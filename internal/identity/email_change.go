// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
)

// Changing the address of a local account (spec 108). The address is what Login matches on, so
// a change needs the holder's fresh proof and a confirmation at the new address, and the old
// address is told (SEC-192). A waiting change and an administrator's proposal are challenges, so
// they are hashed, expire, work once and are refused for an example person by the database.
const (
	challengeEmailChange   = "email_change"
	challengeEmailProposal = "email_proposal"

	// emailChangeTTL is long enough to reach another inbox, as a sign-up link (D2).
	emailChangeTTL = 24 * time.Hour
	// emailProposalTTL gives the holder a working week to see a proposal (D9).
	emailProposalTTL = 7 * 24 * time.Hour

	// reservedDomain is the top-level domain RFC 2606 keeps from ever receiving mail; the
	// addresses of anonymised and service accounts live there.
	reservedDomain = ".invalid"
)

// The mails of a change of address.
const (
	// MailEmailChangeConfirm carries the link to the new address.
	MailEmailChangeConfirm = "email_change_confirm"
	// MailEmailChangeRequested tells the old address that a change was asked.
	MailEmailChangeRequested = "email_change_requested"
	// MailEmailChanged tells the old address that it no longer logs in.
	MailEmailChanged = "email_changed"
)

// errLinkInvalid is the one answer for a link that expired, was used, was replaced, belongs to
// another account or is wrong, so the answer tells none of them apart.
func errLinkInvalid() error {
	return apperr.Conflict("link_invalid", "This link is no longer valid.")
}

// emailChangeData is what a waiting change or proposal holds: the new address, and the address
// it replaces, so it is refused when the account's address changed meanwhile.
type emailChangeData struct {
	Email string `json:"email"`
	From  string `json:"from"`
}

// WaitingAddress is a change of address that waits for its link or for the holder's yes.
type WaitingAddress struct {
	Email     string    `json:"email"`
	ExpiresAt time.Time `json:"expires_at"`
}

// AddressState is what the E-mail section shows of a change of address.
type AddressState struct {
	Email    string          `json:"email"`
	Pending  *WaitingAddress `json:"pending"`
	Proposal *WaitingAddress `json:"proposal"`
}

// addressHolder is the part of an account a change of address looks at.
type addressHolder struct {
	email, source, typ, status string
}

// lockAddressHolder locks a person's row before anything about their address is read or
// written, so one change waits at a time and every route takes its locks in one order (D15).
func lockAddressHolder(ctx context.Context, tx pgx.Tx, id uuid.UUID) (addressHolder, error) {
	var h addressHolder
	err := tx.QueryRow(ctx, "SELECT email, source, type, status FROM users WHERE id = $1 FOR UPDATE", id).
		Scan(&h.email, &h.source, &h.typ, &h.status)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, apperr.NotFound()
	}
	return h, err
}

// mayChangeAddress says why an account's address cannot change here, if it cannot (D8).
func (h addressHolder) mayChangeAddress() error {
	if h.typ == TypeService || h.typ == TypeExample {
		return apperr.Conflict("not_allowed", "This account has no address that can be changed.")
	}
	if h.source != SourceLocal {
		return apperr.Conflict("managed_by_provider", "Your organisation's identity provider manages this address. Change it there.")
	}
	if h.status != StatusActive {
		return apperr.Conflict("not_active", "Enable this account first.")
	}
	return nil
}

// newAddress cleans a new address and refuses one that cannot be one (D7).
func newAddress(raw, current string) (string, error) {
	address := normalizeEmail(raw)
	if !validEmail(address) || strings.HasSuffix(address, reservedDomain) {
		return "", apperr.Invalid("That is not an e-mail address.")
	}
	if address == normalizeEmail(current) {
		return "", apperr.Invalid("That is already the address of this account.")
	}
	return address, nil
}

// AddressState reads a person's address and what waits to change it.
func (s *Service) AddressState(ctx context.Context, userID uuid.UUID) (AddressState, error) {
	var out AddressState
	if err := s.pool.QueryRow(ctx, "SELECT email FROM users WHERE id = $1", userID).Scan(&out.Email); err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, `SELECT kind, data->>'email', expires_at FROM auth_challenges
		WHERE user_id = $1 AND kind IN ($2, $3) AND expires_at > $4`, userID, challengeEmailChange, challengeEmailProposal, s.now())
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var w WaitingAddress
		if err := rows.Scan(&kind, &w.Email, &w.ExpiresAt); err != nil {
			return out, err
		}
		if kind == challengeEmailChange {
			out.Pending = &w
		} else {
			out.Proposal = &w
		}
	}
	return out, rows.Err()
}

// RequestEmailChange asks to move the caller's account to a new address. The address changes only
// when the link mailed there is followed in this account's session; the old address is told now.
// The answer is the same whether or not the new address has an account (D7). The route asks for
// a fresh login.
func (s *Service) RequestEmailChange(ctx context.Context, c Caller, raw string) (WaitingAddress, error) {
	if !s.MailReady() {
		return WaitingAddress{}, apperr.Conflict("mail_not_set_up", "Mail is not set up, so an administrator changes your address.")
	}
	var out WaitingAddress
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		h, err := lockAddressHolder(ctx, tx, c.UserID)
		if err != nil {
			return err
		}
		if err := h.mayChangeAddress(); err != nil {
			return err
		}
		address, err := newAddress(raw, h.email)
		if err != nil {
			return err
		}
		if err := deleteChallengesOf(ctx, tx, c.UserID, challengeEmailChange); err != nil {
			return err
		}
		token, err := s.NewChallenge(ctx, tx, challengeEmailChange, &c.UserID, emailChangeData{Email: address, From: h.email}, emailChangeTTL)
		if err != nil {
			return err
		}
		out = WaitingAddress{Email: address, ExpiresAt: s.now().Add(emailChangeTTL)}
		if err := s.send(ctx, tx, AccountMail{To: address, Kind: MailEmailChangeConfirm, Link: s.link("/me/email", token)}); err != nil {
			return err
		}
		if err := s.send(ctx, tx, AccountMail{To: h.email, Kind: MailEmailChangeRequested}); err != nil {
			return err
		}
		return s.record(ctx, tx, c, "user.email_change_requested", "user", c.UserID.String(), map[string]any{"to": address})
	})
	return out, err
}

// CancelEmailChange drops the caller's waiting change, so its link stops working.
func (s *Service) CancelEmailChange(ctx context.Context, c Caller) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := lockAddressHolder(ctx, tx, c.UserID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM auth_challenges WHERE user_id = $1 AND kind = $2", c.UserID, challengeEmailChange)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound()
		}
		return s.record(ctx, tx, c, "user.email_change_cancelled", "user", c.UserID.String(), nil)
	})
}

// ConfirmEmailChange follows the link of a waiting change, in the session of the account that
// asked for it (D2). A link of another account is as wrong as a made-up one, and a refusal
// leaves the link as it was.
func (s *Service) ConfirmEmailChange(ctx context.Context, c Caller, token string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		h, err := lockAddressHolder(ctx, tx, c.UserID)
		if err != nil {
			return err
		}
		// Reset links first: a reset running now holds its own link and then drops this change,
		// so taking them in that order too keeps the two from waiting on each other.
		if err := deleteChallengesOf(ctx, tx, c.UserID, challengeReset); err != nil {
			return err
		}
		var data emailChangeData
		owner, err := s.TakeChallenge(ctx, tx, challengeEmailChange, token, &data)
		if errors.Is(err, ErrInvalidCredentials) {
			return errLinkInvalid()
		}
		if err != nil {
			return err
		}
		if owner == nil || *owner != c.UserID || h.mayChangeAddress() != nil || data.From != h.email {
			return errLinkInvalid()
		}
		return s.moveAddress(ctx, tx, c, h.email, data.Email, "link")
	})
}

// moveAddress gives an account its new address, ends what still points at the old one, and
// tells the old address. The caller holds the person's row (D15).
func (s *Service) moveAddress(ctx context.Context, tx pgx.Tx, c Caller, from, to, via string) error {
	_, err := tx.Exec(ctx, "UPDATE users SET email = $2, updated_at = now() WHERE id = $1", c.UserID, to)
	if db.IsUniqueViolation(err) {
		return apperr.Conflict("email_taken", "This e-mail address already has an account.")
	}
	if err != nil {
		return err
	}
	// A waiting change or proposal was for the old address. Reset links, which went there too,
	// the caller dropped before it took its own challenge (D15).
	if err := deleteChallengesOf(ctx, tx, c.UserID, challengeEmailChange, challengeEmailProposal); err != nil {
		return err
	}
	if err := s.send(ctx, tx, AccountMail{To: from, Kind: MailEmailChanged}); err != nil {
		return err
	}
	return s.record(ctx, tx, c, "user.email_changed", "user", c.UserID.String(), map[string]any{"from": from, "to": to, "via": via})
}

// ProposeEmail lets an administrator propose a new address while mail is not set up (D9, ADR-051).
// Nothing changes until the holder accepts it with a fresh login. The route requires
// administrator and a fresh login.
func (s *Service) ProposeEmail(ctx context.Context, c Caller, id uuid.UUID, raw string) error {
	if s.MailReady() {
		return apperr.Conflict("mail_set_up", "Mail is set up, so the person changes their address in Your account, where the new address confirms itself.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.mayActOn(ctx, tx, c, id); err != nil {
			return err
		}
		h, err := lockAddressHolder(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := h.mayChangeAddress(); err != nil {
			return err
		}
		address, err := newAddress(raw, h.email)
		if err != nil {
			return err
		}
		if err := deleteChallengesOf(ctx, tx, id, challengeEmailProposal); err != nil {
			return err
		}
		// The token is never handed out: the holder accepts in their own session.
		if _, err := s.NewChallenge(ctx, tx, challengeEmailProposal, &id, emailChangeData{Email: address, From: h.email}, emailProposalTTL); err != nil {
			return err
		}
		return s.record(ctx, tx, c, "user.email_proposed", "user", id.String(), map[string]any{"to": address})
	})
}

// AcceptEmailProposal takes the address an administrator proposed for the caller. The route
// asks for a fresh login, so nobody changes an address without its holder.
func (s *Service) AcceptEmailProposal(ctx context.Context, c Caller) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		h, err := lockAddressHolder(ctx, tx, c.UserID)
		if err != nil {
			return err
		}
		// Reset links first, as when a link is followed (D15).
		if err := deleteChallengesOf(ctx, tx, c.UserID, challengeReset); err != nil {
			return err
		}
		var data emailChangeData
		err = tx.QueryRow(ctx, `DELETE FROM auth_challenges WHERE user_id = $1 AND kind = $2 AND expires_at > $3
			RETURNING data->>'email', data->>'from'`, c.UserID, challengeEmailProposal, s.now()).Scan(&data.Email, &data.From)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		if err := h.mayChangeAddress(); err != nil {
			return err
		}
		if data.From != h.email {
			return apperr.Conflict("proposal_invalid", "Your address changed since this proposal was made.")
		}
		return s.moveAddress(ctx, tx, c, h.email, data.Email, "proposal")
	})
}

// DeclineEmailProposal drops the address an administrator proposed for the caller.
func (s *Service) DeclineEmailProposal(ctx context.Context, c Caller) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := lockAddressHolder(ctx, tx, c.UserID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM auth_challenges WHERE user_id = $1 AND kind = $2", c.UserID, challengeEmailProposal)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound()
		}
		return s.record(ctx, tx, c, "user.email_proposal_declined", "user", c.UserID.String(), nil)
	})
}

// DeleteChallengesOf drops a person's open challenges of the given kinds, such as the round trips
// through another tool that end when the person logs out (spec 127).
func (s *Service) DeleteChallengesOf(ctx context.Context, userID uuid.UUID, kinds ...string) error {
	return deleteChallengesOf(ctx, s.pool, userID, kinds...)
}

// deleteChallengesOf drops a person's challenges of the given kinds.
func deleteChallengesOf(ctx context.Context, q db.Querier, userID uuid.UUID, kinds ...string) error {
	_, err := q.Exec(ctx, "DELETE FROM auth_challenges WHERE user_id = $1 AND kind = ANY($2)", userID, kinds)
	return err
}
