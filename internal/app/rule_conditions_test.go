// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/search"
)

// Spec 121, wave AU6: the conditions that compare values, look at a page, a person or a query in
// the search syntax.

func queryCondition(text string) map[string]any {
	return map[string]any{"kind": "query", "language": "search", "value": text}
}

func comparison(first, how, second string) map[string]any {
	return map[string]any{"kind": "compare", "first": first, "compare": how, "second": second}
}

// withConditions puts conditions on a rule that labels a page when it is commented.
func withConditions(conditions map[string]any) map[string]any {
	definition := onComment(labelStep("matched"))
	definition["conditions"] = conditions
	return definition
}

// reportsOf counts the runs of a rule that ended with a report.
func reportsOf(e *env, rule, report string) int {
	return e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND report = $2", rule, report)
}

func testOutcome(u *user, rule, page string) any {
	return u.ok("POST", "/api/v1/rules/"+rule+"/test", map[string]any{"page_id": page})["outcome"]
}

func TestAQueryConditionHoldsForThePagesTheSearchFinds(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "By query", withConditions(queryCondition("label:wanted")))
	reader.comment(page, "hello")
	e.settle()
	if hasLabel(owner, page, "matched") || reportsOf(e, id, "conditions_not_met") != 1 {
		t.Fatal("a page the query does not find was acted on")
	}
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "wanted"})
	reader.comment(page, "again")
	e.settle()
	if !hasLabel(owner, page, "matched") {
		t.Fatal("a page the query finds was not acted on")
	}
	words := owner.rule(space, "By words", withConditions(queryCondition(`plan AND NOT nothing`)))
	if got := testOutcome(owner, words, page); got != "would_run" {
		t.Fatalf("a query of words says %v", got)
	}
	other := owner.rule(space, "By other words", withConditions(queryCondition(`"no such phrase"`)))
	if got := testOutcome(owner, other, page); got != "conditions_not_met" {
		t.Fatalf("a query that finds nothing says %v", got)
	}
}

func TestAQueryFindsAnArchivedPageToo(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "wanted"})
	id := owner.rule(space, "By query", withConditions(queryCondition("label:wanted")))
	owner.ok("POST", "/api/v1/pages/"+page+"/archive", map[string]any{})
	// Whether a page is archived is a question for a condition of its own, not for the query.
	if got := testOutcome(owner, id, page); got != "would_run" {
		t.Fatalf("a query about an archived page says %v", got)
	}
}

func TestAQueryTheBoxWouldChangeIsAProblemAndNeverAFallback(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	owner.want(400, "POST", "/api/v1/spaces/"+space+"/rules", ruleBody("Broken", true, withConditions(queryCondition("plan label:"))))
	made := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", ruleBody("Broken", false, withConditions(queryCondition("plan label:"))))
	problems := made["problems"].([]any)
	if len(problems) != 1 {
		t.Fatalf("problems %v", problems)
	}
	got := problems[0].(map[string]any)
	if got["code"] != "query_not_understood" || got["reason"] != "empty_field" || got["at"] != float64(6) || got["where"] != "conditions" {
		t.Fatalf("the problem says %v", got)
	}
}

func TestAQueryThatNamesAnAuthorIsJudgedAsThePersonWhoTestsIt(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	// Someone who looks after automation here, may read pages and look at profiles.
	keeper := e.user("keeper@example.com", identity.PermUseProduct, identity.PermViewProfiles)
	e.sql("SELECT rbac_set_exact($1::uuid, 'user', $2::uuid, $3::text[])", space, keeper.id,
		append(append([]string{}, permissions.Templates[permissions.TemplateViewer]...), permissions.SpaceAutomation))
	id := owner.rule(space, "By author", withConditions(queryCondition("author:owner")))
	if got := testOutcome(owner, id, page); got != "author_not_allowed" {
		t.Fatalf("the holder may not look at profiles, and the test says %v", got)
	}
	if got := testOutcome(keeper, id, page); got != "would_run" {
		t.Fatalf("someone who may look at profiles finds the page: %v", got)
	}
	nobody := owner.rule(space, "By nobody", withConditions(queryCondition("author:nobody")))
	if got := testOutcome(keeper, nobody, page); got != "conditions_not_met" {
		t.Fatalf("an author who wrote nothing: %v", got)
	}
	// Not turns a no around, and never a refusal.
	denied := owner.rule(space, "Not by author", withConditions(map[string]any{"kind": "not", "items": []any{queryCondition("author:owner")}}))
	if got := testOutcome(owner, denied, page); got != "author_not_allowed" {
		t.Fatalf("not around a query that was refused says %v", got)
	}
	reader := e.user("second-reader@example.com", identity.PermUseProduct)
	owner.grant(space, "user", reader.id, permissions.TemplateViewer)
	owner.restrict(page, "view", owner.id)
	if got := testOutcome(keeper, id, page); got != "not_visible" {
		t.Fatalf("a page the person who tests may not see: %v", got)
	}
}

func TestAConditionThatCannotBeJudgedStopsTheRunAndNotDoesNotChangeThat(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	notNumber := comparison("{page.title}", "less", "5")
	plain := owner.rule(space, "Order", withConditions(notNumber))
	negated := owner.rule(space, "Not order", withConditions(map[string]any{"kind": "not", "items": []any{notNumber}}))
	reader.comment(page, "hello")
	e.settle()
	if hasLabel(owner, page, "matched") {
		t.Fatal("a rule acted on a condition it could not judge")
	}
	for _, id := range []string{plain, negated} {
		if reportsOf(e, id, "not_comparable") != 1 {
			t.Errorf("the run of %s does not say why it did nothing", id)
		}
	}
	if got := e.count("SELECT count(*) FROM automation_runs WHERE state = 'skipped'"); got != 2 {
		t.Fatalf("%d runs skipped", got)
	}
}

func TestAPersonConditionJudgesTheActorTheAuthorAndTheGroups(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	root := admin(e)
	staff := root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Staff of AU6"})["id"].(string)
	root.want(204, "PUT", "/api/v1/admin/groups/"+staff+"/members/"+reader.id, nil)
	person := func(who string, people, groups []string) map[string]any {
		return map[string]any{"kind": "person", "who": who, "people": people, "groups": groups}
	}
	ownerPages := owner.rule(space, "Author", withConditions(person("author", []string{owner.id}, nil)))
	byActor := owner.rule(space, "Actor", withConditions(person("actor", []string{reader.id}, nil)))
	byGroup := owner.rule(space, "Group", withConditions(person("actor", nil, []string{staff})))
	other := owner.rule(space, "Nobody", withConditions(person("owner", []string{reader.id}, nil)))
	reader.comment(page, "hello")
	e.settle()
	for id, wantRun := range map[string]bool{ownerPages: true, byActor: true, byGroup: true, other: false} {
		ran := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND state = 'done'", id) == 1
		if ran != wantRun {
			t.Errorf("rule %s ran %v", id, ran)
		}
	}
	// The one who comments is the actor; the owner who comments is not in the group.
	owner.comment(page, "me")
	e.settle()
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND state = 'done'", byActor); got != 1 {
		t.Fatalf("the actor condition held for %d comments", got)
	}
}

func TestAnActorCannotBeJudgedWhenNoPersonCausedTheRun(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	person := map[string]any{"kind": "person", "who": "actor", "people": []string{owner.id}}
	// A schedule gives no page and no person, so a rule with it needs a For each step to judge a page.
	step := forEachStep(map[string]any{"kind": "inactive", "months": 12}, labelStep("old"))
	step["when"] = person
	owner.want(400, "POST", "/api/v1/spaces/"+space+"/rules", ruleBody("Actor of a schedule", true, weekly(step)))
	made := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", ruleBody("Actor of a schedule", false, weekly(step)))
	if got := made["problems"].([]any); len(got) != 1 || got[0].(map[string]any)["code"] != "person_needs_actor" {
		t.Fatalf("problems %v", got)
	}
	// By hand, someone runs it: the one who started it is the actor.
	manual := owner.rule(space, "By hand", map[string]any{"trigger": map[string]any{"kind": "manual"}, "conditions": person,
		"actions": []map[string]any{labelStep("by-hand")}})
	if got := testOutcome(owner, manual, page); got != "would_run" {
		t.Fatalf("the one who tests is the actor: %v", got)
	}
	if got := owner.ok("POST", "/api/v1/rules/"+manual+"/test", map[string]any{"page_id": page})["warnings"].([]any); len(got) != 0 {
		t.Fatalf("a manual run is started by the one who tests, and the test warns: %v", got)
	}
	// No event happened in a test of a rule on an event, so the test stands in for the one who caused it.
	onEvent := owner.rule(space, "On a comment", withConditions(person))
	got := owner.ok("POST", "/api/v1/rules/"+onEvent+"/test", map[string]any{"page_id": page})
	if got["outcome"] != "would_run" || len(got["warnings"].([]any)) != 1 || got["warnings"].([]any)[0] != "actor_is_tester" {
		t.Fatalf("a test of a rule on an event says %v", got)
	}
}

func TestAPageConditionAndACompareConditionDecideARun(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "handbook"})
	rows := func(criteria ...map[string]any) map[string]any {
		return map[string]any{"kind": "page", "criteria": criteria}
	}
	cases := []struct {
		name       string
		conditions map[string]any
		want       string
	}{
		{"title and label", rows(map[string]any{"field": "title", "compare": "starts_with", "value": "pla"}, map[string]any{"field": "label", "value": "Handbook"}), "would_run"},
		{"a label the page lacks", rows(map[string]any{"field": "label", "value": "secret"}), "conditions_not_met"},
		{"no label of a kind", rows(map[string]any{"field": "label", "compare": "not_matches_pattern", "value": "hand.*"}), "conditions_not_met"},
		{"created today", rows(map[string]any{"field": "created", "compare": "greater_or_equal", "value": "2020-01-01"}), "would_run"},
		{"an author who is one of", rows(map[string]any{"field": "author", "people": []string{owner.id}}), "would_run"},
		{"an owner who is none of", rows(map[string]any{"field": "owner", "compare": "not_equals", "people": []string{owner.id}}), "conditions_not_met"},
		{"not archived", rows(map[string]any{"field": "archived", "value": "no"}), "would_run"},
		{"a title as a pattern", comparison("{page.title}", "matches_pattern", "pl.n"), "would_run"},
		{"a pattern that needs the whole title", comparison("{page.title}", "matches_pattern", "pl"), "conditions_not_met"},
		{"the author by name", comparison("{page.author}", "contains", "owner"), "would_run"},
		{"a title filled into a pattern", comparison("Plan or other", "has_pattern", "^{page.title} or"), "would_run"},
	}
	for _, c := range cases {
		id := owner.rule(space, c.name, withConditions(c.conditions))
		if got := testOutcome(owner, id, page); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	reader.comment(page, "hello")
	e.settle()
	if got := e.count("SELECT count(*) FROM automation_runs WHERE state = 'done'"); got != 7 {
		t.Fatalf("%d runs went through their conditions", got)
	}
}

func TestARuleOfTheNewConditionsWaitsWhileAnOlderReleaseRuns(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	formatOne := owner.rule(space, "Plain", onComment(labelStep("x")))
	e.sql(`INSERT INTO nodes (id, role, version, max_migration, last_seen_at) VALUES (gen_random_uuid(), 'all', 'older', 57, now())`)
	for name, condition := range map[string]map[string]any{
		"compare": comparison("a", "equals", "a"), "query": queryCondition("label:x"),
		"page":   {"kind": "page", "criteria": []map[string]any{{"field": "title", "value": "x"}}},
		"person": {"kind": "person", "who": "owner", "people": []string{owner.id}},
	} {
		body := ruleBody(name, false, withConditions(condition))
		if code := errorCode(t, owner.want(409, "POST", "/api/v1/spaces/"+space+"/rules", body)); code != "older_release_running" {
			t.Errorf("a new rule with a %s condition got %s", name, code)
		}
		if code := errorCode(t, owner.want(409, "PUT", "/api/v1/rules/"+formatOne, body)); code != "older_release_running" {
			t.Errorf("a change to a %s condition got %s", name, code)
		}
	}
	// Conditions the older release knows save as before.
	owner.ok("PUT", "/api/v1/rules/"+formatOne, ruleBody("Plain", false, withConditions(map[string]any{"kind": "has_label", "value": "x"})))
}

func TestAForEachPassesOverAPageItCannotJudgeAndSaysSoOnce(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	for i := range 3 {
		owner.page(space, nil, "Old "+strconv.Itoa(i), "x")
	}
	e.sql("UPDATE pages SET updated_at = now() - interval '2 years' WHERE space_id = $1", space)
	step := forEachStep(map[string]any{"kind": "inactive", "months": 12, "with_parents": true}, labelStep("seen"))
	step["when"] = comparison("{page.title}", "greater", "5")
	id := owner.rule(space, "Not numbers", weekly(step))
	runNow(t, e, id)
	if hasLabel(owner, page, "seen") {
		t.Fatal("a page that cannot be judged was acted on")
	}
	if got := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND steps::text LIKE '%.unjudged%' AND steps::text LIKE '%not_comparable%'", id); got != 1 {
		t.Fatalf("%d runs say a page was passed over", got)
	}
	if got := e.count("SELECT count(*) FROM automation_runs, jsonb_array_elements(steps) s WHERE rule_id = $1 AND s->>'key' LIKE '%.unjudged'", id); got != 1 {
		t.Fatalf("the report of passed-over pages is %d lines, not one", got)
	}
}

// What the conditions of AU6 add to judging one page in a For each step: the groups of the people a
// person condition tests are one statement, a query is one search, and the rest is read from the
// page the account already read.
func TestTheConditionsOfAU6StayWithinTheirQueryBudget(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	for i := range 10 {
		page := owner.page(space, nil, "Old "+strconv.Itoa(i), "x")
		owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "kept"})
	}
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "kept"})
	staff := admin(e).ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Staff of AU6 load"})["id"].(string)
	// Every rule marks the same pages, so what differs is the judging of them.
	judge := func(name string, conditions map[string]any) int64 {
		e.sql("UPDATE pages SET updated_at = now() - interval '2 years' WHERE space_id = $1", space)
		step := forEachStep(map[string]any{"kind": "inactive", "months": 12, "with_parents": true}, labelStep(name))
		step["when"] = conditions
		used := queriesOfOneRun(t, e, owner.rule(space, name, weekly(step)))
		if got := e.count("SELECT count(*) FROM page_labels WHERE label = $1", name); got < 11 {
			t.Fatalf("%s marked only %d pages", name, got)
		}
		return used
	}
	base := judge("base", map[string]any{"kind": "has_label", "value": "kept"})
	free := judge("free", map[string]any{"kind": "all", "items": []any{
		comparison("{page.title}", "not_equals", "nothing"),
		map[string]any{"kind": "page", "criteria": []map[string]any{{"field": "label", "value": "kept"}, {"field": "archived", "value": "no"}}},
		map[string]any{"kind": "person", "who": "owner", "people": []string{owner.id}},
	}})
	grouped := judge("grouped", map[string]any{"kind": "not", "items": []any{map[string]any{"kind": "person", "who": "owner", "groups": []string{staff}}}})
	asked := judge("asked", queryCondition("label:kept"))
	twice := judge("twice", map[string]any{"kind": "all", "items": []any{queryCondition("label:kept"), queryCondition("label:kept")}})
	t.Logf("queries of one run over 11 pages: has_label %d, conditions on the page %d, a group %d, a query %d, the same query twice %d", base, free, grouped, asked, twice)
	if free > base+runOverheadQueries {
		t.Fatalf("conditions that read what the page gave cost %d queries more than %d", free-base, base)
	}
	if grouped > base+runOverheadQueries+pagesJudged*groupQueriesPerPage {
		t.Fatalf("a group condition cost %d queries more than %d", grouped-base, base)
	}
	if asked > base+pagesJudged*queriesPerQuery+queriesOncePerRun {
		t.Fatalf("a query condition cost %d queries more than %d", asked-base, base)
	}
	// A query that stands twice in a tree is asked once for each page.
	if twice > asked+queriesOncePerRun {
		t.Fatalf("the same query twice cost %d queries more than once, %d", twice-asked, asked)
	}
}

const (
	// pagesJudged is the pages of the set in the test above, and the allowance is one query more.
	pagesJudged = 12
	// runOverheadQueries is what a run with people or groups in its conditions spends once, to
	// check that they still exist, whatever the number of pages.
	runOverheadQueries = 100
	// groupQueriesPerPage is the groups of the people of the page, read in one statement.
	groupQueriesPerPage = 1
	// queriesPerQuery is what asking one query about one page costs: the transaction that sets the
	// time limit of the search, the search and its end.
	queriesPerQuery = 4
	// queriesOncePerRun is what a run asks once whatever the pages: the right to look at profiles.
	queriesOncePerRun = 4
)

func (e *env) matches(user string, q search.MatchQuery) (bool, error) {
	e.t.Helper()
	id := uuid.MustParse(user)
	return e.app.Search().Matches(context.Background(), id, q)
}

// What Matches answers, for the page and the person it is asked about (spec 121, PLT-069): the
// rule of permissions is the person's, never the system's.
func TestAQueryConditionSeesOnlyWhatItsAccountSees(t *testing.T) {
	e := newEnv(t)
	owner, reader, _, page := ruleTeam(t, e)
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "wanted"})
	e.settle()
	pageID := uuid.MustParse(page)
	ask := func(user *user, text string) (bool, error) {
		return e.matches(user.id, search.MatchQuery{Text: text, PageID: pageID, IncludeArchived: true})
	}
	for _, u := range []*user{owner, reader} {
		if found, err := ask(u, "label:wanted"); err != nil || !found {
			t.Fatalf("%s sees the page and the query finds it: %v, %v", u.id, found, err)
		}
	}
	// A restriction leaves the page to the owner: for the reader the query finds nothing, as the box would.
	owner.restrict(page, "view", owner.id)
	if found, err := ask(reader, "label:wanted"); err != nil || found {
		t.Fatalf("the reader may not see the page, and the query found it: %v, %v", found, err)
	}
	if found, err := ask(owner, "label:wanted"); err != nil || !found {
		t.Fatalf("the owner still sees it: %v, %v", found, err)
	}
}

func TestAQueryFindsAPageByItsLabelsAndWordsAsTheBoxDoes(t *testing.T) {
	e := newEnv(t)
	owner, _, _, page := ruleTeam(t, e)
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "wanted"})
	e.settle()
	ask := func(text string) bool {
		found, err := e.matches(owner.id, search.MatchQuery{Text: text, PageID: uuid.MustParse(page), IncludeArchived: true})
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		return found
	}
	if ask("label:other") {
		t.Fatal("a label the page does not have")
	}
	if !ask("plan AND NOT nothing") {
		t.Fatal("the word plan, without the word nothing")
	}
	if ask("plan AND NOT x") {
		t.Fatal("the word plan, without the word x, which the page holds")
	}
}

func TestAQueryJudgesOnlyThePageItIsAskedAbout(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "wanted"})
	pageID := uuid.MustParse(page)
	// Only the one page that is named is judged, never another that the query would find.
	other := owner.page(space, nil, "Other", "x")
	owner.ok("POST", "/api/v1/pages/"+other+"/labels", map[string]any{"label": "wanted"})
	e.settle()
	found, err := e.matches(owner.id, search.MatchQuery{Text: "label:wanted", PageID: uuid.MustParse(other)})
	if err != nil || !found {
		t.Fatalf("the other page has the label too: found %v, error %v", found, err)
	}
	found, err = e.matches(owner.id, search.MatchQuery{Text: "title:other", PageID: pageID})
	if err != nil || found {
		t.Fatalf("a query that finds another page found this one: found %v, error %v", found, err)
	}
}

func TestAnArchivedPageIsFoundOnlyWhenTheQueryIsToldToCountIt(t *testing.T) {
	e := newEnv(t)
	owner, _, _, page := ruleTeam(t, e)
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "wanted"})
	owner.ok("POST", "/api/v1/pages/"+page+"/archive", map[string]any{})
	e.settle()
	ask := func(archived bool) bool {
		found, err := e.matches(owner.id, search.MatchQuery{Text: "label:wanted", PageID: uuid.MustParse(page), IncludeArchived: archived})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	if ask(false) || !ask(true) {
		t.Fatal("the archived page is found unless the query leaves archived pages out")
	}
}

func TestAQueryTheBoxWouldChangeIsRefusedWithItsPlaceAndNamesNobodyWithoutTheRight(t *testing.T) {
	e := newEnv(t)
	owner, _, _, page := ruleTeam(t, e)
	ask := func(q search.MatchQuery) error {
		q.PageID = uuid.MustParse(page)
		_, err := e.matches(owner.id, q)
		return err
	}
	var syntax *search.SyntaxError
	if err := ask(search.MatchQuery{Text: "plan label:"}); !errors.As(err, &syntax) || syntax.Reason != search.ReasonEmptyField || syntax.At != 6 {
		t.Fatalf("a query with a field that has no term: %v", err)
	}
	if err := ask(search.MatchQuery{Text: "author:owner"}); !errors.Is(err, search.ErrCannotNamePeople) {
		t.Fatalf("author: without the right to look at profiles: %v", err)
	}
	if err := ask(search.MatchQuery{Text: "author:owner", MayNamePeople: true}); err != nil {
		t.Fatalf("author: with the right: %v", err)
	}
}

func TestWhenOneRuleStartsAnotherTheActorIsTheAccountOfTheFirst(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	// The first rule labels a commented page. The second is told by that label, and holds
	// only when the person who caused it is the first rule's account, never the commenter.
	owner.rule(space, "First", onComment(labelStep("first")))
	second := onLabelled(labelStep("second"))
	second["conditions"] = map[string]any{"kind": "person", "who": "actor", "people": []string{owner.id}}
	owner.rule(space, "Second", second)
	reader.comment(page, "hello")
	e.settle()
	if !hasLabel(owner, page, "first") {
		t.Fatal("the first rule did not run")
	}
	if !hasLabel(owner, page, "second") {
		t.Fatal("the actor of the second rule was not the account of the first")
	}
}

func onLabelled(actions ...map[string]any) map[string]any {
	return map[string]any{"trigger": map[string]any{"kind": "page.labelled"}, "actions": actions}
}

func TestAQueryOfATestRunBySomeoneElseIsAskedAsThem(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	keeper := e.user("keeper-asks@example.com", identity.PermUseProduct)
	e.sql("SELECT rbac_set_exact($1::uuid, 'user', $2::uuid, $3::text[])", space, keeper.id,
		append(append([]string{}, permissions.Templates[permissions.TemplateViewer]...), permissions.SpaceAutomation))
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "wanted"})
	e.settle()
	id := keeper.rule(space, "Wanted", withConditions(queryCondition("label:wanted")))
	// Only the owner may see the page now, and the rule belongs to someone who may not. A test by
	// the owner reads the page as them, and so must its search: asked as the account of the rule,
	// it would find nothing.
	owner.restrict(page, "view", owner.id)
	if got := testOutcome(keeper, id, page); got != "not_visible" {
		t.Fatalf("the account of the rule may not see the page: %v", got)
	}
	if got := testOutcome(owner, id, page); got != "would_run" {
		t.Fatalf("the person who tests sees the page, and so does their search: %v", got)
	}
}

func TestATestStandsInThePersonWhoTestsAsTheActor(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	byOwner := owner.rule(space, "By the owner", withConditions(map[string]any{"kind": "person", "who": "actor", "people": []string{owner.id}}))
	byReader := owner.rule(space, "By the reader", withConditions(map[string]any{"kind": "person", "who": "actor", "people": []string{reader.id}}))
	if got := testOutcome(owner, byOwner, page); got != "would_run" {
		t.Fatalf("the person who tests is the actor, and the actor is the owner: %v", got)
	}
	if got := testOutcome(owner, byReader, page); got != "conditions_not_met" {
		t.Fatalf("the person who tests is not the reader: %v", got)
	}
	warnings, _ := owner.ok("POST", "/api/v1/rules/"+byOwner+"/test", map[string]any{"page_id": page})["warnings"].([]any)
	if !slices.Contains(warnings, any("actor_is_tester")) {
		t.Fatalf("the test does not say it stood in for the actor: %v", warnings)
	}
}

func TestARuleStartedByHandActsForThePersonWhoStartedIt(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	definition := map[string]any{
		"trigger":    map[string]any{"kind": "manual"},
		"conditions": map[string]any{"kind": "person", "who": "actor", "people": []string{reader.id}},
		"actions":    []map[string]any{{"type": "add_label", "label": "by-hand"}},
	}
	id := owner.rule(space, "By hand", definition)
	owner.want(202, "POST", "/api/v1/rules/"+id+"/run", map[string]any{"page_id": page})
	e.settle()
	if hasLabel(owner, page, "by-hand") {
		t.Fatal("the owner started the rule, and the condition asks for the reader")
	}
	reader.want(202, "POST", "/api/v1/rules/"+id+"/run", map[string]any{"page_id": page})
	e.settle()
	if !hasLabel(owner, page, "by-hand") {
		t.Fatal("the reader started the rule, and the condition asks for the reader")
	}
}
