// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/mail"
	"github.com/kenwerk/kenwerk/internal/webhooks"
)

// The first byte of a sealed value names its layout: 2 is AES-256-GCM alone, 3 both layers.
const (
	oneLayer   = 2
	bothLayers = 3
)

// totpSeedOf is the sealed seed of one person, as the table keeps it.
func totpSeedOf(t *testing.T, e *env, u *user) []byte {
	t.Helper()
	var sealed []byte
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT secret_sealed FROM totp_credentials WHERE user_id = $1", u.id).
		Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	return sealed
}

// logInWithTOTP logs u in with a code of the seed, ahead steps on, and fails unless it works.
func logInWithTOTP(t *testing.T, e *env, u *user, seed string, ahead uint64) {
	t.Helper()
	c := e.client()
	first := e.loginBody(c, u.email)
	if status := e.secondStep(c, first["mfa_token"].(string), totpCode(t, seed, ahead)); status != http.StatusOK {
		t.Fatalf("the second step of %s: %d", u.email, status)
	}
}

// Secrets written before the switch have one layer, which a node of the release before reads;
// secrets written after it have both, and both still work (spec 112, D16).
func TestNewSecretsGetBothLayersOnlyFromTheSwitchOn(t *testing.T) {
	e := newEnv(t)
	admin(e)
	early := e.user("early@example.com", identity.PermUseProduct)
	earlySeed, _ := early.enrolTOTP()
	if got := totpSeedOf(t, e, early)[0]; got != oneLayer {
		t.Fatalf("a seed written before the switch has layout %d", got)
	}
	signNow(t, e)
	late := e.user("late@example.com", identity.PermUseProduct)
	lateSeed, _ := late.enrolTOTP()
	if got := totpSeedOf(t, e, late)[0]; got != bothLayers {
		t.Fatalf("a seed written after the switch has layout %d", got)
	}
	logInWithTOTP(t, e, early, earlySeed, 1)
	logInWithTOTP(t, e, late, lateSeed, 1)
}

// A node that did not make the switch itself learns it and seals in both layers from then on,
// and not a moment before.
func TestANodeLearnsTheSwitchMadeElsewhere(t *testing.T) {
	e := newEnv(t)
	admin(e)
	ring, err := keys.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := app.NoteCascadeSwitchForTest(context.Background(), e.app.Pool(), ring); err != nil || ring.SealsInCascade() {
		t.Fatalf("a keyring seals both layers before the switch: %v", err)
	}
	signNow(t, e)
	if err := app.NoteCascadeSwitchForTest(context.Background(), e.app.Pool(), ring); err != nil {
		t.Fatal(err)
	}
	if !ring.SealsInCascade() {
		t.Fatal("a keyring of a switched installation still seals one layer")
	}
}

// secretEnv is a key environment that holds a secret in every sealed column but the queue of
// mail, each sealed in one layer before the switch.
type secretEnv struct {
	*keyEnv
	values map[string][]byte // the plain value of each column, by "table.column"
}

func newSecretEnv(t *testing.T) *secretEnv {
	t.Helper()
	k := newKeyEnv(t)
	storeConnectionSecrets(t, k)
	tools := k.tools()
	defer tools.Close()
	ctx := context.Background()
	password, _ := tools.Keyring.Seal([]byte("the mail password"), mail.PasswordContext)
	if _, err := tools.Pool.Exec(ctx, `INSERT INTO mail_server (id, host, from_address, password_sealed)
		VALUES (true, 'smtp.example.com', 'wiki@example.com', $1)`, password); err != nil {
		t.Fatal(err)
	}
	hook, _ := tools.Keyring.Seal([]byte("the webhook secret"), webhooks.SecretContext)
	space, _ := k.owner.space("HOOK")
	if _, err := tools.Pool.Exec(ctx, `INSERT INTO webhook_endpoints (id, space_id, address, events, with_titles, secret, old_secret, owner_id)
		VALUES ($1, $2, 'https://example.test/hook', '{}', false, $3, $3, $4)`, uuid.New(), space, hook, k.owner.id); err != nil {
		t.Fatal(err)
	}
	s := &secretEnv{keyEnv: k, values: map[string][]byte{
		"totp_credentials.secret_sealed": []byte("JBSWY3DPEHPK3PXP"),
		"mail_server.password_sealed":    []byte("the mail password"),
		"webhook_endpoints.secret":       []byte("the webhook secret"),
		"webhook_endpoints.old_secret":   []byte("the webhook secret"),
	}}
	for _, purpose := range connectionPurposes {
		s.values[connectionColumn[purpose]] = []byte("value of " + purpose)
	}
	return s
}

// connectionColumn is the column of connections that keeps each purpose.
var connectionColumn = map[string]string{
	connectionPurposes[0]: "connections.oidc_client_secret_sealed",
	connectionPurposes[1]: "connections.pdf_password_sealed",
	connectionPurposes[2]: "connections.office_password_sealed",
	connectionPurposes[3]: "connections.metrics_token_sealed",
}

// storedQuery reads one sealed column of the environment; each of its tables holds one row.
var storedQuery = map[string]string{ //nolint:gosec // G101: queries of column names, no credentials
	"totp_credentials.secret_sealed":        "SELECT secret_sealed FROM totp_credentials",
	"mail_server.password_sealed":           "SELECT password_sealed FROM mail_server",
	"webhook_endpoints.secret":              "SELECT secret FROM webhook_endpoints",
	"webhook_endpoints.old_secret":          "SELECT old_secret FROM webhook_endpoints",
	"connections.oidc_client_secret_sealed": "SELECT oidc_client_secret_sealed FROM connections",
	"connections.pdf_password_sealed":       "SELECT pdf_password_sealed FROM connections",
	"connections.office_password_sealed":    "SELECT office_password_sealed FROM connections",
	"connections.metrics_token_sealed":      "SELECT metrics_token_sealed FROM connections",
}

// stored reads every sealed value of the environment, by "table.column".
func (s *secretEnv) stored() map[string][]byte {
	s.t.Helper()
	out := map[string][]byte{}
	for where := range s.values {
		var sealed []byte
		if err := s.app.Pool().QueryRow(context.Background(), storedQuery[where]).Scan(&sealed); err != nil {
			s.t.Fatalf("%s: %v", where, err)
		}
		out[where] = sealed
	}
	return out
}

// layouts counts the stored values per layout.
func (s *secretEnv) layouts() map[byte]int {
	s.t.Helper()
	n := map[byte]int{}
	for _, sealed := range s.stored() {
		n[sealed[0]]++
	}
	return n
}

// moveRun runs the task of the cascade once.
func (s *secretEnv) moveRun() {
	s.t.Helper()
	if err := s.app.MoveToCascadeWithinForTest(context.Background(), time.Minute); err != nil {
		s.t.Fatal(err)
	}
}

// The task of the cascade leaves secrets alone before the switch, and after it moves every one
// into both layers, each still opening to what it was (D16).
func TestTheCascadeTaskMovesEverySecretAfterTheSwitch(t *testing.T) {
	s := newSecretEnv(t)
	s.moveRun()
	if n := s.layouts(); n[bothLayers] != 0 {
		t.Fatalf("before the switch the task moved secrets: %v", n)
	}
	signNow(t, s.env)
	s.moveRun()
	if n := s.layouts(); n[bothLayers] != len(s.values) {
		t.Fatalf("after the switch: %v", n)
	}
	s.checkEveryValueOpens()
	if p := cryptographyOf(t, admin(s.env)); !p.Secrets.WritingCascade || p.Secrets.Move.Moved != int64(len(s.values)) ||
		p.Secrets.Move.CheckedAt == nil || p.Secrets.Move.Left != 0 {
		t.Fatalf("the page after the move: %+v", p.Secrets)
	}
}

// checkEveryValueOpens fails unless the key check opens every value, and each opens to what was
// stored.
func (s *secretEnv) checkEveryValueOpens() {
	s.t.Helper()
	rep := s.check(false)
	if len(rep.Failures) != 0 || !rep.AllCurrent() {
		s.t.Fatalf("after the move: %+v", rep)
	}
	ring, err := keys.LoadOrCreate(s.cfg.KeyFile(), false)
	if err != nil {
		s.t.Fatal(err)
	}
	for where, sealed := range s.stored() {
		if where == "totp_credentials.secret_sealed" {
			continue // its purpose names the person; the check above opened it
		}
		if plain, err := ring.Open(sealed, purposeOf(where)); err != nil || !bytes.Equal(plain, s.values[where]) {
			s.t.Fatalf("%s after the move: %q %v", where, plain, err)
		}
	}
}

// purposeOf is the purpose a column of the environment seals its value for.
func purposeOf(where string) string {
	for purpose, column := range connectionColumn {
		if column == where {
			return purpose
		}
	}
	if where == "mail_server.password_sealed" {
		return mail.PasswordContext
	}
	return webhooks.SecretContext
}

// A secret written in one layer after the move, by a node that had not learned of the switch yet,
// is moved by the next run: the task never stops looking (D16).
func TestASecretWrittenInOneLayerAfterTheMoveIsMovedByTheNextRun(t *testing.T) {
	s := newSecretEnv(t)
	signNow(t, s.env)
	s.moveRun()
	s.moveRun()
	behind, err := keys.LoadOrCreate(s.cfg.KeyFile(), false)
	if err != nil {
		t.Fatal(err)
	}
	late, _ := behind.Seal([]byte("a later password"), mail.PasswordContext)
	if late[0] != oneLayer {
		t.Fatalf("the node behind sealed layout %d", late[0])
	}
	s.sql("UPDATE mail_server SET password_sealed = $1", late)
	s.moveRun()
	if got := s.stored()["mail_server.password_sealed"]; got[0] != bothLayers {
		t.Fatalf("the later password stayed in layout %d", got[0])
	}
}

// After the switch, a change to either layer of a stored secret makes it fail to open, and the
// key check names it (D16).
func TestAChangedSecretInBothLayersIsNamedByTheCheck(t *testing.T) {
	s := newSecretEnv(t)
	signNow(t, s.env)
	s.moveRun()
	stored := s.stored()
	nearStart := bytes.Clone(stored["mail_server.password_sealed"])
	nearStart[1+8+30] ^= 1 // in the outer layer, past the layout, key id and nonce
	atEnd := bytes.Clone(stored["webhook_endpoints.secret"])
	atEnd[len(atEnd)-1] ^= 1
	s.sql("UPDATE mail_server SET password_sealed = $1", nearStart)
	s.sql("UPDATE webhook_endpoints SET secret = $1", atEnd)
	rep := s.check(false)
	if len(rep.Failures) != 2 {
		t.Fatalf("the check must name both changed values: %+v", rep.Failures)
	}
	for _, f := range rep.Failures {
		if f.Reason != "it does not open" {
			t.Fatalf("%s: %s", f.Where, f.Reason)
		}
	}
}

// A new master key after the switch keeps every secret in both layers: resealing never takes the
// outer layer off again (D16, spec 034).
func TestANewKeyAfterTheSwitchKeepsBothLayers(t *testing.T) {
	s := newSecretEnv(t)
	signNow(t, s.env)
	s.moveRun()
	s.newKey()
	if rep := s.resealAll(); rep.Skipped != 0 || rep.Values != len(s.values) {
		t.Fatalf("resealing with the new key: %+v", rep)
	}
	if n := s.layouts(); n[bothLayers] != len(s.values) {
		t.Fatalf("after resealing with a new key: %v", n)
	}
	if rep := s.check(false); !rep.AllCurrent() {
		t.Fatalf("after resealing: %+v", rep)
	}
}

// The key tools move a secret of one layer too, so `kenwerk key reseal` after the switch also
// finishes the move.
func TestResealAfterTheSwitchMovesSecretsOfOneLayer(t *testing.T) {
	s := newSecretEnv(t)
	signNow(t, s.env)
	if rep := s.resealAll(); rep.Values != len(s.values) || !rep.Done {
		t.Fatalf("resealing after the switch: %+v", rep)
	}
	if n := s.layouts(); n[bothLayers] != len(s.values) {
		t.Fatalf("after resealing: %v", n)
	}
}

// The task leaves a value of a key this node does not hold yet to `kenwerk key reseal`, and does
// not count it as one that does not open: while a key is being replaced, two nodes with different
// keys never seal a value back and forth.
func TestTheTaskLeavesAValueOfAnotherKeyAlone(t *testing.T) {
	s := newSecretEnv(t)
	signNow(t, s.env)
	s.moveRun()
	s.newKey()
	tools := s.tools()
	newer, err := tools.Keyring.SealCascade([]byte("a newer password"), mail.PasswordContext)
	tools.Close()
	if err != nil {
		t.Fatal(err)
	}
	s.sql("UPDATE mail_server SET password_sealed = $1", newer)
	s.moveRun()
	if got := s.stored()["mail_server.password_sealed"]; !bytes.Equal(got, newer) {
		t.Fatal("the task changed a value of a key it does not hold")
	}
	if p := cryptographyOf(t, admin(s.env)); p.Secrets.Move.Left != 0 || p.Secrets.Move.CheckedAt == nil {
		t.Fatalf("the page after the pass: %+v", p.Secrets.Move)
	}
}
