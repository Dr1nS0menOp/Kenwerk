// SPDX-License-Identifier: Apache-2.0

package assistants

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"authelia.com/provider/oauth2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// Why a connection ended, as the audit log and the outbox say it.
const (
	reasonPerson        = "person"
	reasonAdministrator = "administrator"
	reasonRevoked       = "revoked_by_app"
	reasonReused        = "reused"
	reasonClientRemoved = "app_removed"
)

// grantUseEvery is how often the use of a connection is written: like a token, at most once a
// minute, so an assistant does not write on every call.
const grantUseEvery = time.Minute

// Grant is a connection as Your account and the administration list it.
type Grant struct {
	ID         uuid.UUID   `json:"id"`
	ClientID   string      `json:"client_id"`
	ClientName string      `json:"client_name"`
	Scopes     []string    `json:"scopes"`
	Spaces     []uuid.UUID `json:"spaces"`
	CreatedAt  time.Time   `json:"created_at"`
	EndsAt     time.Time   `json:"ends_at"`
	LastUsedAt *time.Time  `json:"last_used_at"`
	// Person is who approved it, in the administration's list only.
	Person *GrantPerson `json:"person,omitempty"`
}

// GrantPerson names the person of a connection.
type GrantPerson struct {
	ID          uuid.UUID `json:"id"`
	DisplayName string    `json:"display_name"`
}

// newGrant is what the person approved on the consent screen.
type newGrant struct {
	userID     uuid.UUID
	clientID   string
	clientName string
	scopes     []string
	spaces     []uuid.UUID
	endsAt     time.Time
}

// createGrant stores a connection the person just approved, in the transaction of its audit
// event and the outbox event that tells the person an app was connected.
func (s *Service) createGrant(ctx context.Context, c identity.Caller, in newGrant) (uuid.UUID, error) {
	id := ids.New()
	var limit []uuid.UUID // NULL in the table: every space
	if len(in.spaces) > 0 {
		limit = in.spaces
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := spacesSeenBy(ctx, tx, in.userID, in.spaces); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO assistant_grants (id, user_id, client_id, client_name, scopes, space_ids, resource, ends_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, id, in.userID, in.clientID, in.clientName, in.scopes, limit,
			s.resource, in.endsAt); err != nil {
			return err
		}
		details := map[string]any{"grant_id": id, "client_id": in.clientID, "client_name": in.clientName,
			"scopes": in.scopes, "space_ids": in.spaces, "ends_at": in.endsAt}
		if _, err := audit.Record(ctx, tx, c.Event("assistant.grant_created", "assistant_grant", id.String(), "", details)); err != nil {
			return err
		}
		_, err := outbox.Enqueue(ctx, tx, "assistant.grant_created", map[string]any{"grant_id": id, "user_id": in.userID,
			"client_id": in.clientID, "client_name": in.clientName})
		return err
	})
	return id, err
}

// spacesSeenBy refuses a space the person cannot see, as if it did not exist: a connection is
// limited only to spaces its person reaches, as a token is.
func spacesSeenBy(ctx context.Context, tx pgx.Tx, userID uuid.UUID, spaces []uuid.UUID) error {
	if len(spaces) == 0 {
		return nil
	}
	var seen int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM perm_spaces($1, 'space.view', $2) ps`, userID, spaces).Scan(&seen); err != nil {
		return err
	}
	if seen != len(spaces) {
		return apperr.Invalid("A connection can be limited only to spaces you can see.")
	}
	return nil
}

// Grants lists the person's own connections that still work, newest first.
func (s *Service) Grants(ctx context.Context, userID uuid.UUID) ([]Grant, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, client_id, client_name, scopes, COALESCE(space_ids, '{}'), created_at, ends_at, last_used_at
		FROM assistant_grants WHERE user_id = $1 AND ended_at IS NULL AND ends_at > now() ORDER BY created_at DESC LIMIT 200`, userID)
	if err != nil {
		return nil, err
	}
	return collectGrants(rows, false)
}

// AllGrants lists every connection on the instance that still works, for an administrator.
func (s *Service) AllGrants(ctx context.Context) ([]Grant, error) {
	// The name of the person is a display column of identity's table (ARC-027).
	rows, err := s.pool.Query(ctx, `SELECT g.id, g.client_id, g.client_name, g.scopes, COALESCE(g.space_ids, '{}'), g.created_at,
		g.ends_at, g.last_used_at, u.id, u.display_name
		FROM assistant_grants g JOIN users u ON u.id = g.user_id
		WHERE g.ended_at IS NULL AND g.ends_at > now() ORDER BY g.created_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	return collectGrants(rows, true)
}

func collectGrants(rows pgx.Rows, withPerson bool) ([]Grant, error) {
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Grant, error) {
		var g Grant
		dest := []any{&g.ID, &g.ClientID, &g.ClientName, &g.Scopes, &g.Spaces, &g.CreatedAt, &g.EndsAt, &g.LastUsedAt}
		if withPerson {
			g.Person = &GrantPerson{}
			dest = append(dest, &g.Person.ID, &g.Person.DisplayName)
		}
		err := r.Scan(dest...)
		return g, err
	})
	if out == nil {
		out = []Grant{}
	}
	return out, err
}

// EndGrant ends one of the person's own connections: its tokens stop on their next use.
func (s *Service) EndGrant(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var owner uuid.UUID
		err := tx.QueryRow(ctx, `SELECT user_id FROM assistant_grants WHERE id = $1 AND ended_at IS NULL`, id).Scan(&owner)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != c.UserID) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		return endGrant(ctx, tx, c, reasonPerson, id)
	})
}

// EndAnyGrant ends any connection on the instance. The route asks for administrator.
func (s *Service) EndAnyGrant(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var live bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM assistant_grants WHERE id = $1 AND ended_at IS NULL)`, id).Scan(&live); err != nil {
			return err
		}
		if !live {
			return apperr.NotFound()
		}
		return endGrant(ctx, tx, c, reasonAdministrator, id)
	})
}

// EndGrantsOf ends every connection of a person, as ending their other sessions does.
func (s *Service) EndGrantsOf(ctx context.Context, c identity.Caller, userID uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE assistant_grants SET ended_at = now(), ended_reason = $2
			WHERE user_id = $1 AND ended_at IS NULL RETURNING id, user_id, client_id`, userID, reasonPerson)
		if err != nil {
			return err
		}
		return afterEnding(ctx, tx, c, reasonPerson, rows)
	})
}

// endGrant ends one connection, if it still works.
func endGrant(ctx context.Context, tx pgx.Tx, c identity.Caller, reason string, id uuid.UUID) error {
	rows, err := tx.Query(ctx, `UPDATE assistant_grants SET ended_at = now(), ended_reason = $2
		WHERE id = $1 AND ended_at IS NULL RETURNING id, user_id, client_id`, id, reason)
	if err != nil {
		return err
	}
	return afterEnding(ctx, tx, c, reason, rows)
}

// endClientGrants ends every connection of one app.
func endClientGrants(ctx context.Context, tx pgx.Tx, c identity.Caller, reason, clientID string) error {
	rows, err := tx.Query(ctx, `UPDATE assistant_grants SET ended_at = now(), ended_reason = $2
		WHERE client_id = $1 AND ended_at IS NULL RETURNING id, user_id, client_id`, clientID, reason)
	if err != nil {
		return err
	}
	return afterEnding(ctx, tx, c, reason, rows)
}

type endedGrant struct {
	ID       uuid.UUID
	UserID   uuid.UUID
	ClientID string
}

// afterEnding ends the tokens of the connections just ended, and records each end.
func afterEnding(ctx context.Context, tx pgx.Tx, c identity.Caller, reason string, rows pgx.Rows) error {
	ended, err := pgx.CollectRows(rows, pgx.RowToStructByPos[endedGrant])
	if err != nil {
		return err
	}
	for _, g := range ended {
		if _, err := tx.Exec(ctx, `UPDATE assistant_tokens SET ended_at = now() WHERE grant_id = $1 AND ended_at IS NULL`, g.ID); err != nil {
			return err
		}
		details := map[string]any{"grant_id": g.ID, "user_id": g.UserID, "client_id": g.ClientID, "reason": reason}
		if _, err := audit.Record(ctx, tx, c.Event("assistant.grant_ended", "assistant_grant", g.ID.String(), "", details)); err != nil {
			return err
		}
		if _, err := outbox.Enqueue(ctx, tx, "assistant.grant_ended", details); err != nil {
			return err
		}
	}
	return nil
}

// Authenticate resolves an access token of a connection to its person, within what the person
// approved. It reads the token, its connection and its person in one query, so ending the
// connection, disabling the person or the end of either holds from the next request. The
// library checks the token's signature and time; the resource must be this instance's /mcp, so
// a token issued for anything else is refused (RFC 8707). A token that does not work is
// ErrNoSession, as for any other credential.
func (s *Service) Authenticate(ctx context.Context, token string) (identity.Principal, error) {
	if !strings.HasPrefix(token, AccessTokenPrefix) {
		return identity.Principal{}, identity.ErrNoSession
	}
	signature := s.strategy.AccessTokenSignature(ctx, token)
	if signature == "" {
		return identity.Principal{}, identity.ErrNoSession
	}
	var raw []byte
	var g Grant
	var u identity.User
	// The person is read with the token in one query, which the load budget of spec 096 asks.
	err := s.pool.QueryRow(ctx, `SELECT t.request, g.id, g.client_id, g.client_name, g.scopes, g.space_ids, g.last_used_at,
		       u.id, u.type, u.status, u.email, u.display_name, u.created_at
		FROM assistant_tokens t JOIN assistant_grants g ON g.id = t.grant_id JOIN users u ON u.id = g.user_id
		WHERE t.signature_digest = $1 AND t.kind = 'access' AND t.ended_at IS NULL AND t.ends_at > now()
		  AND g.ended_at IS NULL AND g.ends_at > now()
		  AND u.status = 'active' AND (u.expires_at IS NULL OR u.expires_at > now())`, digest(signature)).
		Scan(&raw, &g.ID, &g.ClientID, &g.ClientName, &g.Scopes, &g.Spaces, &g.LastUsedAt,
			&u.ID, &u.Type, &u.Status, &u.Email, &u.DisplayName, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.Principal{}, identity.ErrNoSession
	}
	if err != nil {
		return identity.Principal{}, err
	}
	if err := s.mayGoOn(ctx, raw, token, u.ID); err != nil {
		return identity.Principal{}, err
	}
	p := identity.GrantPrincipal(u, identity.GrantRef{ID: g.ID, ClientID: g.ClientID, ClientName: g.ClientName},
		identity.ExpandScopes(g.Scopes), g.Spaces)
	if g.LastUsedAt == nil || time.Since(*g.LastUsedAt) > grantUseEvery {
		if err := s.noteUse(ctx, p); err != nil {
			return identity.Principal{}, err
		}
	}
	return p, nil
}

// mayGoOn says whether a token found may be used: the library holds it (tokenHolds), and its
// person's connections do not rest under the rule of spec 117 (RestWith). ErrNoSession when not.
func (s *Service) mayGoOn(ctx context.Context, raw []byte, token string, userID uuid.UUID) error {
	if !s.tokenHolds(ctx, raw, token) {
		return identity.ErrNoSession
	}
	if s.rests == nil {
		return nil
	}
	rests, err := s.rests(ctx, userID)
	if err != nil {
		return err
	}
	if rests {
		return identity.ErrNoSession
	}
	return nil
}

// tokenHolds lets the library check the token against what was stored: its signature, its
// time, and that it was issued for this instance's /mcp.
func (s *Service) tokenHolds(ctx context.Context, raw []byte, token string) bool {
	var stored storedRequest
	session := &oauth2.DefaultSession{}
	if err := jsonUnmarshal(raw, &stored, session); err != nil {
		return false
	}
	if !slices.Contains(stored.GrantedResource, s.resource) {
		return false
	}
	r := &oauth2.Request{ID: stored.ID, RequestedAt: stored.RequestedAt, Session: session}
	return s.strategy.ValidateAccessToken(ctx, r, token) == nil
}

// noteUse writes when a connection was last used, with its trace in the audit log, as a token's
// use is traced (SEC-807).
func (s *Service) noteUse(ctx context.Context, p identity.Principal) error {
	c := identity.Caller{UserID: p.User.ID, Meta: identity.RequestMeta{Via: p.Via()}}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE assistant_grants SET last_used_at = now() WHERE id = $1`, p.Grant.ID); err != nil {
			return err
		}
		_, err := audit.Record(ctx, tx, c.Event("assistant.grant_used", "assistant_grant", p.Grant.ID.String(), "", nil))
		return err
	})
}

// Purge forgets what no request can use any more: codes past their time, used challenges,
// tokens a day after they ended, connections that never connected an hour after consent, and
// connections a month after they ended. A refresh token that was rotated stays until its own
// end, so its reuse is still found and ends the connection.
func (s *Service) Purge(ctx context.Context) error {
	for _, statement := range purgeStatements {
		if _, err := s.pool.Exec(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

var purgeStatements = []string{
	`DELETE FROM assistant_codes WHERE ends_at < now() - interval '1 hour'`,
	`DELETE FROM assistant_challenges WHERE ends_at < now()`,
	`DELETE FROM assistant_tokens WHERE ends_at < now() - interval '1 day' OR ended_at < now() - interval '1 day'`,
	`DELETE FROM assistant_grants g WHERE g.ended_at IS NULL AND g.created_at < now() - interval '1 hour'
		AND g.last_used_at IS NULL AND NOT EXISTS (SELECT 1 FROM assistant_tokens t WHERE t.grant_id = g.id)`,
	`DELETE FROM assistant_grants WHERE ended_at < now() - interval '30 days' OR ends_at < now() - interval '30 days'`,
	`DELETE FROM assistant_clients WHERE kind = 'metadata' AND document_ends_at < now() - interval '1 day'`,
	`DELETE FROM assistant_clients WHERE removed_at < now() - interval '30 days'`,
}

// LockLiveGrant says, inside tx, whether a connection still works: not ended, not past its end,
// and its person active. It holds the connection's row and its person's row until tx ends, so
// ending the connection or disabling the person waits for tx, and an approval that claims the
// connection's action in tx cannot cross its end (spec 096, D50, MC5b).
func (s *Service) LockLiveGrant(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	var found uuid.UUID
	err := tx.QueryRow(ctx, `SELECT g.id FROM assistant_grants g JOIN users u ON u.id = g.user_id
		WHERE g.id = $1 AND g.ended_at IS NULL AND g.ends_at > now()
		  AND u.status = 'active' AND (u.expires_at IS NULL OR u.expires_at > now())
		FOR SHARE OF g, u`, id).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
