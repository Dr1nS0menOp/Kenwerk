// SPDX-License-Identifier: Apache-2.0

// Package ai connects the installation to one AI model that a system administrator chose, and lets
// people start a page with it (spec 127, wave CR4). It holds the connection with its sealed key, the
// notice each person accepts before anything of theirs is sent, the limits, and the request itself:
// the person's words and the pages they chose go out in one call, and only a whole answer becomes an
// unpublished page. Everything but the adapter in openai.go knows no provider.
package ai

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// KindOpenAICompatible is the one kind of connection there is; wave CR4b adds two.
const KindOpenAICompatible = "openai_compatible"

// Who may use the AI (PLT-186).
const (
	EveryoneButGuests = "everyone_but_guests"
	ChosenGroups      = "chosen_groups"
)

// The audit events of this package (spec 127, D94). None holds a request, an answer or a page's text.
const (
	ActionConnectionChanged  = "ai_connection.changed"
	ActionConnectionRemoved  = "ai_connection.removed"
	ActionConnectionSwitched = "ai_connection.switched"
	ActionConnectionChecked  = "ai_connection.checked"
	ActionNoticeAccepted     = "ai.notice_accepted"
	ActionRequestStarted     = "ai.request_started"
	ActionRequest            = "ai.request"
)

// KeyContext is what the key of a connection is sealed for.
func KeyContext(connection string) string { return "ai provider key " + connection }

const (
	// writeTimeout bounds one request to the AI, its answer included (D90).
	writeTimeout = 120 * time.Second
	// checkTimeout bounds the request of a check.
	checkTimeout = 30 * time.Second
	// placeHeld is how long a request holds its place when its node stopped: longer than the request
	// and what follows it can last (D88).
	placeHeld = 3 * time.Minute
	// maxConvertWait is how long a whole answer waits for a place to become a page.
	maxConvertWait = 15 * time.Second
	// closingTimeout bounds what is stored after a request ended, also when its person left.
	closingTimeout = 10 * time.Second
	// MaxDuration is the longest a request can last once it was sent. Every limit around one is longer.
	MaxDuration = writeTimeout + maxConvertWait + closingTimeout
)

// Identity is what this package needs of the people of the installation.
type Identity interface {
	GetUser(ctx context.Context, q db.Querier, id uuid.UUID) (identity.UserDetail, error)
	GroupsOfIn(ctx context.Context, q db.Querier, userID uuid.UUID) ([]identity.MemberGroup, error)
}

// Pages is what this package needs of the pages: the text of one a person may read, and a new one.
type Pages interface {
	MayWriteHere(ctx context.Context, c identity.Caller, spaceID uuid.UUID, parent *uuid.UUID) error
	TextToSend(ctx context.Context, c identity.Caller, id uuid.UUID) (pages.SendableText, error)
	AddWritten(ctx context.Context, c identity.Caller, in pages.Written, also func(pgx.Tx, pages.Page) error) (pages.Page, error)
}

// Options connect the service to the rest of the installation.
type Options struct {
	Sealer   settings.Sealer
	Outward  *outward.Service
	Identity Identity
	Pages    Pages
	// EnvironmentKey is KENWERK_AI_KEY; when KeyLock is set it wins over the stored key, and the form
	// shows it locked. It belongs to the server of EnvironmentAddress, KENWERK_AI_ADDRESS, and goes
	// to no other one.
	EnvironmentKey     string
	EnvironmentAddress string
	KeyLock            *settings.Lock
	// Client replaces the fenced client of a connection; only tests set it, to reach a fake provider.
	Client func(base *url.URL, internal bool) *http.Client
	// MarkdownPlaces holds a place for every text being converted, shared with what people paste.
	MarkdownPlaces chan struct{}
	Log            *slog.Logger
}

// Service keeps the connection and runs the requests.
type Service struct {
	pool db.Pool
	o    Options
	// checking lets this node run one check at a time.
	checking chan struct{}
	// timeout is writeTimeout; tests shorten it.
	timeout time.Duration
	// convertWait is maxConvertWait; tests shorten it.
	convertWait time.Duration
}

// NewService builds the service.
func NewService(pool db.Pool, o Options) *Service {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.MarkdownPlaces == nil {
		o.MarkdownPlaces = make(chan struct{}, 1)
	}
	return &Service{pool: pool, o: o, checking: make(chan struct{}, 1), timeout: writeTimeout, convertWait: maxConvertWait}
}

// provider is the adapter of a connection, whose calls go through the fence of internal/outward.
func (s *Service) provider(conn Connection, timeout time.Duration) (Provider, error) {
	base, err := url.Parse(conn.Address)
	if err != nil {
		return nil, err
	}
	key, err := s.key(conn)
	if err != nil {
		return nil, err
	}
	client := s.o.Outward.ConnectionClient
	if s.o.Client != nil {
		client = func(base *url.URL, internal bool, _ time.Duration) *http.Client { return s.o.Client(base, internal) }
	}
	return openAICompatible{client: client(base, conn.InternalNetwork, timeout), base: conn.Address, model: conn.Model, key: key}, nil
}

// errNotOffered answers a person who may not use the AI as if there were none, which is also what
// the menu shows them.
func errNotOffered() error {
	return &apperr.Error{Kind: apperr.KindNotFound, Code: "ai_not_offered", Message: "No AI is offered to you on this instance."}
}

// mayUse is the one rule of who may use the AI: an active person, not a guest while everyone but
// guests may, or a member of a chosen group (PLT-186).
func (s *Service) mayUse(ctx context.Context, person uuid.UUID, conn Connection) error {
	u, err := s.o.Identity.GetUser(ctx, s.pool, person)
	if err != nil {
		return err
	}
	if u.Status != identity.StatusActive {
		return errNotOffered()
	}
	if conn.Who == EveryoneButGuests {
		if u.Type == identity.TypeGuest {
			return errNotOffered()
		}
		return nil
	}
	groups, err := s.o.Identity.GroupsOfIn(ctx, s.pool, person)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(groups, func(g identity.MemberGroup) bool { return slices.Contains(conn.Groups, g.ID) }) {
		return errNotOffered()
	}
	return nil
}

// usable is the connection when it is on and this person may use it.
func (s *Service) usable(ctx context.Context, c identity.Caller) (Connection, error) {
	conn, err := s.current(ctx, s.pool)
	if apperr.IsNotFound(err) || (err == nil && !conn.Enabled) {
		return Connection{}, errNotOffered()
	}
	if err != nil {
		return Connection{}, err
	}
	return conn, s.mayUse(ctx, c.UserID, conn)
}

// Offer is what the menu shows a person: the name of the AI they may write with, or that there is none
// for them. NoneIsOn says no AI is on at all, which is when a system administrator is asked to
// connect one (D19).
type Offer struct {
	Name     string
	NoneIsOn bool
}

// OfferFor reads the offer to a person.
func (s *Service) OfferFor(ctx context.Context, c identity.Caller) (Offer, error) {
	conn, err := s.current(ctx, s.pool)
	if apperr.IsNotFound(err) || (err == nil && !conn.Enabled) {
		return Offer{NoneIsOn: true}, nil
	}
	if err != nil {
		return Offer{}, err
	}
	err = s.mayUse(ctx, c.UserID, conn)
	if apperr.IsNotFound(err) {
		return Offer{}, nil
	}
	return Offer{Name: conn.Name}, err
}
