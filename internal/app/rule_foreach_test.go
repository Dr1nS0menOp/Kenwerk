// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pages"
)

// Spec 121, wave AU4: the For each step, its sets, and the format of a rule.

func weekly(actions ...map[string]any) map[string]any {
	return map[string]any{"trigger": map[string]any{"kind": "schedule", "every": "weekly", "at": "09:00"}, "actions": actions}
}

func forEachStep(set map[string]any, steps ...map[string]any) map[string]any {
	return map[string]any{"type": "for_each", "set": set, "steps": steps}
}

func labelStep(label string) map[string]any {
	return map[string]any{"type": "add_label", "label": label}
}

// runNow runs a rule on a schedule at once, as the worker does when its moment came.
func runNow(t *testing.T, e *env, id string) {
	t.Helper()
	e.sql("UPDATE automation_rules SET next_run_at = now() - interval '1 minute' WHERE id = $1", id)
	if err := e.app.Automation().RunSchedules(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.settle()
}

// ageing makes a page look unchanged for two years.
func ageing(e *env, pages ...string) {
	for _, page := range pages {
		e.sql("UPDATE pages SET updated_at = now() - interval '2 years' WHERE id = $1", page)
	}
}

func hasLabel(u *user, page, label string) bool {
	for _, l := range labelsOf(u, page) {
		if l == label {
			return true
		}
	}
	return false
}

func TestASetListsOnlyWhatTheAccountMaySee(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	hidden := owner.page(space, nil, "Hidden", "x")
	owner.restrict(hidden, "view", owner.id)
	ageing(e, page, hidden)
	id := second.rule(space, "Mark old pages", weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))))
	runNow(t, e, id)
	if !hasLabel(owner, page, "old") {
		t.Fatal("the page the account sees was not marked")
	}
	if hasLabel(owner, hidden, "old") {
		t.Fatal("a For each step reached a page its account may not see")
	}
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND steps::text LIKE '%"+hidden+"%'", id); got != 0 {
		t.Fatal("the log of the run names a page its account may not see")
	}
}

// foundNote is what the test run of a rule says its first step found.
func foundNote(u *user, id string) any {
	return u.ok("POST", "/api/v1/rules/"+id+"/test", map[string]any{})["steps"].([]any)[0].(map[string]any)["note"]
}

func TestAnInactiveSetLeavesOutPagesWithChildrenUnlessAsked(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	owner.page(space, page, "Child", "x")
	e.sql("UPDATE pages SET updated_at = now() - interval '2 years' WHERE space_id = $1", space)
	// Of the home page, Plan and Child, only Plan has a child.
	without := owner.rule(space, "Without", weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))))
	with := owner.rule(space, "With", weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12, "with_parents": true}, labelStep("old"))))
	if got := foundNote(owner, without); got != "2 found" {
		t.Fatalf("without parents: %v", got)
	}
	if got := foundNote(owner, with); got != "3 found" {
		t.Fatalf("with parents: %v", got)
	}
}

func TestALinkSetFollowsTheLinkItsWay(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	target := owner.page(space, nil, "Target", "x")
	source := owner.page(space, nil, "Source", "x")
	e.sql("INSERT INTO page_links (source_id, target_id) VALUES ($1, $2), ($3, $1)", page, target, source)
	for related, want := range map[string]string{"links_to": target, "linked_from": source} {
		label := "via-" + related
		id := owner.rule(space, related, onComment(forEachStep(map[string]any{"kind": "related", "related": related}, labelStep(label))))
		reader.comment(page, "hello "+related)
		e.settle()
		owner.ok("DELETE", "/api/v1/rules/"+id, nil)
		for _, p := range []string{page, target, source} {
			if hasLabel(owner, p, label) != (p == want) {
				t.Fatalf("%s: page %s has %v", related, p, labelsOf(owner, p))
			}
		}
	}
}

func TestASetHoldsAtMostAHundredPages(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	// 110 copies of a page, made in one statement rather than through 110 requests.
	e.sql(`INSERT INTO pages SELECT (jsonb_populate_record(NULL::pages, to_jsonb(p) ||
		jsonb_build_object('id', gen_random_uuid(), 'title', p.title || ' ' || g))).*
		FROM pages p, generate_series(1, 110) g WHERE p.id = $1`, page)
	e.sql("UPDATE pages SET updated_at = now() - interval '2 years' WHERE space_id = $1", space)
	// The copies have no versions, so no step could act on them: the listing is what is tested.
	found, err := e.app.Pages().PagesForRule(context.Background(), identity.Caller{UserID: uuid.MustParse(owner.id)},
		pages.RuleQuery{SpaceID: ptr(uuid.MustParse(space)), InactiveMonths: 12, WithParents: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 100 {
		t.Fatalf("a set of over 100 pages listed %d", len(found))
	}
}

func ptr[T any](v T) *T { return &v }

func TestSomeoneElsesTestRunListsTheSetAsThem(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	owner.restrict(page, "view", owner.id)
	ageing(e, page)
	id := owner.rule(space, "Mark old pages", weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))))
	found := func(u *user) any {
		return u.ok("POST", "/api/v1/rules/"+id+"/test", map[string]any{})["steps"].([]any)[0].(map[string]any)["note"]
	}
	if got := found(owner); got != "1 found" {
		t.Fatalf("the holder's test found %v", got)
	}
	if got := found(second); got != "0 found" {
		t.Fatalf("someone else's test found %v", got)
	}
	if hasLabel(owner, page, "old") {
		t.Fatal("a test run changed a page")
	}
}

func TestASetOfAnInstanceRuleStaysInItsSpaces(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	other, _ := owner.space("OTH")
	elsewhere := owner.page(other, nil, "Elsewhere", "x")
	ageing(e, page, elsewhere)
	id := instanceRule(owner, "Mark old pages", []string{space},
		weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))))
	runNow(t, e, id)
	if !hasLabel(owner, page, "old") || hasLabel(owner, elsewhere, "old") {
		t.Fatalf("in the space %v, elsewhere %v", labelsOf(owner, page), labelsOf(owner, elsewhere))
	}
}

func TestTheConditionsOfAForEachJudgeEachPage(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	other := owner.page(space, nil, "Other", "x")
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "keep"})
	ageing(e, page, other)
	step := forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))
	step["when"] = map[string]any{"kind": "not", "items": []any{map[string]any{"kind": "has_label", "value": "keep"}}}
	runNow(t, e, owner.rule(space, "Mark old pages", weekly(step)))
	if hasLabel(owner, page, "old") || !hasLabel(owner, other, "old") {
		t.Fatalf("kept page %v, other page %v", labelsOf(owner, page), labelsOf(owner, other))
	}
}

func TestARefusalOnOnePageSkipsOnlyThatPage(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	locked := owner.page(space, nil, "Locked", "x")
	second := secondManager(t, e, space, owner)
	// The account sees the page but may not change it.
	owner.restrict(locked, "edit", owner.id)
	ageing(e, page, locked)
	id := second.rule(space, "Mark old pages", weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))))
	runNow(t, e, id)
	if !hasLabel(owner, page, "old") || hasLabel(owner, locked, "old") {
		t.Fatalf("open page %v, locked page %v", labelsOf(owner, page), labelsOf(owner, locked))
	}
	run := second.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)[0].(map[string]any)
	if run["state"] != "done" {
		t.Fatalf("one refused page failed the run: %v", run)
	}
	if got := e.count(`SELECT count(*) FROM automation_runs r, jsonb_array_elements(r.steps) s
		WHERE r.rule_id = $1 AND s->>'note' = 'account_may_not' AND s->>'state' = 'skipped'`, id); got != 1 {
		t.Fatalf("%d steps say the account may not", got)
	}
}

func TestAForEachStopsAtFiftyActionsAcrossItsRounds(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	for i := range 30 {
		ageing(e, owner.page(space, nil, "Old "+strconv.Itoa(i), "x"))
	}
	id := owner.rule(space, "Two labels each", weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12},
		labelStep("old"), labelStep("check"))))
	runNow(t, e, id)
	if got := e.count("SELECT count(*) FROM page_labels WHERE label IN ('old', 'check')"); got != 50 {
		t.Fatalf("%d labels added, want the 50 actions of a run", got)
	}
	if got := e.count(`SELECT count(*) FROM automation_runs r, jsonb_array_elements(r.steps) s
		WHERE r.rule_id = $1 AND s->>'note' = 'limit_of_actions'`, id); got != 1 {
		t.Fatalf("%d notes of the limit, want one", got)
	}
}

func TestARunTriedAgainRepeatsNoStepOfAForEach(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	ageing(e, page)
	id := owner.rule(space, "Comment old pages", weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12},
		map[string]any{"type": "add_comment", "text": "Still right?"})))
	runNow(t, e, id)
	// The run is put back as if the worker crashed after its steps and before it finished.
	e.sql("UPDATE automation_runs SET state = 'queued' WHERE rule_id = $1", id)
	e.sql("UPDATE jobs SET status = 'queued', started_at = NULL, finished_at = NULL WHERE kind = 'automation.run'")
	e.settle()
	if got := e.count("SELECT count(*) FROM comments WHERE page_id = $1", page); got != 1 {
		t.Fatalf("%d comments after a retry", got)
	}
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND state = 'done'", id); got != 1 {
		t.Fatalf("the retry did not finish the run: %d done", got)
	}
}

func TestARelatedSetStartsFromThePageOfTheTrigger(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	child := owner.page(space, page, "Child", "x")
	grandchild := owner.page(space, child, "Grandchild", "x")
	cases := map[string][]string{"children": {child}, "below": {child, grandchild}}
	for related, want := range cases {
		label := "under-" + related
		id := owner.rule(space, related, onComment(forEachStep(map[string]any{"kind": "related", "related": related}, labelStep(label))))
		reader.comment(page, "hello "+related)
		e.settle()
		owner.ok("DELETE", "/api/v1/rules/"+id, nil)
		marked := 0
		for _, p := range []string{page, child, grandchild} {
			if hasLabel(owner, p, label) {
				marked++
			}
		}
		for _, p := range want {
			if !hasLabel(owner, p, label) {
				t.Fatalf("%s: %s was not marked", related, p)
			}
		}
		if marked != len(want) {
			t.Fatalf("%s: %d pages marked, want %d", related, marked, len(want))
		}
	}
}

func TestPagesWithTasksListsOnlyPagesWithOpenTasks(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	done := owner.page(space, nil, "Done", "x")
	hidden := owner.page(space, nil, "Hidden", "x")
	owner.restrict(hidden, "view", owner.id)
	second := secondManager(t, e, space, owner)
	e.sql(`INSERT INTO page_tasks (id, page_id, space_id, text, done, creator_id, position) VALUES
		(gen_random_uuid(), $1, $3, 'open', false, $4, 0), (gen_random_uuid(), $2, $3, 'done', true, $4, 0),
		(gen_random_uuid(), $5, $3, 'open', false, $4, 0)`, page, done, space, owner.id, hidden)
	id := second.rule(space, "Mark", weekly(forEachStep(map[string]any{"kind": "pages_with_tasks"}, labelStep("tasks"))))
	runNow(t, e, id)
	if !hasLabel(owner, page, "tasks") || hasLabel(owner, done, "tasks") {
		t.Fatalf("open %v, done %v", labelsOf(owner, page), labelsOf(owner, done))
	}
	// The listing itself leaves the hidden page out: a step on it would be refused anyway.
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND steps::text LIKE '%"+hidden+"%'", id); got != 0 {
		t.Fatal("the set listed a page with tasks its account may not see")
	}
	if got := e.count(`SELECT count(*) FROM automation_runs r, jsonb_array_elements(r.steps) s
		WHERE r.rule_id = $1 AND s->>'note' = '1 found'`, id); got != 1 {
		t.Fatalf("%d notes say one page was found", got)
	}
}

func TestCriteriaFindWhatTheContentScreenFinds(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	other := owner.page(space, nil, "Other", "x")
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "policy"})
	ageing(e, page, other)
	set := map[string]any{"kind": "criteria", "criteria": []any{
		map[string]any{"kind": "label", "value": " Policy "},
		map[string]any{"kind": "owners", "people": []string{owner.id}},
		map[string]any{"kind": "inactive", "months": 12},
	}}
	runNow(t, e, owner.rule(space, "Mark", weekly(forEachStep(set, labelStep("found")))))
	screen := owner.ok("GET", "/api/v1/spaces/"+space+"/content?label=policy&owner_id="+owner.id+"&inactive_months=12", nil)
	rows, _ := screen["pages"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["id"] != page {
		t.Fatalf("the Content screen found %v", screen)
	}
	if !hasLabel(owner, page, "found") || hasLabel(owner, other, "found") {
		t.Fatalf("the set found %v and %v", labelsOf(owner, page), labelsOf(owner, other))
	}
}

// queriesOfOneRun counts the queries of the job that runs one rule on a schedule.
func queriesOfOneRun(t *testing.T, e *env, id string) int64 {
	t.Helper()
	ctx := context.Background()
	e.sql("UPDATE automation_rules SET next_run_at = now() - interval '1 minute' WHERE id = $1", id)
	if err := e.app.Automation().RunSchedules(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.app.DeliverEvents(ctx); err != nil {
		t.Fatal(err)
	}
	before := db.Queries(e.app.Pool())
	if _, err := e.app.Jobs().RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	used := db.Queries(e.app.Pool()) - before
	e.settle()
	return used
}

// The load budget of AU4 (spec 121): the set is one query, and each page then costs what the
// same step costs after Find pages, so a For each step is never dearer than the Find pages rule
// it replaces, and never a query per page of the space.
func TestAForEachStaysWithinItsQueryBudget(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	for i := range 10 {
		owner.page(space, nil, "Old "+strconv.Itoa(i), "x")
	}
	e.sql("UPDATE pages SET updated_at = now() - interval '2 years' WHERE space_id = $1", space)
	find := owner.rule(space, "Find", weekly(map[string]any{"type": "find_pages", "older_days": 365}, labelStep("found")))
	findUsed := queriesOfOneRun(t, e, find)
	owner.ok("DELETE", "/api/v1/rules/"+find, nil)
	// The pages changed when they were labelled; make them old again for the second rule.
	e.sql("UPDATE pages SET updated_at = now() - interval '2 years' WHERE space_id = $1", space)
	each := owner.rule(space, "Each", weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12, "with_parents": true}, labelStep("each"))))
	eachUsed := queriesOfOneRun(t, e, each)
	if got := e.count("SELECT count(*) FROM page_labels WHERE label = 'each'"); got != e.count("SELECT count(*) FROM page_labels WHERE label = 'found'") || got < 12 {
		t.Fatalf("For each marked %d pages, Find pages %d", got, e.count("SELECT count(*) FROM page_labels WHERE label = 'found'"))
	}
	if eachUsed > findUsed+forEachExtraQueries {
		t.Fatalf("a For each over the pages used %d queries, Find pages %d: more than %d over", eachUsed, findUsed, forEachExtraQueries)
	}
	// Conditions inside the step are what a For each adds: the page as the account sees it, once
	// for each page of the set, whatever the steps do.
	e.sql("UPDATE pages SET updated_at = now() - interval '2 years' WHERE space_id = $1", space)
	step := forEachStep(map[string]any{"kind": "inactive", "months": 12, "with_parents": true}, labelStep("judged"))
	step["when"] = map[string]any{"kind": "has_label", "value": "each"}
	judgedUsed := queriesOfOneRun(t, e, owner.rule(space, "Judged", weekly(step)))
	marked := int64(e.count("SELECT count(*) FROM page_labels WHERE label = 'judged'"))
	t.Logf("queries of one run over %d pages: For each %d, Find pages %d, For each with conditions %d", marked, eachUsed, findUsed, judgedUsed)
	if judgedUsed > eachUsed+marked*conditionQueriesPerPage {
		t.Fatalf("conditions over %d pages cost %d queries more, budget %d a page", marked, judgedUsed-eachUsed, conditionQueriesPerPage)
	}
}

// conditionQueriesPerPage is what judging the conditions of a For each step on one page may cost.
const conditionQueriesPerPage = 35

// forEachExtraQueries is what a For each step may cost above the same steps after Find pages:
// the note of how many it found.
const forEachExtraQueries = 5

func TestARuleOfFormatTwoWaitsWhileAnOlderReleaseRuns(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	formatOne := owner.rule(space, "Plain", onComment(labelStep("x")))
	step := forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))
	formatTwo := owner.rule(space, "Each", weekly(step))
	e.sql(`INSERT INTO nodes (id, role, version, max_migration, last_seen_at) VALUES (gen_random_uuid(), 'all', 'older', 57, now())`)
	// Switching a rule of format 2 off keeps its definition, writes nothing new and is never held.
	owner.ok("PUT", "/api/v1/rules/"+formatTwo, ruleBody("Each", false, weekly(step)))
	if code := errorCode(t, owner.want(409, "POST", "/api/v1/spaces/"+space+"/rules", ruleBody("New", false, weekly(step)))); code != "older_release_running" {
		t.Fatalf("a save of format 2 got %s", code)
	}
	if code := errorCode(t, owner.want(409, "PUT", "/api/v1/rules/"+formatOne, ruleBody("Plain", false, weekly(step)))); code != "older_release_running" {
		t.Fatalf("a change to format 2 got %s", code)
	}
	second := secondManager(t, e, space, owner)
	body := ruleBody("Plain", false, weekly(step))
	body["take_over"], body["take_over_reason"] = true, "the owner is away"
	if code := errorCode(t, second.want(409, "PUT", "/api/v1/rules/"+formatOne, body)); code != "older_release_running" {
		t.Fatalf("a take-over to format 2 got %s", code)
	}
	// A rule that stays format 1 saves as before.
	owner.ok("PUT", "/api/v1/rules/"+formatOne, ruleBody("Plain again", false, onComment(labelStep("y"))))
	e.sql("UPDATE nodes SET last_seen_at = now() - interval '2 minutes' WHERE version = 'older'")
	owner.want(201, "POST", "/api/v1/spaces/"+space+"/rules", ruleBody("New", false, weekly(step)))
}

func TestTheFormatIsWorkedOutNeverTaken(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	body := ruleBody("Plain", false, onComment(labelStep("x")))
	body["format"] = 2
	var plain map[string]any
	if err := json.Unmarshal([]byte(owner.want(201, "POST", "/api/v1/spaces/"+space+"/rules", body)), &plain); err != nil {
		t.Fatal(err)
	}
	if plain["format"] != float64(1) || e.count("SELECT format FROM automation_rules WHERE id = $1", plain["id"]) != 1 {
		t.Fatalf("a plain rule claimed format 2: %v", plain["format"])
	}
	id := owner.rule(space, "Each", weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))))
	if got := e.count("SELECT format FROM automation_rules WHERE id = $1", id); got != 2 {
		t.Fatalf("a rule with a For each step stored format %d", got)
	}
	if got := e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.created' AND payload LIKE '%"format":2%'`); got != 1 {
		t.Fatalf("%d audit entries carry format 2", got)
	}
	tooNew := ruleBody("Future", false, onComment(labelStep("x")))
	tooNew["format"] = 3
	if code := errorCode(t, owner.want(400, "POST", "/api/v1/spaces/"+space+"/rules", tooNew)); code != "format_too_new" {
		t.Fatalf("a rule of a newer format got %s", code)
	}
}

func TestTheCheckSaysWhatTheTriggerGivesAndTheFormat(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	check := func(definition map[string]any) map[string]any {
		return owner.ok("POST", "/api/v1/spaces/"+space+"/rules/check", map[string]any{"definition": definition})
	}
	got := check(weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))))
	if got["gives"] != "none" || got["format"] != float64(2) {
		t.Fatalf("a weekly For each: %v", got)
	}
	got = check(onComment(labelStep("x")))
	if got["gives"] != "page" || got["format"] != float64(1) {
		t.Fatalf("a rule on a comment: %v", got)
	}
}

func TestTheRuleFormatMigrationMayRunTwice(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	id := owner.rule(space, "Each", weekly(forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))))
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	ran := false
	for _, m := range migs {
		if m.Name != "rule_format" {
			continue
		}
		e.sql(m.SQL)
		e.sql(m.SQL)
		ran = true
	}
	if !ran {
		t.Fatal("no migration rule_format")
	}
	if got := e.count("SELECT format FROM automation_rules WHERE id = $1", id); got != 2 {
		t.Fatalf("a second run changed the format to %d", got)
	}
	if _, err := e.app.Pool().Exec(context.Background(), "UPDATE automation_rules SET format = 0 WHERE id = $1", id); err == nil {
		t.Fatal("format 0 was stored")
	}
}
