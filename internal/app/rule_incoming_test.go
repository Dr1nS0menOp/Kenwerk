// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Signed incoming calls (spec 121, wave AU9, PLT-179 to PLT-181). The threat model names most of
// these tests. Refusals first.

// labelFromBody is a rule started by a signed call: it finds the page Plan and gives it the label
// that the body names, so what a call did shows on the page.
func labelFromBody() map[string]any {
	return map[string]any{
		"trigger": map[string]any{"kind": "incoming", "fields": []map[string]any{
			{"name": "label", "path": "/label"}, {"name": "title", "path": "/issue/title"},
		}},
		"actions": []map[string]any{{"type": "find_pages", "title": "Plan"}, {"type": "add_label", "label": "{hook.label}"}},
	}
}

// signedHook is a signed address and its secret, as the holder was shown them once.
type signedHook struct {
	path, secret string
}

// makeSignedHook makes the signed address of a rule as its holder.
func makeSignedHook(t *testing.T, u *user, rule string) signedHook {
	t.Helper()
	made := u.ok("POST", "/api/v1/rules/"+rule+"/hook", map[string]any{"signed": true})
	address, _ := made["address"].(string)
	secret, _ := made["secret"].(string)
	at := strings.Index(address, "/hooks/in/")
	if at < 0 || !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("not a signed address and secret: %v", made)
	}
	return signedHook{path: address[at:], secret: secret}
}

// hookSignature is worked out here from the specification, not by the code under test: HMAC-SHA256
// of "id.timestamp.body" with the bytes of the secret, in base64, after "v1,".
func hookSignature(secret, id, timestamp, body string) string {
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + timestamp + "." + body))
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// call sends a call to an address with the headers given; an empty value leaves its header out.
func (e *env) call(path, id, timestamp, sig, body string) (int, string) {
	e.t.Helper()
	var headers []string
	for _, h := range [][2]string{{"webhook-id", id}, {"webhook-timestamp", timestamp}, {"webhook-signature", sig}} {
		if h[1] != "" {
			headers = append(headers, h[0], h[1])
		}
	}
	resp, out := e.do(e.client(), "POST", path, body, headers...)
	return resp.StatusCode, out
}

// send sends a call signed with the secret, at this moment.
func (e *env) send(h signedHook, id, body string) (int, string) {
	e.t.Helper()
	now := strconv.FormatInt(time.Now().Unix(), 10)
	return e.call(h.path, id, now, hookSignature(h.secret, id, now, body), body)
}

func (e *env) runsOf(rule string) int {
	e.t.Helper()
	return e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1", rule)
}

// awayFromTheEndOfAMinute waits, at most a few seconds, until the database's minute has time left,
// so a test of a count of a minute does not see the count start again under it.
func (e *env) awayFromTheEndOfAMinute() {
	e.t.Helper()
	// Half a minute is room for a test of 121 calls even under the race detector in a shard.
	for e.count("SELECT extract(second FROM now())::int") >= 30 {
		time.Sleep(500 * time.Millisecond)
	}
}

func incomingTeam(t *testing.T) (*env, *user, string, string) {
	t.Helper()
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	return e, owner, space, page
}

func TestAnUnsignedCallStartsNothing(t *testing.T) {
	e, owner, space, page := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	now := strconv.FormatInt(time.Now().Unix(), 10)
	if status, _ := e.call(h.path, "msg_1", now, "", `{"label":"urgent"}`); status != http.StatusUnauthorized {
		t.Fatalf("an unsigned call: %d", status)
	}
	e.settle()
	if runs := e.runsOf(rule); runs != 0 {
		t.Fatalf("%d runs from an unsigned call", runs)
	}
	if got := labelsOf(owner, page); len(got) != 0 {
		t.Fatalf("an unsigned call acted: %v", got)
	}
}

func TestAWrongSignatureStartsNothing(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	other := makeSignedHook(t, owner, owner.rule(space, "Another", labelFromBody()))
	now := strconv.FormatInt(time.Now().Unix(), 10)
	body := `{"label":"urgent"}`
	for name, sig := range map[string]string{
		"another secret": hookSignature(other.secret, "msg_1", now, body),
		"another body":   hookSignature(h.secret, "msg_1", now, `{"label":"other"}`),
		"another id":     hookSignature(h.secret, "msg_2", now, body),
		"another time":   hookSignature(h.secret, "msg_1", strconv.FormatInt(time.Now().Unix()-1, 10), body),
		"another scheme": strings.Replace(hookSignature(h.secret, "msg_1", now, body), "v1,", "v2,", 1),
	} {
		if status, _ := e.call(h.path, "msg_1", now, sig, body); status != http.StatusUnauthorized {
			t.Errorf("a signature of %s: %d", name, status)
		}
	}
	e.settle()
	if runs := e.runsOf(rule); runs != 0 {
		t.Fatalf("%d runs from wrongly signed calls", runs)
	}
}

// Every refusal answers the same status and the same body, so a caller learns nothing about which
// check failed (D172).
func TestEveryRefusalLooksTheSame(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	off := owner.rule(space, "Off", labelFromBody())
	offHook := makeSignedHook(t, owner, off)
	owner.ok("PUT", "/api/v1/rules/"+off, ruleBody("Off", false, labelFromBody()))
	if status, _ := e.send(h, "msg_seen", `{"label":"a"}`); status != http.StatusAccepted {
		t.Fatalf("the first call: %d", status)
	}
	var first string
	for name, c := range refusedCalls(h, offHook) {
		status, out := e.call(c[0], c[1], c[2], c[3], c[4])
		if status != http.StatusUnauthorized {
			t.Errorf("%s: %d %s", name, status, out)
			continue
		}
		if first == "" {
			first = out
		}
		if out != first {
			t.Errorf("%s answers otherwise: %s, not %s", name, out, first)
		}
	}
	e.settle()
	if runs := e.runsOf(rule); runs != 1 {
		t.Fatalf("%d runs, only the first call was good", runs)
	}
	if got := e.count("SELECT count(*) FROM automation_rules WHERE paused_at IS NOT NULL"); got != 0 {
		t.Fatalf("a refusal paused %d rules", got)
	}
	// The address of a rule that is off counts nothing: its call goes no further than the address.
	if got := e.count("SELECT received_minute + received_hour FROM automation_hooks WHERE rule_id = $1", off); got != 0 {
		t.Fatalf("the address of a rule that is off counted %d calls", got)
	}
}

// refusedCalls are calls that each fail one check, by what is wrong with them: the address, the
// id, the time, the signature and the body that e.call sends. The id msg_seen was accepted at h.
func refusedCalls(h, offHook signedHook) map[string][5]string {
	now := time.Now().Unix()
	at := func(seconds int64) string { return strconv.FormatInt(seconds, 10) }
	good := `{"label":"a"}`
	signed := func(id, ts, body string) string { return hookSignature(h.secret, id, ts, body) }
	return map[string][5]string{
		"an address that does not exist": {"/hooks/in/0193b5a4-0000-7000-8000-000000000000", "msg_a", at(now), signed("msg_a", at(now), good), good},
		"an address that is no id":       {"/hooks/in/not-an-id", "msg_a", at(now), signed("msg_a", at(now), good), good},
		"a rule that is off":             {offHook.path, "msg_a", at(now), hookSignature(offHook.secret, "msg_a", at(now), good), good},
		"no id":                          {h.path, "", at(now), signed("", at(now), good), good},
		"an id too long":                 {h.path, strings.Repeat("x", 257), at(now), signed(strings.Repeat("x", 257), at(now), good), good},
		"an id with a space":             {h.path, "msg a", at(now), signed("msg a", at(now), good), good},
		// A dot separates the id from the time in what is signed, so an id holds none.
		"an id with a dot": {h.path, "msg.a", at(now), signed("msg.a", at(now), good), good},
		"no time":          {h.path, "msg_b", "", signed("msg_b", "", good), good},
		// Signed over the digits as the signer writes them, so only the writing of the time is wrong.
		"a time with a leading zero": {h.path, "msg_b", "0" + at(now), signed("msg_b", at(now), good), good},
		"a time with a plus":         {h.path, "msg_b", "+" + at(now), signed("msg_b", at(now), good), good},
		"a time six minutes ago":     {h.path, "msg_c", at(now - 360), signed("msg_c", at(now-360), good), good},
		"a time six minutes ahead":   {h.path, "msg_d", at(now + 360), signed("msg_d", at(now+360), good), good},
		"no signature":               {h.path, "msg_e", at(now), "", good},
		"a body that is not JSON":    {h.path, "msg_f", at(now), signed("msg_f", at(now), "label=a"), "label=a"},
		"an id that was accepted":    {h.path, "msg_seen", at(now), signed("msg_seen", at(now), good), good},
		"a body too large": {h.path, "msg_g", at(now), signed("msg_g", at(now), `{"x":"`+strings.Repeat("a", 64<<10)+`"}`),
			`{"x":"` + strings.Repeat("a", 64<<10) + `"}`},
	}
}

// A repeated id is refused on every node, for the address it was accepted for (D179).
func TestARepeatedIdStartsNothing(t *testing.T) {
	tdb := testutil.Database(t)
	dataDir := t.TempDir()
	sameData := func(c *config.Config) { c.DataDir = dataDir }
	first := newEnvOn(t, tdb, sameData, slog.New(slog.DiscardHandler))
	second := newEnvOn(t, tdb, sameData, slog.New(slog.DiscardHandler))
	owner, _, space, _ := ruleTeam(t, first)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	now := strconv.FormatInt(time.Now().Unix(), 10)
	body := `{"label":"once"}`
	sig := hookSignature(h.secret, "msg_repeat", now, body)
	if status, out := first.call(h.path, "msg_repeat", now, sig, body); status != http.StatusAccepted {
		t.Fatalf("the call on the first node: %d %s", status, out)
	}
	if status, _ := second.call(h.path, "msg_repeat", now, sig, body); status != http.StatusUnauthorized {
		t.Fatalf("the same call on the second node: %d", status)
	}
	if status, _ := first.call(h.path, "msg_repeat", now, sig, body); status != http.StatusUnauthorized {
		t.Fatalf("the same call on the first node again: %d", status)
	}
	first.settle()
	if runs := first.runsOf(rule); runs != 1 {
		t.Fatalf("%d runs of one call", runs)
	}
	// Another address may take the same id: an id is a sender's, and two senders may share one.
	other := owner.rule(space, "Another", labelFromBody())
	otherHook := makeSignedHook(t, owner, other)
	if status, _ := second.send(otherHook, "msg_repeat", body); status != http.StatusAccepted {
		t.Fatalf("the id at another address: %d", status)
	}
}

// An id is refused for fifteen minutes after it was accepted, whenever the clean-up last ran, and
// taken again after that with a time of its own (D179). The fifteen minutes are the tolerance on
// both sides and five more, for a clock of a node that is not that of the database.
func TestAnIdIsRefusedForFifteenMinutesWhateverTheCleanUp(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	if status, _ := e.send(h, "msg_1", `{}`); status != http.StatusAccepted {
		t.Fatalf("the call: %d", status)
	}
	e.sql("UPDATE automation_hook_seen SET seen_at = now() - interval '14 minutes'")
	if err := e.app.Automation().PurgeIncoming(context.Background()); err != nil {
		t.Fatal(err)
	}
	if status, _ := e.send(h, "msg_1", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("the id after fourteen minutes and a clean-up: %d", status)
	}
	e.sql("UPDATE automation_hook_seen SET seen_at = now() - interval '16 minutes'")
	if status, _ := e.send(h, "msg_1", `{}`); status != http.StatusAccepted {
		t.Fatalf("the id after sixteen minutes, before any clean-up: %d", status)
	}
	e.sql("UPDATE automation_hook_seen SET seen_at = now() - interval '16 minutes'")
	if err := e.app.Automation().PurgeIncoming(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.count("SELECT count(*) FROM automation_hook_seen"); got != 0 {
		t.Fatalf("%d ids past their fifteen minutes were kept", got)
	}
}

// Past 60 accepted calls in a minute the address refuses, and the rule is not paused: a refused
// call pauses nothing (PLT-180).
func TestAFloodIsRefusedWithoutPausingTheRule(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	e.awayFromTheEndOfAMinute()
	e.sql(`UPDATE automation_hooks SET minute_start = date_trunc('minute', now()), received_minute = 59, accepted_minute = 59,
		hour_start = date_trunc('hour', now()), received_hour = 59, accepted_hour = 59 WHERE rule_id = $1`, rule)
	if status, _ := e.send(h, "msg_60", `{}`); status != http.StatusAccepted {
		t.Fatalf("the sixtieth call: %d", status)
	}
	status, _ := e.send(h, "msg_61", `{}`)
	if status != http.StatusTooManyRequests {
		t.Fatalf("the sixty-first call: %d", status)
	}
	if got := e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NULL AND enabled", rule); got != 1 {
		t.Fatal("the flood paused or stopped the rule")
	}
	if got := e.count("SELECT count(*) FROM automation_hook_seen WHERE message_id = 'msg_61'"); got != 0 {
		t.Fatal("a call past the count kept its id, so its sender could not try it again")
	}
	if got := e.auditActions("rule.paused"); got != 0 {
		t.Fatalf("%d pauses", got)
	}
	e.settle()
	if runs := e.runsOf(rule); runs != 1 {
		t.Fatalf("%d runs; only the sixtieth call ran", runs)
	}
}

// An address id is not a secret, so unsigned calls on it are counted before the signature is
// computed, on every node together: past 120 in a minute even a good call waits, and the refusals
// show on the Settings tab.
func TestAnUnsignedFloodIsBoundedBeforeTheSignature(t *testing.T) {
	tdb := testutil.Database(t)
	dataDir := t.TempDir()
	sameData := func(c *config.Config) { c.DataDir = dataDir }
	e := newEnvOn(t, tdb, sameData, slog.New(slog.DiscardHandler))
	second := newEnvOn(t, tdb, sameData, slog.New(slog.DiscardHandler))
	owner, _, space, _ := ruleTeam(t, e)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	e.awayFromTheEndOfAMinute()
	now := strconv.FormatInt(time.Now().Unix(), 10)
	// Sixty on each node, so neither node's own count is reached.
	for i := range 120 {
		node := e
		if i%2 == 1 {
			node = second
		}
		if status, _ := node.call(h.path, fmt.Sprintf("msg_%d", i), now, "v1,AAAA", `{}`); status != http.StatusUnauthorized {
			t.Fatalf("unsigned call %d: %d", i+1, status)
		}
	}
	status, out := e.send(h, "msg_good", `{}`)
	if status != http.StatusTooManyRequests {
		t.Fatalf("a good call after 120 unsigned ones: %d %s", status, out)
	}
	hook := owner.ok("GET", "/api/v1/rules/"+rule, nil)["hook"].(map[string]any)
	if hook["signed"] != true || hook["refused_this_hour"] != float64(121) {
		t.Fatalf("the Settings tab shows %v", hook)
	}
	if got := e.auditActions("access.denied"); got != 0 {
		t.Fatalf("refusals wrote %d audit events", got)
	}
}

// The calls of one network address to every /hooks/ route count together, on every node.
func TestTheCallsOfANetworkAddressCountOnEveryNode(t *testing.T) {
	tdb := testutil.Database(t)
	dataDir := t.TempDir()
	sameData := func(c *config.Config) { c.DataDir = dataDir }
	first := newEnvOn(t, tdb, sameData, slog.New(slog.DiscardHandler))
	second := newEnvOn(t, tdb, sameData, slog.New(slog.DiscardHandler))
	first.awayFromTheEndOfAMinute()
	for i := range 300 {
		// Another address each time, so the count of one address on a node is never what refuses.
		node, path := first, fmt.Sprintf("/hooks/in/0193b5a4-0000-7000-8000-%012d", i)
		if i%2 == 1 {
			node, path = second, "/hooks/"+strings.Repeat("a", 43)
		}
		if resp, _ := node.do(node.client(), "POST", path, "{}"); resp.StatusCode == http.StatusTooManyRequests {
			t.Fatalf("call %d was counted too soon", i+1)
		}
	}
	resp, _ := second.do(second.client(), "POST", "/hooks/in/0193b5a4-0000-7000-8000-000000000000", "{}")
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "60" {
		t.Fatalf("the 301st call from one address on two nodes: %d %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}

// A node counts the calls of one address before it asks the database anything of them, so a flood
// on one address costs that node no write past 120 a minute, whether the address exists or not.
func TestANodeCountsTheCallsOfAnAddressBeforeTheDatabase(t *testing.T) {
	e := newEnv(t)
	e.awayFromTheEndOfAMinute()
	path := "/hooks/in/0193b5a4-0000-7000-8000-000000000000"
	for i := range 120 {
		if resp, _ := e.do(e.client(), "POST", path, "{}"); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("call %d: %d", i+1, resp.StatusCode)
		}
	}
	resp, _ := e.do(e.client(), "POST", path, "{}")
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("the 121st call to one address on one node: %d", resp.StatusCode)
	}
	if got := e.count("SELECT coalesce(sum(calls), 0)::int FROM automation_hook_callers"); got != 120 {
		t.Fatalf("the database counted %d calls; the node refused the last one before it", got)
	}
}

// The address of a rule, and how many calls it refused, are shown to the rule's holder alone.
func TestOnlyTheHolderSeesTheAddressOfARule(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	second := secondManager(t, e, space, owner)
	rule := owner.rule(space, "From outside", labelFromBody())
	makeSignedHook(t, owner, rule)
	if hook, ok := owner.ok("GET", "/api/v1/rules/"+rule, nil)["hook"].(map[string]any); !ok || hook["address"] == "" {
		t.Fatal("the holder does not see the address")
	}
	if got := second.ok("GET", "/api/v1/rules/"+rule, nil); got["hook"] != nil {
		t.Fatalf("another manager sees the address: %v", got["hook"])
	}
}

// The values of a body leave a run when it ends. A run that has not ended keeps them, however long
// it waits, so it never runs on values that went; the log of an ended run is cleared after a day
// even if its end did not clear it (D174).
func TestARunThatHasNotEndedKeepsTheValuesOfItsBody(t *testing.T) {
	e, owner, space, page := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	if status, _ := e.send(h, "msg_waits", `{"label":"waiting"}`); status != http.StatusAccepted {
		t.Fatalf("the call: %d", status)
	}
	e.sql("UPDATE automation_runs SET created_at = now() - interval '2 days' WHERE rule_id = $1", rule)
	e.sql(`INSERT INTO automation_runs (id, rule_id, event_id, state, context, finished_at, created_at)
		VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'failed', '{"hook":{"label":"ended"}}', now(), now() - interval '2 days')`, rule)
	if err := e.app.Automation().PurgeRuns(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND state = 'queued' AND context::text LIKE '%waiting%'", rule); got != 1 {
		t.Fatal("a run that waits lost the values it runs on")
	}
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND context::text LIKE '%ended%'", rule); got != 0 {
		t.Fatal("an ended run kept the values of its body past a day")
	}
	e.settle()
	if got := labelsOf(owner, page); len(got) != 1 || got[0] != "waiting" {
		t.Fatalf("the run that waited acted with %v", got)
	}
}

// A run that a stopped worker left keeps the values of its body for the time it runs once more,
// and loses them when it ends failed as interrupted (D174).
func TestARunLeftTwiceLosesTheValuesOfItsBody(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	if status, _ := e.send(h, "msg_left", `{"label":"left"}`); status != http.StatusAccepted {
		t.Fatalf("the call: %d", status)
	}
	e.leaveRunsRunning()
	e.failStaleJobs()
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND state = 'queued' AND context ? 'hook'", rule); got != 1 {
		t.Fatal("a run queued once more lost the values it runs on")
	}
	e.leaveRunsRunning()
	e.failStaleJobs()
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND state = 'failed' AND report = 'interrupted'", rule); got != 1 {
		t.Fatal("the run left twice did not end as interrupted")
	}
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND context ? 'hook'", rule); got != 0 {
		t.Fatal("a run that ended as interrupted kept the values of its body")
	}
}

// A sweep that a signed call started loses the values of its body when it ends, as every other run
// does: a sweep ends its run in a statement of its own (D174).
func TestASweepStartedByACallLosesTheValuesOfItsBodyWhenItEnds(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	definition := map[string]any{
		"trigger": map[string]any{"kind": "incoming", "fields": []map[string]any{{"name": "label", "path": "/label"}}},
		"actions": []map[string]any{forEachStep(scopeOf("space"), labelStep("seen"))},
	}
	rule := owner.sweepOn(space, "Every page from outside", definition)
	h := makeSignedHook(t, owner, rule)
	if status, out := e.send(h, "msg_sweep", `{"label":"swept"}`); status != http.StatusAccepted {
		t.Fatalf("the call: %d %s", status, out)
	}
	e.settle()
	if state, report, _ := sweepRun(e, rule); state != "done" {
		t.Fatalf("the sweep ended %s %q", state, report)
	}
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND context ? 'hook'", rule); got != 0 {
		t.Fatal("a sweep that ended kept the values of its body")
	}
}

// A fault while a call starts its run is no refusal: a missing row met while the rule at its limit
// tells its holder, as with a home page removed meanwhile, answers 500 and is logged, and leaves
// the rule as it was, where a 401 would hide it from everyone.
func TestAFaultWhileACallTellsTheHolderIsNoRefusal(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": 1})
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	if status, _ := e.send(h, "msg_0", `{"label":"a"}`); status != http.StatusAccepted {
		t.Fatalf("the first call: %d", status)
	}
	e.sql(`CREATE FUNCTION hook_notice_fails() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE foreign_key_violation USING MESSAGE = 'the page went meanwhile'; END $$`)
	e.sql("CREATE TRIGGER hook_notice_fails BEFORE INSERT ON notifications FOR EACH ROW EXECUTE FUNCTION hook_notice_fails()")
	if status, _ := e.send(h, "msg_1", `{"label":"b"}`); status != http.StatusInternalServerError {
		t.Fatalf("a fault while the rule at its limit told its holder answered %d", status)
	}
	if got := e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NULL", rule); got != 1 {
		t.Fatal("the call that failed left the rule paused")
	}
}

// A rule that names no fields reads nothing of the body, and still takes JSON alone (D172).
func TestABodyThatIsNotJSONStartsNothingEvenWithoutFields(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", incomingRule())
	h := makeSignedHook(t, owner, rule)
	if status, _ := e.send(h, "msg_1", `label=urgent`); status != http.StatusUnauthorized {
		t.Fatalf("a body that is not JSON: %d", status)
	}
	e.settle()
	if runs := e.runsOf(rule); runs != 0 {
		t.Fatalf("%d runs", runs)
	}
}

// A rule whose trigger is no longer incoming keeps its address row, but a call starts nothing.
func TestACallToARuleWithAnotherTriggerStartsNothing(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", incomingRule())
	h := makeSignedHook(t, owner, rule)
	owner.ok("PUT", "/api/v1/rules/"+rule, ruleBody("From outside", true, onComment(map[string]any{"type": "add_label", "label": "x"})))
	if status, _ := e.send(h, "msg_1", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("a call to a rule on comments: %d", status)
	}
	e.settle()
	if runs := e.runsOf(rule); runs != 0 {
		t.Fatalf("%d runs", runs)
	}
}

// A sealed secret copied to another address does not open there (D186), so it verifies no call.
func TestASecretCopiedToAnotherAddressVerifiesNoCallThere(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	first := makeSignedHook(t, owner, owner.rule(space, "First", incomingRule()))
	other := owner.rule(space, "Other", incomingRule())
	second := makeSignedHook(t, owner, other)
	e.sql(`UPDATE automation_hooks SET secret = (SELECT secret FROM automation_hooks WHERE id = $1) WHERE rule_id = $2`,
		strings.TrimPrefix(first.path, "/hooks/in/"), other)
	if status, _ := e.send(signedHook{path: second.path, secret: first.secret}, "msg_1", `{}`); status == http.StatusAccepted {
		t.Fatal("a copied secret verified a call at another address")
	}
	e.settle()
	if runs := e.runsOf(other); runs != 0 {
		t.Fatalf("%d runs", runs)
	}
}

func TestALateCallStartsNothingAndAFreshOneDoes(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	// Half a minute past the tolerance either way, so a slow test machine does not move the call inside it.
	for _, offset := range []int64{-330, 330} {
		ts := strconv.FormatInt(time.Now().Unix()+offset, 10)
		if status, _ := e.call(h.path, "msg_late", ts, hookSignature(h.secret, "msg_late", ts, `{}`), `{}`); status != http.StatusUnauthorized {
			t.Fatalf("a call %d seconds off: %d", offset, status)
		}
	}
	ts := strconv.FormatInt(time.Now().Unix()-240, 10)
	if status, _ := e.call(h.path, "msg_late", ts, hookSignature(h.secret, "msg_late", ts, `{}`), `{}`); status != http.StatusAccepted {
		t.Fatalf("a call four minutes old: %d", status)
	}
}

// The fields the holder names become values of the texts of later steps; the body is not kept, and
// the values leave the run when it ends (PLT-181, D174).
func TestABodyValueFillsTheTextOfAStepAndLeavesTheRun(t *testing.T) {
	e, owner, space, page := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	if status, out := e.send(h, "msg_fill", `{"label":"urgent","issue":{"title":"Broken build"},"secret":"not named"}`); status != http.StatusAccepted {
		t.Fatalf("the call: %d %s", status, out)
	}
	e.settle()
	if got := labelsOf(owner, page); len(got) != 1 || got[0] != "urgent" {
		t.Fatalf("labels %v", got)
	}
	var stored string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT context::text FROM automation_runs WHERE rule_id = $1", rule).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "urgent") || strings.Contains(stored, "Broken") || strings.Contains(stored, "not named") {
		t.Fatalf("the run kept words of the body: %s", stored)
	}
	if !strings.Contains(stored, "msg_fill") {
		t.Fatalf("the run lost the id of the call: %s", stored)
	}
}

// A body names pages, spaces and people by their ids; none of it ever chooses what a step acts on.
// The steps act on what the rule chose, and a value of the body is only text in a label.
func TestABodyValueNeverChoosesWhatAStepActsOn(t *testing.T) {
	e, owner, space, page := incomingTeam(t)
	elsewhere := owner.page(space, nil, "Elsewhere", "x")
	definition := map[string]any{
		"trigger": map[string]any{"kind": "incoming", "fields": []map[string]any{{"name": "page", "path": "/page_id"}}},
		"actions": []map[string]any{{"type": "find_pages", "title": "Plan"}, {"type": "add_label", "label": "seen"}},
	}
	rule := owner.rule(space, "From outside", definition)
	h := makeSignedHook(t, owner, rule)
	body := fmt.Sprintf(`{"page_id":%q,"space_id":%q,"target_id":%q,"title":"Elsewhere"}`, elsewhere, space, elsewhere)
	if status, _ := e.send(h, "msg_target", body); status != http.StatusAccepted {
		t.Fatalf("the call: %d", status)
	}
	e.settle()
	if got := labelsOf(owner, elsewhere); len(got) != 0 {
		t.Fatalf("the body chose a page: %v", got)
	}
	if got := labelsOf(owner, page); len(got) != 1 {
		t.Fatalf("the rule did not act on the page it chose: %v", got)
	}
	// A value of the body in a field that chooses is refused by the check: the address of a call.
	call := map[string]any{"trigger": definition["trigger"],
		"actions": []map[string]any{{"type": "webhook", "address": "https://hooks.example.com/{hook.page}", "body": "{}"}}}
	out := owner.want(400, "POST", "/api/v1/spaces/"+space+"/rules", ruleBody("Call", true, call))
	if !strings.Contains(out, "value_in_address") {
		t.Fatalf("a value in the address was let through: %s", out)
	}
}

func TestAnAddressFieldTakesNoPlaceholder(t *testing.T) {
	_, owner, space, _ := incomingTeam(t)
	for _, action := range []map[string]any{
		{"type": "webhook", "address": "https://hooks.example.com/{rule.name}", "body": "{}"},
		{"type": "chat", "address": "https://{page.title}.example.com/x", "text": "hi"},
	} {
		definition := onComment(action)
		rule := owner.rule(space, "Off", map[string]any{"trigger": definition["trigger"], "actions": []map[string]any{{"type": "add_label", "label": "x"}}})
		out := owner.want(400, "PUT", "/api/v1/rules/"+rule, ruleBody("Off", true, definition))
		if !strings.Contains(out, "value_in_address") {
			t.Fatalf("%v: %s", action["address"], out)
		}
	}
}

// Fields of a body are a part of the trigger incoming alone, at most 20, each named once with a
// JSON Pointer.
func TestTheFieldsOfABodyAreChecked(t *testing.T) {
	_, owner, space, _ := incomingTeam(t)
	fields := func(list ...map[string]any) map[string]any {
		return map[string]any{"trigger": map[string]any{"kind": "incoming", "fields": list},
			"actions": []map[string]any{{"type": "find_pages", "title": "Plan"}, {"type": "add_label", "label": "x"}}}
	}
	many := []map[string]any{}
	for i := range 21 {
		many = append(many, map[string]any{"name": fmt.Sprintf("f%d", i), "path": "/x"})
	}
	onAComment := onComment(map[string]any{"type": "add_label", "label": "x"})
	onAComment["trigger"] = map[string]any{"kind": "page.commented", "fields": []map[string]any{{"name": "a", "path": "/a"}}}
	for code, definition := range map[string]map[string]any{
		"field_name_not_valid": fields(map[string]any{"name": "Title", "path": "/title"}),
		"field_name_twice":     fields(map[string]any{"name": "a", "path": "/a"}, map[string]any{"name": "a", "path": "/b"}),
		"field_path_not_valid": fields(map[string]any{"name": "a", "path": "title"}),
		"too_many_fields":      fields(many...),
		"fields_need_incoming": onAComment,
	} {
		out := owner.want(400, "POST", "/api/v1/spaces/"+space+"/rules", ruleBody("Fields", true, definition))
		if !strings.Contains(out, code) {
			t.Errorf("%s was not found: %s", code, out)
		}
	}
	// A value of a field the trigger does not name does not exist.
	unknown := fields(map[string]any{"name": "a", "path": "/a"})
	unknown["actions"] = []map[string]any{{"type": "find_pages", "title": "Plan"}, {"type": "add_label", "label": "{hook.b}"}}
	if out := owner.want(400, "POST", "/api/v1/spaces/"+space+"/rules", ruleBody("Fields", true, unknown)); !strings.Contains(out, "unknown_value") {
		t.Fatalf("an unnamed field was let through: %s", out)
	}
	made := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", ruleBody("Fields", false, fields(map[string]any{"name": "a", "path": "/a"})))
	if made["format"] != float64(2) {
		t.Fatalf("a rule with fields of a body is format %v", made["format"])
	}
}

func TestOnlyTheHolderMakesASignedAddress(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	second := secondManager(t, e, space, owner)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	if code := errorCode(t, second.want(409, "POST", "/api/v1/rules/"+rule+"/hook", map[string]any{"signed": true})); code != "rule_held" {
		t.Fatalf("code %q", code)
	}
	if status, _ := e.send(h, "msg_1", `{}`); status != http.StatusAccepted {
		t.Fatalf("the holder's address no longer works: %d", status)
	}
	if got := e.auditActions("rule.hook_made"); got != 1 {
		t.Fatalf("%d addresses made", got)
	}
}

// A take-over ends the signed address, which the previous holder knows (D183).
func TestATakeOverEndsTheSignedAddress(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	second := secondManager(t, e, space, owner)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	body := ruleBody("From outside", false, labelFromBody())
	body["take_over"], body["take_over_reason"] = true, "the owner is away"
	second.ok("PUT", "/api/v1/rules/"+rule, body)
	second.ok("PUT", "/api/v1/rules/"+rule, ruleBody("From outside", true, labelFromBody()))
	if status, _ := e.send(h, "msg_1", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("the previous holder's address after a take-over: %d", status)
	}
	if got := e.count("SELECT count(*) FROM automation_hooks WHERE rule_id = $1", rule); got != 0 {
		t.Fatalf("%d addresses left", got)
	}
}

// Make a new secret keeps the address, and the replaced secret verifies for a day; Make a new
// address ends the old one at once (D171).
func TestANewSecretKeepsTheAddressAndANewAddressEndsTheOldOne(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	first := makeSignedHook(t, owner, rule)
	second := makeSignedHook(t, owner, rule)
	if second.path != first.path || second.secret == first.secret {
		t.Fatalf("a new secret: %v then %v", first, second)
	}
	if status, _ := e.send(first, "msg_old", `{}`); status != http.StatusAccepted {
		t.Fatalf("the replaced secret within its day: %d", status)
	}
	if status, _ := e.send(second, "msg_new", `{}`); status != http.StatusAccepted {
		t.Fatalf("the new secret: %d", status)
	}
	e.sql("UPDATE automation_hooks SET old_until = now() - interval '1 second' WHERE rule_id = $1", rule)
	if status, _ := e.send(first, "msg_old_2", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("the replaced secret after its day: %d", status)
	}
	if got := e.auditActions("rule.hook_secret_replaced"); got != 1 {
		t.Fatalf("%d replacements recorded", got)
	}
	made := owner.ok("POST", "/api/v1/rules/"+rule+"/hook", map[string]any{"signed": true, "new_address": true})
	address := made["address"].(string)
	third := signedHook{path: address[strings.Index(address, "/hooks/in/"):], secret: made["secret"].(string)}
	if third.path == first.path {
		t.Fatal("a new address kept the old one")
	}
	if status, _ := e.send(signedHook{path: first.path, secret: third.secret}, "msg_x", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("the old address after a new one: %d", status)
	}
	if status, _ := e.send(third, "msg_y", `{}`); status != http.StatusAccepted {
		t.Fatalf("the new address: %d", status)
	}
}

// Making a signed address ends the unsigned one, which keeps working until then (PLT-179).
func TestASignedAddressEndsTheUnsignedOne(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", incomingRule())
	token := hookToken(owner.ok("POST", "/api/v1/rules/"+rule+"/hook", map[string]any{})["address"].(string))
	hook := owner.ok("GET", "/api/v1/rules/"+rule, nil)["hook"].(map[string]any)
	if hook["signed"] != false {
		t.Fatalf("an unsigned address shows as %v", hook)
	}
	if resp, _ := e.do(e.client(), "POST", "/hooks/"+token, ""); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("the unsigned address: %d", resp.StatusCode)
	}
	makeSignedHook(t, owner, rule)
	if resp, _ := e.do(e.client(), "POST", "/hooks/"+token, ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the unsigned address after a signed one: %d", resp.StatusCode)
	}
	if got := e.auditActions("rule.hook_unsigned_ended"); got != 1 {
		t.Fatalf("%d ends of an unsigned address recorded", got)
	}
}

// An unsigned address replaces a signed one that has accepted calls, and those ids go with it.
func TestAnUnsignedAddressEndsASignedOneThatWasCalled(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	if status, _ := e.send(h, "msg_1", `{}`); status != http.StatusAccepted {
		t.Fatalf("the call: %d", status)
	}
	owner.ok("POST", "/api/v1/rules/"+rule+"/hook", map[string]any{})
	if status, _ := e.send(h, "msg_2", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("the signed address after an unsigned one: %d", status)
	}
	if got := e.count("SELECT count(*) FROM automation_hook_seen"); got != 0 {
		t.Fatalf("%d ids of an ended address were kept", got)
	}
}

func TestASignedAddressWaitsWhileAnOlderReleaseRuns(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", incomingRule())
	e.sql(`INSERT INTO nodes (id, role, version, max_migration, last_seen_at) VALUES (gen_random_uuid(), 'all', 'older', 57, now())`)
	if code := errorCode(t, owner.want(409, "POST", "/api/v1/rules/"+rule+"/hook", map[string]any{"signed": true})); code != "older_release_running" {
		t.Fatalf("code %q", code)
	}
	// The unsigned address works on both releases.
	owner.ok("POST", "/api/v1/rules/"+rule+"/hook", map[string]any{})
}

// A paused rule answers a good call as if it ran, and starts nothing; a bad call still gets the
// refusal (D178).
func TestAPausedRuleAnswersOnlyAGoodCallAndStartsNothing(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	e.sql("UPDATE automation_rules SET paused_at = now() WHERE id = $1", rule)
	now := strconv.FormatInt(time.Now().Unix(), 10)
	if status, _ := e.call(h.path, "msg_1", now, "v1,AAAA", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("an unsigned call to a paused rule: %d", status)
	}
	if status, _ := e.send(h, "msg_2", `{}`); status != http.StatusAccepted {
		t.Fatalf("a good call to a paused rule: %d", status)
	}
	e.settle()
	if runs := e.runsOf(rule); runs != 0 {
		t.Fatalf("%d runs of a paused rule", runs)
	}
	if status, _ := e.send(h, "msg_2", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("a repeat to a paused rule: %d", status)
	}
}

// The load budget of a call (spec 121, AU9, D187): a refused call costs the count of its network
// address and one statement on the address, before any signature is computed; an accepted one adds
// the lock and the read of the rule, the count and the id at the address, and the run. Neither grows
// with the rules, the calls or the ids kept.
const (
	refusedCallQueries  = 3
	acceptedCallQueries = 16
)

func TestACallStaysWithinItsQueryBudget(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	for i := range 20 {
		e.send(h, fmt.Sprintf("msg_before_%d", i), `{}`)
	}
	e.settle()
	lowest := func(call func(i int) int) int64 {
		low := int64(-1)
		for i := range 3 {
			before := db.Queries(e.app.Pool())
			call(i)
			if n := db.Queries(e.app.Pool()) - before; low < 0 || n < low {
				low = n
			}
		}
		return low
	}
	refused := lowest(func(i int) int {
		status, _ := e.call(h.path, fmt.Sprintf("msg_bad_%d", i), strconv.FormatInt(time.Now().Unix(), 10), "v1,AAAA", `{}`)
		return status
	})
	accepted := lowest(func(i int) int {
		status, _ := e.send(h, fmt.Sprintf("msg_good_%d", i), `{"label":"x"}`)
		return status
	})
	// The unsigned address of before, on a rule of the same steps: what a call cost without AU9.
	plain := owner.rule(space, "Unsigned", labelFromBody())
	token := hookToken(owner.ok("POST", "/api/v1/rules/"+plain+"/hook", map[string]any{})["address"].(string))
	unsigned := lowest(func(int) int {
		resp, _ := e.do(e.client(), "POST", "/hooks/"+token, "")
		return resp.StatusCode
	})
	t.Logf("a refused call: %d statements, an accepted one: %d, an unsigned one: %d", refused, accepted, unsigned)
	if refused > refusedCallQueries || accepted > acceptedCallQueries {
		t.Fatalf("a refused call costs %d statements (budget %d), an accepted one %d (budget %d)",
			refused, refusedCallQueries, accepted, acceptedCallQueries)
	}
}

// A new master key reseals the secret of a signed address and the one it replaced, and passes over
// an unsigned address, which has no secret (D186).
func TestANewKeyResealsTheSecretsOfASignedAddress(t *testing.T) {
	k := newKeyEnv(t)
	space, _ := k.owner.space("HOK")
	unsigned := k.owner.rule(space, "Unsigned", incomingRule())
	k.owner.ok("POST", "/api/v1/rules/"+unsigned+"/hook", map[string]any{})
	signed := k.owner.rule(space, "Signed", incomingRule())
	old := makeSignedHook(t, k.owner, signed)
	current := makeSignedHook(t, k.owner, signed)
	k.newKey()
	// The seed of the second factor that newKeyEnv keeps, and the two secrets of the signed address.
	if rep := k.resealAll(); rep.Values != 3 || rep.Skipped != 0 {
		t.Fatalf("resealing: %+v", rep)
	}
	if after := k.check(false); !after.AllCurrent() {
		t.Fatalf("after resealing: %+v", after)
	}
	tools := k.tools()
	defer tools.Close()
	address := strings.TrimPrefix(current.path, "/hooks/in/")
	var secret, oldSecret []byte
	if err := tools.Pool.QueryRow(context.Background(), "SELECT secret, old_secret FROM automation_hooks WHERE id = $1", address).
		Scan(&secret, &oldSecret); err != nil {
		t.Fatal(err)
	}
	for sealed, shown := range map[*[]byte]string{&secret: current.secret, &oldSecret: old.secret} {
		plain, err := tools.Keyring.Open(*sealed, automation.HookSecretContext(address))
		if err != nil || "whsec_"+base64.StdEncoding.EncodeToString(plain) != shown {
			t.Fatalf("a resealed secret of the address does not open to what was shown: %v", err)
		}
	}
}

// No secret and no word of a body reaches the audit log, the outbox, a run or an error.
func TestNoHookSecretOrBodyInAuditRunOrError(t *testing.T) {
	logs := &lockedBuffer{}
	e := newEnvLogging(t, func(*config.Config) {}, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	owner, _, space, _ := ruleTeam(t, e)
	rule := owner.rule(space, "From outside", labelFromBody())
	first := makeSignedHook(t, owner, rule)
	second := makeSignedHook(t, owner, rule)
	e.send(second, "msg_1", `{"label":"words-of-the-body"}`)
	e.send(second, "msg_2", `not json words-of-the-body`)
	e.settle()
	for _, secret := range []string{first.secret, second.secret, strings.TrimPrefix(second.secret, "whsec_")} {
		for _, query := range []string{
			"SELECT count(*) FROM audit_events WHERE payload LIKE '%' || $1 || '%'",
			"SELECT count(*) FROM outbox_events WHERE payload::text LIKE '%' || $1 || '%'",
			"SELECT count(*) FROM automation_runs WHERE context::text || steps::text || coalesce(report, '') LIKE '%' || $1 || '%'",
		} {
			if got := e.count(query, secret); got != 0 {
				t.Fatalf("a secret is in: %s", query)
			}
		}
	}
	if got := e.count("SELECT count(*) FROM automation_runs WHERE context::text LIKE '%words-of-the-body%'"); got != 0 {
		t.Fatal("a run kept words of the body")
	}
	written := logs.String()
	for _, secret := range []string{first.secret, second.secret, strings.TrimPrefix(second.secret, "whsec_"), "words-of-the-body"} {
		if strings.Contains(written, secret) {
			t.Fatal("the log holds a secret or a word of a body")
		}
	}
	if !strings.Contains(written, "/hooks/{token}") {
		t.Fatal("the calls were not logged, so the check of the log proves nothing")
	}
	got := owner.ok("GET", "/api/v1/rules/"+rule, nil)
	if strings.Contains(fmt.Sprint(got), "whsec_") {
		t.Fatalf("the rule shows a secret: %v", got)
	}
}
