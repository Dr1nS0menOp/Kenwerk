// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/config"
)

// The calls a rule sends (spec 121, wave AU10, PLT-182): signed as Standard Webhooks says, never to
// the installation itself, and with no secret or body in a log. Refusals first.

// callOutRule is a rule that calls an address when a page is commented on.
func callOutRule(address, body string) map[string]any {
	return onComment(map[string]any{"type": "webhook", "address": address, "body": body})
}

// verifiesWith says whether the call carries a signature that the secret makes, worked out here
// from the specification (HMAC-SHA256 of "id.timestamp.body", base64) and compared in constant time.
func verifiesWith(secret string, req *http.Request, body string) bool {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(req.Header.Get("webhook-id") + "." + req.Header.Get("webhook-timestamp") + "." + body))
	want := mac.Sum(nil)
	for _, versioned := range strings.Fields(req.Header.Get("webhook-signature")) {
		got, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(versioned, "v1,"))
		if err == nil && strings.HasPrefix(versioned, "v1,") && hmac.Equal(got, want) {
			return true
		}
	}
	return false
}

func TestACallOfARuleIsSignedWithItsSecret(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	id := owner.ruleOn(space, "Call", callOutRule(r.URL+"/rule", `{"title":"{page.title}"}`), page)
	secret := owner.ok("POST", "/api/v1/rules/"+id+"/secret", map[string]any{})["secret"].(string)
	if !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("the secret is not in the form of the specification: %q", secret)
	}
	owner.comment(page, "hello")
	e.settle()
	if len(r.requests) != 1 {
		t.Fatalf("%d calls", len(r.requests))
	}
	req, body := r.requests[0], r.bodies[0]
	if !strings.HasPrefix(req.Header.Get("webhook-id"), "msg_") || req.Header.Get("webhook-timestamp") == "" {
		t.Fatalf("headers %v", req.Header)
	}
	if !verifiesWith(secret, req, body) {
		t.Fatalf("the call is not signed with the secret that was shown: %q", req.Header.Get("webhook-signature"))
	}
	if verifiesWith(secret, req, body+" ") {
		t.Fatal("a signature held for a body that is not the one sent")
	}
}

// A call is never sent unsigned: a secret that cannot be opened stops the step, and nothing leaves.
func TestACallIsNeverSentUnsignedWhenItsSecretCannotBeOpened(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	id := owner.ruleOn(space, "Call", callOutRule(r.URL+"/rule", `{}`), page)
	owner.ok("POST", "/api/v1/rules/"+id+"/secret", map[string]any{})
	e.sql("UPDATE automation_secrets SET secret = '\\x0102030405'::bytea WHERE rule_id = $1", id)
	owner.comment(page, "hello")
	e.settle()
	if len(r.requests) != 0 {
		t.Fatalf("%d calls left although the secret could not be opened", len(r.requests))
	}
	runs := owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)
	if len(runs) != 1 || runs[0].(map[string]any)["state"] != "failed" {
		t.Fatalf("the step was meant to fail: %v", runs)
	}
}

// The secret is sealed for its rule, so one copied to another rule signs nothing there.
func TestASecretCopiedToAnotherRuleSignsNoCallOfThatRule(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	first := owner.ruleOn(space, "First", callOutRule(r.URL+"/first", `{}`), page)
	second := owner.ruleOn(space, "Second", callOutRule(r.URL+"/second", `{}`), page)
	owner.ok("POST", "/api/v1/rules/"+first+"/secret", map[string]any{})
	owner.ok("POST", "/api/v1/rules/"+second+"/secret", map[string]any{})
	e.sql(`UPDATE automation_secrets SET secret = (SELECT secret FROM automation_secrets WHERE rule_id = $1)
		WHERE rule_id = $2`, first, second)
	owner.comment(page, "hello")
	e.settle()
	for _, req := range r.requests {
		if req.URL.Path == "/second" {
			t.Fatal("a secret sealed for another rule signed a call")
		}
	}
	if len(r.requests) != 1 || r.requests[0].URL.Path != "/first" {
		t.Fatalf("the rule with its own secret must still call: %d calls", len(r.requests))
	}
}

func TestARuleThatNeverHadASecretSignsItsFirstCallAndKeepsTheSecret(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	owner.ruleOn(space, "Call", callOutRule(r.URL+"/rule", `{}`), page)
	owner.comment(page, "one")
	e.settle()
	owner.comment(page, "two")
	e.settle()
	if len(r.requests) != 2 {
		t.Fatalf("%d calls", len(r.requests))
	}
	for i, req := range r.requests {
		if !strings.HasPrefix(req.Header.Get("webhook-signature"), "v1,") {
			t.Fatalf("call %d was not signed: %v", i, req.Header)
		}
	}
	if got := e.count("SELECT count(*) FROM automation_secrets"); got != 1 {
		t.Fatalf("%d secrets for one rule", got)
	}
}

func TestAReplacedSecretSignsBesideTheNewOneForADay(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	id := owner.ruleOn(space, "Call", callOutRule(r.URL+"/rule", `{}`), page)
	first := owner.ok("POST", "/api/v1/rules/"+id+"/secret", map[string]any{})["secret"].(string)
	second := owner.ok("POST", "/api/v1/rules/"+id+"/secret", map[string]any{})["secret"].(string)
	if first == second {
		t.Fatal("a replaced secret is the same")
	}
	owner.comment(page, "one")
	e.settle()
	if req := r.requests[0]; !verifiesWith(first, req, r.bodies[0]) || !verifiesWith(second, req, r.bodies[0]) {
		t.Fatalf("both secrets must sign during the overlap: %q", req.Header.Get("webhook-signature"))
	}
	e.sql("UPDATE automation_secrets SET old_until = now() - interval '1 minute' WHERE rule_id = $1", id)
	owner.comment(page, "two")
	e.settle()
	late := r.requests[1]
	if verifiesWith(first, late, r.bodies[1]) || !verifiesWith(second, late, r.bodies[1]) {
		t.Fatalf("after the day only the new secret signs: %q", late.Header.Get("webhook-signature"))
	}
}

// A replaced secret does not outlive its day: the daily task forgets it, and only it.
func TestTheDailyTaskForgetsAReplacedSecretOnlyAfterItsDay(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	id := owner.ruleOn(space, "Call", callOutRule(r.URL+"/rule", `{}`), page)
	owner.ok("POST", "/api/v1/rules/"+id+"/secret", map[string]any{})
	owner.ok("POST", "/api/v1/rules/"+id+"/secret", map[string]any{})
	forget := func() {
		t.Helper()
		if err := e.app.Automation().PurgeSecrets(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	const kept = "SELECT count(*) FROM automation_secrets WHERE old_secret IS NOT NULL"
	forget()
	if got := e.count(kept); got != 1 {
		t.Fatalf("a secret that signs for a day more was forgotten: %d kept", got)
	}
	e.sql("UPDATE automation_secrets SET old_until = now() - interval '1 minute' WHERE rule_id = $1", id)
	forget()
	if got := e.count(kept); got != 0 {
		t.Fatalf("a secret past its day was kept: %d", got)
	}
	if got := e.count("SELECT count(*) FROM automation_secrets WHERE secret IS NOT NULL"); got != 1 {
		t.Fatalf("the current secret was lost: %d", got)
	}
}

// A run tried again sends the same id, so the receiver can drop a repeat.
func TestARunTriedAgainSendsTheSameCallId(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	r.status = 500
	id := owner.ruleOn(space, "Call", callOutRule(r.URL+"/rule", `{}`), page)
	owner.comment(page, "hello")
	e.settle()
	if len(r.requests) != 1 {
		t.Fatalf("%d calls", len(r.requests))
	}
	r.Lock()
	r.status = 200
	r.Unlock()
	var run string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT id::text FROM automation_runs WHERE rule_id = $1", id).Scan(&run); err != nil {
		t.Fatal(err)
	}
	// As when the worker stopped right after the call, before it stored the step: the run is
	// queued once more without it (spec 121 D141).
	e.sql("UPDATE automation_runs SET state = 'queued', steps = '[]', report = '', finished_at = NULL WHERE id = $1", run)
	if err := e.app.Automation().Execute(context.Background(), uuid.MustParse(run)); err != nil {
		t.Fatal(err)
	}
	if len(r.requests) != 2 || r.requests[0].Header.Get("webhook-id") != r.requests[1].Header.Get("webhook-id") {
		t.Fatalf("a retry of the run must send the id of the first call: %d calls", len(r.requests))
	}
}

func TestOnlyTheHolderReplacesTheSecretOfARule(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	second := secondManager(t, e, space, owner)
	id := owner.ruleOn(space, "Call", callOutRule(r.URL+"/rule", `{}`), page)
	if code := errorCode(t, second.want(409, "POST", "/api/v1/rules/"+id+"/secret", map[string]any{})); code != "rule_held" {
		t.Fatalf("code %q", code)
	}
	reader := e.user("outsider@example.com")
	reader.want(404, "POST", "/api/v1/rules/"+id+"/secret", map[string]any{})
	if got := e.count("SELECT count(*) FROM automation_secrets"); got != 0 {
		t.Fatalf("%d secrets made by someone who does not hold the rule", got)
	}
	if got := e.auditActions("rule.secret_replaced"); got != 0 {
		t.Fatalf("%d replacements recorded for refusals", got)
	}
	owner.ok("POST", "/api/v1/rules/"+id+"/secret", map[string]any{})
	if got := e.auditActions("rule.secret_replaced"); got != 1 {
		t.Fatalf("%d replacements recorded", got)
	}
}

// The previous holder knew the secret, so a take-over ends it, as it ends the incoming address.
func TestATakeOverEndsTheSecretOfTheCalls(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	second := secondManager(t, e, space, owner)
	definition := callOutRule(r.URL+"/rule", `{}`)
	id := owner.ruleOn(space, "Call", definition, page)
	known := owner.ok("POST", "/api/v1/rules/"+id+"/secret", map[string]any{})["secret"].(string)
	second.ok("PUT", "/api/v1/rules/"+id, map[string]any{"name": "Call", "enabled": false, "definition": definition, "take_over": true, "take_over_reason": "the owner is away"})
	if got := e.count("SELECT count(*) FROM automation_secrets WHERE rule_id = $1", id); got != 0 {
		t.Fatalf("the secret of the previous holder lived on: %d", got)
	}
	second.ruleOn(space, "Call again", definition, page)
	owner.comment(page, "hello")
	e.settle()
	if len(r.requests) == 0 || verifiesWith(known, r.requests[len(r.requests)-1], r.bodies[len(r.bodies)-1]) {
		t.Fatal("a call was signed with the secret of the previous holder")
	}
}

// secretAnswer is what the route that replaces a signing secret answered.
type secretAnswer struct {
	status int
	out    string
}

// heldTakeOver starts a take-over of a rule and leaves it uncommitted, with the row of the rule
// changed and its secret deleted, as it is between its own update and its commit.
func heldTakeOver(t *testing.T, e *env, ruleID, holderID string) pgx.Tx {
	t.Helper()
	ctx := context.Background()
	tx, err := e.app.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	if _, err := tx.Exec(ctx, "UPDATE automation_rules SET owner_id = $2, account_id = $2, enabled = false WHERE id = $1", ruleID, holderID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM automation_secrets WHERE rule_id = $1", ruleID); err != nil {
		t.Fatal(err)
	}
	return tx
}

// startReplacement replaces the signing secret of a rule in the background; the answer comes on the
// channel.
func startReplacement(owner *user, ruleID string) <-chan secretAnswer {
	answer := make(chan secretAnswer, 1)
	go func() {
		status, out := owner.do("POST", "/api/v1/rules/"+ruleID+"/secret", map[string]any{})
		answer <- secretAnswer{status, out}
	}()
	return answer
}

// answerOrLockWait returns the answer if it comes before any statement waits for a lock, and nil once
// one does, or after three seconds.
func answerOrLockWait(e *env, answer <-chan secretAnswer) *secretAnswer {
	for i := 0; i < 150; i++ {
		select {
		case a := <-answer:
			return &a
		default:
			if e.count("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") > 0 {
				return nil
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	return nil
}

// A replacement that passed the check of the holder just before a take-over must not write a secret
// after the take-over deleted the old one: it would hand the new secret to the previous holder. The
// take-over here is held back, uncommitted, with the row of the rule changed, as it is between its
// own update and its commit; the replacement has been through its check by then.
func TestAReplacementThatLostTheRaceToATakeOverWritesNoSecret(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	second := secondManager(t, e, space, owner)
	id := owner.ruleOn(space, "Call", callOutRule(r.URL+"/rule", `{}`), page)
	takeOver := heldTakeOver(t, e, id, second.id)
	answer := startReplacement(owner, id)
	// The replacement either waits for the row of the rule, as it must, or is done at once, which
	// is the fault this test is for.
	got := answerOrLockWait(e, answer)
	if err := takeOver.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got == nil {
		a := <-answer
		got = &a
	}
	if got.status != http.StatusConflict || errorCode(t, got.out) != "rule_changed" {
		t.Fatalf("a replacement by someone who no longer holds the rule: %d %s", got.status, got.out)
	}
	if n := e.count("SELECT count(*) FROM automation_secrets WHERE rule_id = $1", id); n != 0 {
		t.Fatalf("%d secrets written for a rule that was taken over meanwhile", n)
	}
}

// The installation's own address is refused when the rule is checked, and the rule is not run
// when it is on by other means (spec 121, D17).
func TestARuleCannotCallItsOwnInstance(t *testing.T) {
	r := newReceiver(t)
	// The installation answers at a name, as passkeys need one; here it is the name of the receiver's machine.
	public, err := url.Parse("http://localhost:" + strings.TrimPrefix(r.URL, "http://127.0.0.1:"))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnvWith(t, func(c *config.Config) {
		c.OutwardAllowPrivate, c.OutwardAllowLoopbackInTests, c.PublicURL = true, true, public
	})
	owner, _, space, page := ruleTeam(t, e)
	owner.ok("PUT", "/api/v1/admin/outgoing-hosts", map[string]any{"hosts": []string{public.Hostname()}})
	definition := callOutRule(public.String()+"/hooks/in/anything", `{}`)
	id := owner.ruleOff(space, "Loop", definition)

	problems := owner.ok("GET", "/api/v1/rules/"+id, nil)["problems"].([]any)
	if len(problems) != 1 || problems[0].(map[string]any)["code"] != "host_not_allowed" ||
		!strings.Contains(problems[0].(map[string]any)["message"].(string), "this installation") {
		t.Fatalf("the rule does not show the refusal: %v", problems)
	}
	status, out := owner.switchOn(id, "Loop", definition, "")
	if status != http.StatusBadRequest || errorCode(t, out) != "rule_not_ready" {
		t.Fatalf("a rule that calls its own instance was switched on: %d %s", status, out)
	}

	e.sql("UPDATE automation_rules SET enabled = true WHERE id = $1", id)
	owner.comment(page, "hello")
	e.settle()
	if len(r.requests) != 0 {
		t.Fatalf("the installation was called: %d calls", len(r.requests))
	}
}

// A rule never calls the machine itself, even on an installation that allows private addresses for
// its mail relay and its other outside systems (spec 121, D110). The test does not set the option that
// the tests with a receiver on this machine use, so this is how an installation runs.
func TestARuleNeverCallsTheLoopbackWhenPrivateAddressesAreAllowed(t *testing.T) {
	r := newReceiver(t)
	e := newEnvWith(t, func(c *config.Config) { c.OutwardAllowPrivate = true })
	owner, _, space, page := ruleTeam(t, e)
	owner.ok("PUT", "/api/v1/admin/outgoing-hosts", map[string]any{"hosts": []string{"127.0.0.1"}})
	definition := callOutRule(r.URL+"/rule", `{}`)
	id := owner.ruleOff(space, "To this machine", definition)

	problems := owner.ok("GET", "/api/v1/rules/"+id, nil)["problems"].([]any)
	if len(problems) != 1 || problems[0].(map[string]any)["code"] != "host_not_allowed" {
		t.Fatalf("the rule does not show the refusal: %v", problems)
	}
	status, out := owner.switchOn(id, "To this machine", definition, "")
	if status != http.StatusBadRequest || errorCode(t, out) != "rule_not_ready" {
		t.Fatalf("a rule that calls the loopback was switched on: %d %s", status, out)
	}
	e.sql("UPDATE automation_rules SET enabled = true WHERE id = $1", id)
	owner.comment(page, "hello")
	e.settle()
	if len(r.requests) != 0 {
		t.Fatalf("the loopback was called: %d calls", len(r.requests))
	}
}

// The markers of the address and of the body of the calls in the test below.
const (
	tracePathMarker = "T0PATHSECRETMARKER"
	traceBodyMarker = "BODYMARKER"
)

// tracesOfTheCalls collects every place a call of a rule could leave a trace in, by name.
func tracesOfTheCalls(t *testing.T, owner *user, log, ruleID string) map[string]string {
	t.Helper()
	places := map[string]string{"the log": log}
	for table, query := range map[string]string{
		"the audit":  "SELECT COALESCE(string_agg(to_jsonb(a)::text, ' '), '') FROM audit_entries a",
		"the runs":   "SELECT COALESCE(string_agg(to_jsonb(r)::text, ' '), '') FROM automation_runs r",
		"the jobs":   "SELECT COALESCE(string_agg(to_jsonb(j)::text, ' '), '') FROM jobs j",
		"the outbox": "SELECT COALESCE(string_agg(to_jsonb(o)::text, ' '), '') FROM outbox_events o",
		"the rules":  "SELECT COALESCE(string_agg(to_jsonb(r)::text, ' '), '') FROM automation_rules r WHERE name = 'Fails'",
	} {
		var text string
		if err := owner.e.app.Pool().QueryRow(context.Background(), query).Scan(&text); err != nil {
			t.Fatal(err)
		}
		places[table] = text
	}
	places["the rule as the API shows it"] = mustJSON(t, owner.ok("GET", "/api/v1/rules/"+ruleID, nil))
	return places
}

// checkNoTraceOfTheCalls fails when a place holds a signing secret, the body of an answer, or, where
// the definition of the rule is not meant to be, the address or the body of a call.
func checkNoTraceOfTheCalls(t *testing.T, where, text string, secrets []string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.Contains(text, secret) || strings.Contains(text, strings.TrimPrefix(secret, "whsec_")) {
			t.Errorf("%s holds a signing secret", where)
		}
	}
	if strings.Contains(text, "ANSWERMARKER") {
		t.Errorf("%s holds the body of an answer", where)
	}
	// The address and the body are in the definition of the rule, which the API shows; the rest never
	// repeats them.
	if where == "the rules" || where == "the rule as the API shows it" {
		return
	}
	for _, marker := range []string{tracePathMarker, traceBodyMarker} {
		if strings.Contains(text, marker) {
			t.Errorf("%s holds %s", where, marker)
		}
	}
}

// The secret, the address of a call (which can itself be a secret), what was sent and what came
// back are in no log, no audit event, no run and no error.
func TestNoSecretInAuditRunOrError(t *testing.T) {
	logs := &lockedBuffer{}
	e := newEnvLogging(t, func(c *config.Config) { c.OutwardAllowPrivate, c.OutwardAllowLoopbackInTests = true, true },
		slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	owner, _, space, page := ruleTeam(t, e)
	answering := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("ANSWERMARKER"))
	}))
	defer answering.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	goneAt := gone.URL
	gone.Close()
	owner.ok("PUT", "/api/v1/admin/outgoing-hosts", map[string]any{"hosts": []string{"127.0.0.1"}})

	body := `{"note":"` + traceBodyMarker + `"}`
	failing := owner.ruleOn(space, "Fails", callOutRule(answering.URL+"/services/"+tracePathMarker, body), page)
	unreachable := owner.ruleOn(space, "Unreachable", callOutRule(goneAt+"/services/"+tracePathMarker, body), page)
	secrets := []string{
		owner.ok("POST", "/api/v1/rules/"+failing+"/secret", map[string]any{})["secret"].(string),
		owner.ok("POST", "/api/v1/rules/"+unreachable+"/secret", map[string]any{})["secret"].(string),
	}
	owner.comment(page, "hello")
	e.settle()

	for _, id := range []string{failing, unreachable} {
		run := owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)
		if len(run) != 1 || run[0].(map[string]any)["state"] != "failed" {
			t.Fatalf("the call was meant to fail: %v", run)
		}
	}
	for where, text := range tracesOfTheCalls(t, owner, logs.String(), failing) {
		checkNoTraceOfTheCalls(t, where, text, secrets)
	}
}
