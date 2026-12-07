// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/ids"
)

const (
	challengePasskeyRegister = "passkey_register"
	challengePasskeyLogin    = "passkey_login"
	challengePasskeyReauth   = "passkey_reauth"
	challengePasskeyMFA      = "passkey_mfa"
	passkeyTTL               = 5 * time.Minute
)

// NewWebAuthn builds the relying party from the public URL of this installation.
func NewWebAuthn(instanceName, host, origin string) (*webauthn.WebAuthn, error) {
	return webauthn.New(&webauthn.Config{RPDisplayName: instanceName, RPID: host, RPOrigins: []string{origin}})
}

// requireLocalCheck asks for a PIN or biometric on the device. A passkey counts as a
// second factor, so a stolen key alone must not be enough (SEC-134). The library
// enforces this from the session it stores, and only when it says required.
func requireLocalCheck() webauthn.LoginOption {
	return webauthn.WithUserVerification(protocol.VerificationRequired)
}

// passkeyUser adapts an account to the webauthn library.
type passkeyUser struct {
	id          uuid.UUID
	email       string
	displayName string
	credentials []webauthn.Credential
}

func (u *passkeyUser) WebAuthnID() []byte                         { return u.id[:] }
func (u *passkeyUser) WebAuthnName() string                       { return u.email }
func (u *passkeyUser) WebAuthnDisplayName() string                { return u.displayName }
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

func (s *Service) loadPasskeyUser(ctx context.Context, q db.Querier, id uuid.UUID) (*passkeyUser, error) {
	u := &passkeyUser{id: id}
	err := q.QueryRow(ctx, "SELECT email, display_name FROM users WHERE id = $1", id).Scan(&u.email, &u.displayName)
	if err != nil {
		return nil, err
	}
	// While only the provider lets an account of the provider in, its passkeys rest: every use
	// sees none, so login, the second step, confirming and signing all fail (spec 117, D4).
	closed, err := s.closedByRule(ctx, q, id)
	if err != nil || closed {
		return u, err
	}
	rows, err := q.Query(ctx, "SELECT credential FROM webauthn_credentials WHERE user_id = $1", id)
	if err != nil {
		return nil, err
	}
	raw, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return nil, err
	}
	for _, b := range raw {
		var c webauthn.Credential
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, err
		}
		// The library sets the warning and never clears it, so it starts clear for each use and
		// then says whether this use counted down (keepUsedPasskey).
		c.Authenticator.CloneWarning = false
		u.credentials = append(u.credentials, c)
	}
	return u, nil
}

// keepUsedPasskey stores what a use changed in a passkey, inside tx. A counter that went down
// is a sign of a copy of the key (SEC-136). The library only flags it: it keeps the highest
// count and lets the use go on, because synced passkeys count nothing, which it does not take
// for a fall. Each fall is audited, so whoever reads the log can act on it.
func (s *Service) keepUsedPasskey(ctx context.Context, tx pgx.Tx, userID uuid.UUID, meta RequestMeta, cred *webauthn.Credential) error {
	fell := cred.Authenticator.CloneWarning
	cred.Authenticator.CloneWarning = false
	updated, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `UPDATE webauthn_credentials SET credential = $2, last_used_at = now()
		WHERE credential_id = $1 AND user_id = $3 RETURNING id`, cred.ID, updated, userID).Scan(&id); err != nil {
		return err
	}
	if !fell {
		return nil
	}
	_, err = audit.Record(ctx, tx, event(meta, Actor{Type: audit.ActorUser, ID: userID.String()}, "auth.passkey_counter_fell",
		"passkey", id.String(), audit.ResultSuccess, map[string]any{"highest_count": cred.Authenticator.SignCount}))
	return err
}

// BeginPasskey starts registering a passkey. It returns the options for the
// browser and a token for FinishPasskey.
func (s *Service) BeginPasskey(ctx context.Context, c Caller) (any, string, error) {
	if err := s.refuseWhileProviderOnly(ctx, c.UserID); err != nil {
		return nil, "", err
	}
	u, err := s.loadPasskeyUser(ctx, s.pool, c.UserID)
	if err != nil {
		return nil, "", err
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(u.credentials))
	for _, cred := range u.credentials {
		exclude = append(exclude, cred.Descriptor())
	}
	options, session, err := s.webauthn.BeginRegistration(u,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		}),
		webauthn.WithExclusions(exclude))
	if err != nil {
		return nil, "", err
	}
	token, err := s.NewChallenge(ctx, s.pool, challengePasskeyRegister, &c.UserID, session, passkeyTTL)
	return options, token, err
}

// FinishPasskey stores a new passkey.
func (s *Service) FinishPasskey(ctx context.Context, c Caller, token, name string, response []byte) error {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return apperr.Invalid("Give the passkey a name of at most 100 characters.")
	}
	// A registration begun just before the rule was turned on ends here too.
	if err := s.refuseWhileProviderOnly(ctx, c.UserID); err != nil {
		return err
	}
	var session webauthn.SessionData
	owner, err := s.TakeChallenge(ctx, s.pool, challengePasskeyRegister, token, &session)
	if err != nil || owner == nil || *owner != c.UserID {
		return apperr.Invalid("The passkey setup expired. Try again.")
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(bytes.NewReader(response))
	if err != nil {
		return apperr.Invalid("The browser sent an invalid passkey.")
	}
	u, err := s.loadPasskeyUser(ctx, s.pool, c.UserID)
	if err != nil {
		return err
	}
	cred, err := s.webauthn.CreateCredential(u, session, parsed)
	if err != nil {
		return apperr.Invalid("The passkey could not be verified.")
	}
	body, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	id := ids.New()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.clearSecondFactorDemand(ctx, tx, c.UserID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO webauthn_credentials (id, user_id, credential_id, credential, name) VALUES ($1, $2, $3, $4, $5)",
			id, c.UserID, cred.ID, body, name)
		if db.IsUniqueViolation(err) {
			return apperr.Conflict("passkey_exists", "This passkey is already registered.")
		}
		if err != nil {
			return err
		}
		if err := s.record(ctx, tx, c, "auth.passkey_added", "passkey", id.String(), map[string]any{"name": name}); err != nil {
			return err
		}
		return s.tellOfChange(ctx, tx, c.UserID)
	})
}

// PasskeyInfo describes a registered passkey.
type PasskeyInfo struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// Passkeys lists a user's own passkeys.
func (s *Service) Passkeys(ctx context.Context, userID uuid.UUID) ([]PasskeyInfo, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, name, created_at, last_used_at FROM webauthn_credentials WHERE user_id = $1 ORDER BY created_at", userID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PasskeyInfo, error) {
		var p PasskeyInfo
		err := r.Scan(&p.ID, &p.Name, &p.CreatedAt, &p.LastUsedAt)
		return p, err
	})
	if out == nil {
		out = []PasskeyInfo{}
	}
	return out, err
}

// RemovePasskey deletes one of the caller's passkeys.
func (s *Service) RemovePasskey(ctx context.Context, c Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM webauthn_credentials WHERE id = $1 AND user_id = $2", id, c.UserID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound()
		}
		if err := s.record(ctx, tx, c, "auth.passkey_removed", "passkey", id.String(), nil); err != nil {
			return err
		}
		return s.tellOfChange(ctx, tx, c.UserID)
	})
}

// BeginPasskeyReauth asks for a passkey of the person already logged in, for a
// sensitive action (spec 013, F6).
func (s *Service) BeginPasskeyReauth(ctx context.Context, c Caller) (any, string, error) {
	u, err := s.loadPasskeyUser(ctx, s.pool, c.UserID)
	if err != nil {
		return nil, "", err
	}
	options, session, err := s.webauthn.BeginLogin(u, requireLocalCheck())
	if err != nil {
		return nil, "", apperr.Invalid("This account has no passkey.")
	}
	token, err := s.NewChallenge(ctx, s.pool, challengePasskeyReauth, &c.UserID, session, passkeyTTL)
	return options, token, err
}

// FinishPasskeyReauth verifies the assertion. Only a passkey of the caller counts.
func (s *Service) FinishPasskeyReauth(ctx context.Context, c Caller, sessionID uuid.UUID, token string, response []byte) error {
	var session webauthn.SessionData
	owner, err := s.TakeChallenge(ctx, s.pool, challengePasskeyReauth, token, &session)
	if err != nil || owner == nil || *owner != c.UserID {
		return ErrInvalidCredentials
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(bytes.NewReader(response))
	if err != nil {
		return ErrInvalidCredentials
	}
	u, err := s.loadPasskeyUser(ctx, s.pool, c.UserID)
	if err != nil {
		return err
	}
	cred, err := s.webauthn.ValidateLogin(u, session, parsed)
	if err != nil {
		return ErrInvalidCredentials
	}
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return s.keepUsedPasskey(ctx, tx, c.UserID, c.Meta, cred)
	}); err != nil {
		return err
	}
	return s.confirmSession(ctx, c, sessionID, ConfirmedByPasskey)
}

// BeginMFAPasskey asks for a passkey of the account whose password was right, as the
// second step of its login. challenge is the token of that first step, which stays.
func (s *Service) BeginMFAPasskey(ctx context.Context, challenge string) (any, string, error) {
	var userID *uuid.UUID
	var expires time.Time
	var attempts int
	err := s.pool.QueryRow(ctx, `SELECT user_id, expires_at, attempts FROM auth_challenges
		WHERE token_hash = $1 AND kind = $2`, hashToken(challenge), challengeMFA).Scan(&userID, &expires, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrInvalidCredentials
	}
	if err != nil {
		return nil, "", err
	}
	if userID == nil || !s.now().Before(expires) || attempts >= maxMFAAttempts {
		return nil, "", ErrInvalidCredentials
	}
	u, err := s.loadPasskeyUser(ctx, s.pool, *userID)
	if err != nil {
		return nil, "", err
	}
	options, session, err := s.webauthn.BeginLogin(u, requireLocalCheck())
	if err != nil {
		return nil, "", ErrInvalidCredentials
	}
	token, err := s.NewChallenge(ctx, s.pool, challengePasskeyMFA, userID, session, passkeyTTL)
	return options, token, err
}

// CompleteMFAPasskey finishes a login with a passkey of the account of challenge. Only a
// passkey step begun for that account counts.
func (s *Service) CompleteMFAPasskey(ctx context.Context, challenge, token string, response []byte, meta RequestMeta) (string, Principal, error) {
	return s.completeMFA(ctx, challenge, secondStep{failure: "bad_passkey",
		check: func(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (string, error) {
			return s.usePasskey(ctx, tx, userID, passkeyAnswer{token: token, response: response, meta: meta})
		}}, meta)
}

// passkeyAnswer is what the browser sends back for a passkey step, and where it came from.
type passkeyAnswer struct {
	token    string
	response []byte
	meta     RequestMeta
}

// usePasskey checks a passkey assertion of userID inside tx. It returns
// SecondFactorPasskey, or "" when the assertion does not hold.
func (s *Service) usePasskey(ctx context.Context, tx pgx.Tx, userID uuid.UUID, a passkeyAnswer) (string, error) {
	var session webauthn.SessionData
	owner, err := s.TakeChallenge(ctx, tx, challengePasskeyMFA, a.token, &session)
	if errors.Is(err, ErrInvalidCredentials) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if owner == nil || *owner != userID {
		return "", nil
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(bytes.NewReader(a.response))
	if err != nil {
		return "", nil
	}
	u, err := s.loadPasskeyUser(ctx, tx, userID)
	if err != nil {
		return "", err
	}
	cred, err := s.webauthn.ValidateLogin(u, session, parsed)
	if err != nil {
		return "", nil
	}
	if err := s.keepUsedPasskey(ctx, tx, userID, a.meta, cred); err != nil {
		return "", err
	}
	return SecondFactorPasskey, nil
}

// BeginPasskeyLogin starts a login without a user name: the browser offers the
// passkeys it has for this site.
func (s *Service) BeginPasskeyLogin(ctx context.Context) (any, string, error) {
	options, session, err := s.webauthn.BeginDiscoverableLogin(requireLocalCheck())
	if err != nil {
		return nil, "", err
	}
	token, err := s.NewChallenge(ctx, s.pool, challengePasskeyLogin, nil, session, passkeyTTL)
	return options, token, err
}

// FinishPasskeyLogin verifies the assertion and opens a session. A passkey needs
// no second factor: it already is possession plus a local check on the device.
func (s *Service) FinishPasskeyLogin(ctx context.Context, token string, response []byte, meta RequestMeta) (string, Principal, error) {
	fail := func(reason string) (string, Principal, error) {
		if err := s.RecordLoginFailure(ctx, "passkey", reason, meta); err != nil {
			return "", Principal{}, err
		}
		return "", Principal{}, ErrInvalidCredentials
	}
	var session webauthn.SessionData
	if _, err := s.TakeChallenge(ctx, s.pool, challengePasskeyLogin, token, &session); err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			return fail("expired_challenge")
		}
		return "", Principal{}, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(bytes.NewReader(response))
	if err != nil {
		return fail("bad_response")
	}
	var found *passkeyUser
	handler := func(_, userHandle []byte) (webauthn.User, error) {
		id, err := uuid.FromBytes(userHandle)
		if err != nil {
			return nil, err
		}
		found, err = s.loadPasskeyUser(ctx, s.pool, id)
		return found, err
	}
	cred, err := s.webauthn.ValidateDiscoverableLogin(handler, session, parsed)
	if err != nil || found == nil {
		return fail("bad_assertion")
	}
	var sessionToken string
	var p Principal
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.keepUsedPasskey(ctx, tx, found.id, meta, cred); err != nil {
			return err
		}
		var err error
		sessionToken, p, err = s.OpenSession(ctx, tx, found.id, "passkey", meta)
		return err
	})
	if reason := sessionRefusal(err); reason != "" {
		return fail(reason)
	}
	return sessionToken, p, err
}

// sessionRefusal names why opening a session was refused for the audit log, or "" when it was
// not: the rule of spec 117 closed the account, or the account is no longer active.
func sessionRefusal(err error) string {
	switch {
	case errors.Is(err, errProviderOnly):
		return CodeProviderOnly
	case errors.Is(err, ErrInvalidCredentials):
		return "user_disabled"
	}
	return ""
}
