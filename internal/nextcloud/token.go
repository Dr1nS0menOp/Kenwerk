// SPDX-License-Identifier: Apache-2.0

package nextcloud

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Nextcloud's access tokens last an hour, and every refresh gives a new refresh token and makes
// the old pair invalid. Two nodes that both spent one refresh token would leave the person with a
// dead pair, so a refresh runs under a lease (spec 127, Failure modes; D11): one short statement
// takes it where it is empty or past and the access token is still out of date, and only the node
// whose statement changed the row calls Nextcloud. No row lock is held across that call. The node
// writes the new pair only while the lease it took is still the row's, so an unlink or a new link
// meanwhile is never undone.

const (
	// refreshLease is how long a refresh may hold the row; callTimeout is well inside it.
	refreshLease = 30 * time.Second
	// freshFor is how long an access token must still last to be used as it is.
	freshFor = time.Minute
	// spendTimeout bounds a refresh once its lease is taken: the call to Nextcloud, within
	// callTimeout, and the write of what came of it. It ends well inside the lease.
	spendTimeout = callTimeout + 5*time.Second
)

var (
	// errNotLinked says the person has no account at the connection.
	errNotLinked = &apperr.Error{Kind: apperr.KindNotFound, Code: "not_linked", Message: "Link your Nextcloud account first."}
	// errRelink says Nextcloud refused the refresh: the person links again (spec 127, Failure modes).
	errRelink = apperr.Conflict("needs_relink", "Link your Nextcloud account again: Nextcloud no longer accepts the old one.")
	// errMoment says Nextcloud could not be reached, or another node is refreshing: try again soon.
	errMoment = apperr.Busy("Nextcloud cannot be reached for a moment. Try again.")
)

// accessToken is the person's access token, refreshed first when it is out of date. It is for the
// calls of this package only and is never returned to a route. A person the connection no longer
// lets link is refused, whatever account they linked before (deny by default).
func (s *Service) accessToken(ctx context.Context, person uuid.UUID) (string, error) {
	conn, err := s.current(ctx, s.pool)
	if err != nil {
		return "", err
	}
	if err := s.MayLink(ctx, s.pool, person, conn); err != nil {
		return "", err
	}
	var sealed []byte
	var fresh, relink bool
	err = s.pool.QueryRow(ctx, `UPDATE tool_accounts SET last_used_at = now() WHERE user_id = $1 AND connection_id = $2
		RETURNING access_token_sealed, access_expires_at > now() + $3::interval, needs_relink`,
		person, conn.ID, freshFor).Scan(&sealed, &fresh, &relink)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotLinked
	}
	if err != nil {
		return "", err
	}
	switch {
	case relink:
		return "", errRelink
	case fresh && sealed != nil:
		return s.open(sealed, AccessTokenContext(conn.ID.String(), person.String()))
	}
	return s.refreshed(ctx, conn, person)
}

func (s *Service) open(sealed []byte, purpose string) (string, error) {
	plain, err := s.o.Sealer.Open(sealed, purpose)
	if err != nil {
		return "", errors.New("nextcloud: a token does not open")
	}
	return string(plain), nil
}

// refreshed takes the lease and refreshes, or waits for the node that holds it. A slot of the node
// is held only while it takes the lease and spends it, never while it waits for another node.
func (s *Service) refreshed(ctx context.Context, conn Connection, person uuid.UUID) (string, error) {
	select {
	case s.refreshing <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	var sealedRefresh []byte
	var lease time.Time
	err := s.pool.QueryRow(ctx, `UPDATE tool_accounts SET refreshing_until = now() + $3::interval
		WHERE user_id = $1 AND connection_id = $2 AND NOT needs_relink AND refresh_token_sealed IS NOT NULL
		  AND access_expires_at <= now() + $4::interval AND (refreshing_until IS NULL OR refreshing_until < now())
		RETURNING refresh_token_sealed, refreshing_until`, person, conn.ID, refreshLease, freshFor).Scan(&sealedRefresh, &lease)
	if errors.Is(err, pgx.ErrNoRows) {
		<-s.refreshing
		return s.awaitOther(ctx, conn, person)
	}
	defer func() { <-s.refreshing }()
	if err != nil {
		return "", err
	}
	return s.spend(ctx, conn, person, sealedRefresh, lease)
}

// spend calls Nextcloud with the refresh token while this node holds the lease, and writes what
// came of it under the same lease. Once the call is made the old refresh token is spent, so a
// request that ends meanwhile does not stop it: the new pair is stored for the next request.
func (s *Service) spend(ctx context.Context, conn Connection, person uuid.UUID, sealedRefresh []byte, lease time.Time) (string, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), spendTimeout)
	defer cancel()
	pair, reason, err := s.callRefresh(ctx, conn, person, sealedRefresh)
	if err != nil {
		return "", errors.Join(err, s.dropLease(ctx, conn.ID, person, lease))
	}
	switch reason {
	case "":
		return s.writePair(ctx, conn.ID, person, pair, lease)
	case reasonInvalidGrant:
		return "", s.markRelink(ctx, conn.ID, person, lease)
	}
	s.o.Log.Warn("refreshing a Nextcloud token failed", "reason", reason)
	if err := s.dropLease(ctx, conn.ID, person, lease); err != nil {
		return "", err
	}
	return "", errMoment
}

func (s *Service) callRefresh(ctx context.Context, conn Connection, person uuid.UUID, sealedRefresh []byte) (tokens, string, error) {
	refreshToken, err := s.open(sealedRefresh, RefreshTokenContext(conn.ID.String(), person.String()))
	if err != nil {
		return tokens{}, "", err
	}
	r, err := s.remoteOf(conn)
	if err != nil {
		return tokens{}, "", err
	}
	pair, reason := refresh(ctx, r.client, r.conf, refreshToken, time.Now())
	return pair, reason, nil
}

// writePair stores the new pair and ends the lease, only while the lease is still this node's.
func (s *Service) writePair(ctx context.Context, conn, person uuid.UUID, pair tokens, lease time.Time) (string, error) {
	sealed, err := s.sealPair(conn, person, pair)
	if err != nil {
		return "", err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE tool_accounts SET access_token_sealed = $3, refresh_token_sealed = $4,
		access_expires_at = $5, refreshing_until = NULL WHERE user_id = $1 AND connection_id = $2 AND refreshing_until = $6`,
		person, conn, sealed.access, sealed.refresh, sealed.expires, lease)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", s.lostLease(ctx, conn, person)
	}
	return pair.access, nil
}

// lostLease says why this node's lease was gone when it came to write: the account was unlinked or
// removed meanwhile, or it is still there and another node took the lease over or the person linked
// again; then the next request reads what is stored now.
func (s *Service) lostLease(ctx context.Context, conn, person uuid.UUID) error {
	var linked bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM tool_accounts WHERE user_id = $1 AND connection_id = $2)",
		person, conn).Scan(&linked)
	if err != nil {
		return err
	}
	if linked {
		return errMoment
	}
	return errNotLinked
}

// markRelink records that Nextcloud refused the refresh token: the tokens go, the person is asked
// to link again, and nothing retries in a loop. When the lease is no longer this node's, it changes
// nothing and says why, as writePair does.
func (s *Service) markRelink(ctx context.Context, conn, person uuid.UUID, lease time.Time) error {
	marked := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE tool_accounts SET needs_relink = true, access_token_sealed = NULL,
			refresh_token_sealed = NULL, refreshing_until = NULL WHERE user_id = $1 AND connection_id = $2 AND refreshing_until = $3`,
			person, conn, lease)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		marked = true
		c := identity.SystemCaller("nextcloud")
		_, err = audit.Record(ctx, tx, c.Event(ActionRelinkNeeded, "user", person.String(), "",
			map[string]any{"kind": Kind, "connection": conn.String()}))
		return err
	})
	if err != nil {
		return err
	}
	if !marked {
		return s.lostLease(ctx, conn, person)
	}
	return errRelink
}

// dropLease ends this node's lease after a refresh that did not reach Nextcloud, so the next
// request may try again at once.
func (s *Service) dropLease(ctx context.Context, conn, person uuid.UUID, lease time.Time) error {
	_, err := s.pool.Exec(context.WithoutCancel(ctx), `UPDATE tool_accounts SET refreshing_until = NULL
		WHERE user_id = $1 AND connection_id = $2 AND refreshing_until = $3`, person, conn, lease)
	return err
}

// awaitOther waits briefly for the pair another node is fetching, and reads it; when none comes,
// Nextcloud is not reachable for a moment.
func (s *Service) awaitOther(ctx context.Context, conn Connection, person uuid.UUID) (string, error) {
	deadline := time.Now().Add(s.waitFor)
	for {
		var sealed []byte
		var fresh, relink bool
		err := s.pool.QueryRow(ctx, `SELECT access_token_sealed, access_expires_at > now() + $3::interval, needs_relink
			FROM tool_accounts WHERE user_id = $1 AND connection_id = $2`, person, conn.ID, freshFor).Scan(&sealed, &fresh, &relink)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return "", errNotLinked
		case err != nil:
			return "", err
		case relink:
			return "", errRelink
		case fresh && sealed != nil:
			return s.open(sealed, AccessTokenContext(conn.ID.String(), person.String()))
		case !time.Now().Before(deadline):
			return "", errMoment
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(s.waitStep):
		}
	}
}
