// SPDX-License-Identifier: Apache-2.0

package assistants

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"authelia.com/provider/oauth2"
	"authelia.com/provider/oauth2/handler/cimd"
	"authelia.com/provider/oauth2/handler/rfc7591"
	"github.com/google/uuid"
	"github.com/hashicorp/go-retryablehttp"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/settings"
)

const (
	maxClientName   = 100
	maxRedirectURIs = 10
	maxRedirectURI  = 2000
	// metadataFetchTimeout bounds one fetch of a published client document (spec 096).
	metadataFetchTimeout = 5 * time.Second
)

// The kinds of app.
const (
	KindRegistered = "registered"
	KindMetadata   = "metadata"
)

// OfferedScopes are the scopes an app may ask for: those a token may hold, of both styles (spec
// 129, D15). offline_access is accepted for apps that ask for it, and means nothing more, as every
// connection refreshes.
var OfferedScopes = slices.Concat(identity.ChoosableScopes, identity.ChoosableGranularScopes())

const scopeOfflineAccess = "offline_access"

// askableScopes are the scopes a request of an app may name.
func askableScopes() []string { return append(slices.Clone(OfferedScopes), scopeOfflineAccess) }

// derive gives a key for one purpose from the token key.
func derive(key []byte, purpose string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("kenwerk assistants " + purpose))
	return mac.Sum(nil)
}

// client is an app as the library sees it: public, with exact redirect addresses, allowed only
// the one resource of the instance.
type client struct {
	*oauth2.DefaultClient
	name         string
	kind         string
	trustedAdmin bool
}

// GetApplicationType makes every app a web app for the library, which then compares redirect
// addresses exactly, also on the computer the app runs on (spec 096: exact match only).
func (c *client) GetApplicationType() string { return "web" }

func newClient(id, name, kind string, redirects []string, trustedAdmin bool, resource string) *client {
	return &client{DefaultClient: &oauth2.DefaultClient{
		ID: id, RedirectURIs: redirects, Public: true,
		GrantTypes:    []string{"authorization_code", "refresh_token"},
		ResponseTypes: []string{"code"},
		Scopes:        askableScopes(),
		Resource:      []string{resource},
	}, name: name, kind: kind, trustedAdmin: trustedAdmin}
}

// metadataClient is an app known by the document it publishes at its client id. The document
// may not grant itself a resource, so the instance gives it the one it has.
//
// Its application type is the one the document names. For a native app the library then accepts
// another port on a listed http address of the computer the app runs on, and nothing else that
// differs, as such an app takes the port that is free at that moment (spec 096, D38; RFC 8252,
// section 7.3).
type metadataClient struct {
	*cimd.Client
	resource string
}

func (c *metadataClient) GetResource() oauth2.Arguments { return oauth2.Arguments{c.resource} }

// GetScopes are the scopes the app may ask for. A document that lists none Kenwerk knows says nothing about them
// (RFC 7591, section 2, leaves the set to the server), so such an app may ask for what an app that
// an administrator added may. The person still chooses on the consent screen.
func (c *metadataClient) GetScopes() oauth2.Arguments {
	if listed := c.Client.GetScopes(); len(listed) > 0 {
		return listed
	}
	return askableScopes()
}

type metadataStrategy struct{ resource string }

func (m metadataStrategy) NewClient(ctx context.Context, record *oauth2.ClientIDMetadataDocumentRecord) (oauth2.Client, error) {
	built, err := cimd.DefaultClientStrategy{}.NewClient(ctx, record)
	if err != nil {
		return nil, err
	}
	c, ok := built.(*cimd.Client)
	if !ok {
		return nil, errors.New("assistants: unexpected client of a published document")
	}
	return &metadataClient{Client: c, resource: m.resource}, nil
}

// documentValidator holds a published document to every check of the library, except that a native
// app may list http on localhost. The library refuses that name and accepts 127.0.0.1 and [::1],
// while apps in use publish both (spec 096, D38).
type documentValidator struct {
	library oauth2.ClientRegistrationValidator
}

// ValidateClientRegistrationMetadata checks a copy of the document in which http on localhost
// reads https: the document that is kept stays as published.
func (v documentValidator) ValidateClientRegistrationMetadata(ctx context.Context, c oauth2.Client, metadata *oauth2.ClientRegistrationMetadata) error {
	checked := *metadata
	checked.RedirectURIs = slices.Clone(metadata.RedirectURIs)
	for i, raw := range checked.RedirectURIs {
		checked.RedirectURIs[i] = localhostOverHTTPS(raw)
	}
	return v.library.ValidateClientRegistrationMetadata(ctx, c, &checked)
}

// localhostOverHTTPS is raw with https for http when its host is localhost, and raw itself for any
// other address. The host stays, because the library also counts the hosts of a document. A web
// app gains nothing by it: the library refuses localhost to a web app over https as well.
func localhostOverHTTPS(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() != "localhost" {
		return raw
	}
	u.Scheme = "https"
	return u.String()
}

// metadataResolver resolves an app by the document it publishes, through the outward client of
// the instance: never to a private or local address unless the operator allows that, no
// redirects, at most 5 kB and 5 seconds, kept at most a day (spec 096).
func (s *Service) metadataResolver(o Options) (*cimd.Resolver, error) {
	httpClient := o.MetadataClient
	if httpClient == nil {
		httpClient = o.Outward.Client(metadataFetchTimeout)
	}
	fetcher := retryablehttp.NewClient()
	fetcher.HTTPClient = httpClient
	fetcher.RetryMax = 0
	// The library logs nothing of a fetch through this client.
	fetcher.Logger = nil
	validator := documentValidator{library: rfc7591.NewLocalMetadataDocumentValidator(s.config)}
	return cimd.NewResolver(cimd.Config{
		Storage:                  s.store,
		HTTPClient:               fetcher,
		Policy:                   s.metadataPolicy,
		Strategy:                 metadataStrategy{resource: s.resource},
		Validators:               []oauth2.ClientRegistrationValidator{validator},
		ValidatorConfig:          s.config,
		Scopes:                   askableScopes(),
		GrantTypes:               []string{"authorization_code", "refresh_token"},
		ResponseTypes:            []string{"code"},
		TokenEndpointAuthMethods: []string{authMethodNone},
		FetchTimeout:             metadataFetchTimeout,
		MaxBodyBytes:             cimd.DefaultMaxBodyBytes,
		MaxLifespan:              cimd.DefaultMaxLifespan,
	})
}

// metadataPolicy applies the administrator's choice before anything is fetched: only the apps
// added here, or any app that publishes its details outside a blocked domain.
func (s *Service) metadataPolicy(ctx context.Context, id *url.URL) error {
	a, err := s.assistantSettings(ctx)
	if err != nil {
		return err
	}
	if a.ClientsInForce() == settings.AssistantClientsRegistered {
		return oauth2.ErrInvalidClient.WithHint("Only apps an administrator added may connect to this instance.")
	}
	if a.Blocks(id.Hostname()) {
		return oauth2.ErrInvalidClient.WithHint("An administrator blocked apps from this domain.")
	}
	return nil
}

func (s *Service) assistantSettings(ctx context.Context) (settings.Assistants, error) {
	a := settings.DefaultAssistants
	err := s.settings.ReadSection(ctx, settings.SectionAssistants, &a)
	return a, err
}

// Client is an app as the administration lists it.
type Client struct {
	ID           uuid.UUID  `json:"id"`
	ClientID     string     `json:"client_id"`
	Kind         string     `json:"kind"`
	Name         string     `json:"name"`
	RedirectURIs []string   `json:"redirect_uris"`
	TrustedAdmin bool       `json:"trusted_admin"`
	FetchedAt    *time.Time `json:"fetched_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// NewRegisteredClient is what an administrator enters to add an app.
type NewRegisteredClient struct {
	Name         string
	RedirectURIs []string
	TrustedAdmin bool
}

func (in NewRegisteredClient) valid() (NewRegisteredClient, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > maxClientName || strings.ContainsAny(in.Name, "\r\n\x00") {
		return in, apperr.Invalid("An app needs a name of at most 100 characters.")
	}
	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > maxRedirectURIs {
		return in, apperr.Invalid("An app needs one to ten redirect addresses.")
	}
	for _, raw := range in.RedirectURIs {
		if !validRedirect(raw) {
			return in, apperr.Invalid("A redirect address is a full https address, or http on localhost, without a fragment.")
		}
	}
	return in, nil
}

// validRedirect says whether an administrator may register raw as a redirect address: a full
// address over https, or http on the computer the app runs on, without a user or a fragment.
func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= maxRedirectURI && u.Host != "" && u.Fragment == "" && u.User == nil &&
		secureRedirect(context.Background(), u)
}

// RegisterClient adds an app an administrator trusts by name and redirect addresses. Its client
// id is new and is what the person types into the app. The route asks for administrator.
func (s *Service) RegisterClient(ctx context.Context, c identity.Caller, in NewRegisteredClient) (Client, error) {
	in, err := in.valid()
	if err != nil {
		return Client{}, err
	}
	out := Client{ID: ids.New(), Kind: KindRegistered, Name: in.Name, RedirectURIs: in.RedirectURIs,
		TrustedAdmin: in.TrustedAdmin, CreatedAt: time.Now().UTC()}
	out.ClientID = out.ID.String()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO assistant_clients (id, client_id, kind, name, redirect_uris, trusted_admin, created_by, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, out.ID, out.ClientID, out.Kind, out.Name, out.RedirectURIs, out.TrustedAdmin,
			c.UserID, out.CreatedAt)
		if err != nil {
			return err
		}
		_, err = audit.Record(ctx, tx, c.Event("assistant.client_added", "assistant_client", out.ID.String(), "",
			map[string]any{"client_id": out.ClientID, "redirect_uris": out.RedirectURIs, "trusted_admin": out.TrustedAdmin}))
		return err
	})
	return out, err
}

// RemoveClient takes an app away and ends every connection it has. The route asks for
// administrator.
func (s *Service) RemoveClient(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var clientID string
		err := tx.QueryRow(ctx, `UPDATE assistant_clients SET removed_at = now()
			WHERE id = $1 AND removed_at IS NULL RETURNING client_id`, id).Scan(&clientID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		if _, err := audit.Record(ctx, tx, c.Event("assistant.client_removed", "assistant_client", id.String(), "",
			map[string]any{"client_id": clientID})); err != nil {
			return err
		}
		return endClientGrants(ctx, tx, c, reasonClientRemoved, clientID)
	})
}

// Clients lists the apps an administrator added and those that connected by their published
// details, newest first.
func (s *Service) Clients(ctx context.Context) ([]Client, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, client_id, kind, name, redirect_uris, trusted_admin, fetched_at, created_at
		FROM assistant_clients WHERE removed_at IS NULL ORDER BY created_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Client, error) {
		var c Client
		err := r.Scan(&c.ID, &c.ClientID, &c.Kind, &c.Name, &c.RedirectURIs, &c.TrustedAdmin, &c.FetchedAt, &c.CreatedAt)
		return c, err
	})
	if out == nil {
		out = []Client{}
	}
	return out, err
}

// clientFor is the app of a request as the consent screen describes it.
func clientFor(c oauth2.Client) (name, kind string, trustedAdmin bool) {
	switch v := c.(type) {
	case *client:
		return v.name, v.kind, v.trustedAdmin
	case *metadataClient:
		if v.DefaultRegisteredClient != nil && v.ClientName != "" {
			return v.ClientName, KindMetadata, false
		}
		return hostOf(v.GetID()), KindMetadata, false
	}
	return hostOf(c.GetID()), KindMetadata, false
}

// hostOf is the host of an address, or the address itself when it has none.
func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}
