// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The button in the text of a page that runs a rule (spec 121, wave AU12, D196 to D207).

const olderNode = `INSERT INTO nodes (id, role, version, max_migration, last_seen_at) VALUES (gen_random_uuid(), 'all', 'older', 86, now())`

func addsLabel() map[string]any {
	return manualRule(map[string]any{"type": "add_label", "label": "x"})
}

func ruleButton(rule string) map[string]any {
	return map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "dynamic", "attrs": map[string]any{"kind": "rule_button", "settings": map[string]any{"rule": rule, "label": "Ready"}}}}}
}

// press starts a rule on a page as the button does, and answers the status, the run and its state.
func (u *user) press(rule, page, press string) (status int, run, state string) {
	u.e.t.Helper()
	status, out := u.do("POST", "/api/v1/rules/"+rule+"/run", map[string]any{"page_id": page, "press": press})
	var body struct {
		RunID string `json:"run_id"`
		State string `json:"state"`
	}
	if status == http.StatusAccepted {
		if err := json.Unmarshal([]byte(out), &body); err != nil {
			u.e.t.Fatalf("%v: %s", err, out)
		}
	}
	return status, body.RunID, body.State
}

func (u *user) outcome(rule, run string) string {
	u.e.t.Helper()
	state, _ := u.ok("GET", "/api/v1/rules/"+rule+"/runs/"+run+"/outcome", nil)["state"].(string)
	return state
}

func TestAPressRunsTheRuleOnceHoweverOftenItIsSent(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Label now", addsLabel())
	press := uuid.NewString()
	status, run, state := reader.press(rule, page, press)
	if status != http.StatusAccepted || run == "" || state != "queued" {
		t.Fatalf("%d %q %q", status, run, state)
	}
	if _, again, _ := reader.press(rule, page, press); again != run {
		t.Fatalf("a repeat made run %s beside %s", again, run)
	}
	e.settle()
	if _, again, state := reader.press(rule, page, press); again != run || state != "done" {
		t.Fatalf("a repeat after the run: %s %s", again, state)
	}
	e.wantRows(1, "SELECT count(*) FROM automation_runs WHERE rule_id = $1", rule)
	if _, other, _ := reader.press(rule, page, uuid.NewString()); other == run {
		t.Fatal("a second press started nothing")
	}
}

// The id of a press is the browser's, so it never stands for the press of someone else.
func TestAPressOfSomeoneElseWithTheSameIDIsAPressOfItsOwn(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Label now", addsLabel())
	press := uuid.NewString()
	_, first, _ := reader.press(rule, page, press)
	_, second, _ := owner.press(rule, page, press)
	other := owner.page(space, nil, "Other", "x")
	_, third, _ := reader.press(rule, other, press)
	if first == second || first == third || second == "" || third == "" {
		t.Fatalf("runs %q %q %q", first, second, third)
	}
}

func TestTwoPressesAtTheSameMomentRunTheRuleOnce(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Label now", addsLabel())
	tx, pid := e.holder()
	ctx := context.Background()
	if _, err := tx.Exec(ctx, "SELECT 1 FROM automation_rules WHERE id = $1 FOR UPDATE", rule); err != nil {
		t.Fatal(err)
	}
	body := mustJSON(t, map[string]any{"page_id": page, "press": uuid.NewString()})
	first := e.sendAsync(reader.c, "/api/v1/rules/"+rule+"/run", body)
	waiting := e.blockedBy(pid)
	second := e.sendAsync(reader.c, "/api/v1/rules/"+rule+"/run", body)
	e.blockedBy(pid, waiting)
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for name, sent := range map[string]<-chan reply{"the first": first, "the second": second} {
		if status := e.awaitAnswer(sent, name); status != http.StatusAccepted {
			t.Fatalf("%s: %d", name, status)
		}
	}
	e.wantRows(1, "SELECT count(*) FROM automation_runs WHERE rule_id = $1", rule)
}

// A press is judged by the rule as it is when its run would start.
func TestARuleChangedWhileAPressWaitsIsNotStarted(t *testing.T) {
	for name, change := range map[string]string{
		"switched off":    "UPDATE automation_rules SET enabled = false WHERE id = $1",
		"paused":          "UPDATE automation_rules SET paused_at = now() WHERE id = $1",
		"another trigger": `UPDATE automation_rules SET definition = jsonb_set(definition, '{trigger}', '{"kind":"page.commented"}') WHERE id = $1`,
		"deleted":         "DELETE FROM automation_rules WHERE id = $1",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			owner, reader, space, page := ruleTeam(t, e)
			rule := owner.rule(space, "Label now", addsLabel())
			tx, pid := e.holder()
			ctx := context.Background()
			if _, err := tx.Exec(ctx, "SELECT 1 FROM automation_rules WHERE id = $1 FOR UPDATE", rule); err != nil {
				t.Fatal(err)
			}
			sent := e.sendAsync(reader.c, "/api/v1/rules/"+rule+"/run", mustJSON(t, map[string]any{"page_id": page}))
			e.blockedBy(pid)
			if _, err := tx.Exec(ctx, change, rule); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if status := e.awaitAnswer(sent, "the press"); status != http.StatusNotFound {
				t.Fatalf("a press on a rule %s: %d", name, status)
			}
			e.wantRows(0, "SELECT count(*) FROM automation_runs WHERE rule_id = $1", rule)
		})
	}
}

// The page is judged with the rule: hidden or moved while a press waited, it is not acted on (D208).
func TestAPageHiddenOrMovedWhileAPressWaitsIsNotActedOn(t *testing.T) {
	for name, change := range map[string]func(owner *user, page, other string){
		"hidden": func(owner *user, page, _ string) { owner.restrict(page, "view", owner.id) },
		"moved": func(owner *user, page, other string) {
			owner.ok("POST", "/api/v1/pages/"+page+"/move", map[string]any{"space_id": other, "parent_id": nil})
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			owner, reader, space, page := ruleTeam(t, e)
			other, _ := owner.space("OTH")
			owner.grant(other, "user", reader.id, permissions.TemplateViewer)
			rule := owner.rule(space, "Label now", addsLabel())
			tx, pid := e.holder()
			ctx := context.Background()
			if _, err := tx.Exec(ctx, "SELECT 1 FROM automation_rules WHERE id = $1 FOR UPDATE", rule); err != nil {
				t.Fatal(err)
			}
			sent := e.sendAsync(reader.c, "/api/v1/rules/"+rule+"/run", mustJSON(t, map[string]any{"page_id": page}))
			e.blockedBy(pid)
			change(owner, page, other)
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			if status := e.awaitAnswer(sent, "the press"); status != http.StatusNotFound {
				t.Fatalf("a press on a page %s meanwhile: %d", name, status)
			}
			e.wantRows(0, "SELECT count(*) FROM automation_runs WHERE rule_id = $1", rule)
		})
	}
}

// A press waits for a move that is under way, so it is judged by the space the page ends in.
func TestAPressWaitsForAMoveOfItsPage(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	other, _ := owner.space("OTH")
	owner.grant(other, "user", reader.id, permissions.TemplateViewer)
	rule := owner.rule(space, "Label now", addsLabel())
	tx, pid := e.holder()
	ctx := context.Background()
	if _, err := tx.Exec(ctx, "UPDATE pages SET space_id = $2, parent_id = NULL WHERE id = $1", page, other); err != nil {
		t.Fatal(err)
	}
	sent := e.sendAsync(reader.c, "/api/v1/rules/"+rule+"/run", mustJSON(t, map[string]any{"page_id": page}))
	e.blockedBy(pid)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if status := e.awaitAnswer(sent, "the press"); status != http.StatusNotFound {
		t.Fatalf("a press on a page that moved: %d", status)
	}
	e.wantRows(0, "SELECT count(*) FROM automation_runs WHERE rule_id = $1", rule)
}

// Whatever stops a press, a reader gets the same answer, so it says nothing about the rule (D201).
func TestAReaderIsNotToldWhyARuleDoesNotStart(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	other, _ := owner.space("OTH")
	off := owner.ruleOff(space, "Off", addsLabel())
	paused := owner.rule(space, "Paused", addsLabel())
	e.sql("UPDATE automation_rules SET paused_at = now() WHERE id = $1", paused)
	answers := map[string]string{}
	for name, rule := range map[string]string{
		"no rule": uuid.NewString(), "off": off, "paused": paused,
		"another trigger": owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"})),
		"another space":   owner.rule(other, "Elsewhere", addsLabel()),
	} {
		answers[name] = reader.want(http.StatusNotFound, "POST", "/api/v1/rules/"+rule+"/run", map[string]any{"page_id": page})
	}
	on := owner.rule(space, "On", addsLabel())
	owner.ok("PUT", "/api/v1/spaces/"+space+"/features", map[string]any{"automation": false})
	answers["automation off"] = reader.want(http.StatusNotFound, "POST", "/api/v1/rules/"+on+"/run", map[string]any{"page_id": page})
	for name, answer := range answers {
		if errorCode(t, answer) != "not_found" || answer != answers["no rule"] {
			t.Errorf("%s answers %s, not as a rule that does not exist: %s", name, answer, answers["no rule"])
		}
	}
	for _, rule := range []string{off, paused, on} {
		if code := errorCode(t, owner.want(http.StatusConflict, "POST", "/api/v1/rules/"+rule+"/run", map[string]any{"page_id": page})); code != "rule_off" {
			t.Errorf("whoever manages the rule is told %q", code)
		}
	}
	e.wantRows(0, "SELECT count(*) FROM automation_runs")
}

func TestThePageListsNoRuleWhileAutomationIsOffForItsSpace(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.rule(space, "Label now", addsLabel())
	list := func() int { return len(reader.ok("GET", "/api/v1/pages/"+page+"/rules", nil)["rules"].([]any)) }
	if list() != 1 {
		t.Fatal("the rule is not listed")
	}
	owner.ok("PUT", "/api/v1/spaces/"+space+"/features", map[string]any{"automation": false})
	if list() != 0 {
		t.Fatal("a rule that cannot run is listed")
	}
}

func TestTheOutcomeOfARunIsForThePersonWhoStartedIt(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Label now", addsLabel())
	_, run, _ := reader.press(rule, page, uuid.NewString())
	if got := reader.outcome(rule, run); got != "queued" {
		t.Fatalf("before the worker: %q", got)
	}
	e.settle()
	answer := reader.ok("GET", "/api/v1/rules/"+rule+"/runs/"+run+"/outcome", nil)
	if answer["state"] != "done" || answer["run_id"] != run || len(answer) != 2 {
		t.Fatalf("answer %v", answer)
	}
	path := "/runs/" + run + "/outcome"
	owner.want(http.StatusNotFound, "GET", "/api/v1/rules/"+rule+path, nil)
	reader.want(http.StatusNotFound, "GET", "/api/v1/rules/"+uuid.NewString()+path, nil)
	reader.want(http.StatusNotFound, "GET", "/api/v1/rules/"+rule+"/runs/"+uuid.NewString()+"/outcome", nil)

	// Once the page is hidden from the person, its run is too.
	owner.restrict(page, "view", owner.id)
	reader.want(http.StatusNotFound, "GET", "/api/v1/rules/"+rule+path, nil)
}

// A run that an event started has the person of the event as its actor, who never pressed anything.
func TestARunThatAnEventStartedHasNoOutcomeForItsActor(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	reader.comment(page, "hello")
	e.settle()
	var run string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT id::text FROM automation_runs WHERE rule_id = $1", rule).Scan(&run); err != nil {
		t.Fatal(err)
	}
	reader.want(http.StatusNotFound, "GET", "/api/v1/rules/"+rule+"/runs/"+run+"/outcome", nil)
}

func TestTheOutcomeSaysWhenAStepWasLeftOutOrARunFailed(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	partly := owner.rule(space, "Back from the archive", manualRule(map[string]any{"type": "unarchive"}, map[string]any{"type": "add_label", "label": "x"}))
	_, run, _ := reader.press(partly, page, uuid.NewString())
	e.settle()
	if got := reader.outcome(partly, run); got != "partly" {
		t.Fatalf("a run with a step left out: %q", got)
	}
	e.sql("UPDATE automation_runs SET state = 'failed', report = 'a secret reason' WHERE id = $1", run)
	if out := reader.want(http.StatusOK, "GET", "/api/v1/rules/"+partly+"/runs/"+run+"/outcome", nil); !strings.Contains(out, `"failed"`) || strings.Contains(out, "secret") {
		t.Fatalf("a failed run: %s", out)
	}
}

// A sweep that stopped before the end of its scope is done, and its report says why (D203).
func TestASweepThatStoppedBeforeItsEndRanInPart(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 2, Pages: 1})
	manyPages(owner, space, 3)
	rule := owner.sweepOn(space, "Mark", manualRule(forEachStep(scopeOf("space"), labelStep("seen"))))
	press := uuid.NewString()
	_, run, _ := reader.press(rule, page, press)
	e.settle()
	wantSweep(t, e, rule, sweepEnded{state: "done", report: "limit_of_pages", looked: 1})
	for _, report := range []string{"limit_of_pages", "limit_of_actions", "rule_off", "rule_changed"} {
		e.sql("UPDATE automation_runs SET report = $2 WHERE id = $1", run, report)
		if got := reader.outcome(rule, run); got != "partly" {
			t.Errorf("a sweep that stopped with %s is told as %q", report, got)
		}
		if _, _, got := reader.press(rule, page, press); got != "partly" {
			t.Errorf("a repeat of the press, stopped with %s: %q", report, got)
		}
	}
}

// refusedPress presses once more and wants it refused with this code.
func (u *user) refusedPress(rule, page, code string) {
	u.e.t.Helper()
	status, out := u.do("POST", "/api/v1/rules/"+rule+"/run", map[string]any{"page_id": page, "press": uuid.NewString()})
	if status != http.StatusTooManyRequests || !strings.Contains(out, code) {
		u.e.t.Fatalf("want 429 %s, got %d %s", code, status, out)
	}
}

// D209: whoever sees the page could else switch the rule off for everybody.
func TestAPressOverTheLimitIsRefusedAndDoesNotPauseTheRule(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": 1})
	rule := owner.rule(space, "Label now", addsLabel())
	press := uuid.NewString()
	reader.press(rule, page, press)
	// A repeat of the press that ran is no second run, so it does not reach the limit.
	if status, _, state := reader.press(rule, page, press); status != http.StatusAccepted || state != "queued" {
		t.Fatalf("a repeat at the limit: %d %q", status, state)
	}
	reader.refusedPress(rule, page, "rule_at_limit")
	owner.refusedPress(rule, page, "rule_at_limit")
	e.wantRows(1, "SELECT count(*) FROM automation_runs WHERE rule_id = $1", rule)
	e.wantRows(0, "SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NOT NULL", rule)
	e.wantRows(0, "SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'rule'", owner.id)
	e.sql("UPDATE automation_runs SET created_at = created_at - interval '61 minutes' WHERE rule_id = $1", rule)
	if status, _, state := reader.press(rule, page, uuid.NewString()); status != http.StatusAccepted || state != "queued" {
		t.Fatalf("an hour later: %d %q", status, state)
	}
}

// Each press is one of its own, by someone who has not pressed before, so only the limit of the rule
// can refuse one.
func TestPressesAtTheSameMomentRunTheRuleAsOftenAsTheLimitAllows(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	third := e.user("third@example.com", identity.PermUseProduct)
	owner.grant(space, "user", third.id, permissions.TemplateViewer)
	owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": 2})
	rule := owner.rule(space, "Label now", addsLabel())
	tx, pid := e.holder()
	ctx := context.Background()
	if _, err := tx.Exec(ctx, "SELECT 1 FROM automation_rules WHERE id = $1 FOR UPDATE", rule); err != nil {
		t.Fatal(err)
	}
	waiting := []int{pid}
	var sent []<-chan reply
	for _, person := range []*user{owner, reader, third} {
		body := mustJSON(t, map[string]any{"page_id": page, "press": uuid.NewString()})
		sent = append(sent, e.sendAsync(person.c, "/api/v1/rules/"+rule+"/run", body))
		waiting = append(waiting, e.blockedBy(waiting...))
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	answers := map[int]int{}
	for _, press := range sent {
		answers[e.awaitAnswer(press, "a press")]++
	}
	if answers[http.StatusAccepted] != 2 || answers[http.StatusTooManyRequests] != 1 {
		t.Errorf("answers %v, want two taken and one refused", answers)
	}
	e.wantRows(2, "SELECT count(*) FROM automation_runs WHERE rule_id = $1", rule)
	e.wantRows(0, "SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NOT NULL", rule)
}

func TestPressesUpToTheirLimitDoNotStopARuleForEvents(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": 1})
	// Its holder may also start a rule by hand that waits for an event.
	rule := owner.rule(space, "On a comment", onComment(map[string]any{"type": "add_label", "label": "x"}))
	if status, _, _ := owner.press(rule, page, uuid.NewString()); status != http.StatusAccepted {
		t.Fatalf("the press: %d", status)
	}
	owner.refusedPress(rule, page, "rule_at_limit")
	reader.comment(page, "go")
	e.settle()
	e.wantRows(2, "SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND state <> 'skipped'", rule)
	e.wantRows(0, "SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NOT NULL", rule)
}

func TestEventsUpToTheirLimitLeaveThePressesAndThenPauseTheRule(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": 1})
	rule := owner.rule(space, "On a comment", onComment(map[string]any{"type": "add_label", "label": "x"}))
	reader.comment(page, "go")
	e.settle()
	if status, _, state := owner.press(rule, page, uuid.NewString()); status != http.StatusAccepted || state != "queued" {
		t.Fatalf("a press after the events of the hour: %d %q", status, state)
	}
	e.wantRows(0, "SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NOT NULL", rule)
	reader.comment(page, "again")
	e.settle()
	e.wantRows(1, "SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NOT NULL", rule)
	e.wantRows(1, "SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND report = 'paused_at_limit'", rule)
}

func TestOnePersonCannotUseUpTheHourOfARuleForTheOthers(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": 4})
	rule := owner.rule(space, "Label now", addsLabel())
	for range 2 {
		if status, _, _ := reader.press(rule, page, uuid.NewString()); status != http.StatusAccepted {
			t.Fatalf("a press within the share of one person: %d", status)
		}
	}
	reader.refusedPress(rule, page, "too_many_presses")
	if status, _, state := owner.press(rule, page, uuid.NewString()); status != http.StatusAccepted || state != "queued" {
		t.Fatalf("someone else: %d %q", status, state)
	}
	// Another rule has an hour of its own.
	other := owner.rule(space, "Label again", addsLabel())
	if status, _, _ := reader.press(other, page, uuid.NewString()); status != http.StatusAccepted {
		t.Fatalf("another rule: %d", status)
	}
}

func TestAPressWhoseRunDidNothingCountsForItsPerson(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": 4})
	d := addsLabel()
	d["conditions"] = map[string]any{"kind": "has_label", "value": "wanted"}
	rule := owner.rule(space, "Never", d)
	for range 2 {
		_, run, _ := reader.press(rule, page, uuid.NewString())
		e.settle()
		if state := reader.outcome(rule, run); state != "skipped" {
			t.Fatalf("a press whose condition does not hold: %q", state)
		}
	}
	reader.refusedPress(rule, page, "too_many_presses")
}

func TestOnePersonStartsARuleAtMostTenTimesAnHour(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Label now", addsLabel())
	for i := range 10 {
		if status, _, _ := reader.press(rule, page, uuid.NewString()); status != http.StatusAccepted {
			t.Fatalf("press %d: %d", i+1, status)
		}
	}
	reader.refusedPress(rule, page, "too_many_presses")
}

func TestATokenOfAnotherSpaceNeitherPressesNorReadsTheOutcome(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	other, _ := owner.space("OTH")
	owner.grant(other, "user", reader.id, permissions.TemplateViewer)
	rule := owner.rule(space, "Label now", addsLabel())
	_, run, _ := reader.press(rule, page, uuid.NewString())
	outcome := "/api/v1/rules/" + rule + "/runs/" + run + "/outcome"
	scopes := []string{"automation:read", "automation:write"}
	if status, out := e.bearer("GET", outcome, e.tokenWith(reader, scopes, space), ""); status != http.StatusOK {
		t.Fatalf("a token of the space: %d %s", status, out)
	}
	secret := e.tokenWith(reader, scopes, other)
	if status, out := e.bearer("GET", outcome, secret, ""); status != http.StatusNotFound {
		t.Fatalf("a token of another space reads the outcome: %d %s", status, out)
	}
	if status, out := e.bearer("POST", "/api/v1/rules/"+rule+"/run", secret, mustJSON(t, map[string]any{"page_id": page})); status != http.StatusNotFound {
		t.Fatalf("a token of another space presses: %d %s", status, out)
	}
	if status, out := e.bearer("GET", outcome, e.tokenWith(reader, []string{"page:read"}, space), ""); status != http.StatusForbidden {
		t.Fatalf("a token without the scope: %d %s", status, out)
	}
}

// D206: the writer sees why there is no button; a reader is not told.
func TestOnlyAWriterIsToldWhichRulesOfTheSpaceAreOff(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	other, _ := owner.space("OTH")
	on := owner.rule(space, "On", addsLabel())
	off := owner.ruleOff(space, "Off", addsLabel())
	owner.ruleOff(space, "Off, on a comment", onComment(map[string]any{"type": "add_label", "label": "x"}))
	owner.ruleOff(other, "Off elsewhere", addsLabel())
	path := "/api/v1/pages/" + page + "/rules?for=editor"
	reader.want(http.StatusForbidden, "GET", path, nil)
	got := owner.ok("GET", path, nil)
	want := map[string]any{"rules": []any{map[string]any{"id": on, "name": "On"}}, "off": []any{off}, "automation": true, "held": false}
	if mustJSON(t, got) != mustJSON(t, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if plain := reader.ok("GET", "/api/v1/pages/"+page+"/rules", nil); len(plain) != 1 {
		t.Fatalf("a reader is told more than the rules: %v", plain)
	}
	e.sql(olderNode)
	if got := owner.ok("GET", path, nil); got["held"] != true {
		t.Fatalf("the block is offered while an older release runs: %v", got)
	}
	owner.ok("PUT", "/api/v1/spaces/"+space+"/features", map[string]any{"automation": false})
	if got := owner.ok("GET", path, nil); got["automation"] != false || len(got["rules"].([]any)) != 0 || len(got["off"].([]any)) != 0 {
		t.Fatalf("automation off: %v", got)
	}
}

// D198: a node of the release before refuses a text with the block, so a first button waits.
func TestAFirstRuleButtonWaitsUntilNoOlderReleaseRuns(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Label now", addsLabel())
	publish := func(base int, doc any) (int, string) {
		return owner.do("POST", "/api/v1/pages/"+page+"/publish", map[string]any{"title": "Page", "document": doc, "base_version": base})
	}
	e.sql(olderNode)
	status, out := publish(1, ruleButton(rule))
	wantRefusal(t, status, out, http.StatusConflict, "older_release_running")
	if status, out = publish(1, para("Without a button.")); status != http.StatusOK {
		t.Fatalf("a text without a button: %d %s", status, out)
	}
	e.sql("DELETE FROM nodes WHERE version = 'older'")
	if status, out = publish(2, ruleButton(rule)); status != http.StatusOK {
		t.Fatalf("after the upgrade: %d %s", status, out)
	}
	e.sql(olderNode)
	if status, out = publish(3, ruleButton(uuid.NewString())); status != http.StatusOK {
		t.Fatalf("a page that has a button already: %d %s", status, out)
	}
}

// Someone who may not edit the page is refused as such, also while an older release runs.
func TestThePublishOfAButtonAsksForTheRightFirst(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Label now", addsLabel())
	e.sql(olderNode)
	reader.want(http.StatusForbidden, "POST", "/api/v1/pages/"+page+"/publish", map[string]any{"title": "Page", "document": ruleButton(rule), "base_version": 1})
}

func TestAButtonComesBackAsItWasPublished(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Label now", addsLabel())
	owner.ok("POST", "/api/v1/pages/"+page+"/publish", map[string]any{"title": "Page", "document": ruleButton(rule), "base_version": 1})
	if out := reader.want(http.StatusOK, "GET", "/api/v1/pages/"+page, nil); !strings.Contains(out, rule) || !strings.Contains(out, "Ready") {
		t.Fatalf("the published page lost its button: %s", out)
	}
	stranger := e.user("stranger@example.com", identity.PermUseProduct)
	stranger.want(http.StatusNotFound, "GET", "/api/v1/pages/"+page+"/rules", nil)
}
