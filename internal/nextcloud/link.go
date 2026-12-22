// SPDX-License-Identifier: Apache-2.0

package nextcloud

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// A link goes through Nextcloud's own sign-in and consent (PLT-198). The person's session starts it
// and Kenwerk keeps a single-use state, valid ten minutes, with the person, the connection and the
// PKCE verifier; a separate flow cookie carries a random binding. The session cookie is SameSite
// Strict and does not come back on the return from Nextcloud, so the callback trusts only the state
// and the binding together. It stores no account: it leaves the pair waiting, and the person confirms
// it from their own session in the browser that came back (spec 127, D50, D54).

const (
	challengeKind = "nextcloud_link"
	flowTTL       = 10 * time.Minute
)

// The purposes of a round trip through Nextcloud: a person links an account, or a system
// administrator's Check proves that the client id, the secret and the redirect address work. A
// check keeps no token (D52).
const (
	purposeLink  = "link"
	purposeCheck = "check"
)

// Where the browser goes after a return, each a fixed path of this installation.
const (
	PathLinkConfirm = "/me/tools?link=confirm"
	PathLinkFailed  = "/me/tools?link=failed"
	PathCheckWorked = "/admin/connections?check=working"
	PathCheckFailed = "/admin/connections?check=failed"
)

// LandingKind says which of the fixed paths a return ends at. It is a closed set, and the web layer
// turns it into a path by a switch over constants, so nothing a return carries, from the query or
// from its state, can become the address the browser is sent to.
type LandingKind int

// The kinds of landing. A failed link is the zero value, so a Landing nobody filled in still ends
// at a failure.
const (
	LandingLinkFailed LandingKind = iota
	LandingLinkConfirm
	LandingCheckWorked
	LandingCheckFailed
)

// flow is what the state of a round trip keeps: the binding of the flow cookie, the connection as
// it was when the round trip started, and the PKCE verifier, which never leaves this installation.
type flow struct {
	Binding    string `json:"binding"`
	Connection string `json:"connection"`
	Address    string `json:"address"`
	ClientID   string `json:"client_id"`
	Verifier   string `json:"verifier"`
	Purpose    string `json:"purpose"`
}

// names says whether conn is still the connection the round trip started with: the same row, at the
// same address, with the same OAuth client.
func (f flow) names(conn Connection) bool {
	return conn.ID.String() == f.Connection && conn.Address == f.Address && conn.ClientID == f.ClientID
}

// Started is where to send the browser, and the binding the flow cookie must carry back.
type Started struct {
	Redirect string `json:"redirect"`
	Binding  string `json:"-"`
}

// StartLink begins linking the caller's account, from their own session.
func (s *Service) StartLink(ctx context.Context, c identity.Caller) (Started, error) {
	conn, err := s.current(ctx, s.pool)
	if err != nil {
		return Started{}, err
	}
	if err := s.MayLink(ctx, s.pool, c.UserID, conn); err != nil {
		return Started{}, err
	}
	return s.start(ctx, c.UserID, conn, purposeLink)
}

// StartCheck begins the sign-in of a Check, with the system administrator's own Nextcloud account.
func (s *Service) StartCheck(ctx context.Context, c identity.Caller, id uuid.UUID) (Started, error) {
	conn, err := s.byID(ctx, s.pool, id)
	if err != nil {
		return Started{}, err
	}
	return s.start(ctx, c.UserID, conn, purposeCheck)
}

func (s *Service) start(ctx context.Context, person uuid.UUID, conn Connection, purpose string) (Started, error) {
	base, err := url.Parse(conn.Address)
	if err != nil {
		return Started{}, err
	}
	f := flow{Binding: oauth2.GenerateVerifier(), Connection: conn.ID.String(), Address: conn.Address,
		ClientID: conn.ClientID, Verifier: oauth2.GenerateVerifier(), Purpose: purpose}
	state, err := s.o.Identity.NewChallenge(ctx, s.pool, challengeKind, &person, f, flowTTL)
	if err != nil {
		return Started{}, err
	}
	conf := oauthConfig(base, conn.ClientID, "", s.RedirectAddress())
	return Started{Redirect: conf.AuthCodeURL(state, oauth2.S256ChallengeOption(f.Verifier)), Binding: f.Binding}, nil
}

// Return is what the callback received: never logged or audited as it is.
type Return struct {
	State         string
	Code          string
	ProviderError string
	// Binding is the value of the flow cookie, or empty when none came back.
	Binding string
	Meta    identity.RequestMeta
}

// Landing is where the browser goes after a return, and what the flow cookie carries from then on:
// the offer of an account to confirm from the person's session, or nothing.
type Landing struct {
	Kind  LandingKind
	Offer string
}

// providerError is the form of an OAuth error code, which is all of Nextcloud's error the audit keeps.
var providerError = regexp.MustCompile(`^[a-z_]{1,64}$`)

// Callback finishes a return from Nextcloud and says where the browser goes. It admits a return
// only with an unused, unexpired state whose binding matches the flow cookie; the state is spent
// either way. An unknown state is logged without the code and not audited, since anyone may send
// one; a refusal of a known state is audited with its reason, as the person's own event.
func (s *Service) Callback(ctx context.Context, in Return) (Landing, error) {
	var f flow
	person, err := s.o.Identity.TakeChallenge(ctx, s.pool, challengeKind, in.State, &f)
	if errors.Is(err, identity.ErrInvalidCredentials) || (err == nil && person == nil) {
		s.o.Log.Info("a return from Nextcloud was refused", "reason", "bad_state")
		return Landing{Kind: LandingLinkFailed}, nil
	}
	if err != nil {
		return Landing{Kind: LandingLinkFailed}, err
	}
	c := identity.Caller{UserID: *person, Meta: in.Meta}
	reason, err := s.admit(ctx, c, f, in)
	if err != nil {
		return failed(f), err
	}
	if reason != "" {
		return failed(f), s.refuse(ctx, c, f, reason)
	}
	return s.finish(ctx, c, f, in.Code)
}

// failed is where a refused or failed return of f goes.
func failed(f flow) Landing {
	if f.Purpose == purposeCheck {
		return Landing{Kind: LandingCheckFailed}
	}
	return Landing{Kind: LandingLinkFailed}
}

// admit checks everything about a return that needs no call to Nextcloud, and answers the reason
// of a refusal.
func (s *Service) admit(ctx context.Context, c identity.Caller, f flow, in Return) (string, error) {
	if reason := admitReturn(f, in); reason != "" {
		return reason, nil
	}
	conn, err := s.current(ctx, s.pool)
	if apperr.IsNotFound(err) {
		return "no_connection", nil
	}
	if err != nil {
		return "", err
	}
	if !f.names(conn) {
		return "other_connection", nil
	}
	return s.admitPerson(ctx, c, f, conn)
}

// admitReturn checks the return itself: the binding of the flow cookie, Nextcloud's own refusal and
// the code. Only the form of Nextcloud's error code is kept, never its text.
func admitReturn(f flow, in Return) string {
	if in.Binding == "" || subtle.ConstantTimeCompare([]byte(in.Binding), []byte(f.Binding)) != 1 {
		return "bad_binding"
	}
	if in.ProviderError != "" {
		if !providerError.MatchString(in.ProviderError) {
			return "provider_error:unknown"
		}
		return "provider_error:" + in.ProviderError
	}
	if in.Code == "" {
		return "no_code"
	}
	return ""
}

// admitPerson checks that the person who started the round trip may still finish it: link now, or,
// for a check, still hold System administrator.
func (s *Service) admitPerson(ctx context.Context, c identity.Caller, f flow, conn Connection) (string, error) {
	switch f.Purpose {
	case purposeLink:
		err := s.MayLink(ctx, s.pool, c.UserID, conn)
		if isForbidden(err) {
			return "may_not_link", nil
		}
		return "", err
	case purposeCheck:
		ok, err := s.o.Identity.HasGlobalPermission(ctx, c.UserID, identity.PermSystemAdministrator)
		if err != nil || ok {
			return "", err
		}
		return "not_system_administrator", nil
	default:
		return "bad_state", nil
	}
}

// refuse records a refused return: as the person's refused link, or as a check that failed.
func (s *Service) refuse(ctx context.Context, c identity.Caller, f flow, reason string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if f.Purpose == purposeCheck {
			return s.refuseCheck(ctx, tx, c, f, reason)
		}
		_, err := audit.Record(ctx, tx, c.Event(ActionLinkRefused, "tool_connection", f.Connection, "",
			map[string]any{"kind": Kind, "reason": reason}))
		return err
	})
}

// refuseCheck records a check whose sign-in failed. Only a refused client changes the status: the
// other reasons say nothing about the connection itself.
func (s *Service) refuseCheck(ctx context.Context, tx pgx.Tx, c identity.Caller, f flow, reason string) error {
	if id, err := uuid.Parse(f.Connection); err == nil && reason == reasonInvalidClient {
		if err := s.setStatus(ctx, tx, id, StatusRefused); err != nil {
			return err
		}
	}
	_, err := audit.Record(ctx, tx, c.Event(ActionConnectionChecked, "tool_connection", f.Connection, "",
		map[string]any{"kind": Kind, "signed_in": false, "reason": reason}))
	return err
}

// remote is how this package reaches a connection: its address, its fenced client, and its OAuth
// client with the secret in force.
type remote struct {
	base   *url.URL
	client *http.Client
	conf   *oauth2.Config
}

func (s *Service) remoteOf(conn Connection) (remote, error) {
	base, err := url.Parse(conn.Address)
	if err != nil {
		return remote{}, err
	}
	secret, err := s.secret(conn)
	if err != nil {
		return remote{}, err
	}
	return remote{base: base, client: s.client(base, conn.InternalNetwork),
		conf: oauthConfig(base, conn.ClientID, secret, s.RedirectAddress())}, nil
}

// finish exchanges the code through the connection's client, still the one the round trip started
// with, and records the status of a check or leaves a link waiting for the person to confirm it.
func (s *Service) finish(ctx context.Context, c identity.Caller, f flow, code string) (Landing, error) {
	conn, err := s.current(ctx, s.pool)
	if err != nil {
		return failed(f), err
	}
	if !f.names(conn) {
		return failed(f), s.refuse(ctx, c, f, "other_connection")
	}
	r, err := s.remoteOf(conn)
	if err != nil {
		return failed(f), err
	}
	pair, reason := exchange(ctx, r.client, r.conf, grant{code: code, verifier: f.Verifier}, time.Now())
	if reason != "" {
		return failed(f), s.refuse(ctx, c, f, reason)
	}
	if f.Purpose == purposeCheck {
		return Landing{Kind: LandingCheckWorked}, s.checkWorked(ctx, c, conn)
	}
	remoteUser, reason := currentUser(ctx, r.client, r.base, pair.access)
	if reason != "" {
		return failed(f), s.refuse(ctx, c, f, "user_"+reason)
	}
	offer, err := s.park(ctx, c.UserID, conn, remoteUser, pair)
	if err != nil {
		return failed(f), err
	}
	return Landing{Kind: LandingLinkConfirm, Offer: offer}, nil
}

// checkWorked records that the sign-in of a check worked.
func (s *Service) checkWorked(ctx context.Context, c identity.Caller, conn Connection) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.setStatus(ctx, tx, conn.ID, StatusWorking); err != nil {
			return err
		}
		_, err := audit.Record(ctx, tx, c.Event(ActionConnectionChecked, "tool_connection", conn.ID.String(), "",
			map[string]any{"kind": Kind, "signed_in": true}))
		return err
	})
}

// sealedPair is a token pair sealed for its connection and person, with the end of the access token.
type sealedPair struct {
	access, refresh []byte
	expires         time.Time
}

func (s *Service) sealPair(conn, person uuid.UUID, pair tokens) (sealedPair, error) {
	access, err := s.o.Sealer.Seal([]byte(pair.access), AccessTokenContext(conn.String(), person.String()))
	if err != nil {
		return sealedPair{}, err
	}
	refreshToken, err := s.o.Sealer.Seal([]byte(pair.refresh), RefreshTokenContext(conn.String(), person.String()))
	if err != nil {
		return sealedPair{}, err
	}
	return sealedPair{access: access, refresh: refreshToken, expires: pair.expires}, nil
}

// Unlink deletes the caller's account and its tokens at once. Nextcloud offers no documented way
// for a client to revoke a token, so the screen tells the person where to remove the access there.
func (s *Service) Unlink(ctx context.Context, c identity.Caller) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var conn uuid.UUID
		err := tx.QueryRow(ctx, `DELETE FROM tool_accounts a USING tool_connections c
			WHERE a.connection_id = c.id AND c.kind = $2 AND a.user_id = $1 RETURNING a.connection_id`, c.UserID, Kind).Scan(&conn)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		_, err = audit.Record(ctx, tx, c.Event(ActionUnlinked, "tool_connection", conn.String(), "", map[string]any{"kind": Kind}))
		return err
	})
}

// MyTool is the Nextcloud as Connected tools shows it to one person: never a token.
type MyTool struct {
	ConnectionID uuid.UUID  `json:"connection_id"`
	Name         string     `json:"name"`
	Address      string     `json:"address"`
	MayLink      bool       `json:"may_link"`
	Account      *MyAccount `json:"account"`
}

// MyAccount is the person's linked account.
type MyAccount struct {
	RemoteUser  string     `json:"remote_user"`
	LinkedAt    time.Time  `json:"linked_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	NeedsRelink bool       `json:"needs_relink"`
}

// Mine lists the tool the caller may link, with their account where they linked one. A person the
// connection no longer lets link sees the tool only while they still have an account there, with
// may_link false, so they can unlink it; the account is not used for them (NAV-004, deny by default).
func (s *Service) Mine(ctx context.Context, c identity.Caller) ([]MyTool, error) {
	conn, err := s.current(ctx, s.pool)
	if apperr.IsNotFound(err) {
		return []MyTool{}, nil
	}
	if err != nil {
		return nil, err
	}
	mayLink := true
	switch err := s.MayLink(ctx, s.pool, c.UserID, conn); {
	case isForbidden(err):
		mayLink = false
	case err != nil:
		return nil, err
	}
	account, err := s.accountOf(ctx, c.UserID, conn.ID)
	if err != nil {
		return nil, err
	}
	if !mayLink && account == nil {
		return []MyTool{}, nil
	}
	return []MyTool{{ConnectionID: conn.ID, Name: conn.Name, Address: conn.Address, MayLink: mayLink, Account: account}}, nil
}

// accountOf is the person's account at the connection, or nil when they have none.
func (s *Service) accountOf(ctx context.Context, person, conn uuid.UUID) (*MyAccount, error) {
	var a MyAccount
	err := s.pool.QueryRow(ctx, `SELECT remote_user, linked_at, last_used_at, needs_relink FROM tool_accounts
		WHERE user_id = $1 AND connection_id = $2`, person, conn).Scan(&a.RemoteUser, &a.LinkedAt, &a.LastUsedAt, &a.NeedsRelink)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func isForbidden(err error) bool {
	e, ok := apperr.As(err)
	return ok && e.Kind == apperr.KindForbidden
}
