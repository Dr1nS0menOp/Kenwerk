// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The Automation screen (spec 121, wave AU3): the list of rules, the run log across rules and
// the usage figures, and who may read each of them.

// automationWorld is a space with a manager, a reader who manages nothing, and an
// administrator who manages the instance but holds nothing in the space.
type automationWorld struct {
	manager, reader, admin *user
	space                  string
	page                   string
}

func newAutomationWorld(t *testing.T, e *env) automationWorld {
	t.Helper()
	w := automationWorld{
		manager: e.user("manager@example.com", identity.PermUseProduct, identity.PermCreateSpace),
		reader:  e.user("reader@example.com", identity.PermUseProduct),
		admin:   e.user("admin@example.com", identity.PermUseProduct, identity.PermAdministrator),
	}
	w.space, _ = w.manager.space("AUT")
	w.manager.grant(w.space, "user", w.reader.id, permissions.TemplateViewer)
	w.page = w.manager.page(w.space, nil, "Plan", "x")
	return w
}

func (u *user) instanceRule(name string, definition map[string]any) string {
	u.e.t.Helper()
	out := u.ok("POST", "/api/v1/admin/rules", ruleBody(name, false, definition))
	return out["id"].(string)
}

// runRow is what a test puts into the run log directly, so it can pick the state a real run
// would reach only through a long chain of events.
type runRow struct {
	rule       string
	state      string
	report     string
	trigger    string
	page       string
	steps      string
	ageHours   int
	tookSecond int
}

func (e *env) logRun(r runRow) string {
	e.t.Helper()
	id := uuid.NewString()
	steps := r.steps
	if steps == "" {
		steps = "[]"
	}
	trigger := r.trigger
	if trigger == "" {
		trigger = "page.commented"
	}
	context := fmt.Sprintf(`{"trigger":%q}`, trigger)
	if r.page != "" {
		context = fmt.Sprintf(`{"trigger":%q,"page_id":%q}`, trigger, r.page)
	}
	e.sql(`INSERT INTO automation_runs (id, rule_id, event_id, state, report, context, steps, created_at, finished_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now() - make_interval(hours => $8), now() - make_interval(hours => $8) + make_interval(secs => $9))`,
		id, r.rule, uuid.NewString(), r.state, r.report, context, steps, r.ageHours, r.tookSecond)
	return id
}

func idsOf(list any, key string) []string {
	out := []string{}
	for _, item := range list.([]any) {
		out = append(out, item.(map[string]any)[key].(string))
	}
	return out
}

func get(u *user, path string, params url.Values) map[string]any {
	u.e.t.Helper()
	if len(params) > 0 {
		path += "?" + params.Encode()
	}
	return u.ok("GET", path, nil)
}

func TestOnlyWhoManageRulesReadTheRunLog(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	w.reader.want(403, "GET", "/api/v1/spaces/"+w.space+"/runs", nil)
	w.manager.want(403, "GET", "/api/v1/admin/runs", nil)
	w.reader.want(403, "GET", "/api/v1/spaces/"+w.space+"/automation/usage", nil)
	w.manager.want(403, "GET", "/api/v1/admin/automation/usage", nil)
	w.manager.want(200, "GET", "/api/v1/spaces/"+w.space+"/runs", nil)
	w.admin.want(200, "GET", "/api/v1/admin/runs", nil)
}

func TestARunOfARuleTheViewerMayNotManageStaysOut(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	other := e.user("other@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	otherSpace, _ := other.space("OTH")
	mine := w.manager.rule(w.space, "Mine", onComment(map[string]any{"type": "add_label", "label": "x"}))
	theirs := other.rule(otherSpace, "Theirs", onComment(map[string]any{"type": "add_label", "label": "x"}))
	instance := w.admin.instanceRule("Everywhere", onComment(map[string]any{"type": "add_label", "label": "x"}))
	for _, rule := range []string{mine, theirs, instance} {
		e.logRun(runRow{rule: rule, state: "done"})
	}

	got := get(w.manager, "/api/v1/spaces/"+w.space+"/runs", nil)
	if ids := idsOf(got["runs"], "rule_id"); len(ids) != 1 || ids[0] != mine {
		t.Fatalf("a space manager saw the runs of %v", ids)
	}
	// Naming a rule of another space or of the instance finds nothing, and says nothing about it.
	for _, rule := range []string{theirs, instance} {
		out := get(w.manager, "/api/v1/spaces/"+w.space+"/runs", url.Values{"rule": {rule}})
		if len(out["runs"].([]any)) != 0 || out["total"].(float64) != 0 {
			t.Fatalf("the rule %s leaked into another space's log: %v", rule, out)
		}
	}
}

func TestTheRunLogOfTheAdministrationHoldsInstanceRulesAndRulesOfSpacesItManages(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	other := e.user("other@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	otherSpace, _ := other.space("OTH")
	// The administrator also manages one space, which is not the space of the other person.
	w.manager.grant(w.space, "user", w.admin.id, permissions.TemplateSpaceAdmin)
	inSpace := w.manager.rule(w.space, "In my space", onComment(map[string]any{"type": "add_label", "label": "x"}))
	elsewhere := other.rule(otherSpace, "Elsewhere", onComment(map[string]any{"type": "add_label", "label": "x"}))
	instance := w.admin.instanceRule("Everywhere", onComment(map[string]any{"type": "add_label", "label": "x"}))
	for _, rule := range []string{inSpace, elsewhere, instance} {
		e.logRun(runRow{rule: rule, state: "done"})
	}
	got := idsOf(get(w.admin, "/api/v1/admin/runs", nil)["runs"], "rule_id")
	if len(got) != 2 || !contains(got, inSpace) || !contains(got, instance) || contains(got, elsewhere) {
		t.Fatalf("the administration's log held %v", got)
	}
	// A manager of a space who is no administrator reads only the log of that space.
	w.manager.want(403, "GET", "/api/v1/admin/runs", nil)
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestAPageTheViewerMayNotSeeIsNotNamedInTheRunLog(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	second := secondManager(t, e, w.space, w.manager)
	secret := w.manager.page(w.space, nil, "Salary review", "x")
	w.manager.restrict(secret, "view", w.manager.id)
	rule := w.manager.rule(w.space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	e.logRun(runRow{rule: rule, state: "done", page: secret,
		steps: fmt.Sprintf(`[{"key":"0:%s","action":"add_label","state":"done","page_id":%q}]`, secret, secret)})

	seen := get(second, "/api/v1/spaces/"+w.space+"/runs", nil)
	if strings.Contains(fmt.Sprint(seen), "Salary review") || strings.Contains(fmt.Sprint(seen), secret) {
		t.Fatalf("a page the viewer may not see was named: %v", seen)
	}
	run := seen["runs"].([]any)[0].(map[string]any)
	if run["page_hidden"] != true {
		t.Fatalf("the run does not say that its page is hidden: %v", run)
	}
	if step := run["steps"].([]any)[0].(map[string]any); step["page_hidden"] != true {
		t.Fatalf("the step does not say that its page is hidden: %v", step)
	}
	// Whoever may see the page is told its name, in the run and in its step.
	own := get(w.manager, "/api/v1/spaces/"+w.space+"/runs", nil)["runs"].([]any)[0].(map[string]any)
	if own["page_title"] != "Salary review" || own["steps"].([]any)[0].(map[string]any)["page_title"] != "Salary review" {
		t.Fatalf("the manager was not told the page: %v", own)
	}
}

func TestTheRunLogSaysWhatEachRunCameTo(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := w.manager.rule(w.space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	done := `[{"key":"0","action":"add_label","state":"done"}]`
	runs := map[string]string{
		"done":          e.logRun(runRow{rule: rule, state: "done", steps: done}),
		"nothing_to_do": e.logRun(runRow{rule: rule, state: "skipped", report: "conditions_not_met"}),
		"partly_failed": e.logRun(runRow{rule: rule, state: "failed", report: "forbidden", steps: done}),
		"failed":        e.logRun(runRow{rule: rule, state: "failed", report: "forbidden"}),
		"paused":        e.logRun(runRow{rule: rule, state: "skipped", report: "paused_at_limit"}),
		"running":       e.logRun(runRow{rule: rule, state: "queued"}),
	}
	path := "/api/v1/spaces/" + w.space + "/runs"
	for status, id := range runs {
		out := get(w.manager, path, url.Values{"status": {status}})
		if ids := idsOf(out["runs"], "id"); len(ids) != 1 || ids[0] != id {
			t.Fatalf("status %s found %v, want %s", status, ids, id)
		}
	}
	w.manager.want(400, "GET", path+"?status=nonsense", nil)
}

func TestTheRunLogFiltersByNumberTriggerActionAndPeriod(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := w.manager.rule(w.space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	old := e.logRun(runRow{rule: rule, state: "done", ageHours: 24 * 10, trigger: "schedule",
		steps: `[{"key":"0","action":"archive","state":"done"}]`})
	recent := e.logRun(runRow{rule: rule, state: "done", ageHours: 1})
	path := "/api/v1/spaces/" + w.space + "/runs"
	only := func(params url.Values, want string) {
		t.Helper()
		out := get(w.manager, path, params)
		if ids := idsOf(out["runs"], "id"); len(ids) != 1 || ids[0] != want {
			t.Fatalf("%v found %v, want %s", params, ids, want)
		}
	}
	only(url.Values{"trigger": {"schedule"}}, old)
	only(url.Values{"action": {"archive"}}, old)
	only(url.Values{"since": {e.scalar("SELECT (now() - interval '3 days')::date::text")}}, recent)
	only(url.Values{"until": {e.scalar("SELECT (now() - interval '5 days')::date::text")}}, old)
	number := e.scalar("SELECT number::text FROM automation_runs WHERE id = $1", recent)
	only(url.Values{"run": {number}}, recent)
	w.manager.want(400, "GET", path+"?run=abc", nil)
	w.manager.want(400, "GET", path+"?since=yesterday", nil)
	// A word that is no trigger and no step is refused, as the list of rules refuses it, and not
	// answered with an empty log that looks like a rule that never ran.
	w.manager.want(400, "GET", path+"?trigger=page.exploded", nil)
	w.manager.want(400, "GET", path+"?action=format_disk", nil)
}

// turnThroughTheLog reads a log page by page, by the cursor each page gives, and says which runs
// it saw and over how many pages. It fails on a page of more than fifty rows, on a run that comes
// twice and on a count that is anywhere but on the first page.
func turnThroughTheLog(t *testing.T, u *user, path string, total float64) (map[string]bool, int) {
	t.Helper()
	seen := map[string]bool{}
	cursor, pages := "", 0
	for {
		params := url.Values{}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		out := get(u, path, params)
		// Only the first page counts the log, so turning a page costs no second count.
		if want := map[bool]float64{true: total, false: 0}[cursor == ""]; out["total"].(float64) != want {
			t.Fatalf("total %v on the page after %q", out["total"], cursor)
		}
		rows := out["runs"].([]any)
		if len(rows) > 50 {
			t.Fatalf("%d rows on a page", len(rows))
		}
		for _, id := range idsOf(rows, "id") {
			if seen[id] {
				t.Fatalf("run %s came twice", id)
			}
			seen[id] = true
		}
		pages++
		if cursor, _ = out["next"].(string); cursor == "" {
			return seen, pages
		}
	}
}

func TestTheRunLogGivesFiftyRowsAPageAndSaysHowManyThereAre(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := w.manager.rule(w.space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	for i := range 120 {
		e.logRun(runRow{rule: rule, state: "done", ageHours: i})
	}
	path := "/api/v1/spaces/" + w.space + "/runs"
	seen, pages := turnThroughTheLog(t, w.manager, path, 120)
	if len(seen) != 120 || pages != 3 {
		t.Fatalf("%d runs over %d pages", len(seen), pages)
	}
	w.manager.want(400, "GET", path+"?cursor=garbage", nil)
}
func TestTheRunLogIsNewestFirstAndTimesEachRun(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := w.manager.rule(w.space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	older := e.logRun(runRow{rule: rule, state: "done", ageHours: 5, tookSecond: 3})
	newer := e.logRun(runRow{rule: rule, state: "done", ageHours: 1})
	out := get(w.manager, "/api/v1/spaces/"+w.space+"/runs", nil)
	rows := out["runs"].([]any)
	if ids := idsOf(rows, "id"); ids[0] != newer || ids[1] != older {
		t.Fatalf("order %v", ids)
	}
	if rows[1].(map[string]any)["took_ms"].(float64) != 3000 {
		t.Fatalf("took %v", rows[1])
	}
	if rows[1].(map[string]any)["number"].(float64) >= rows[0].(map[string]any)["number"].(float64) {
		t.Fatalf("numbers do not count up: %v", rows)
	}
}

func TestAStepRecordsHowLongItTook(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	reader.comment(page, "hello")
	e.settle()
	rows := owner.ok("GET", "/api/v1/spaces/"+space+"/runs", nil)["runs"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["rule_id"] != id {
		t.Fatalf("runs %v", rows)
	}
	step := rows[0].(map[string]any)["steps"].([]any)[0].(map[string]any)
	if _, ok := step["took_ms"]; !ok {
		t.Fatalf("the step has no time: %v", step)
	}
}

func TestARulePausedAtItsLimitLeavesARunThatSaysSo(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": 1})
	id := owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	reader.comment(page, "one")
	e.settle()
	reader.comment(page, "two")
	e.settle()
	if got := e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NOT NULL", id); got != 1 {
		t.Fatal("the rule did not pause")
	}
	out := get(owner, "/api/v1/spaces/"+space+"/runs", url.Values{"status": {"paused"}})
	if len(out["runs"].([]any)) != 1 {
		t.Fatalf("the pause left no run: %v", out)
	}
}

// rulesByID indexes the rows of a list of rules.
func rulesByID(list any) map[string]map[string]any {
	byID := map[string]map[string]any{}
	for _, r := range list.([]any) {
		byID[r.(map[string]any)["id"].(string)] = r.(map[string]any)
	}
	return byID
}

// requireNothingOfTheInstanceRuleLeaks fails when the row of an instance rule in the list of a
// space shows what it keeps to itself: its address, its account or its problems.
func requireNothingOfTheInstanceRuleLeaks(t *testing.T, row map[string]any) {
	t.Helper()
	text := fmt.Sprint(row)
	for _, leak := range []string{"secret-path", "hooks.example.org"} {
		if strings.Contains(text, leak) {
			t.Fatalf("the instance rule showed %q to a space manager: %s", leak, text)
		}
	}
	if row["account_id"] != uuid.Nil.String() {
		t.Fatalf("the instance rule showed its account to a space manager: %v", row["account_id"])
	}
	if problems, _ := row["problems"].([]any); len(problems) != 0 {
		t.Fatalf("the instance rule showed its problems to a space manager: %v", problems)
	}
}

func TestTheListOfASpaceShowsTheRulesOfTheInstanceThatActThereAndOnlyReadsThem(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	own := w.manager.rule(w.space, "Mine", onComment(map[string]any{"type": "add_label", "label": "x"}))
	everywhere := w.admin.instanceRule("Everywhere", onComment(map[string]any{"type": "webhook", "address": "https://hooks.example.org/secret-path"}))
	// An instance rule that names other spaces does not act here, so the list leaves it out.
	other := e.user("other@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	otherSpace, _ := other.space("OTH")
	w.admin.instanceRule("Elsewhere", map[string]any{
		"trigger": map[string]any{"kind": "page.commented"}, "spaces": []string{otherSpace},
		"actions": []map[string]any{{"type": "add_label", "label": "x"}}})

	out := get(w.manager, "/api/v1/spaces/"+w.space+"/rules", nil)
	byID := rulesByID(out["rules"])
	if len(byID) != 2 || byID[own] == nil || byID[everywhere] == nil {
		t.Fatalf("the list holds %v", idsOf(out["rules"], "name"))
	}
	if byID[own]["read_only"] == true || byID[everywhere]["read_only"] != true {
		t.Fatalf("read only is wrong: %v", out)
	}
	requireNothingOfTheInstanceRuleLeaks(t, byID[everywhere])
	// And it cannot be opened, changed or deleted from there.
	w.manager.want(403, "GET", "/api/v1/rules/"+everywhere, nil)
	w.manager.want(403, "PUT", "/api/v1/rules/"+everywhere, ruleBody("Mine now", false, onComment(map[string]any{"type": "add_label", "label": "x"})))
	w.manager.want(403, "DELETE", "/api/v1/rules/"+everywhere, nil)
}
func TestTheListFiltersByNameOwnerActionTriggerAndPlace(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	second := secondManager(t, e, w.space, w.manager)
	tag := w.manager.rule(w.space, "Tag new pages", map[string]any{"trigger": map[string]any{"kind": "page.published"},
		"actions": []map[string]any{{"type": "add_label", "label": "new"}}})
	note := second.rule(w.space, "Tell the owner", onComment(map[string]any{"type": "notify", "to": "owner", "text": "hi"}))
	instance := w.admin.instanceRule("Tag everywhere", onComment(map[string]any{"type": "add_label", "label": "x"}))
	path := "/api/v1/spaces/" + w.space + "/rules"
	only := func(params url.Values, want ...string) {
		t.Helper()
		got := idsOf(get(w.manager, path, params)["rules"], "id")
		if len(got) != len(want) {
			t.Fatalf("%v found %v, want %v", params, got, want)
		}
		for _, id := range want {
			if !contains(got, id) {
				t.Fatalf("%v found %v, want %v", params, got, want)
			}
		}
	}
	only(url.Values{"q": {"TAG"}}, tag, instance)
	only(url.Values{"owner": {second.id}}, note)
	only(url.Values{"action": {"notify"}}, note)
	only(url.Values{"trigger": {"page.published"}}, tag)
	only(url.Values{"place": {"space"}}, tag, note)
	only(url.Values{"place": {"instance"}}, instance)
	only(url.Values{"q": {"nothing like it"}})
	for _, bad := range []string{"owner=x", "place=elsewhere", "sort=cost"} {
		w.manager.want(400, "GET", path+"?"+bad, nil)
	}
}

func TestTheAdministrationListNamesWhereEachRuleActs(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	w.manager.grant(w.space, "user", w.admin.id, permissions.TemplateSpaceAdmin)
	inSpace := w.manager.rule(w.space, "In a space", onComment(map[string]any{"type": "add_label", "label": "x"}))
	instance := w.admin.instanceRule("Everywhere", onComment(map[string]any{"type": "add_label", "label": "x"}))
	other := e.user("other@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	otherSpace, _ := other.space("OTH")
	other.rule(otherSpace, "Not mine to manage", onComment(map[string]any{"type": "add_label", "label": "x"}))

	rules := get(w.admin, "/api/v1/admin/rules", nil)["rules"].([]any)
	if len(rules) != 2 {
		t.Fatalf("the administration listed %v", idsOf(rules, "name"))
	}
	for _, r := range rules {
		rule := r.(map[string]any)
		switch rule["id"] {
		case inSpace:
			if rule["space"].(map[string]any)["key"] != "AUT" {
				t.Fatalf("the space of a rule is not named: %v", rule)
			}
		case instance:
			if rule["space"] != nil {
				t.Fatalf("an instance rule names a space: %v", rule)
			}
		default:
			t.Fatalf("an unexpected rule: %v", rule)
		}
	}
	only := idsOf(get(w.admin, "/api/v1/admin/rules", url.Values{"place": {"instance"}})["rules"], "id")
	if len(only) != 1 || only[0] != instance {
		t.Fatalf("place=instance found %v", only)
	}
	here := idsOf(get(w.admin, "/api/v1/admin/rules", url.Values{"place": {w.space}})["rules"], "id")
	if len(here) != 2 {
		t.Fatalf("place=space found %v", here)
	}
}

// The number stands beside the limit that pauses a rule, and a press never pauses one (spec 121, D209).
func TestTheBusiestHourOfARuleLeavesOutThePresses(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := w.manager.rule(w.space, "Both ways", onComment(map[string]any{"type": "add_label", "label": "x"}))
	pressed := w.manager.rule(w.space, "By hand", addsLabel())
	e.logRun(runRow{rule: rule, state: "done"})
	for range 3 {
		e.logRun(runRow{rule: rule, state: "done", trigger: "manual"})
	}
	e.logRun(runRow{rule: pressed, state: "done", trigger: "manual"})

	out := get(w.manager, "/api/v1/spaces/"+w.space+"/automation/usage", url.Values{
		"from": {e.scalar("SELECT (now() - interval '7 days')::date::text")}, "to": {e.scalar("SELECT now()::date::text")}})
	if out["runs"].(float64) != 5 {
		t.Fatalf("the presses are missing from the total: %v", out)
	}
	want := map[string][2]float64{rule: {4, 1}, pressed: {1, 0}}
	for _, r := range out["rules"].([]any) {
		used := r.(map[string]any)
		id := used["id"].(string)
		if got := [2]float64{used["runs"].(float64), used["peak_hour"].(float64)}; got != want[id] {
			t.Errorf("%s: runs and busiest hour %v, want %v", used["name"], got, want[id])
		}
		delete(want, id)
	}
	if len(want) != 0 {
		t.Errorf("rules missing from the ranking: %v", want)
	}
}

func TestTheUsageCountsTheStepsThatRanOfTheRulesTheViewerManages(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	other := e.user("other@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	otherSpace, _ := other.space("OTH")
	busy := w.manager.rule(w.space, "Busy", onComment(map[string]any{"type": "add_label", "label": "x"}))
	quiet := w.manager.rule(w.space, "Quiet", onComment(map[string]any{"type": "add_label", "label": "x"}))
	theirs := other.rule(otherSpace, "Theirs", onComment(map[string]any{"type": "add_label", "label": "x"}))
	two := `[{"key":"0","action":"add_label","state":"done"},{"key":"1","action":"notify","state":"done"},{"key":"2","action":"notify","state":"skipped"}]`
	e.logRun(runRow{rule: busy, state: "done", steps: two})
	e.logRun(runRow{rule: busy, state: "done", steps: two, ageHours: 1})
	e.logRun(runRow{rule: theirs, state: "done", steps: two})
	e.logRun(runRow{rule: quiet, state: "done", steps: two, ageHours: 24 * 20})

	out := get(w.manager, "/api/v1/spaces/"+w.space+"/automation/usage", url.Values{
		"from": {e.scalar("SELECT (now() - interval '7 days')::date::text")}, "to": {e.scalar("SELECT now()::date::text")}})
	if out["steps"].(float64) != 4 || out["runs"].(float64) != 2 {
		t.Fatalf("totals %v", out)
	}
	ranked := out["rules"].([]any)
	if len(ranked) != 1 || ranked[0].(map[string]any)["id"] != busy {
		t.Fatalf("ranking %v", ranked)
	}
	if ranked[0].(map[string]any)["peak_hour"].(float64) < 1 || out["limit"].(float64) < 1 {
		t.Fatalf("the busiest hour and the limit are missing: %v", out)
	}
	if out["computed_at"] == "" || out["kept_from"] == "" {
		t.Fatalf("the answer does not say when it was worked out: %v", out)
	}
	w.manager.want(400, "GET", "/api/v1/spaces/"+w.space+"/automation/usage?from=x", nil)
}
