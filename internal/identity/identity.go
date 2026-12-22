// SPDX-License-Identifier: Apache-2.0

// Package identity owns users, local credentials, sessions and global
// permissions (layer 1 of docs/blueprint/05).
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/plaintext"
)

// Global permissions.
const (
	PermUseProduct          = "use_product"
	PermCreateSpace         = "create_space"
	PermViewProfiles        = "view_profiles"
	PermAdministrator       = "administrator"
	PermSystemAdministrator = "system_administrator"
	PermPersonalSpace       = "create_personal_space"
	// PermInvitePeople lets someone ask for an invitation for a person without an account.
	// An administrator still approves each one (ADR-033).
	PermInvitePeople = "invite_people"
)

// AllGlobalPermissions lists every global permission.
var AllGlobalPermissions = []string{PermUseProduct, PermCreateSpace, PermViewProfiles, PermAdministrator, PermSystemAdministrator, PermPersonalSpace, PermInvitePeople}

// User types and statuses.
const (
	TypeMember  = "member"
	TypeGuest   = "guest"
	TypeService = "service"
	// TypeExample is an invented person of the Welcome space, who never signs in (spec 104).
	TypeExample = "example"

	StatusActive   = "active"
	StatusDisabled = "disabled"
)

var (
	ErrInvalidCredentials = errors.New("identity: invalid credentials")
	ErrEmailTaken         = errors.New("identity: email address already in use")
	ErrInvalidInput       = errors.New("identity: invalid input")
	ErrNoSession          = errors.New("identity: no valid session")
)

// User is an account.
type User struct {
	ID          uuid.UUID
	Type        string
	Status      string
	Email       string
	DisplayName string
	CreatedAt   time.Time
}

// Principal is an authenticated user plus the session or token used.
type Principal struct {
	User      User
	SessionID uuid.UUID
	// ViaToken says a personal access token was used. CanWrite is its scope.
	ViaToken bool
	CanWrite bool
	TokenID  uuid.UUID
	// Scopes are what the token holds (spec 096); storedScopes is what its row says, which for
	// a token made before spec 096 are the old words.
	Scopes       []string
	storedScopes []string
	// granted is the set of granular scopes the token holds, which the router checks (spec 129).
	granted ScopeSet
	// Spaces limits the token to these spaces; nil is every space its person reaches.
	Spaces []uuid.UUID
	// Assistant marks a token made for an assistant.
	Assistant bool
	// Grant names the connection of an app, when the credential is one of its access tokens
	// (spec 096, MC4b). TokenID is then the grant's id, so every limit counts per connection.
	Grant *GrantRef
	// Approved is the credential's via, with the session and the pending action, while a request a
	// credential asked for runs from the session of the person who approved it (spec 096, MC5).
	Approved *audit.Via
	// UsesOldWrite says this request reaches its route only through the word write of a token
	// made before spec 096. The router sets it, and the audit log notes it.
	UsesOldWrite bool
	// ConfirmedAt is when the person last proved who they are in this session.
	ConfirmedAt time.Time
	// NeedsSecondFactor limits the session to setting up a second factor.
	NeedsSecondFactor bool
}

// RequestMeta describes where a request came from, for the audit log.
type RequestMeta struct {
	IP        string
	UserAgent string
	RequestID string
	// Via names the credential the request came with, for every audit event it causes; nil
	// for a browser session (spec 096).
	Via *audit.Via
}

// Actor is who performs an action, for the audit log.
type Actor struct {
	Type string // audit.ActorUser, audit.ActorSystem, ...
	ID   string
}

// SystemActor is used for CLI and background actions.
func SystemActor(component string) Actor { return Actor{Type: audit.ActorSystem, ID: component} }

// Options configure the service.
type Options struct {
	Params             Params
	SessionIdleTimeout time.Duration
	SessionMaxAge      time.Duration
	Now                func() time.Time // for tests
	Keyring            *keys.Keyring
	WebAuthn           *webauthn.WebAuthn
	Issuer             string // name shown in authenticator apps
	// PasswordBlocklist holds known bad passwords, in lower case.
	PasswordBlocklist map[string]bool
}

// Service implements identity operations.
type Service struct {
	pool       db.Pool
	instanceID uuid.UUID
	params     Params
	idle       time.Duration
	maxAge     time.Duration
	now        func() time.Time
	keyring    *keys.Keyring
	webauthn   *webauthn.WebAuthn
	issuer     string
	// issuerName, when set, is the name in force for authenticator apps, which the
	// administration can change while the process runs (spec 101).
	issuerName func(context.Context) (string, error)

	idleSetting      func(context.Context, db.Querier) time.Duration
	secondFactorRule func(context.Context, db.Querier) string
	// providerOnlyRule says whether accounts of the identity provider sign in only through it
	// (spec 117); contextWords are the names of the instance a password may not hold (SEC-106).
	providerOnlyRule func(context.Context, db.Querier) (bool, error)
	contextWords     func(context.Context) ([]string, error)
	mailer           Mailer
	origin           string
	blocklist        map[string]bool

	dummyOnce sync.Once
	dummy     string
}

// NewService creates the service.
func NewService(pool db.Pool, instanceID uuid.UUID, opts Options) *Service {
	if opts.Params == (Params{}) {
		opts.Params = DefaultParams
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Issuer == "" {
		opts.Issuer = "Kenwerk"
	}
	return &Service{pool: pool, instanceID: instanceID, params: opts.Params,
		idle: opts.SessionIdleTimeout, maxAge: opts.SessionMaxAge, now: opts.Now,
		keyring: opts.Keyring, webauthn: opts.WebAuthn, issuer: opts.Issuer, blocklist: opts.PasswordBlocklist}
}

// SetIssuerName makes authenticator apps show the name name gives at each enrolment, in place
// of Options.Issuer.
func (s *Service) SetIssuerName(name func(context.Context) (string, error)) { s.issuerName = name }

// dummyHash is verified against when a user does not exist, so the response
// time does not reveal which email addresses have accounts.
func (s *Service) dummyHash() string {
	s.dummyOnce.Do(func() {
		// Made once and kept for every later login, so no single request may cut it short.
		s.dummy, _ = HashPassword(context.Background(), "kenwerk-timing-equaliser", s.params)
	})
	return s.dummy
}

func normalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func validEmail(e string) bool {
	if len(e) > 254 || strings.ContainsAny(e, " \t\r\n<>") {
		return false
	}
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && strings.Contains(e[strings.LastIndex(e, "@")+1:], ".")
}

func event(meta RequestMeta, actor Actor, action, objType, objID, result string, details map[string]any) audit.Event {
	return audit.Event{ActorType: actor.Type, ActorID: actor.ID, Action: action, ObjectType: objType,
		ObjectID: objID, Result: result, IP: meta.IP, UserAgent: meta.UserAgent, RequestID: meta.RequestID,
		Details: details, Via: meta.Via}
}

// NewUser is the input for CreateLocalUser.
type NewUser struct {
	Email             string
	DisplayName       string
	Type              string
	Password          string
	GlobalPermissions []string
	// ContextWords are names a password may not hold that are not stored yet, such as those the
	// first setup is given in the same step (SEC-106).
	ContextWords []string
}

// CreateLocalUser creates an account with a password and global permissions.
func (s *Service) CreateLocalUser(ctx context.Context, in NewUser, actor Actor, meta RequestMeta) (User, error) {
	var u User
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		u, err = s.CreateLocalUserIn(ctx, tx, in, actor, meta)
		return err
	})
	if err != nil {
		return User{}, err
	}
	return u, nil
}

// CreateLocalUserIn is CreateLocalUser inside a transaction of the caller, so the first
// setup can create its administrator and use its code as one step (spec 038).
func (s *Service) CreateLocalUserIn(ctx context.Context, tx pgx.Tx, in NewUser, actor Actor, meta RequestMeta) (User, error) {
	in.Email = normalizeEmail(in.Email)
	in.DisplayName = strings.TrimSpace(plaintext.WithoutDirectionMarks(in.DisplayName))
	if in.Type == "" {
		in.Type = TypeMember
	}
	switch {
	case !validEmail(in.Email):
		return User{}, fmt.Errorf("%w: invalid email address", ErrInvalidInput)
	case in.DisplayName == "" || utf8.RuneCountInString(in.DisplayName) > 200:
		return User{}, fmt.Errorf("%w: display name must be 1 to 200 characters", ErrInvalidInput)
	case in.Type != TypeMember && in.Type != TypeGuest:
		return User{}, fmt.Errorf("%w: type must be member or guest", ErrInvalidInput)
	}
	for _, p := range in.GlobalPermissions {
		if !slices.Contains(AllGlobalPermissions, p) {
			return User{}, fmt.Errorf("%w: unknown permission %q", ErrInvalidInput, p)
		}
	}
	if err := s.validateNewPassword(ctx, newPassword{password: in.Password, email: in.Email, name: in.DisplayName,
		extra: in.ContextWords}); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(ctx, in.Password, s.params)
	if err != nil {
		return User{}, err
	}

	u := User{ID: ids.New(), Type: in.Type, Status: StatusActive, Email: in.Email, DisplayName: in.DisplayName}
	err = tx.QueryRow(ctx, `INSERT INTO users (id, origin_instance_id, type, status, email, display_name)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING created_at`,
		u.ID, s.instanceID, u.Type, u.Status, u.Email, u.DisplayName).Scan(&u.CreatedAt)
	if db.IsUniqueViolation(err) {
		return User{}, ErrEmailTaken
	}
	if err != nil {
		return User{}, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO local_credentials (user_id, password_hash) VALUES ($1, $2)", u.ID, hash); err != nil {
		return User{}, err
	}
	if _, err := audit.Record(ctx, tx, event(meta, actor, "user.created", "user", u.ID.String(), audit.ResultSuccess,
		map[string]any{"email": u.Email, "type": u.Type, "auth": "local"})); err != nil {
		return User{}, err
	}
	for _, p := range in.GlobalPermissions {
		if _, err := tx.Exec(ctx, "SELECT rbac_add_permissions(NULL, 'user', $1, ARRAY[$2::text])", u.ID, p); err != nil {
			return User{}, err
		}
		if _, err := audit.Record(ctx, tx, event(meta, actor, "permission.global.granted", "user", u.ID.String(), audit.ResultSuccess,
			map[string]any{"permission": p})); err != nil {
			return User{}, err
		}
	}
	if _, err := outbox.Enqueue(ctx, tx, "user.created", map[string]any{"user_id": u.ID, "type": u.Type}); err != nil {
		return User{}, err
	}
	return u, nil
}

// Login checks a local password and opens a session. It returns the session
// token, which the caller puts in a cookie. All outcomes are audited.
func (s *Service) Login(ctx context.Context, email, password string, meta RequestMeta) (string, Principal, error) {
	email = normalizeEmail(email)
	var u User
	var hash string
	var locked, ofProvider bool
	var failedInRow int
	// An account past its end date is treated like a disabled one.
	err := s.pool.QueryRow(ctx, `SELECT u.id, u.type,
			CASE WHEN u.expires_at IS NOT NULL AND u.expires_at <= now() THEN 'disabled' ELSE u.status END,
			u.email, u.display_name, u.created_at, c.password_hash, c.password_locked_at IS NOT NULL, c.failed_logins_in_row,
			u.source <> 'local'
		FROM users u JOIN local_credentials c ON c.user_id = u.id WHERE lower(u.email) = $1 AND u.type NOT IN ('service', 'example')`, email).
		Scan(&u.ID, &u.Type, &u.Status, &u.Email, &u.DisplayName, &u.CreatedAt, &hash, &locked, &failedInRow, &ofProvider)
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", Principal{}, err
	}
	if !found {
		hash = s.dummyHash()
	}
	// The hash runs for a locked account too, so a lock costs the same time as a wrong
	// password and its answer is the same: the lock says nothing to a guesser.
	ok, rehash, verr := VerifyPassword(ctx, hash, password, s.params)
	// A request that ended while it waited for a hash is not a wrong password.
	if verr != nil && ctx.Err() != nil {
		return "", Principal{}, verr
	}
	// The rule is read only for an account of the provider, after the hash, so its answer
	// costs the same time and says the same as a wrong password (spec 117, D3).
	closed := false
	if found && ofProvider {
		if closed, err = s.providerOnly(ctx, s.pool); err != nil {
			return "", Principal{}, err
		}
	}

	reason := ""
	switch {
	case !found:
		reason = "unknown_user"
	case verr != nil:
		reason = "unusable_password_hash"
	case u.Status != StatusActive:
		reason = "user_disabled"
	case closed:
		reason = CodeProviderOnly
	case locked:
		reason = "password_locked"
	case !ok:
		reason = "bad_password"
	}
	if reason != "" {
		if err := s.recordFailedLogin(ctx, failedLogin{reason: reason, email: email, account: u, known: found}, meta); err != nil {
			return "", Principal{}, err
		}
		return "", Principal{}, ErrInvalidCredentials
	}

	// Any second factor of the account is asked for after the password, also when it is
	// only a passkey.
	methods, err := s.secondFactors(ctx, s.pool, u.ID)
	if err != nil {
		return "", Principal{}, err
	}
	mfa := len(methods) > 0
	var token string
	var p Principal
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		// A right password ends a run of wrong ones (ADR-038). Written only when there was a run.
		if failedInRow > 0 {
			if _, err := tx.Exec(ctx, "UPDATE local_credentials SET failed_logins_in_row = 0 WHERE user_id = $1", u.ID); err != nil {
				return err
			}
		}
		if !mfa {
			token, p.SessionID, err = s.createSession(ctx, tx, sessionStart{UserID: u.ID, Method: "password", Meta: meta})
			if err != nil {
				return err
			}
		}
		if rehash {
			newHash, err := HashPassword(ctx, password, s.params)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE local_credentials SET password_hash = $2, updated_at = now() WHERE user_id = $1", u.ID, newHash); err != nil {
				return err
			}
		}
		if mfa {
			token, err = s.NewChallenge(ctx, tx, challengeMFA, &u.ID, map[string]any{}, mfaTTL)
			return err
		}
		actor := Actor{Type: audit.ActorUser, ID: u.ID.String()}
		if _, err := audit.Record(ctx, tx, event(meta, actor, "auth.login", "session", p.SessionID.String(), audit.ResultSuccess,
			map[string]any{"method": "password", "password_rehashed": rehash})); err != nil {
			return err
		}
		_, err = outbox.Enqueue(ctx, tx, "auth.login_succeeded", map[string]any{"user_id": u.ID, "session_id": p.SessionID})
		return err
	})
	if err != nil {
		return "", Principal{}, err
	}
	if mfa {
		return "", Principal{}, &MFARequiredError{Token: token, Methods: methods}
	}
	p.User = u
	return token, p, nil
}

// failedLogin is what is known of a login that did not work.
type failedLogin struct {
	reason  string
	email   string
	account User
	known   bool
}

// recordFailedLogin never stores what was typed. People sometimes type a password in
// the address field, and an audit row cannot be changed afterwards (SEC-820). A known
// account gets its id. An unknown address gets a keyed hash, which still shows
// credential stuffing: many tries with one address.
func (s *Service) recordFailedLogin(ctx context.Context, f failedLogin, meta RequestMeta) error {
	details := map[string]any{"reason": f.reason, "method": "password"}
	objectID := ""
	if f.known {
		objectID = f.account.ID.String()
	} else if s.keyring != nil {
		sum, err := s.keyring.Fingerprint("login address", []byte(strings.ToLower(strings.TrimSpace(f.email))))
		if err != nil {
			return err
		}
		details["address_hash"] = hex.EncodeToString(sum)
	}
	lockedNow := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if lockedNow, err = s.countWrongPassword(ctx, tx, f); err != nil {
			return err
		}
		if _, err := audit.Record(ctx, tx, event(meta, Actor{Type: audit.ActorAnonymous}, "auth.login", "user", objectID,
			audit.ResultFailure, details)); err != nil {
			return err
		}
		if !lockedNow {
			return nil
		}
		_, err = audit.Record(ctx, tx, event(meta, SystemActor("login"), "auth.password_locked", "user", objectID,
			audit.ResultSuccess, map[string]any{"failed_in_row": PasswordLockAfter}))
		return err
	})
	if err != nil || !lockedNow {
		return err
	}
	return s.send(ctx, s.pool, AccountMail{To: f.account.Email, Kind: MailPasswordLocked})
}

// PasswordLockAfter is how many wrong passwords in a row stop password login for an
// account (ADR-038, NIST SP 800-63B: at most 100).
const PasswordLockAfter = 100

// countWrongPassword adds one to the run of wrong passwords of a known account, and
// reports whether this one stopped password login. Only a wrong password on a live
// account counts: an unknown address, a disabled account or a locked one does not, so
// nothing but guessing this account's password can lock it. An unknown address runs
// the same statement on no row, so it costs about the same and says nothing.
func (s *Service) countWrongPassword(ctx context.Context, tx pgx.Tx, f failedLogin) (bool, error) {
	id := uuid.Nil
	if f.known && f.reason == "bad_password" {
		id = f.account.ID
	}
	return countGuess(ctx, tx, id)
}

// countGuess adds one to the run of wrong guesses of an account, a password or a code of a
// signing confirmation (DOC-732), and reports whether this one stopped password login.
func countGuess(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	var locked bool
	err := tx.QueryRow(ctx, `UPDATE local_credentials SET failed_logins_in_row = failed_logins_in_row + 1,
			password_locked_at = CASE WHEN failed_logins_in_row + 1 >= $2 THEN now() END
		WHERE user_id = $1 AND password_locked_at IS NULL
		RETURNING password_locked_at IS NOT NULL`, id, PasswordLockAfter).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return locked, err
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func (s *Service) createSession(ctx context.Context, tx pgx.Tx, in sessionStart) (string, uuid.UUID, error) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	id := ids.New()
	now := s.now()
	// Every way a session opens comes here, so the rule closes each of them but the provider's,
	// also the second step of a login that began before the rule was turned on (spec 117, D3).
	if in.Method != MethodProvider {
		closed, err := s.closedByRule(ctx, tx, in.UserID)
		if err != nil {
			return "", id, err
		}
		if closed {
			return "", id, errProviderOnly
		}
	}
	needsFactor, err := s.needsSecondFactor(ctx, tx, in.UserID)
	if err != nil {
		return "", id, err
	}
	var confirmedAt *time.Time
	var confirmedBy *string
	if in.Fresh {
		by := ConfirmedByProvider
		confirmedAt, confirmedBy = &now, &by
	}
	_, err = tx.Exec(ctx, `INSERT INTO sessions (id, token_hash, user_id, created_at, last_seen_at, expires_at, ip, user_agent,
			needs_second_factor, method, provider_sid, reauth_at, reauth_method)
		VALUES ($1, $2, $3, $4, $4, $5, $6, $7, $8, $9, NULLIF($10, ''), $11, $12)`,
		id, hashToken(token), in.UserID, now, now.Add(s.maxAge), in.Meta.IP, truncate(in.Meta.UserAgent, 512), needsFactor,
		in.Method, in.ProviderSID, confirmedAt, confirmedBy)
	if err != nil {
		return "", id, err
	}
	return token, id, s.noteLogin(ctx, tx, in)
}

// session resolves a session token and removes it when it has ended. Only a hash
// of the token is stored, so a database leak does not leak sessions.
func (s *Service) session(ctx context.Context, token string) (Principal, time.Time, error) {
	if token == "" || len(token) > 128 {
		return Principal{}, time.Time{}, ErrNoSession
	}
	return s.sessionWhere(ctx, sessionByTokenHash, hashToken(token))
}

// The two ways a session is found. Each is a fixed condition on one parameter.
const (
	sessionByTokenHash = "s.token_hash = $1"
	sessionByID        = "s.id = $1"
)

// pastAbsoluteLimit says whether a session has reached its absolute limit: the end stamped when it
// opened, or the limit in force now counted from its start, so a session opened under a longer
// limit ends at the one in force (spec 117, D16).
func (s *Service) pastAbsoluteLimit(now, created, expires time.Time) bool {
	return !now.Before(expires) || !now.Before(created.Add(s.maxAge))
}

// sessionWhere resolves the session that matches condition, one of the constants above,
// and removes it when it has ended.
func (s *Service) sessionWhere(ctx context.Context, condition string, arg any) (Principal, time.Time, error) {
	var p Principal
	var lastSeen, created, expires time.Time
	var confirmed, accountEnds *time.Time
	err := s.pool.QueryRow(ctx, `SELECT s.id, s.last_seen_at, s.created_at, s.expires_at, s.reauth_at, s.needs_second_factor,
			u.id, u.type, u.status, u.email, u.display_name, u.created_at, u.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE `+condition, arg).
		Scan(&p.SessionID, &lastSeen, &created, &expires, &confirmed, &p.NeedsSecondFactor,
			&p.User.ID, &p.User.Type, &p.User.Status, &p.User.Email, &p.User.DisplayName, &p.User.CreatedAt, &accountEnds)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, time.Time{}, ErrNoSession
	}
	if err != nil {
		return Principal{}, time.Time{}, err
	}
	now := s.now()
	accountEnded := accountEnds != nil && !now.Before(*accountEnds)
	if p.User.Status != StatusActive || accountEnded || s.pastAbsoluteLimit(now, created, expires) || !now.Before(lastSeen.Add(s.idleLimit(ctx, s.pool))) {
		_, _ = s.pool.Exec(ctx, "DELETE FROM sessions WHERE id = $1", p.SessionID)
		return Principal{}, time.Time{}, ErrNoSession
	}
	p.CanWrite = true
	p.ConfirmedAt = created
	if confirmed != nil && confirmed.After(created) {
		p.ConfirmedAt = *confirmed
	}
	return p, lastSeen, nil
}

// idleLimit is the idle time an administrator chose, or the configured one.
func (s *Service) idleLimit(ctx context.Context, q db.Querier) time.Duration {
	if s.idleSetting != nil {
		if d := s.idleSetting(ctx, q); d > 0 {
			return d
		}
	}
	return s.idle
}

// AuthenticateSession resolves a session token, and counts as activity.
func (s *Service) AuthenticateSession(ctx context.Context, token string) (Principal, error) {
	p, lastSeen, err := s.session(ctx, token)
	if err != nil {
		return p, err
	}
	// Refresh at most once a minute to avoid a write on every request.
	if now := s.now(); now.Sub(lastSeen) > time.Minute {
		_, _ = s.pool.Exec(ctx, "UPDATE sessions SET last_seen_at = $2 WHERE id = $1", p.SessionID, now)
	}
	return p, nil
}

// PeekSession resolves a session token without counting as activity. Polling in an
// open tab must not keep a session alive for ever (spec 013, D8).
func (s *Service) PeekSession(ctx context.Context, token string) (Principal, error) {
	p, _, err := s.session(ctx, token)
	return p, err
}

// PeekSessionByID is PeekSession for a session named by its id, for a holder that never
// saw the token: the service for editing together asks about a session this way, and an
// open editor must not keep it alive (spec 067).
func (s *Service) PeekSessionByID(ctx context.Context, id uuid.UUID) (Principal, error) {
	if id == uuid.Nil {
		return Principal{}, ErrNoSession
	}
	p, _, err := s.sessionWhere(ctx, sessionByID, id)
	return p, err
}

// HoldSession says when a login of a person ends, through q, for a change that rests on that login:
// the login cannot be ended before the transaction of q is, so a logout and the change have an order.
// ErrNoSession means the login is over, also by its idle limit, is someone else's, or still waits for
// a second factor. Holding a login does not count as activity.
func (s *Service) HoldSession(ctx context.Context, q db.Querier, id, userID uuid.UUID) (time.Time, error) {
	var created, expires, lastSeen time.Time
	err := q.QueryRow(ctx, `SELECT s.created_at, s.expires_at, s.last_seen_at FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.id = $1 AND s.user_id = $2 AND NOT s.needs_second_factor AND u.status = $3 AND (u.expires_at IS NULL OR u.expires_at > now())
		FOR KEY SHARE OF s`, id, userID, StatusActive).Scan(&created, &expires, &lastSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, ErrNoSession
	}
	if err != nil {
		return time.Time{}, err
	}
	now := s.now()
	if s.pastAbsoluteLimit(now, created, expires) || !now.Before(lastSeen.Add(s.idleLimit(ctx, q))) {
		return time.Time{}, ErrNoSession
	}
	if limit := created.Add(s.maxAge); limit.Before(expires) {
		return limit, nil
	}
	return expires, nil
}

// Logout ends the principal's current session.
func (s *Service) Logout(ctx context.Context, p Principal, meta RequestMeta) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE id = $1", p.SessionID); err != nil {
			return err
		}
		_, err := audit.Record(ctx, tx, event(meta, Actor{Type: audit.ActorUser, ID: p.User.ID.String()},
			"auth.logout", "session", p.SessionID.String(), audit.ResultSuccess, nil))
		return err
	})
}

// HasGlobalPermission reports whether the user holds perm, directly or through
// a group.
func (s *Service) HasGlobalPermission(ctx context.Context, userID uuid.UUID, perm string) (bool, error) {
	return s.HasGlobalPermissionIn(ctx, s.pool, userID, perm)
}

// HasGlobalPermissionIn is HasGlobalPermission through q, for code that holds a
// transaction: it never waits for a second connection while holding one (spec 050).
func (s *Service) HasGlobalPermissionIn(ctx context.Context, q db.Querier, userID uuid.UUID, perm string) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, "SELECT perm_has_global($1, $2)", userID, perm).Scan(&ok)
	return ok, err
}

// GlobalPermissions lists the user's global permissions.
func (s *Service) GlobalPermissions(ctx context.Context, userID uuid.UUID) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT permission FROM global_grants
		WHERE (subject_type = 'user' AND subject_id = $1)
		   OR (subject_type = 'group' AND subject_id IN (SELECT group_id FROM group_members WHERE user_id = $1))
		ORDER BY permission`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// RecordAccessDenied audits a request that was refused for lack of permission.
func (s *Service) RecordAccessDenied(ctx context.Context, p Principal, permission, method, path string, meta RequestMeta) error {
	return audit.RecordStandalone(ctx, s.pool, event(meta, Actor{Type: audit.ActorUser, ID: p.User.ID.String()},
		"access.denied", "route", method+" "+truncate(path, 300), audit.ResultDenied,
		map[string]any{"permission": permission}))
}

// RecordObjectDenied audits a refused action on an object.
func (s *Service) RecordObjectDenied(ctx context.Context, p Principal, action, objectType, objectID, spaceID string, meta RequestMeta) error {
	e := event(meta, Actor{Type: audit.ActorUser, ID: p.User.ID.String()}, "access.denied", objectType, objectID, audit.ResultDenied,
		map[string]any{"permission": action})
	e.SpaceID = spaceID
	return audit.RecordStandalone(ctx, s.pool, e)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// Cut on a rune boundary.
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
