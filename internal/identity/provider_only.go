// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
)

// The rule "sign in only through the identity provider" (spec 117, ACC-100): while it holds,
// an account of the provider has no way in but the provider. Local accounts are untouched.

const (
	// MethodProvider is the way a session opened through the identity provider.
	MethodProvider = "oidc"
	// ConfirmedByProvider marks a session opened by a fresh login at the provider, with
	// prompt=login and a checked auth_time (SEC-150).
	ConfirmedByProvider = "provider"
	// CodeProviderOnly is the error code of what the rule refuses.
	CodeProviderOnly = "provider_only"
	// ProviderSignInForTokens is how long after its last sign-in through the provider a token or
	// app connection of an account of the provider keeps working while the rule holds (D7).
	ProviderSignInForTokens = 30 * 24 * time.Hour
)

// errProviderOnly is a way in that the rule closes. It answers as wrong credentials do.
var errProviderOnly = fmt.Errorf("%w: the identity provider is the only way in", ErrInvalidCredentials)

// providerOnlyRefusal is what a signed-in person of the provider is told.
func providerOnlyRefusal() *apperr.Error {
	return apperr.Conflict(CodeProviderOnly, "Your organisation's identity provider is the only way into this account.")
}

// providerOnly says whether the rule holds. Without a policy it never does.
func (s *Service) providerOnly(ctx context.Context, q db.Querier) (bool, error) {
	if s.providerOnlyRule == nil {
		return false, nil
	}
	return s.providerOnlyRule(ctx, q)
}

// closedByRule says whether the rule closes every way into the account but the provider:
// the rule holds and the account is not local.
func (s *Service) closedByRule(ctx context.Context, q db.Querier, userID uuid.UUID) (bool, error) {
	on, err := s.providerOnly(ctx, q)
	if err != nil || !on {
		return false, err
	}
	var provider bool
	err = q.QueryRow(ctx, "SELECT source <> 'local' FROM users WHERE id = $1", userID).Scan(&provider)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return provider, err
}

// ClosedByProviderRule says whether only the identity provider lets this person in now, for
// the screens that show a notice in place of a control that cannot work (ACC-110).
func (s *Service) ClosedByProviderRule(ctx context.Context, userID uuid.UUID) (bool, error) {
	return s.closedByRule(ctx, s.pool, userID)
}

// refuseWhileProviderOnly refuses what the rule closes for a signed-in person, such as
// registering a passkey.
func (s *Service) refuseWhileProviderOnly(ctx context.Context, userID uuid.UUID) error {
	return s.refuseWhileProviderOnlyIn(ctx, s.pool, userID)
}

// refuseWhileProviderOnlyIn is refuseWhileProviderOnly through q, such as a transaction.
func (s *Service) refuseWhileProviderOnlyIn(ctx context.Context, q db.Querier, userID uuid.UUID) error {
	closed, err := s.closedByRule(ctx, q, userID)
	if err != nil {
		return err
	}
	if closed {
		return providerOnlyRefusal()
	}
	return nil
}

// breakGlassHolds says whether a local system administrator who can sign in remains: an active
// local member without an end date, holding administrator and system administrator, whose
// password is not stopped or who holds a passkey (D5).
func breakGlassHolds(ctx context.Context, q db.Querier) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users u
		WHERE u.status = 'active' AND u.source = 'local' AND u.type = 'member' AND u.anonymised_at IS NULL
		  AND u.expires_at IS NULL
		  AND perm_has_global(u.id, 'administrator') AND perm_has_global(u.id, 'system_administrator')
		  AND (EXISTS (SELECT 1 FROM local_credentials l WHERE l.user_id = u.id AND l.password_locked_at IS NULL)
		    OR EXISTS (SELECT 1 FROM webauthn_credentials w WHERE w.user_id = u.id)))`).Scan(&ok)
	return ok, err
}

// KeepsABreakGlassAccount refuses, while the rule holds, a change that leaves no local system
// administrator who can sign in. A system caller passes, as for the last administrator: a
// provider that removes the last one cannot be refused without refusing its login, and
// "kenwerk user create-admin" is the way back. Other modules that guard the last
// administrator call it in the same transaction.
func (s *Service) KeepsABreakGlassAccount(ctx context.Context, tx pgx.Tx, c Caller) error {
	if c.System != "" {
		return nil
	}
	on, err := s.providerOnly(ctx, tx)
	if err != nil || !on {
		return err
	}
	ok, err := breakGlassHolds(ctx, tx)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.Conflict("last_break_glass", "While only the identity provider lets its people in, one local system "+
			"administrator who can sign in must remain.")
	}
	return nil
}

// ProviderRuleChanged does what turning the rule on or off does, inside the transaction that
// stores it. Turning it on needs a break-glass account, and ends every session of an account of
// the provider that did not open through the provider: a session from before migration 0097,
// whose way is unknown, counts as such (D13).
func (s *Service) ProviderRuleChanged(ctx context.Context, tx pgx.Tx, c Caller, on bool) error {
	if !on {
		return s.record(ctx, tx, c, "auth.provider_only_off", "settings", "login", nil)
	}
	ok, err := breakGlassHolds(ctx, tx)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.Conflict("no_break_glass", "First make sure a local system administrator can sign in with a "+
			"password or a passkey: while the identity provider is down, that account is the way in.")
	}
	tag, err := tx.Exec(ctx, `DELETE FROM sessions s USING users u
		WHERE u.id = s.user_id AND u.source <> 'local' AND s.method IS DISTINCT FROM $1`, MethodProvider)
	if err != nil {
		return err
	}
	var resting int
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT w.user_id) FROM webauthn_credentials w
		JOIN users u ON u.id = w.user_id WHERE u.source <> 'local'`).Scan(&resting); err != nil {
		return err
	}
	return s.record(ctx, tx, c, "auth.provider_only_on", "settings", "login", map[string]any{
		"sessions_ended": tag.RowsAffected(), "accounts_with_resting_passkeys": resting})
}

// TokenRests says whether a token or app connection of this person rests: the rule holds, the
// account is the provider's, and its last sign-in through the provider is older than
// ProviderSignInForTokens, or never happened (D7). A sign-in through the provider wakes it.
func (s *Service) TokenRests(ctx context.Context, userID uuid.UUID) (bool, error) {
	closed, err := s.closedByRule(ctx, s.pool, userID)
	if err != nil || !closed {
		return false, err
	}
	var recent bool
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_identities
		WHERE user_id = $1 AND last_login_at > $2)`, userID, s.now().Add(-ProviderSignInForTokens)).Scan(&recent)
	return !recent, err
}

// ProviderLogin is what a login through the provider adds to its session.
type ProviderLogin struct {
	// SID is the provider's id of its session, from the id token, for back-channel logout.
	SID string
	// Fresh says the provider asked again (prompt=login) and said so (auth_time): a step-up.
	Fresh bool
}

// OpenProviderSession is OpenSession for a login through the identity provider.
func (s *Service) OpenProviderSession(ctx context.Context, tx pgx.Tx, userID uuid.UUID, login ProviderLogin, meta RequestMeta) (string, Principal, error) {
	return s.openSession(ctx, tx, sessionStart{UserID: userID, Method: MethodProvider, Meta: meta,
		ProviderSID: login.SID, Fresh: login.Fresh})
}

// ProviderLogout is a back-channel logout the provider sent, once its token was checked.
type ProviderLogout struct {
	Issuer  string
	Subject string
	SID     string
	// IssuedAt is when the provider made the token. Only sessions opened before it end, so a
	// replayed token never ends a newer session.
	IssuedAt time.Time
}

// logoutSkew allows for clocks that differ a little between the provider and this server.
const logoutSkew = time.Minute

// EndProviderSessions ends the sessions a back-channel logout names (SEC-148): with a sid, the
// sessions opened through the provider with it, of the person of the subject when one is
// given; without, every session of that person. It answers how many ended.
func (s *Service) EndProviderSessions(ctx context.Context, out ProviderLogout, meta RequestMeta) (int64, error) {
	var ended int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var person *uuid.UUID
		if out.Subject != "" {
			var id uuid.UUID
			err := tx.QueryRow(ctx, "SELECT user_id FROM user_identities WHERE provider = $1 AND subject = $2",
				out.Issuer, out.Subject).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return s.recordLogout(ctx, tx, meta, "", 0)
			}
			if err != nil {
				return err
			}
			person = &id
		}
		before := out.IssuedAt.Add(logoutSkew)
		var tag pgconn.CommandTag
		var err error
		if out.SID != "" {
			tag, err = tx.Exec(ctx, `DELETE FROM sessions WHERE provider_sid = $1 AND method = $2 AND created_at <= $3
				AND ($4::uuid IS NULL OR user_id = $4)`, out.SID, MethodProvider, before, person)
		} else {
			tag, err = tx.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1 AND created_at <= $2", *person, before)
		}
		if err != nil {
			return err
		}
		ended = tag.RowsAffected()
		objectID := ""
		if person != nil {
			objectID = person.String()
		}
		return s.recordLogout(ctx, tx, meta, objectID, ended)
	})
	return ended, err
}

func (s *Service) recordLogout(ctx context.Context, tx pgx.Tx, meta RequestMeta, objectID string, ended int64) error {
	_, err := audit.Record(ctx, tx, event(meta, SystemActor("oidc"), "auth.backchannel_logout", "user", objectID,
		audit.ResultSuccess, map[string]any{"sessions_ended": ended}))
	return err
}

// RecordLogoutRefused audits a back-channel logout whose token did not hold.
func (s *Service) RecordLogoutRefused(ctx context.Context, reason string, meta RequestMeta) error {
	return audit.RecordStandalone(ctx, s.pool, event(meta, SystemActor("oidc"), "auth.backchannel_logout", "user", "",
		audit.ResultFailure, map[string]any{"reason": reason}))
}
