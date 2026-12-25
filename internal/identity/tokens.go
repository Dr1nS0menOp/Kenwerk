// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/ids"
)

const (
	// tokenPrefix lets secret scanners find a leaked token.
	tokenPrefix  = "kenwerk_"
	maxTokenLife = 366 * 24 * time.Hour
	// A token always ends, also when nobody chose a date (SEC-156).
	defaultTokenLife = 365 * 24 * time.Hour
	maxTokenName     = 100
	maxTokenLength   = 128
	// MaxTokenSpaces is how many spaces a credential may be limited to (spec 096).
	MaxTokenSpaces = 50
	// MaxLiveTokens is how many tokens that still work an account may hold (ACC-082, spec 102):
	// it keeps the person's list to one screen and bounds revoking them all.
	MaxLiveTokens = 25
)

// Token is a personal access token. The secret is shown once and never stored.
type Token struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	CanWrite bool      `json:"can_write"`
	// Scopes are what the token holds, with the words of an older token as their bundles.
	Scopes []string `json:"scopes"`
	// Style is classic, granular or mixed, by what the token stores (spec 129, D8).
	Style string `json:"style"`
	// Granular are the granular scopes the token reaches (spec 129, section 5.2).
	Granular []string `json:"granular"`
	// Spaces limits the token to these spaces; empty means every space its person reaches.
	Spaces []uuid.UUID `json:"spaces"`
	// Assistant marks a token made for an assistant (spec 096).
	Assistant  bool       `json:"assistant"`
	ExpiresAt  time.Time  `json:"expires_at"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// NewToken is what a person asks for.
type NewToken struct {
	Name     string
	CanWrite bool
	// Scopes says what the token may do: scopes, or the words read, write, export and admin.
	// Left out (nil), CanWrite decides as it always did; an empty list is refused.
	Scopes []string
	// Spaces limits the token to some spaces. Left out, the token reaches every space its
	// person reaches (decided by the product owner on 2026-11-22).
	Spaces    []uuid.UUID
	Assistant bool
	ExpiresAt time.Time
}

func (in NewToken) scopes() ([]string, error) {
	asked := in.Scopes
	if asked != nil && len(asked) == 0 {
		return nil, apperr.Invalid("A token holds at least one scope. Leave scopes out for a token that only reads.")
	}
	if asked == nil {
		asked = []string{ScopeRead}
		if in.CanWrite {
			asked = []string{ScopeRead, ScopeWrite, ScopeExport}
		}
	}
	var held []string
	granular := ChoosableGranularScopes()
	for _, scope := range asked {
		switch {
		case newTokenWords[scope] != nil:
			held = append(held, newTokenWords[scope]...)
		case slices.Contains(ChoosableScopes, scope), slices.Contains(granular, scope):
			held = append(held, scope)
		default:
			return nil, apperr.Invalid("A scope is one of " + scopeChoices() + ", or read, write, export or admin.")
		}
	}
	// What is stored is what was chosen, classic and granular alike, each once, in the order of
	// ExpandScopes: a classic scope keeps growing with its kind of work (spec 129, D6 and D8).
	out := ExpandScopes(held)
	if len(in.Spaces) > 0 && slices.ContainsFunc(out, IsAdminScope) {
		return nil, apperr.Invalid("A token limited to some spaces cannot reach Administration.")
	}
	return out, nil
}

func (s *Service) validToken(in NewToken) (NewToken, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > maxTokenName || strings.ContainsAny(in.Name, "\r\n\x00") {
		return in, apperr.Invalid("A token needs a name of at most 100 characters.")
	}
	now := s.now()
	if in.ExpiresAt.IsZero() {
		in.ExpiresAt = now.Add(defaultTokenLife)
	}
	if !in.ExpiresAt.After(now) || in.ExpiresAt.After(now.Add(maxTokenLife)) {
		return in, apperr.Invalid("A token ends within a year.")
	}
	return in, validSpaces(in.Spaces)
}

// validSpaces checks the space limit asked for: at most MaxTokenSpaces, each named once.
func validSpaces(spaces []uuid.UUID) error {
	if len(spaces) > MaxTokenSpaces {
		return apperr.Invalid("A token can be limited to at most 50 spaces.")
	}
	named := make(map[uuid.UUID]bool, len(spaces))
	for _, id := range spaces {
		if id == uuid.Nil || named[id] {
			return apperr.Invalid("Name each space once.")
		}
		named[id] = true
	}
	return nil
}

// CreateToken makes a token for the caller, and returns its secret once.
func (s *Service) CreateToken(ctx context.Context, c Caller, in NewToken) (Token, string, error) {
	return s.createTokenFor(ctx, c, c.UserID, in)
}

func (s *Service) createTokenFor(ctx context.Context, c Caller, userID uuid.UUID, in NewToken) (Token, string, error) {
	in, err := s.validToken(in)
	if err != nil {
		return Token{}, "", err
	}
	scopes, err := in.scopes()
	if err != nil {
		return Token{}, "", err
	}
	secret := tokenPrefix + randomToken()
	// Spaces is never nil, so the answer says [] for a token of every space.
	t := Token{ID: ids.New(), Name: in.Name, CanWrite: writesContent(scopes), Spaces: append([]uuid.UUID{}, in.Spaces...),
		Assistant: in.Assistant, ExpiresAt: in.ExpiresAt, CreatedAt: s.now()}
	t.describeScopes(scopes)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := refuseExamplePerson(ctx, tx, userID); err != nil {
			return err
		}
		if err := liveTokensBelowLimit(ctx, tx, userID); err != nil {
			return err
		}
		if err := spacesSeenBy(ctx, tx, userID, in.Spaces); err != nil {
			return err
		}
		var limit []uuid.UUID // NULL in the table: every space
		if len(in.Spaces) > 0 {
			limit = in.Spaces
		}
		_, err := tx.Exec(ctx, `INSERT INTO api_tokens (id, user_id, name, token_hash, can_write, scopes, space_ids, assistant, expires_at, created_at, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, t.ID, userID, t.Name, hashToken(secret), t.CanWrite, t.Scopes,
			limit, t.Assistant, t.ExpiresAt, t.CreatedAt, makerOf(c))
		if err != nil {
			return err
		}
		return s.record(ctx, tx, c, "token.created", "user", userID.String(), map[string]any{"token_id": t.ID,
			"can_write": t.CanWrite, "scopes": t.Scopes, "style": t.Style, "space_ids": t.Spaces, "assistant": t.Assistant})
	})
	if err != nil {
		return Token{}, "", err
	}
	return t, secret, nil
}

// describeScopes fills in what a token holds from what it stores: the names, the style and the
// granular expansion.
func (t *Token) describeScopes(stored []string) {
	t.Scopes, t.Style, t.Granular = ExpandScopes(stored), ScopeStyleOf(stored), GrantedScopes(stored).Names()
}

// writesContent says whether stored scopes write content in any way, as can_write always said.
func writesContent(stored []string) bool {
	return GrantedScopes(stored).ContainsFunc(func(name string) bool { return ClassicScopeOf(name) == ScopeContentWrite })
}

// makerOf is who makes a token, for the four eyes of a service account's pending actions (spec
// 096, D60); nil for a token the command line makes. A token a service account makes in an
// approved request is the approving person's: they gave the account that power (D71).
func makerOf(c Caller) *uuid.UUID {
	if via := c.Meta.Via; via != nil && via.ApprovedBy != "" {
		if approver, err := uuid.Parse(via.ApprovedBy); err == nil {
			return &approver
		}
	}
	if c.UserID == uuid.Nil {
		return nil
	}
	return &c.UserID
}

// liveTokensBelowLimit refuses a new token to an account that holds MaxLiveTokens tokens that
// still work. The account's row is locked first, so two tokens made at the same moment count
// each other; tokens over the limit from before it existed keep working.
func liveTokensBelowLimit(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if _, err := tx.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE", userID); err != nil {
		return err
	}
	var live int
	err := tx.QueryRow(ctx, "SELECT count(*) FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now()", userID).
		Scan(&live)
	if err != nil {
		return err
	}
	if live >= MaxLiveTokens {
		return apperr.Conflict("token_limit", fmt.Sprintf("This account holds %d tokens that still work, the most an account may hold. Revoke one first.", MaxLiveTokens))
	}
	return nil
}

// spacesSeenBy refuses a space the person cannot see, as if it did not exist: a limit names
// only spaces the token's person reaches.
func spacesSeenBy(ctx context.Context, tx pgx.Tx, userID uuid.UUID, spaces []uuid.UUID) error {
	if len(spaces) == 0 {
		return nil
	}
	var seen int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM perm_spaces($1, 'space.view', $2) ps`, userID, spaces).Scan(&seen)
	if err != nil {
		return err
	}
	if seen != len(spaces) {
		return apperr.Invalid("A token can be limited only to spaces you can see.")
	}
	return nil
}

// Tokens lists a person's tokens that still work.
func (s *Service) Tokens(ctx context.Context, userID uuid.UUID) ([]Token, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, can_write, scopes, COALESCE(space_ids, '{}'), assistant, expires_at, created_at, last_used_at
		FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now() ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Token, error) {
		var t Token
		var stored []string
		err := r.Scan(&t.ID, &t.Name, &t.CanWrite, &stored, &t.Spaces, &t.Assistant, &t.ExpiresAt, &t.CreatedAt, &t.LastUsedAt)
		t.describeScopes(stored)
		return t, err
	})
	if out == nil {
		out = []Token{}
	}
	return out, err
}

// RevokeToken ends one of the caller's own tokens.
func (s *Service) RevokeToken(ctx context.Context, c Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE api_tokens SET revoked_at = now() WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL", id, c.UserID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound()
		}
		return s.record(ctx, tx, c, "token.revoked", "user", c.UserID.String(), map[string]any{"token_id": id})
	})
}

// RevokeAllTokens ends every token of the caller that still works, in one transaction, and
// records each as a single revoke is (ACC-084). It returns how many it ended.
func (s *Service) RevokeAllTokens(ctx context.Context, c Caller) (int, error) {
	var ended []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE api_tokens SET revoked_at = now()
			WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now() RETURNING id`, c.UserID)
		if err != nil {
			return err
		}
		ended, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		for _, id := range ended {
			if err := s.record(ctx, tx, c, "token.revoked", "user", c.UserID.String(), map[string]any{"token_id": id}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(ended), nil
}

// IsToken says whether a bearer value looks like one of our tokens.
func IsToken(secret string) bool {
	return strings.HasPrefix(secret, tokenPrefix) && len(secret) <= maxTokenLength
}

// AuthenticateToken resolves a token to the person it acts for. Every permission
// check stays the same: a token is that person, within its scopes and spaces.
func (s *Service) AuthenticateToken(ctx context.Context, secret string) (Principal, error) {
	if !IsToken(secret) {
		return Principal{}, ErrNoSession
	}
	var p Principal
	var id uuid.UUID
	var lastUsed *time.Time
	var ofProvider bool
	err := s.pool.QueryRow(ctx, `SELECT t.id, t.can_write, t.scopes, t.space_ids, t.assistant, t.last_used_at,
		       u.id, u.type, u.status, u.email, u.display_name, u.created_at, u.source <> 'local'
		FROM api_tokens t JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = $1 AND t.revoked_at IS NULL AND t.expires_at > now()
		  AND u.status = 'active' AND (u.expires_at IS NULL OR u.expires_at > now())`, hashToken(secret)).
		Scan(&id, &p.CanWrite, &p.storedScopes, &p.Spaces, &p.Assistant, &lastUsed,
			&p.User.ID, &p.User.Type, &p.User.Status, &p.User.Email, &p.User.DisplayName, &p.User.CreatedAt, &ofProvider)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrNoSession
	}
	if err != nil {
		return Principal{}, err
	}
	if err := s.refuseRestingToken(ctx, ofProvider, p.User.ID); err != nil {
		return Principal{}, err
	}
	p.ViaToken, p.TokenID, p.Scopes, p.granted = true, id, ExpandScopes(p.storedScopes), GrantedScopes(p.storedScopes)
	// At most once a minute, like a session: a script must not write on each call. The
	// audit log shows when a token was in use (SEC-807), and a token that cannot be
	// recorded does not get used.
	if now := s.now(); lastUsed == nil || now.Sub(*lastUsed) > time.Minute {
		c := Caller{UserID: p.User.ID, Meta: RequestMeta{Via: p.Via()}}
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE api_tokens SET last_used_at = $2 WHERE id = $1", id, now); err != nil {
				return err
			}
			return s.record(ctx, tx, c, "token.used", "user", p.User.ID.String(), map[string]any{"token_id": id})
		})
		if err != nil {
			return Principal{}, err
		}
	}
	return p, nil
}

// GrantRef names the connection of an app that a request came through.
type GrantRef struct {
	ID         uuid.UUID
	ClientID   string
	ClientName string
}

// GrantPrincipal is the principal of an access token of a connection: the person, within the
// scopes and spaces the person approved, always as an assistant (spec 096, MC4b). Every rule of
// a token applies to it unchanged, the limits counting per connection. stored are the scopes as
// the grant stores them.
func GrantPrincipal(user User, grant GrantRef, stored []string, spaces []uuid.UUID) Principal {
	return Principal{User: user, ViaToken: true, TokenID: grant.ID, Scopes: ExpandScopes(stored), storedScopes: stored,
		granted: GrantedScopes(stored), Spaces: spaces, Assistant: true, Grant: &grant}
}

// Holds says whether the credential holds a scope: a granular scope, or a classic one with every
// granular scope it holds. A browser session holds no scope; it is not limited by them.
func (p Principal) Holds(scope string) bool { return p.granted.Contains(scope) }

// Granted is the set of granular scopes the credential holds.
func (p Principal) Granted() ScopeSet { return p.granted }

// ScopeStyle is the style of the credential by what it stores (spec 129, D8).
func (p Principal) ScopeStyle() string { return ScopeStyleOf(p.storedScopes) }

// Via names the credential of a principal for the audit log, or nil for a browser session.
func (p Principal) Via() *audit.Via {
	switch {
	case p.Approved != nil:
		return p.Approved
	case !p.ViaToken:
		return nil
	case p.Grant != nil:
		return &audit.Via{Kind: audit.ViaGrant, Assistant: true, GrantID: p.Grant.ID.String(),
			ClientID: p.Grant.ClientID, ClientName: p.Grant.ClientName}
	}
	return &audit.Via{Kind: audit.ViaToken, TokenID: p.TokenID.String(), Assistant: p.Assistant, OldWrite: p.UsesOldWrite}
}

// HeldThroughOldWrite says the token reaches scope only because it was made with the word
// write before spec 096. It still does, and the audit log says so on each such action.
func (p Principal) HeldThroughOldWrite(scope string) bool {
	return p.ViaToken && heldThroughOldWrite(p.storedScopes, scope)
}

// RecordSessionRateLimited notes in the audit log that a person went past one of the limits of
// their sessions (spec 110).
func (s *Service) RecordSessionRateLimited(ctx context.Context, c Caller, limit string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return s.record(ctx, tx, c, "session.rate_limited", "user", c.UserID.String(), map[string]any{"limit": limit})
	})
}

// RecordTokenRateLimited notes in the audit log that a token went past one of its limits.
func (s *Service) RecordTokenRateLimited(ctx context.Context, c Caller, tokenID uuid.UUID, limit string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return s.record(ctx, tx, c, "token.rate_limited", "user", c.UserID.String(), map[string]any{"token_id": tokenID, "limit": limit})
	})
}

// refusalNotedEvery is how often the refusals of one token are written.
const refusalNotedEvery = time.Minute

// RecordTokenRefused notes in the audit log that a token, or a connection of an app, tried what it may
// not: the granular scopes of the call, and the classic scopes they lie inside. At most once a minute
// per token on all nodes together, as its use is; the first refusal of the minute is the one that is
// noted (spec 129, section 9 and D77).
func (s *Service) RecordTokenRefused(ctx context.Context, c Caller, tokenID uuid.UUID, scopes []string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Refusals of one token take turns, so the second finds what the first wrote.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('token.refused:' || $1::text, 0))", tokenID); err != nil {
			return err
		}
		noted, err := audit.Happened(ctx, tx, audit.Recent{Action: "token.refused", Actor: c.UserID.String(),
			Key: "token_id", Value: tokenID.String(), Since: s.now().Add(-refusalNotedEvery)})
		if err != nil || noted {
			return err
		}
		return s.record(ctx, tx, c, "token.refused", "user", c.UserID.String(), map[string]any{"token_id": tokenID,
			"scope": strings.Join(scopes, " "), "classic_scope": strings.Join(ClassicScopesOf(scopes), " ")})
	})
}

// ReauthWindow is how long confirming who you are lasts for sensitive actions.
const ReauthWindow = 10 * time.Minute

// Reauthenticate confirms who is behind a session, with their password.
func (s *Service) Reauthenticate(ctx context.Context, c Caller, sessionID uuid.UUID, password string) error {
	if err := s.checkPassword(ctx, c, password); err != nil {
		return err
	}
	return s.confirmSession(ctx, c, sessionID, ConfirmedByPassword)
}

// How a person last proved who they are in a session.
const (
	ConfirmedByPassword = "password"
	ConfirmedByPasskey  = "passkey"
)

// confirmSession notes that the person just proved who they are, and how.
func (s *Service) confirmSession(ctx context.Context, c Caller, sessionID uuid.UUID, method string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE sessions SET reauth_at = $2, reauth_method = $3 WHERE id = $1", sessionID, s.now(), method); err != nil {
			return err
		}
		return s.record(ctx, tx, c, "auth.reauthenticated", "session", sessionID.String(), map[string]any{"method": method})
	})
}

// refuseRestingToken answers ErrNoSession for a token of an account of the provider that rests
// under the rule of spec 117 (D7). A token of a local account never rests, and costs no query.
func (s *Service) refuseRestingToken(ctx context.Context, ofProvider bool, userID uuid.UUID) error {
	if !ofProvider {
		return nil
	}
	rests, err := s.TokenRests(ctx, userID)
	if err != nil {
		return err
	}
	if rests {
		return ErrNoSession
	}
	return nil
}

// ConfirmSecondFactor asks for more than a password, for the most dangerous actions such as
// a restore over the live installation (spec 059): a code from the authenticator app or a
// recovery code given now, or a passkey confirmed in this session within ReauthWindow.
func (s *Service) ConfirmSecondFactor(ctx context.Context, c Caller, sessionID uuid.UUID, code string) error {
	if code != "" {
		wrong := false
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			on, err := s.hasTOTP(ctx, tx, c.UserID)
			if err != nil {
				return err
			}
			if !on {
				return secondFactorRequired("Set up an authenticator app or a passkey first.")
			}
			method, err := s.useSecondFactor(ctx, tx, c.UserID, code)
			if err != nil {
				return err
			}
			if method == "" {
				wrong = true
				return secondFactorRequired("The code is wrong or was used already.")
			}
			return s.record(ctx, tx, c, "auth.second_factor_confirmed", "session", sessionID.String(), map[string]any{"method": method})
		})
		if wrong {
			// The refusal rolled its transaction back, so the trace of a wrong code gets
			// one of its own: a run of them is how a guessed code shows in the audit log.
			if rerr := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
				return s.record(ctx, tx, c, "auth.second_factor_failed", "session", sessionID.String(), nil)
			}); rerr != nil {
				return rerr
			}
		}
		return err
	}
	return s.confirmedBySession(ctx, c, sessionID)
}

// confirmedBySession accepts, without a code, a session that confirmed who it is just now with a
// passkey, or, for an account the rule of spec 117 closes, with a fresh login at the provider.
func (s *Service) confirmedBySession(ctx context.Context, c Caller, sessionID uuid.UUID) error {
	var method *string
	var at *time.Time
	if err := s.pool.QueryRow(ctx, "SELECT reauth_method, reauth_at FROM sessions WHERE id = $1", sessionID).Scan(&method, &at); err != nil {
		return err
	}
	fresh := at != nil && s.now().Sub(*at) <= ReauthWindow
	if method != nil && *method == ConfirmedByPasskey && fresh {
		return nil
	}
	// While only the provider lets an account of the provider in, a fresh login there is its
	// only factor, and the provider's sign-in is the provider's business (spec 117, D8).
	if method != nil && *method == ConfirmedByProvider && fresh {
		closed, err := s.closedByRule(ctx, s.pool, c.UserID)
		if err != nil {
			return err
		}
		if closed {
			return nil
		}
	}
	return secondFactorRequired("Confirm with a code from your authenticator app, a recovery code or a passkey.")
}

func secondFactorRequired(message string) *apperr.Error {
	return &apperr.Error{Kind: apperr.KindForbidden, Code: "second_factor_required", Message: message}
}
