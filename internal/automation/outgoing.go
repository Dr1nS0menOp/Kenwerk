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
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/webhooks"
)

// The calls a rule sends to other systems (spec 121, PLT-182): the webhook and chat steps. Each
// call is signed as the Standard Webhooks specification says, with a secret of the rule, and goes
// through the one outward client, which refuses every address that is not an allowed host, a public
// address, or is the installation itself (D17). Neither the secret, nor the body sent, nor the body
// of the answer reaches a log, an audit event, a run or an error.

const (
	signingSecretBytes = 32
	signingSecretLabel = "whsec_"
	// secretOverlap is how long the secret that a new one replaced goes on signing beside it, so a
	// receiver has a day to change over.
	secretOverlap = 24 * time.Hour
	// messageIDPrefix starts the id of a call, which Standard Webhooks leaves free to choose.
	messageIDPrefix = "msg_"
)

// SecretContext is the purpose a rule's signing secret is sealed for. It names the rule, so a
// sealed secret that is copied to another rule does not open there. Key rotation seals it again
// under the same purpose.
func SecretContext(ruleID string) string { return "automation-rule-secret:" + ruleID }

// doing is the step a run is at: its place in the log, the action and the page it acts on.
type doing struct {
	key    string
	action Action
	page   *uuid.UUID
}

// messageID is the id of the call a step makes in a run. It depends only on the run and the step,
// so a run that is tried again sends the same id and the receiver can drop a repeat.
func messageID(runID uuid.UUID, stepKey string) string {
	return messageIDPrefix + uuid.NewSHA1(runID, []byte(stepKey)).String()
}

// callBody makes what a webhook or chat step sends, with its values filled in and escaped.
func callBody(a Action, values map[string]string) ([]byte, error) {
	if a.Type == ActChat {
		return json.Marshal(map[string]string{"text": expand(a.Text, values)})
	}
	body, err := expandJSON(a.Body, values)
	if err != nil {
		return nil, apperr.Invalid("The body of this call is not JSON.")
	}
	return []byte(body), nil
}

// callOut sends a webhook or chat step through the one outward client, signed. The host must be on
// the list when the call is made, not only when the rule was saved, and the address is checked
// again then against the installation's own. A secret that cannot be read stops the call: a call
// never leaves unsigned.
func (s *Service) callOut(ctx context.Context, r *run, d doing, values map[string]string) error {
	body, err := callBody(d.action, values)
	if err != nil {
		return err
	}
	secrets, err := s.signingSecrets(ctx, r.rule.ID)
	if err != nil {
		return err
	}
	answer, err := s.Outward.Post(ctx, d.action.Address, body, signedHeaders(secrets, messageID(r.id, d.key), s.now(), body))
	if err != nil {
		return callFailed(ctx, err)
	}
	if answer.Status < 200 || answer.Status >= 300 {
		return apperr.Conflict("call_refused", "The other server said no.")
	}
	return nil
}

// signedHeaders are the headers of Standard Webhooks for one call. While a replaced secret still
// signs, the signature header holds both, separated by a space, so a receiver that knows either
// accepts the call.
func signedHeaders(secrets [][]byte, id string, at time.Time, body []byte) map[string]string {
	signatures := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		signatures = append(signatures, webhooks.Sign(secret, id, at, body))
	}
	return map[string]string{
		"webhook-id":        id,
		"webhook-timestamp": strconv.FormatInt(at.Unix(), 10),
		"webhook-signature": strings.Join(signatures, " "),
	}
}

// callFailed turns the error of a call that did not get an answer into one that is safe to keep. The
// error of the client holds the whole address, and the address of a chat service is a secret, so it
// is never passed on or logged: a refusal of ours keeps its words, anything else says only that the
// other server could not be reached. A call stopped by the end of its context is the context's.
func callFailed(ctx context.Context, err error) error {
	if _, ok := apperr.As(err); ok {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, outward.ErrRefused) {
		return apperr.Conflict("call_refused", "This address may not be called.")
	}
	return apperr.Conflict("call_failed", "The other server could not be reached.")
}

// newSigningSecret makes a secret and seals it for the rule.
func (s *Service) newSigningSecret(ruleID uuid.UUID) (shown string, sealed []byte, err error) {
	raw := make([]byte, signingSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("automation: make a signing secret: %w", err)
	}
	sealed, err = s.Keyring.Seal(raw, SecretContext(ruleID.String()))
	if err != nil {
		return "", nil, fmt.Errorf("automation: seal a signing secret: %w", err)
	}
	return signingSecretLabel + base64.StdEncoding.EncodeToString(raw), sealed, nil
}

// signingSecrets reads the secrets a call of the rule is signed with: the current one, and the one
// it replaced while that still signs. A rule that never had one gets one now, so a rule that was on
// before signing existed keeps working and its calls are signed from the first. The one read of the
// sealed secret is the cost of a call (spec 121, load budget).
func (s *Service) signingSecrets(ctx context.Context, ruleID uuid.UUID) ([][]byte, error) {
	var current, old []byte
	var oldUntil *time.Time
	read := func() error {
		return s.Pool.QueryRow(ctx, "SELECT secret, old_secret, old_until FROM automation_secrets WHERE rule_id = $1", ruleID).
			Scan(&current, &old, &oldUntil)
	}
	err := read()
	if errors.Is(err, pgx.ErrNoRows) {
		if err = s.makeFirstSecret(ctx, ruleID); err == nil {
			err = read()
		}
	}
	if err != nil {
		return nil, fmt.Errorf("automation: read the signing secret: %w", err)
	}
	return s.openSecrets(ruleID, current, old, oldUntil)
}

// openSecrets opens the sealed secrets of a rule, and leaves out the replaced one when its day is up.
func (s *Service) openSecrets(ruleID uuid.UUID, current, old []byte, oldUntil *time.Time) ([][]byte, error) {
	purpose := SecretContext(ruleID.String())
	raw, err := s.Keyring.Open(current, purpose)
	if err != nil {
		return nil, fmt.Errorf("automation: open the signing secret: %w", err)
	}
	secrets := [][]byte{raw}
	if old == nil || oldUntil == nil || !s.now().Before(*oldUntil) {
		return secrets, nil
	}
	rawOld, err := s.Keyring.Open(old, purpose)
	if err != nil {
		return nil, fmt.Errorf("automation: open the replaced signing secret: %w", err)
	}
	return append(secrets, rawOld), nil
}

// makeFirstSecret stores a first secret for a rule that has none. Two calls that race both succeed:
// the one that is second finds the row of the first and leaves it.
func (s *Service) makeFirstSecret(ctx context.Context, ruleID uuid.UUID) error {
	_, sealed, err := s.newSigningSecret(ruleID)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, "INSERT INTO automation_secrets (rule_id, secret) VALUES ($1, $2) ON CONFLICT (rule_id) DO NOTHING", ruleID, sealed)
	return err
}

// ReplaceSecret makes a new signing secret for the calls of a rule, and answers with it, this once.
// The one it replaces goes on signing beside it for a day. Only the holder of the rule does it,
// because a call is the rule's, made with its account's rights (spec 093). The audit event says
// that the secret was replaced, and nothing of it.
func (s *Service) ReplaceSecret(ctx context.Context, c identity.Caller, id uuid.UUID) (string, error) {
	r, err := s.Get(ctx, c, id)
	if err != nil {
		return "", err
	}
	if err := s.requireHolder(ctx, c, r); err != nil {
		return "", err
	}
	shown, sealed, err := s.newSigningSecret(id)
	if err != nil {
		return "", err
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		// The holder was checked before this transaction. A take-over that landed since changed the
		// owner or the account of the row, and has deleted the secret the previous holder knew; this
		// one must not write a new secret that goes to the previous holder. The lock on the row is the
		// one a take-over takes, so the two cannot interleave.
		var held int
		err := tx.QueryRow(ctx, `SELECT 1 FROM automation_rules WHERE id = $1 AND owner_id = $2
			AND account_id IS NOT DISTINCT FROM $3::uuid FOR UPDATE`, id, r.OwnerID, r.AccountID).Scan(&held)
		if errors.Is(err, pgx.ErrNoRows) {
			return errMoved()
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO automation_secrets (rule_id, secret) VALUES ($1, $2)
			ON CONFLICT (rule_id) DO UPDATE SET old_secret = automation_secrets.secret, old_until = $3,
				secret = EXCLUDED.secret, replaced_at = now()`, id, sealed, s.now().Add(secretOverlap)); err != nil {
			return err
		}
		return s.recordWith(ctx, tx, c, "rule.secret_replaced", r, map[string]any{})
	})
	if err != nil {
		return "", err
	}
	return shown, nil
}

// PurgeSecrets forgets the replaced secrets whose day is up, so a secret does not outlive its use.
func (s *Service) PurgeSecrets(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, "UPDATE automation_secrets SET old_secret = NULL, old_until = NULL WHERE old_until < now()")
	return err
}
