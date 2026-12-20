// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/webhooks"
)

// Signed incoming calls (spec 121, PLT-179 to PLT-181). An address names its row by an id that is
// not secret; the permission is the signature of Standard Webhooks, made with a secret that the key
// ring seals for that address. The checks run cheapest first, and every refusal looks the same to
// the caller (ErrCallRefused), so it learns nothing about which check failed. A refused call starts
// no run, pauses nothing and writes no audit event; the counts bound how many there can be.

const (
	// MaxHookBody is the largest body a call may have.
	MaxHookBody = 64 << 10
	// hookTolerance is how far the time of a call may be from now.
	hookTolerance = 5 * time.Minute
	// hookSeenFor is how long an accepted id is refused again: the tolerance on both sides, so a call
	// can never be repeated after its id was forgotten, and five minutes more, because a node checks
	// the time of a call by its own clock and the database keeps the id by its own (D179).
	hookSeenFor = 2*hookTolerance + 5*time.Minute
	// CallsPerNetworkAddress bound the calls of one network address to every /hooks/ route, a minute.
	CallsPerNetworkAddress = 300
	// ReceivedPerAddress bounds the calls one address receives a minute, signed or not. Its id is
	// not a secret: each node counts the calls of an address before it asks the database anything of
	// them, so a flood on one address sends at most this many calls a minute from a node to the
	// database, each of a few statements, and the count in the address's row holds every node
	// together to it (D190).
	ReceivedPerAddress = 120
	// acceptedPerAddress bounds the calls one address accepts a minute.
	acceptedPerAddress = 60
	// maxMessageIDBytes bounds the id of a call.
	maxMessageIDBytes = 256
	// hookCallerPurpose is the purpose of the fingerprint that stands for a network address.
	hookCallerPurpose = "automation hook caller"
	// hookPath is where a signed address is served.
	hookPath = "/hooks/in/"
)

var (
	// ErrCallRefused answers every refusal of an incoming call alike.
	ErrCallRefused = errors.New("automation: the call is refused")
	// ErrTooManyCalls answers a call past one of the counts of a minute.
	ErrTooManyCalls = errors.New("automation: too many calls")
)

// HookSecretContext is the purpose the secret of a signed address is sealed for. It names the
// address, so a sealed secret copied to another address does not open there (D186).
func HookSecretContext(addressID string) string { return "automation-hook-secret:" + addressID }

// SignedCall is an incoming call as the route received it.
type SignedCall struct {
	// Address is the id in the path, as it came.
	Address   string
	MessageID string
	Timestamp string
	Signature string
	// Body is the raw body, at most MaxHookBody bytes.
	Body []byte
}

// HookAddress is the incoming address of a rule as its Settings tab shows it. The secret is never
// in it.
type HookAddress struct {
	Signed bool `json:"signed"`
	// Address is the whole address of a signed one; an unsigned address holds its token, which is
	// kept only as a hash, so it cannot be shown again.
	Address string `json:"address"`
	// RefusedThisHour counts the calls the address refused since the hour began (D184).
	RefusedThisHour int `json:"refused_this_hour"`
}

// MadeHook is a signed address and its secret, shown once.
type MadeHook struct {
	Address string `json:"address"`
	Secret  string `json:"secret"`
}

// CountHookCaller counts a call of a network address to the /hooks/ routes, on every node, before
// anything of the call is read (D173). key is the address as the limits of requests write it; it
// is stored as a keyed fingerprint only.
func (s *Service) CountHookCaller(ctx context.Context, key string) error {
	if s.Keyring == nil {
		return errors.New("automation: no keyring to count callers with")
	}
	hash, err := s.Keyring.Fingerprint(hookCallerPurpose, []byte(key))
	if err != nil {
		return err
	}
	var calls int
	err = s.Pool.QueryRow(ctx, `INSERT INTO automation_hook_callers (key_hash, calls, window_ends_at) VALUES ($1, 1, now() + interval '1 minute')
		ON CONFLICT (key_hash) DO UPDATE SET
			calls = CASE WHEN automation_hook_callers.window_ends_at > now() THEN automation_hook_callers.calls + 1 ELSE 1 END,
			window_ends_at = CASE WHEN automation_hook_callers.window_ends_at > now() THEN automation_hook_callers.window_ends_at
				ELSE EXCLUDED.window_ends_at END
		RETURNING calls`, hash).Scan(&calls)
	if err != nil {
		return err
	}
	if calls > CallsPerNetworkAddress {
		return ErrTooManyCalls
	}
	return nil
}

// receivedHook is what a call needs of its address once it has been counted.
type receivedHook struct {
	id                uuid.UUID
	ruleID            uuid.UUID
	secret, oldSecret []byte
	oldUntil          *time.Time
	received          int
}

// ReceiveSigned takes a signed call to an address (PLT-179, PLT-180). It answers nil for a call
// that was accepted, also when its rule is paused and starts nothing (D178).
func (s *Service) ReceiveSigned(ctx context.Context, call SignedCall) error {
	id, err := uuid.Parse(call.Address)
	if err != nil || id.String() != call.Address {
		return ErrCallRefused
	}
	h, err := s.receive(ctx, id)
	if err != nil {
		return err
	}
	if h.received > ReceivedPerAddress {
		return ErrTooManyCalls
	}
	at, ok := s.callTime(call)
	if !ok {
		return ErrCallRefused
	}
	secrets, err := s.hookSecrets(h)
	if err != nil {
		return err
	}
	if !webhooks.Verify(secrets, call.MessageID, at, call.Body, call.Signature) {
		return ErrCallRefused
	}
	// Only a signed body is read as JSON, so an unsigned caller makes the server parse nothing (D172).
	if !json.Valid(call.Body) {
		return ErrCallRefused
	}
	return s.accept(ctx, h, call)
}

// receive finds the address and its rule, and counts the call as received, in one statement: an
// address that does not exist, that is not signed, or whose rule is off counts nothing and is
// refused like every other call.
func (s *Service) receive(ctx context.Context, id uuid.UUID) (receivedHook, error) {
	h := receivedHook{id: id}
	err := s.Pool.QueryRow(ctx, `UPDATE automation_hooks h SET
			received_minute = CASE WHEN h.minute_start = date_trunc('minute', now()) THEN h.received_minute + 1 ELSE 1 END,
			accepted_minute = CASE WHEN h.minute_start = date_trunc('minute', now()) THEN h.accepted_minute ELSE 0 END,
			minute_start = date_trunc('minute', now()),
			received_hour = CASE WHEN h.hour_start = date_trunc('hour', now()) THEN h.received_hour + 1 ELSE 1 END,
			accepted_hour = CASE WHEN h.hour_start = date_trunc('hour', now()) THEN h.accepted_hour ELSE 0 END,
			hour_start = date_trunc('hour', now())
		FROM automation_rules r
		WHERE h.id = $1 AND h.secret IS NOT NULL AND r.id = h.rule_id AND r.enabled
		RETURNING h.rule_id, h.secret, h.old_secret, h.old_until, h.received_minute`, id).
		Scan(&h.ruleID, &h.secret, &h.oldSecret, &h.oldUntil, &h.received)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, ErrCallRefused
	}
	return h, err
}

// callTime reads the id and the time of a call: an id of 1 to 256 printable characters, and a time
// in whole seconds written as webhooks.Sign writes it, within the tolerance of now (D181).
func (s *Service) callTime(call SignedCall) (time.Time, bool) {
	if !validMessageID(call.MessageID) {
		return time.Time{}, false
	}
	seconds, err := strconv.ParseInt(call.Timestamp, 10, 64)
	if err != nil || strconv.FormatInt(seconds, 10) != call.Timestamp || seconds < 0 {
		return time.Time{}, false
	}
	at := time.Unix(seconds, 0)
	if off := s.now().Sub(at); off > hookTolerance || off < -hookTolerance {
		return time.Time{}, false
	}
	return at, true
}

// validMessageID says whether an id of a call is 1 to 256 printable characters without spaces or
// dots. A dot separates the id from the time in what is signed, so an id with one could stand for
// another id and time (D181).
func validMessageID(id string) bool {
	if id == "" || len(id) > maxMessageIDBytes {
		return false
	}
	for i := 0; i < len(id); i++ {
		if c := id[i]; c < 0x21 || c > 0x7e || c == '.' {
			return false
		}
	}
	return true
}

// hookSecrets opens the secrets that verify the calls of an address: its secret, and the one it
// replaced while that still verifies.
func (s *Service) hookSecrets(h receivedHook) ([][]byte, error) {
	purpose := HookSecretContext(h.id.String())
	current, err := s.Keyring.Open(h.secret, purpose)
	if err != nil {
		return nil, fmt.Errorf("automation: open the secret of an address: %w", err)
	}
	secrets := [][]byte{current}
	if h.oldSecret == nil || h.oldUntil == nil || !s.now().Before(*h.oldUntil) {
		return secrets, nil
	}
	old, err := s.Keyring.Open(h.oldSecret, purpose)
	if err != nil {
		return nil, fmt.Errorf("automation: open the replaced secret of an address: %w", err)
	}
	return append(secrets, old), nil
}

// accept starts the run of a call that holds, in one transaction: the rule is taken and read as it
// is now, the call is counted as accepted at its address, its id is kept, and the run starts. The
// rule is taken before its address, as every change of either takes them (D189), so a call and a
// change never wait for each other in a circle. A rule or address that went in the meantime refuses
// the call like any other refusal (D172), found by calledRule and keepCall under their locks. Any
// other error is a fault and answers as one, also one that a missing row causes, such as a home
// page removed while the rule at its limit tells its holder: a refusal would hide it.
func (s *Service) accept(ctx context.Context, h receivedHook, call SignedCall) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		r, paused, err := s.calledRule(ctx, tx, h.ruleID)
		if err != nil {
			return err
		}
		values, err := bodyValues(r.Definition.Trigger.Fields, call.Body)
		if err != nil {
			return ErrCallRefused
		}
		rc := runContext{SpaceID: r.SpaceID, Trigger: TriggerIncoming, MessageID: call.MessageID, Hook: values}
		allowed, err := s.spaceAllowsRules(ctx, tx, rc)
		if err != nil {
			return err
		}
		if err := keepCall(ctx, tx, h.id, call.MessageID); err != nil {
			return err
		}
		if paused || !allowed {
			return nil
		}
		return s.startIn(ctx, tx, r, uuid.NewSHA1(h.id, []byte(call.MessageID)), rc)
	})
}

// calledRule takes the lock of a called rule and reads it, so a change of the rule waits for the
// call and the call is judged by the rule as it is when its run starts (D191): a rule that is off,
// went, or is no longer started by a call refuses it. paused says whether the rule is paused, which
// accepts the call and starts nothing (D178).
func (s *Service) calledRule(ctx context.Context, tx pgx.Tx, id uuid.UUID) (r Rule, paused bool, err error) {
	err = tx.QueryRow(ctx, "SELECT paused_at IS NOT NULL FROM automation_rules WHERE id = $1 AND enabled FOR NO KEY UPDATE", id).
		Scan(&paused)
	if errors.Is(err, pgx.ErrNoRows) {
		return Rule{}, false, ErrCallRefused
	}
	if err != nil {
		return Rule{}, false, err
	}
	if r, err = s.load(ctx, tx, id); err != nil {
		return Rule{}, false, err
	}
	if r.Definition.Trigger.Kind != TriggerIncoming {
		return Rule{}, false, ErrCallRefused
	}
	return r, paused, nil
}

// keepCall counts a call as accepted at its address and keeps its id, in the transaction that
// starts its run. An address that ended since the call was received refuses it. Past the accepted
// count the caller rolls back, so nothing is kept, and an id seen in the last 15 minutes is refused
// whatever the clean-up did (D179).
func keepCall(ctx context.Context, tx pgx.Tx, address uuid.UUID, messageID string) error {
	var accepted int
	err := tx.QueryRow(ctx, `UPDATE automation_hooks SET
			accepted_minute = CASE WHEN minute_start = date_trunc('minute', now()) THEN accepted_minute + 1 ELSE 1 END,
			received_minute = CASE WHEN minute_start = date_trunc('minute', now()) THEN received_minute ELSE 1 END,
			minute_start = date_trunc('minute', now()),
			accepted_hour = CASE WHEN hour_start = date_trunc('hour', now()) THEN accepted_hour + 1 ELSE 1 END,
			received_hour = CASE WHEN hour_start = date_trunc('hour', now()) THEN received_hour ELSE 1 END,
			hour_start = date_trunc('hour', now())
		WHERE id = $1 AND secret IS NOT NULL RETURNING accepted_minute`, address).Scan(&accepted)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCallRefused
	}
	if err != nil {
		return err
	}
	if accepted > acceptedPerAddress {
		return ErrTooManyCalls
	}
	tag, err := tx.Exec(ctx, `INSERT INTO automation_hook_seen (hook_id, message_id) VALUES ($1, $2)
		ON CONFLICT (hook_id, message_id) DO UPDATE SET seen_at = now()
		WHERE automation_hook_seen.seen_at < now() - make_interval(secs => $3)`, address, messageID, hookSeenFor.Seconds())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCallRefused
	}
	return nil
}

// SignHook makes the signed address of a rule, or a new secret for the one it has (PLT-179). The
// replaced secret verifies beside the new one for a day (D171). Making the first signed address
// ends the unsigned one. Only the holder does it, and the answer is shown once.
func (s *Service) SignHook(ctx context.Context, c identity.Caller, id uuid.UUID) (MadeHook, error) {
	return s.makeSignedHook(ctx, c, id, keepAddress)
}

// NewSignedAddress makes a new signed address with a new secret for a rule, and ends its old
// address at once: the way out of a flood on an address (D171).
func (s *Service) NewSignedAddress(ctx context.Context, c identity.Caller, id uuid.UUID) (MadeHook, error) {
	return s.makeSignedHook(ctx, c, id, newAddress)
}

// addressChoice says whether making a secret keeps the signed address a rule has.
type addressChoice int

const (
	keepAddress addressChoice = iota
	newAddress
)

func (s *Service) makeSignedHook(ctx context.Context, c identity.Caller, id uuid.UUID, choice addressChoice) (MadeHook, error) {
	r, err := s.Get(ctx, c, id)
	if err != nil {
		return MadeHook{}, err
	}
	if err := s.requireHolder(ctx, c, r); err != nil {
		return MadeHook{}, err
	}
	if r.Definition.Trigger.Kind != TriggerIncoming {
		return MadeHook{}, apperr.Invalid("Only a rule with an incoming webhook has an address.")
	}
	// A node of an older release does not know the signed address and answers 404 at it (D182).
	if err := s.Features.RefuseFormatWhileOlderReleaseRuns(ctx); err != nil {
		return MadeHook{}, err
	}
	var made MadeHook
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := lockHeld(ctx, tx, r); err != nil {
			return err
		}
		address, token, err := lockHookOf(ctx, tx, id)
		if err != nil {
			return err
		}
		if address != nil && choice == keepAddress {
			made, err = s.replaceHookSecret(ctx, tx, c, r, *address)
			return err
		}
		made, err = s.newHookAddress(ctx, tx, c, r, token != nil)
		return err
	})
	return made, err
}

// lockHeld takes the lock of the rule's row and checks that it still has the owner and account
// that were read (D183, as D109): a take-over in between has ended the address the previous holder
// knew, and no new secret may reach that holder. The lock is the one a call takes on its rule, so
// the two wait for each other, and the rule is taken before its address (D189).
func lockHeld(ctx context.Context, tx pgx.Tx, r Rule) error {
	var held int
	err := tx.QueryRow(ctx, `SELECT 1 FROM automation_rules WHERE id = $1 AND owner_id = $2
		AND account_id IS NOT DISTINCT FROM $3::uuid FOR NO KEY UPDATE`, r.ID, r.OwnerID, r.AccountID).Scan(&held)
	if errors.Is(err, pgx.ErrNoRows) {
		return errMoved()
	}
	return err
}

// lockHookOf takes the lock of a rule's address, after the rule's own (D189), before anything of the
// address changes or goes. It answers the id of a signed address and the token of an unsigned one;
// both are nil when the rule has no address.
func lockHookOf(ctx context.Context, tx pgx.Tx, ruleID uuid.UUID) (address *uuid.UUID, token []byte, err error) {
	err = tx.QueryRow(ctx, "SELECT id, token_hash FROM automation_hooks WHERE rule_id = $1 FOR UPDATE", ruleID).Scan(&address, &token)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	return address, token, err
}

// newHookSecret makes a secret and seals it for an address.
func (s *Service) newHookSecret(address uuid.UUID) (shown string, sealed []byte, err error) {
	raw := make([]byte, signingSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("automation: make the secret of an address: %w", err)
	}
	sealed, err = s.Keyring.Seal(raw, HookSecretContext(address.String()))
	if err != nil {
		return "", nil, fmt.Errorf("automation: seal the secret of an address: %w", err)
	}
	return signingSecretLabel + base64.StdEncoding.EncodeToString(raw), sealed, nil
}

// newHookAddress gives the rule a new signed address and secret, in place of the address it had.
func (s *Service) newHookAddress(ctx context.Context, tx pgx.Tx, c identity.Caller, r Rule, hadToken bool) (MadeHook, error) {
	address := ids.New()
	shown, sealed, err := s.newHookSecret(address)
	if err != nil {
		return MadeHook{}, err
	}
	if err := forgetSeenCalls(ctx, tx, r.ID); err != nil {
		return MadeHook{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO automation_hooks (rule_id, token_hash, id, secret, made_at) VALUES ($1, NULL, $2, $3, now())
		ON CONFLICT (rule_id) DO UPDATE SET token_hash = NULL, id = EXCLUDED.id, secret = EXCLUDED.secret, old_secret = NULL,
			old_until = NULL, made_at = now(), minute_start = NULL, received_minute = 0, accepted_minute = 0,
			hour_start = NULL, received_hour = 0, accepted_hour = 0`, r.ID, address, sealed); err != nil {
		return MadeHook{}, err
	}
	details := map[string]any{"address": address.String()}
	if hadToken {
		if err := s.recordWith(ctx, tx, c, "rule.hook_unsigned_ended", r, details); err != nil {
			return MadeHook{}, err
		}
	}
	if err := s.recordWith(ctx, tx, c, "rule.hook_made", r, details); err != nil {
		return MadeHook{}, err
	}
	return MadeHook{Address: s.Origin + hookPath + address.String(), Secret: shown}, nil
}

// forgetSeenCalls forgets the ids accepted at the signed address of a rule, before that address
// ends: they point at its id, and an id accepted there means nothing at another address. It takes
// the locks of the ids in the order of their keys, as PurgeIncoming does, so the two never wait for
// each other in a circle. Whatever ends an address calls it first, so the ids never go with the
// address by the foreign key, in an order of the database's own.
func forgetSeenCalls(ctx context.Context, tx pgx.Tx, ruleID uuid.UUID) error {
	_, err := tx.Exec(ctx, `WITH forgotten AS MATERIALIZED (
			SELECT hook_id, message_id FROM automation_hook_seen
			WHERE hook_id = (SELECT id FROM automation_hooks WHERE rule_id = $1)
			ORDER BY hook_id, message_id FOR UPDATE)
		DELETE FROM automation_hook_seen s USING forgotten f WHERE s.hook_id = f.hook_id AND s.message_id = f.message_id`, ruleID)
	return err
}

// ForgetRulesOfSpace makes ready, in tx, the purge of a space that removes its rules by the foreign
// key (spec 121, D195). It locks the rules of the space, then their addresses, then the ids of the calls
// those addresses accepted (D189), each in the order of their keys, and forgets the ids, the way
// forgetSeenCalls and PurgeIncoming take them: the ids then never go by the foreign keys, in an order
// of the database's own, and the purge never waits in a circle with the clean-up of old ids or the end
// of an address. Holding the rules also keeps a call from keeping a new id before the rules go.
func (s *Service) ForgetRulesOfSpace(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID) error {
	if _, err := tx.Exec(ctx, "SELECT 1 FROM automation_rules WHERE space_id = $1 ORDER BY id FOR UPDATE", spaceID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM automation_hooks WHERE rule_id IN (SELECT id FROM automation_rules WHERE space_id = $1)
		ORDER BY rule_id FOR UPDATE`, spaceID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `WITH forgotten AS MATERIALIZED (
			SELECT s.hook_id, s.message_id FROM automation_hook_seen s
			WHERE s.hook_id IN (SELECT h.id FROM automation_hooks h JOIN automation_rules r ON r.id = h.rule_id WHERE r.space_id = $1)
			ORDER BY s.hook_id, s.message_id FOR UPDATE)
		DELETE FROM automation_hook_seen s USING forgotten f WHERE s.hook_id = f.hook_id AND s.message_id = f.message_id`, spaceID)
	return err
}

// replaceHookSecret gives a signed address a new secret; the one it replaces verifies for a day.
func (s *Service) replaceHookSecret(ctx context.Context, tx pgx.Tx, c identity.Caller, r Rule, address uuid.UUID) (MadeHook, error) {
	shown, sealed, err := s.newHookSecret(address)
	if err != nil {
		return MadeHook{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE automation_hooks SET old_secret = secret, old_until = $2, secret = $3 WHERE id = $1`,
		address, s.now().Add(secretOverlap), sealed); err != nil {
		return MadeHook{}, err
	}
	if err := s.recordWith(ctx, tx, c, "rule.hook_secret_replaced", r, map[string]any{"address": address.String()}); err != nil {
		return MadeHook{}, err
	}
	return MadeHook{Address: s.Origin + hookPath + address.String(), Secret: shown}, nil
}

// hookOf reads the incoming address of a rule for its Settings tab, or nil when it has none.
func (s *Service) hookOf(ctx context.Context, ruleID uuid.UUID) (*HookAddress, error) {
	var address *uuid.UUID
	var refused int
	err := s.Pool.QueryRow(ctx, `SELECT id,
			CASE WHEN hour_start = date_trunc('hour', now()) THEN greatest(received_hour - accepted_hour, 0) ELSE 0 END
		FROM automation_hooks WHERE rule_id = $1`, ruleID).Scan(&address, &refused)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if address == nil {
		return &HookAddress{}, nil
	}
	return &HookAddress{Signed: true, Address: s.Origin + hookPath + address.String(), RefusedThisHour: refused}, nil
}

// PurgeIncoming forgets what incoming calls left behind: the ids past their 15 minutes, the counts
// of network addresses past their minute, and the replaced secrets past their day. The ids go with
// their locks taken in the order of their keys, as forgetSeenCalls takes them, so a clean-up and the
// end of an address that meet never wait for each other in a circle.
func (s *Service) PurgeIncoming(ctx context.Context) error {
	if _, err := s.Pool.Exec(ctx, `WITH expired AS MATERIALIZED (
			SELECT hook_id, message_id FROM automation_hook_seen
			WHERE seen_at < now() - make_interval(secs => $1)
			ORDER BY hook_id, message_id FOR UPDATE)
		DELETE FROM automation_hook_seen s USING expired e WHERE s.hook_id = e.hook_id AND s.message_id = e.message_id`, hookSeenFor.Seconds()); err != nil {
		return err
	}
	if _, err := s.Pool.Exec(ctx, "DELETE FROM automation_hook_callers WHERE window_ends_at < now()"); err != nil {
		return err
	}
	_, err := s.Pool.Exec(ctx, "UPDATE automation_hooks SET old_secret = NULL, old_until = NULL WHERE old_until < now()")
	return err
}
