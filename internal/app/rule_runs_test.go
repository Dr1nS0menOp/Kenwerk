// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// The Runs tab of a rule (spec 121, wave AU2): the runs of one rule, one run with its steps, and the
// pages of one step; who may read them and what each of them is told of a page.

func runsPath(rule string, more ...string) string {
	return "/api/v1/rules/" + rule + "/runs" + strings.Join(more, "")
}

func tagRule(w automationWorld, name string) string {
	return w.manager.rule(w.space, name, onComment(map[string]any{"type": "add_label", "label": "x"}))
}

func TestOnlyWhoManageARuleReadItsRuns(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := tagRule(w, "Mine")
	oneStep := `[{"key":"0","action":"add_label","state":"done"}]`
	run := e.logRun(runRow{rule: rule, state: "done", steps: oneStep})
	instance := w.admin.instanceRule("Everywhere", onComment(map[string]any{"type": "add_label", "label": "x"}))
	instanceRun := e.logRun(runRow{rule: instance, state: "done", steps: oneStep})

	for _, path := range []string{runsPath(rule), runsPath(rule, "/", run), runsPath(rule, "/", run, "/steps/0/pages")} {
		w.reader.want(403, "GET", path, nil)
		w.manager.want(200, "GET", path, nil)
	}
	// A rule of the instance is read by an administrator, not by the manager of a space.
	for _, path := range []string{runsPath(instance), runsPath(instance, "/", instanceRun), runsPath(instance, "/", instanceRun, "/steps/0/pages")} {
		w.manager.want(403, "GET", path, nil)
		w.admin.want(200, "GET", path, nil)
	}
	w.manager.want(404, "GET", runsPath(uuid.NewString()), nil)
}

func TestARunIsNotFoundUnderTheAddressOfAnotherRule(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	mine, other := tagRule(w, "Mine"), tagRule(w, "Other")
	theirs := e.logRun(runRow{rule: other, state: "done", steps: `[{"key":"0","action":"add_label","state":"done"}]`})
	w.manager.want(404, "GET", runsPath(mine, "/", theirs), nil)
	w.manager.want(404, "GET", runsPath(mine, "/", theirs, "/steps/0/pages"), nil)
	w.manager.want(404, "GET", runsPath(mine, "/", uuid.NewString()), nil)
	w.manager.want(200, "GET", runsPath(other, "/", theirs), nil)
}

func TestTheCursorOfAnotherRulesLogOnlyTurnsThroughThisRulesRuns(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	mine, other := tagRule(w, "Mine"), tagRule(w, "Other")
	for i := range 3 {
		e.logRun(runRow{rule: mine, state: "done", ageHours: 500 + i})
	}
	for i := range 60 {
		e.logRun(runRow{rule: other, state: "done", ageHours: 10 + i})
	}
	cursor := get(w.manager, runsPath(other), nil)["next"].(string)
	if cursor == "" {
		t.Fatal("the other rule's log has no second page")
	}
	out := get(w.manager, runsPath(mine), url.Values{"cursor": {cursor}})
	ids := idsOf(out["runs"], "rule_id")
	if len(ids) != 3 {
		t.Fatalf("the cursor of another rule hid or added runs: %v", ids)
	}
	for _, id := range ids {
		if id != mine {
			t.Fatalf("the cursor of another rule's log reached the runs of %s", id)
		}
	}
	w.manager.want(400, "GET", runsPath(mine, "?cursor=garbage"), nil)
}

func TestARulesRunsAreFilteredByStatusAndPeriodAndTurnedFiftyAtATime(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := tagRule(w, "Mine")
	for i := range 120 {
		e.logRun(runRow{rule: rule, state: "done", ageHours: i})
	}
	failed := e.logRun(runRow{rule: rule, state: "failed", report: "forbidden", ageHours: 2})
	old := e.logRun(runRow{rule: rule, state: "done", ageHours: 24 * 40})
	e.logRun(runRow{rule: tagRule(w, "Other"), state: "failed", report: "forbidden"})

	seen, pages := turnThroughTheLog(t, w.manager, runsPath(rule), 122)
	if len(seen) != 122 || pages != 3 {
		t.Fatalf("%d runs over %d pages", len(seen), pages)
	}
	only := func(params url.Values, want string) {
		t.Helper()
		out := get(w.manager, runsPath(rule), params)
		if ids := idsOf(out["runs"], "id"); len(ids) != 1 || ids[0] != want || out["total"].(float64) != 1 {
			t.Fatalf("%v found %v of %v, want %s", params, ids, out["total"], want)
		}
	}
	only(url.Values{"status": {"failed"}}, failed)
	only(url.Values{"until": {e.scalar("SELECT (now() - interval '30 days')::date::text")}}, old)
	w.manager.want(400, "GET", runsPath(rule, "?status=nonsense"), nil)
	w.manager.want(400, "GET", runsPath(rule, "?since=yesterday"), nil)
}

func TestARunsPageIsNamedOnlyAsTheViewerMaySeeIt(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	second := secondManager(t, e, w.space, w.manager)
	secret := w.manager.page(w.space, nil, "Salary review", "x")
	w.manager.restrict(secret, "view", w.manager.id)
	rule := tagRule(w, "Tag")
	steps := fmt.Sprintf(`[{"key":"0","action":"add_label","state":"done"},{"key":"1:%s","action":"add_label","state":"done","page_id":%q}]`, secret, secret)
	run := e.logRun(runRow{rule: rule, state: "done", page: secret, steps: steps})

	paths := []string{runsPath(rule), runsPath(rule, "/", run), runsPath(rule, "/", run, "/steps/1/pages")}
	for _, path := range paths {
		seen := second.want(200, "GET", path, nil)
		if strings.Contains(seen, "Salary review") || strings.Contains(seen, secret) {
			t.Fatalf("%s named a page the viewer may not see: %s", path, seen)
		}
	}
	if one := get(second, runsPath(rule, "/", run), nil); one["page_hidden"] != true {
		t.Fatalf("the run does not say that its page is hidden: %v", one)
	}
	if got := get(second, runsPath(rule, "/", run, "/steps/1/pages"), nil)["pages"].([]any)[0].(map[string]any); got["page_hidden"] != true {
		t.Fatalf("the page of the step is not said to be hidden: %v", got)
	}
	// Whoever may see the page is told its name, in the run and in its step.
	own := get(w.manager, runsPath(rule, "/", run), nil)
	if own["page_title"] != "Salary review" || own["page_id"] != secret {
		t.Fatalf("the manager was not told the page: %v", own)
	}
	if got := get(w.manager, runsPath(rule, "/", run, "/steps/1/pages"), nil)["pages"].([]any)[0].(map[string]any); got["page_title"] != "Salary review" {
		t.Fatalf("the manager was not told the page of the step: %v", got)
	}
}

func TestAnOpenRunTellsEachStepWithCountsAndNoPage(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := tagRule(w, "Tag")
	one, two, three := w.manager.page(w.space, nil, "One", "x"), w.manager.page(w.space, nil, "Two", "x"), w.manager.page(w.space, nil, "Three", "x")
	line := func(key, action, state, note, page string) string {
		return fmt.Sprintf(`{"key":%q,"action":%q,"state":%q,"note":%q,"page_id":%q}`, key, action, state, note, page)
	}
	steps := "[" + strings.Join([]string{
		`{"key":"0","action":"find_pages","state":"done","note":"3 found"}`,
		line("1:"+one, "archive", "done", "", one),
		line("1:"+two, "archive", "skipped", "account_may_not", two),
		line("1:"+three, "archive", "done", "", three),
		line("2.0:"+one, "add_label", "done", "", one),
	}, ",") + "]"
	run := e.logRun(runRow{rule: rule, state: "done", steps: steps})

	out := w.manager.want(200, "GET", runsPath(rule, "/", run), nil)
	for _, page := range []string{one, two, three} {
		if strings.Contains(out, page) {
			t.Fatalf("a step of a run names the id of a page: %s", out)
		}
	}
	got := get(w.manager, runsPath(rule, "/", run), nil)["steps"].([]any)
	type line3 struct {
		place, state string
		count, pages float64
	}
	var told []line3
	for _, s := range got {
		m := s.(map[string]any)
		pages, _ := m["pages"].(float64)
		told = append(told, line3{m["place"].(string), m["state"].(string), m["count"].(float64), pages})
	}
	want := []line3{{"0", "done", 1, 0}, {"1", "done", 2, 2}, {"1", "skipped", 1, 1}, {"2.0", "done", 1, 1}}
	if fmt.Sprint(told) != fmt.Sprint(want) {
		t.Fatalf("steps told %v, want %v", told, want)
	}
}

func TestThePagesOfOneStepComeFiftyAtATimeInTheOrderTheyWereDone(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := tagRule(w, "Tag")
	var lines []string
	for i := range 60 {
		page := w.manager.page(w.space, nil, fmt.Sprintf("Sweep %02d", i), "x")
		lines = append(lines, fmt.Sprintf(`{"key":"1:%s","action":"archive","state":"done","page_id":%q}`, page, page))
	}
	run := e.logRun(runRow{rule: rule, state: "done", steps: "[" + strings.Join(lines, ",") + "]"})

	path := runsPath(rule, "/", run, "/steps/1/pages")
	first := get(w.manager, path, nil)
	rows := first["pages"].([]any)
	if len(rows) != 50 || first["total"].(float64) != 60 || first["next"] == "" {
		t.Fatalf("first page: %d rows, total %v, next %q", len(rows), first["total"], first["next"])
	}
	second := get(w.manager, path, url.Values{"cursor": {first["next"].(string)}})
	rest := second["pages"].([]any)
	if len(rest) != 10 || second["next"] != "" {
		t.Fatalf("second page: %d rows, next %q", len(rest), second["next"])
	}
	for i, row := range append(rows, rest...) {
		if title := row.(map[string]any)["page_title"]; title != fmt.Sprintf("Sweep %02d", i) {
			t.Fatalf("row %d is %v", i, title)
		}
	}
}

func TestAStepWithExactlyFiftyPagesHasNoNextAndOtherStepsAreToldApart(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := tagRule(w, "Tag")
	var lines []string
	for i := range 50 {
		page := w.manager.page(w.space, nil, fmt.Sprintf("Sweep %02d", i), "x")
		lines = append(lines, fmt.Sprintf(`{"key":"2:%s","action":"add_label","state":"done","page_id":%q}`, page, page))
	}
	lines = append(lines, `{"key":"3","action":"notify","state":"done"}`)
	run := e.logRun(runRow{rule: rule, state: "done", steps: "[" + strings.Join(lines, ",") + "]"})

	path := runsPath(rule, "/", run, "/steps/2/pages")
	exactly := get(w.manager, path, nil)
	if len(exactly["pages"].([]any)) != 50 || exactly["total"].(float64) != 50 || exactly["next"] != "" {
		t.Fatalf("a step with exactly fifty pages: %v", exactly)
	}
	// A step without pages has an empty list, and a step the run never had is not found.
	if none := get(w.manager, runsPath(rule, "/", run, "/steps/3/pages"), nil); len(none["pages"].([]any)) != 0 {
		t.Fatalf("a step without a page lists pages: %v", none)
	}
	w.manager.want(404, "GET", runsPath(rule, "/", run, "/steps/7/pages"), nil)
	w.manager.want(400, "GET", runsPath(rule, "/", run, "/steps/one/pages"), nil)
	w.manager.want(400, "GET", path+"?cursor=-3", nil)
	w.manager.want(400, "GET", path+"?cursor=abc", nil)
}

func TestTheStepsOfAnArmAreToldByTheirPlaceInIt(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := tagRule(w, "Tag")
	page := w.manager.page(w.space, nil, "Arm", "x")
	steps := fmt.Sprintf(`[{"key":"3.1:%[1]s","action":"archive","state":"done","page_id":%[1]q},
		{"key":"3.limit","action":"for_each","state":"skipped","note":"limit_of_actions"}]`, page)
	run := e.logRun(runRow{rule: rule, state: "done", steps: steps})
	pages := get(w.manager, runsPath(rule, "/", run, "/steps/3.1/pages"), nil)["pages"].([]any)
	if len(pages) != 1 || pages[0].(map[string]any)["page_title"] != "Arm" {
		t.Fatalf("pages of step 3.1: %v", pages)
	}
	places := []string{}
	for _, s := range get(w.manager, runsPath(rule, "/", run), nil)["steps"].([]any) {
		places = append(places, s.(map[string]any)["place"].(string))
	}
	if fmt.Sprint(places) != "[3 3.1]" {
		t.Fatalf("places %v", places)
	}
}

func TestARuleWithoutRunsHasAnEmptyLog(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	out := get(w.manager, runsPath(tagRule(w, "Quiet")), nil)
	if rows, ok := out["runs"].([]any); !ok || len(rows) != 0 || out["total"].(float64) != 0 {
		t.Fatalf("an empty log reads %v", out)
	}
}
