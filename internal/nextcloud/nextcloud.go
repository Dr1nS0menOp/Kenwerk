// SPDX-License-Identifier: Apache-2.0

// Package nextcloud connects the installation to an existing Nextcloud (spec 127, wave NC1): the
// connection a system administrator sets in the administration's Connections section, the account
// each person links to it through Nextcloud's OAuth sign-in, and the tokens of those accounts, sealed
// and refreshed under a short lease so two nodes never spend one refresh token. Kenwerk never runs
// Nextcloud. Tokens are opened only inside this package, and no function returns one to a route.
package nextcloud

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// Kind is the kind of tool of a Nextcloud connection, the only kind there is (spec 127, D24).
const Kind = "nextcloud"

// The audit and outbox events of this package (spec 127, "Permissions and audit"). The names of a
// connection start with tool_connection, because connection.changed is already the event of the
// helper services of spec 101 (D46).
const (
	ActionConnectionAdded   = "tool_connection.added"
	ActionConnectionChanged = "tool_connection.changed"
	ActionConnectionChecked = "tool_connection.checked"
	ActionConnectionRemoved = "tool_connection.removed"
	ActionLinked            = "tool_account.linked"
	ActionUnlinked          = "tool_account.unlinked"
	ActionLinkRefused       = "tool_account.link_refused"
	ActionRelinkNeeded      = "tool_account.relink_needed"
)

// CallbackPath is where Nextcloud sends the browser back to; the form of the connection shows it
// with the public address in front, for Nextcloud's administrator to register.
const CallbackPath = "/api/v1/tools/nextcloud/callback"

// FlowCookiePath is the path of the flow cookie. It is the root, as the __Host- prefix requires on https,
// so no neighbouring site can set a cookie of that name for this installation (spec 127, D54).
const FlowCookiePath = "/"

// The statuses of a connection, in words on the list (PLT-154).
const (
	StatusNotChecked   = "not_checked"
	StatusWorking      = "working"
	StatusNotReachable = "not_reachable"
	StatusRefused      = "refused"
)

// ClientSecretContext is what the client secret of a connection is sealed for.
//
//nolint:gosec // G101: names a purpose, it is no credential.
func ClientSecretContext(connection string) string { return "nextcloud client secret " + connection }

// AccessTokenContext and RefreshTokenContext are what a person's two tokens are sealed for; each is
// bound to its column, its connection and its person, so no sealed value opens in another place (D49).
func AccessTokenContext(connection, person string) string {
	return "nextcloud access token " + connection + "/" + person
}

// RefreshTokenContext is the purpose of a sealed refresh token; see AccessTokenContext.
func RefreshTokenContext(connection, person string) string {
	return "nextcloud refresh token " + connection + "/" + person
}

// Identity is what this package needs of the people of the installation.
type Identity interface {
	GetUser(ctx context.Context, q db.Querier, id uuid.UUID) (identity.UserDetail, error)
	GroupsOfIn(ctx context.Context, q db.Querier, userID uuid.UUID) ([]identity.MemberGroup, error)
	HasGlobalPermission(ctx context.Context, userID uuid.UUID, permission string) (bool, error)
	NewChallenge(ctx context.Context, q db.Querier, kind string, userID *uuid.UUID, data any, ttl time.Duration) (string, error)
	TakeChallenge(ctx context.Context, q db.Querier, kind, token string, data any) (*uuid.UUID, error)
	DeleteChallengesOf(ctx context.Context, userID uuid.UUID, kinds ...string) error
}

// Options connect the service to the rest of the installation.
type Options struct {
	Sealer   settings.Sealer
	Outward  *outward.Service
	Identity Identity
	// PublicOrigin is the address of this installation, which the redirect address starts with.
	PublicOrigin string
	// EnvironmentSecret is KENWERK_NEXTCLOUD_CLIENT_SECRET; when SecretLock is set it wins over the
	// stored secret, and the form shows it locked.
	EnvironmentSecret string
	SecretLock        *settings.Lock
	// Client replaces the fenced client of a connection; only tests set it, to reach a stub.
	Client func(base *url.URL, internal bool) *http.Client
	Log    *slog.Logger
}

// Service keeps the Nextcloud connection and the accounts linked to it.
type Service struct {
	pool db.Pool
	o    Options
	// refreshing bounds the refreshes this node runs at once (spec 127, Failure modes).
	refreshing chan struct{}
	// waitStep and waitFor are how often and how long a node that did not get the lease looks for
	// the pair another node writes; tests shorten them.
	waitStep, waitFor time.Duration
}

// maxRefreshesPerNode is how many refreshes one node runs at once.
const maxRefreshesPerNode = 4

// NewService builds the service.
func NewService(pool db.Pool, o Options) *Service {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Service{pool: pool, o: o, refreshing: make(chan struct{}, maxRefreshesPerNode),
		waitStep: 200 * time.Millisecond, waitFor: 3 * time.Second}
}

// RedirectAddress is the address Nextcloud's administrator registers for the OAuth client.
func (s *Service) RedirectAddress() string { return s.o.PublicOrigin + CallbackPath }

// client is the client that reaches a connection: bound to its host, through internal/outward.
func (s *Service) client(base *url.URL, internal bool) *http.Client {
	if s.o.Client != nil {
		return s.o.Client(base, internal)
	}
	return s.o.Outward.ConnectionClient(base, internal, callTimeout)
}

// errNoConnection answers a person or a route when no Nextcloud is connected.
func errNoConnection() error {
	return &apperr.Error{Kind: apperr.KindNotFound, Code: "no_connection", Message: "No Nextcloud is connected to this instance."}
}

// errMayNotLink answers a person whom the connection does not let link an account.
func errMayNotLink() error {
	return &apperr.Error{Kind: apperr.KindForbidden, Code: "may_not_link",
		Message: "An administrator has not let you link an account to this Nextcloud."}
}

// MayLink is the one rule of who may link an account (spec 127, "Permissions and audit"): an
// active person, not a guest when the connection lets everyone but guests, or a member of a chosen
// group. A person who may not is refused; nothing is assumed when the rule cannot be read.
func (s *Service) MayLink(ctx context.Context, q db.Querier, person uuid.UUID, conn Connection) error {
	u, err := s.o.Identity.GetUser(ctx, q, person)
	if err != nil {
		return err
	}
	if u.Status != identity.StatusActive || u.Type == identity.TypeService {
		return errMayNotLink()
	}
	if conn.LinkWho == LinkEveryoneButGuests {
		if u.Type == identity.TypeGuest {
			return errMayNotLink()
		}
		return nil
	}
	groups, err := s.o.Identity.GroupsOfIn(ctx, q, person)
	if err != nil {
		return err
	}
	for _, g := range groups {
		if slices.Contains(conn.LinkGroups, g.ID) {
			return nil
		}
	}
	return errMayNotLink()
}
