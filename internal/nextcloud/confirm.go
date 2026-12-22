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

// The return from Nextcloud comes without the session cookie, so it cannot tell who holds the
// browser now. A cookie set from a neighbouring site, or another person signed in on a shared
// computer, could otherwise end up with an account linked to the wrong person. The callback
// therefore stores nothing: it leaves the pair waiting under a new single-use value, which it puts
// in the flow cookie, and the account is stored only when a request with the SameSite Strict session
// cookie brings that value back and its person is the one who started the link (spec 127, D54).

const (
	offerKind = "nextcloud_offer"
	offerTTL  = 10 * time.Minute
)

// offer is a linked account waiting for its person to confirm it: the connection as it was, the
// account at Nextcloud, and the pair sealed for its connection and person, so it opens nowhere else.
type offer struct {
	Connection string    `json:"connection"`
	Address    string    `json:"address"`
	ClientID   string    `json:"client_id"`
	RemoteUser string    `json:"remote_user"`
	Access     []byte    `json:"access"`
	Refresh    []byte    `json:"refresh"`
	Expires    time.Time `json:"expires"`
}

// errLinkNotFinished answers a confirmation that stores nothing, whatever the reason; the audit
// keeps the reason.
var errLinkNotFinished = apperr.Conflict("link_not_finished",
	"The link to Nextcloud could not be finished. Start it again from Connected tools.")

// park leaves a pair waiting for the person to confirm it, and answers the value that confirms it.
// The waiting pair lives in auth_challenges, which a new master key does not reseal: during a key
// rotation it may stay under the old key for at most offerTTL, after which it is gone. That is
// accepted: a pair confirmed in that time lands in tool_accounts, where the check of the keys finds
// it before the old key may be retired, and the next reseal reaches it.
func (s *Service) park(ctx context.Context, person uuid.UUID, conn Connection, remoteUser string, pair tokens) (string, error) {
	sealed, err := s.sealPair(conn.ID, person, pair)
	if err != nil {
		return "", err
	}
	o := offer{Connection: conn.ID.String(), Address: conn.Address, ClientID: conn.ClientID, RemoteUser: remoteUser,
		Access: sealed.access, Refresh: sealed.refresh, Expires: sealed.expires}
	return s.o.Identity.NewChallenge(ctx, s.pool, offerKind, &person, o, offerTTL)
}

// Confirm stores the account a return from Nextcloud left waiting, for the caller of a session
// request that carries the value of the flow cookie. The value is spent either way. Another person's
// waiting link is dropped and recorded as refused.
func (s *Service) Confirm(ctx context.Context, c identity.Caller, value string) error {
	var o offer
	person, err := s.o.Identity.TakeChallenge(ctx, s.pool, offerKind, value, &o)
	if errors.Is(err, identity.ErrInvalidCredentials) || (err == nil && person == nil) {
		return errLinkNotFinished
	}
	if err != nil {
		return err
	}
	f := flow{Connection: o.Connection, Address: o.Address, ClientID: o.ClientID, Purpose: purposeLink}
	reason := "other_person"
	if *person == c.UserID {
		if reason, err = s.confirmOffer(ctx, c, f, o); err != nil {
			return err
		}
	}
	if reason == "" {
		return nil
	}
	if err := s.refuse(ctx, c, f, reason); err != nil {
		return err
	}
	return errLinkNotFinished
}

// confirmOffer stores the waiting account while the connection is still the one it came from.
func (s *Service) confirmOffer(ctx context.Context, c identity.Caller, f flow, o offer) (string, error) {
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
	return s.storeAccount(ctx, c, conn, o.RemoteUser, sealedPair{access: o.Access, refresh: o.Refresh, expires: o.Expires})
}

// storeAccount keeps the account with its sealed tokens, unless the person or the connection changed
// meanwhile; it answers the reason then. Linking again replaces the pair and clears a lease and the
// need to link again.
func (s *Service) storeAccount(ctx context.Context, c identity.Caller, conn Connection, remoteUser string, pair sealedPair) (string, error) {
	reason := ""
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if reason, err = s.stillAdmitted(ctx, tx, c.UserID, conn); err != nil || reason != "" {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tool_accounts (user_id, connection_id, remote_user, access_token_sealed,
			refresh_token_sealed, access_expires_at) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (user_id, connection_id) DO UPDATE SET remote_user = EXCLUDED.remote_user,
			access_token_sealed = EXCLUDED.access_token_sealed, refresh_token_sealed = EXCLUDED.refresh_token_sealed,
			access_expires_at = EXCLUDED.access_expires_at, refreshing_until = NULL, needs_relink = false, linked_at = now()`,
			c.UserID, conn.ID, remoteUser, pair.access, pair.refresh, pair.expires); err != nil {
			return err
		}
		_, err = audit.Record(ctx, tx, c.Event(ActionLinked, "tool_connection", conn.ID.String(), "", map[string]any{"kind": Kind}))
		return err
	})
	return reason, err
}

// stillAdmitted checks again, in the transaction that stores the account, what admit checked before
// the code was exchanged. It holds the rows of the connection and the person until the account is
// stored, so a change, a removal or a disable that commits meanwhile either comes first and refuses
// the link, or comes after and finds the account to delete (D50, D53). Who may link is read in the
// same transaction, groups included.
func (s *Service) stillAdmitted(ctx context.Context, tx pgx.Tx, person uuid.UUID, conn Connection) (string, error) {
	var address, clientID string
	err := tx.QueryRow(ctx, "SELECT base_url, client_id FROM tool_connections WHERE id = $1 FOR SHARE", conn.ID).Scan(&address, &clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "no_connection", nil
	}
	if err != nil {
		return "", err
	}
	if address != conn.Address || clientID != conn.ClientID {
		return "other_connection", nil
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR SHARE", person); err != nil {
		return "", err
	}
	err = s.MayLink(ctx, tx, person, conn)
	if isForbidden(err) {
		return "may_not_link", nil
	}
	return "", err
}

// EndRoundTrips drops the round trips through Nextcloud a person has open, started or waiting to be
// confirmed; logging out ends them, so no one who signs in after on the same browser finishes them.
func (s *Service) EndRoundTrips(ctx context.Context, person uuid.UUID) error {
	return s.o.Identity.DeleteChallengesOf(ctx, person, challengeKind, offerKind)
}
