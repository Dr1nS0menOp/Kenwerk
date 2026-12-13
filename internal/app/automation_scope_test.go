// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// What the Automation screen reads must stay inside what the reader may see: the run log and the
// usage figures for a credential limited to some spaces, the pages a log names, the list of rules
// and the people it names, and the rules that are imported (spec 121, wave AU3).

func stepNaming(index int, page string) string {
	return fmt.Sprintf(`{"key":"%d:%s","action":"add_label","state":"done","page_id":%q}`, index, page, page)
}

func TestNoIdOfAPageSurvivesInTheRunLogPastTheOnesItAsksTheTitlesOf(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := w.manager.rule(w.space, "Many pages", onComment(map[string]any{"type": "add_label", "label": "x"}))
	var named []string
	for range 3 {
		var steps []string
		for i := range 200 {
			page := uuid.NewString()
			named = append(named, page)
			steps = append(steps, stepNaming(i, page))
		}
		e.logRun(runRow{rule: rule, state: "done", steps: "[" + strings.Join(steps, ",") + "]"})
	}
	body := w.manager.want(200, "GET", "/api/v1/spaces/"+w.space+"/runs", nil)
	leaked := 0
	for _, page := range named {
		if strings.Contains(body, page) {
			leaked++
		}
	}
	if leaked != 0 {
		t.Fatalf("the log let out the ids of %d of %d pages that it did not check", leaked, len(named))
	}
}

// limitedWorld is an administrator who reads the runs of two spaces and of the instance, and a
// credential of theirs that is limited to the first space.
type limitedWorld struct {
	service *automation.Service
	caller  identity.Caller
	limited context.Context
	// outside is the space the credential may not read.
	outside uuid.UUID
	// runs holds the id of each run, by what it is.
	runs map[string]string
	// readable are the runs the limited credential may read.
	readable []string
}

func newLimitedWorld(t *testing.T) limitedWorld {
	t.Helper()
	e := newEnv(t)
	admin := e.user("limited@example.com", identity.PermUseProduct, identity.PermCreateSpace, identity.PermAdministrator)
	inside, _ := admin.space("INS")
	outside, _ := admin.space("OUT")
	pageIn := admin.page(inside, nil, "Inside page", "x")
	pageOut := admin.page(outside, nil, "Outside page", "x")
	tag := onComment(map[string]any{"type": "add_label", "label": "x"})
	instance := admin.instanceRule("Everywhere", tag)
	ruleIn := admin.rule(inside, "Inside rule", tag)
	ruleOut := admin.rule(outside, "Outside rule", tag)
	me := uuid.MustParse(admin.id)
	return limitedWorld{
		service: e.app.Automation(),
		caller:  identity.Caller{UserID: me},
		limited: permissions.WithCredentialSpaces(context.Background(), me, []uuid.UUID{uuid.MustParse(inside)}),
		outside: uuid.MustParse(outside),
		runs: map[string]string{
			"instance rule on a page inside":  e.logRun(runRow{rule: instance, state: "done", page: pageIn}),
			"instance rule on a page outside": e.logRun(runRow{rule: instance, state: "done", page: pageOut}),
			"instance rule on no page":        e.logRun(runRow{rule: instance, state: "done"}),
			"rule inside naming a page outside": e.logRun(runRow{rule: ruleIn, state: "done", page: pageIn,
				steps: "[" + stepNaming(0, pageOut) + "]"}),
			"rule outside": e.logRun(runRow{rule: ruleOut, state: "done", page: pageOut}),
		},
		readable: []string{"instance rule on a page inside", "rule inside naming a page outside"},
	}
}

// The administration's list is shut to a limited token at the door, so this asks the service itself:
// the list must hold back the rules of the instance, which lie in no space of the credential, and
// keep the rules of the spaces it has.
func TestTheAdministrationsListOfRulesHoldsNoRuleOfTheInstanceForACredentialLimitedToSpaces(t *testing.T) {
	w := newLimitedWorld(t)
	namesIn := func(ctx context.Context) []string {
		list, err := w.service.List(ctx, w.caller, nil, automation.RuleFilter{})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, rule := range list.Rules {
			names = append(names, rule.Name)
		}
		slices.Sort(names)
		return names
	}
	if all := namesIn(context.Background()); !slices.Equal(all, []string{"Everywhere", "Inside rule", "Outside rule"}) {
		t.Fatalf("without a limit the administration lists %v", all)
	}
	if kept := namesIn(w.limited); !slices.Equal(kept, []string{"Inside rule"}) {
		t.Errorf("a credential limited to one space lists %v, want only the rule of that space", kept)
	}
}

func TestACredentialLimitedToSpacesReadsNoRunOfAnotherSpace(t *testing.T) {
	w := newLimitedWorld(t)
	everything, err := w.service.RunLog(context.Background(), w.caller, automation.RunQuery{})
	if err != nil || len(everything.Runs) != len(w.runs) {
		t.Fatalf("without a limit the administration reads %d of %d runs: %v", len(everything.Runs), len(w.runs), err)
	}
	kept, err := w.service.RunLog(w.limited, w.caller, automation.RunQuery{})
	if err != nil {
		t.Fatal(err)
	}
	read := map[string]bool{}
	for _, run := range kept.Runs {
		read[run.ID.String()] = true
	}
	for what, id := range w.runs {
		if wanted := slices.Contains(w.readable, what); read[id] != wanted {
			t.Errorf("a credential limited to one space read %q: %v, want %v", what, read[id], wanted)
		}
	}
	if kept.Total != len(w.readable) {
		t.Errorf("the count of a limited credential is %d, want %d", kept.Total, len(w.readable))
	}
}

func TestALimitedCredentialIsToldNoPageOutsideItsSpacesAndNoLogOfAnotherSpace(t *testing.T) {
	w := newLimitedWorld(t)
	kept, err := w.service.RunLog(w.limited, w.caller, automation.RunQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range kept.Runs {
		for _, step := range run.Steps {
			if step.PageID != nil || step.PageTitle != nil || !step.PageHidden {
				t.Errorf("a page outside the limit was named in a step: %+v", step)
			}
		}
	}
	if _, err := w.service.RunLog(w.limited, w.caller, automation.RunQuery{SpaceID: &w.outside}); err == nil {
		t.Error("a credential limited to one space read the log of another")
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	usage, err := w.service.Usage(w.limited, w.caller, automation.UsageQuery{From: today, To: today})
	if err != nil || usage.Runs != len(w.readable) {
		t.Errorf("the usage of a limited credential counts %d runs, want %d: %v", usage.Runs, len(w.readable), err)
	}
}

func TestARunFromBeforeTheNumbersBeganIsListedWithoutOne(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := w.manager.rule(w.space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	old := e.logRun(runRow{rule: rule, state: "done", ageHours: 5})
	numbered := e.logRun(runRow{rule: rule, state: "done"})
	e.sql(`UPDATE automation_runs SET number = NULL WHERE id = $1`, old)
	log := get(w.manager, "/api/v1/spaces/"+w.space+"/runs", nil)
	rows := log["runs"].([]any)
	if len(rows) != 2 || rows[0].(map[string]any)["id"] != numbered || rows[1].(map[string]any)["number"] != nil {
		t.Fatalf("the log of a numbered and an unnumbered run is %v", rows)
	}
	if rows[0].(map[string]any)["number"] == nil {
		t.Fatalf("the numbered run lost its number: %v", rows[0])
	}
}

func TestRunsThatShareAMomentAreTurnedThroughOnceEach(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := w.manager.rule(w.space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	for range 120 {
		e.logRun(runRow{rule: rule, state: "done"})
	}
	e.sql(`UPDATE automation_runs SET created_at = '2026-12-01 10:00:00+00' WHERE rule_id = $1`, rule)
	seen, pages := turnThroughTheLog(t, w.manager, "/api/v1/spaces/"+w.space+"/runs", 120)
	if len(seen) != 120 || pages != 3 {
		t.Fatalf("%d runs over %d pages", len(seen), pages)
	}
}

func TestACursorOfAnotherLogHoldsNothingOfIt(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	other, _ := w.manager.space("BEE")
	mine := w.manager.rule(w.space, "Mine", onComment(map[string]any{"type": "add_label", "label": "x"}))
	theirs := w.manager.rule(other, "Theirs", onComment(map[string]any{"type": "add_label", "label": "x"}))
	for i := range 60 {
		e.logRun(runRow{rule: mine, state: "done", ageHours: i})
		e.logRun(runRow{rule: theirs, state: "done", ageHours: i})
	}
	first := get(w.manager, "/api/v1/spaces/"+w.space+"/runs", nil)
	cursor, _ := first["next"].(string)
	if cursor == "" {
		t.Fatal("the first page gave no cursor")
	}
	page := get(w.manager, "/api/v1/spaces/"+other+"/runs", url.Values{"cursor": {cursor}})
	rules := idsOf(page["runs"], "rule_id")
	if len(rules) == 0 {
		t.Fatal("the cursor of another log led to no run of this one")
	}
	for _, rule := range rules {
		if rule != theirs {
			t.Fatalf("a cursor of one log let a run of another through: %v", rules)
		}
	}
}

func TestTheListOfASpaceNamesTheOwnerOfAnInstanceRuleOnlyToWhoMaySeeThem(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	everywhere := w.admin.instanceRule("Everywhere", onComment(map[string]any{"type": "add_label", "label": "x"}))
	path := "/api/v1/spaces/" + w.space + "/rules"
	row := func() map[string]any { return rulesByID(get(w.manager, path, nil)["rules"])[everywhere] }

	hidden := row()
	if hidden == nil || hidden["owner_id"] != uuid.Nil.String() || hidden["owner_name"] != "" {
		t.Fatalf("a space manager who may not see the administrator was told who owns the rule: %v", hidden)
	}
	// Sharing a space makes the person visible, as it does everywhere else.
	w.manager.grant(w.space, "user", w.admin.id, permissions.TemplateViewer)
	if shown := row(); shown["owner_id"] != w.admin.id || shown["owner_name"] == "" {
		t.Fatalf("a space manager who may see the administrator was not told who owns the rule: %v", shown)
	}
}

func TestAnInstanceRuleThatNamesTheSpaceActsThereAndOneThatNamesOthersDoesNot(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	other, _ := w.manager.space("BEE")
	chosen := func(name string, spaces ...string) string {
		return w.admin.instanceRule(name, map[string]any{"trigger": map[string]any{"kind": "page.commented"},
			"spaces": spaces, "actions": []map[string]any{{"type": "add_label", "label": "x"}}})
	}
	here := chosen("Here", w.space)
	both := chosen("Both", other, w.space)
	elsewhere := chosen("Elsewhere", other)
	everywhere := chosen("Everywhere")
	got := idsOf(get(w.manager, "/api/v1/spaces/"+w.space+"/rules", nil)["rules"], "id")
	slices.Sort(got)
	want := []string{here, both, everywhere}
	slices.Sort(want)
	if !slices.Equal(got, want) || contains(got, elsewhere) {
		t.Fatalf("the list holds %v, want %v", got, want)
	}
}

// seedSortingRules makes three rules whose columns run in six different orders: name, owner,
// trigger, place, changed and last run. Bravo is the one that is off.
func seedSortingRules(e *env, admin *user) {
	type seed struct{ name, owner, space, trigger string }
	ids := map[string]string{}
	for _, m := range []seed{
		{"Alpha", "cleo", "MMM", "page.edited"},
		{"Bravo", "amy", "AAA", "page.published"},
		{"Charlie", "bob", "ZZZ", "page.commented"},
	} {
		owner := e.user(m.owner+"@example.com", identity.PermUseProduct, identity.PermCreateSpace)
		space, _ := owner.space(m.space)
		owner.grant(space, "user", admin.id, permissions.TemplateSpaceAdmin)
		made := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", ruleBody(m.name, m.name != "Bravo", map[string]any{
			"trigger": map[string]any{"kind": m.trigger}, "actions": []map[string]any{{"type": "add_label", "label": "x"}}}))
		ids[m.name] = made["id"].(string)
	}
	e.sql(`UPDATE automation_rules SET updated_at = now() - interval '3 hours' WHERE id = $1`, ids["Alpha"])
	e.sql(`UPDATE automation_rules SET updated_at = now() - interval '2 hours' WHERE id = $1`, ids["Charlie"])
	e.sql(`UPDATE automation_rules SET updated_at = now() - interval '1 hours' WHERE id = $1`, ids["Bravo"])
	e.logRun(runRow{rule: ids["Alpha"], state: "done", ageHours: 1})
	e.logRun(runRow{rule: ids["Bravo"], state: "done", ageHours: 5})
}

func TestTheListSortsByEveryColumnAndTheColumnsGiveDifferentOrders(t *testing.T) {
	e := newEnv(t)
	admin := e.user("sorting-admin@example.com", identity.PermUseProduct, identity.PermAdministrator)
	seedSortingRules(e, admin)

	order := func(sort string) string {
		params := url.Values{}
		if sort != "" {
			params.Set("sort", sort)
		}
		return strings.Join(idsOf(get(admin, "/api/v1/admin/rules", params)["rules"], "name"), ",")
	}
	for column, want := range map[string][2]string{
		"name":     {"Alpha,Bravo,Charlie", "Charlie,Bravo,Alpha"},
		"owner":    {"Bravo,Charlie,Alpha", "Alpha,Charlie,Bravo"},
		"trigger":  {"Charlie,Alpha,Bravo", "Bravo,Alpha,Charlie"},
		"place":    {"Bravo,Alpha,Charlie", "Charlie,Alpha,Bravo"},
		"changed":  {"Alpha,Charlie,Bravo", "Bravo,Charlie,Alpha"},
		"last_run": {"Charlie,Bravo,Alpha", "Alpha,Bravo,Charlie"},
		// Two rules are on and tie, so they come by name.
		"on": {"Bravo,Alpha,Charlie", "Alpha,Charlie,Bravo"},
		// No rule has a label yet, so every rule ties.
		"labels": {"Alpha,Bravo,Charlie", "Alpha,Bravo,Charlie"},
	} {
		if got := order(column); got != want[0] {
			t.Errorf("by %s: %s, want %s", column, got, want[0])
		}
		if got := order("-" + column); got != want[1] {
			t.Errorf("by %s reversed: %s, want %s", column, got, want[1])
		}
	}
	if got := order(""); got != "Alpha,Bravo,Charlie" {
		t.Errorf("the default is not A to Z: %s", got)
	}
}

func TestTheListCapsWhatMatchesAndSaysSoWithoutHidingARuleThatWasAskedFor(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	e.sql(`INSERT INTO automation_rules (id, space_id, name, enabled, definition, trigger, owner_id, account_id)
		SELECT gen_random_uuid(), $1, 'Filler ' || lpad(n::text, 4, '0'), false,
			'{"trigger":{"kind":"page.commented"},"actions":[{"type":"add_label","label":"x"}]}', 'page.commented', $2, $2
		FROM generate_series(1, 501) n`, w.space, w.manager.id)
	needle := w.manager.ok("POST", "/api/v1/spaces/"+w.space+"/rules",
		ruleBody("Needle", false, onComment(map[string]any{"type": "add_label", "label": "x"})))["id"].(string)
	path := "/api/v1/spaces/" + w.space + "/rules"

	all := get(w.manager, path, nil)
	if got := len(all["rules"].([]any)); got != 500 || all["truncated"] != true {
		t.Fatalf("the list holds %d rules and truncated is %v, want 500 and true", got, all["truncated"])
	}
	// The needle sorts after every filler, so it lies past the cap; asking for it must still find it.
	found := get(w.manager, path, url.Values{"q": {"needle"}})
	if ids := idsOf(found["rules"], "id"); len(ids) != 1 || ids[0] != needle || found["truncated"] != false {
		t.Fatalf("a rule asked for by name was lost behind the cap: %v truncated %v", ids, found["truncated"])
	}
	if few := get(w.manager, path, url.Values{"q": {"filler 0001"}}); few["truncated"] != false {
		t.Fatalf("a short answer says it was cut: %v", few["truncated"])
	}
}

func TestTheListOfRulesCostsTheSameQueriesWhateverTheRules(t *testing.T) {
	e := newEnv(t)
	owner := e.user("many-rules@example.com", identity.PermUseProduct, identity.PermCreateSpace, identity.PermAdministrator)
	space, _ := owner.space("MNY")
	group := owner.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Readers"})["id"].(string)
	robot, err := e.app.Identity().CreateServiceAccount(context.Background(), identity.SystemCaller("test"), "Robot")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/spaces/" + space + "/rules"
	addFourKindsOfRule(owner, space, group, robot.ID.String(), 0, 1)
	few := queriesOf(t, e, owner, path)
	addFourKindsOfRule(owner, space, group, robot.ID.String(), 1, 9)
	many := queriesOf(t, e, owner, path)
	if many != few {
		t.Fatalf("the list costs %d queries for 4 rules and %d for 40: it grows with the rules", few, many)
	}
	rows := rulesByID(get(owner, path, nil)["rules"])
	if refused, gone := countProblems(rows, "host_not_allowed"), countProblems(rows, "group_gone"); refused != 10 || gone != 0 {
		t.Fatalf("%d rules show a refused host, want 10; %d show a missing group, want 0", refused, gone)
	}
	if held := countHeld(rows); held != 40 {
		t.Fatalf("%d rules are held by the viewer, want 40", held)
	}
	// A group that is gone shows on each rule that names it.
	e.sql(`DELETE FROM groups WHERE id = $1`, group)
	if gone := countProblems(rulesByID(get(owner, path, nil)["rules"]), "group_gone"); gone != 20 {
		t.Fatalf("%d rules show a missing group, want 20", gone)
	}
	// Without the right to lend a service account, the viewer holds no rule that acts as one.
	e.sql("DELETE FROM global_grants WHERE subject_type = 'user' AND subject_id = $1 AND permission = $2", owner.id, identity.PermAdministrator)
	if held := countHeld(rulesByID(get(owner, path, nil)["rules"])); held != 30 {
		t.Fatalf("%d rules are held by a viewer who may not lend an account, want 30", held)
	}
}

// addFourKindsOfRule adds, for each number from first, four rules that the list checks things for:
// one with a webhook, one that notifies a group, one that restricts to a group, and one held by
// a service account.
func addFourKindsOfRule(owner *user, space, group, account string, first, count int) {
	for i := first; i < first+count; i++ {
		for _, action := range []map[string]any{
			{"type": "webhook", "address": fmt.Sprintf("https://hooks%d.example.org/path", i)},
			{"type": "notify", "to": "group", "target_id": group, "text": "hello"},
			{"type": "restrict", "restricted": "view", "target_id": group},
			{"type": "add_label", "label": "held by a robot"},
		} {
			body := ruleBody(fmt.Sprintf("Rule %s %03d", action["type"], i), false, onComment(action))
			if action["type"] == "add_label" {
				body["account_id"] = account
			}
			owner.ok("POST", "/api/v1/spaces/"+space+"/rules", body)
		}
	}
}

// countProblems counts the rows of a list of rules that show a problem with this code.
func countProblems(rows map[string]map[string]any, code string) int {
	found := 0
	for _, row := range rows {
		for _, problem := range row["problems"].([]any) {
			if problem.(map[string]any)["code"] == code {
				found++
			}
		}
	}
	return found
}

// countHeld counts the rows of a list of rules that the viewer holds.
func countHeld(rows map[string]map[string]any) int {
	held := 0
	for _, row := range rows {
		if row["you_hold"] == true {
			held++
		}
	}
	return held
}

func importBody(rules ...map[string]any) map[string]any {
	return map[string]any{"rules": rules}
}

func importedRule(name string) map[string]any {
	return map[string]any{"name": name, "definition": onComment(map[string]any{"type": "add_label", "label": "x"})}
}

func TestAnImportAddsEveryRuleOrNone(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	path := "/api/v1/spaces/" + w.space + "/rules/import"
	broken := map[string]any{"name": "Without a trigger", "definition": map[string]any{
		"trigger": map[string]any{}, "actions": []map[string]any{{"type": "add_label", "label": "x"}}}}
	out := w.manager.want(400, "POST", path, importBody(importedRule("One"), importedRule("Two"), broken))
	if !strings.Contains(out, "Rule 3 (Without a trigger)") {
		t.Fatalf("the refusal does not name the rule that failed: %s", out)
	}
	if got := e.count("SELECT count(*) FROM automation_rules WHERE space_id = $1", w.space); got != 0 {
		t.Fatalf("a list with one bad rule added %d rules", got)
	}
	// Spaces may be chosen only by a rule of the instance, which a space's import may not make.
	spaced := importedRule("Spaced")
	spaced["definition"] = map[string]any{"trigger": map[string]any{"kind": "page.commented"}, "spaces": []string{w.space},
		"actions": []map[string]any{{"type": "add_label", "label": "x"}}}
	w.manager.want(400, "POST", path, importBody(importedRule("One"), spaced))
	if got := e.count("SELECT count(*) FROM automation_rules WHERE space_id = $1", w.space); got != 0 {
		t.Fatalf("a refused list added %d rules", got)
	}
}

func TestAnImportMakesRulesThatAreOffAndActAsWhoImportedThem(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	path := "/api/v1/spaces/" + w.space + "/rules/import"
	loud := importedRule("Two")
	loud["enabled"], loud["account_id"] = true, w.admin.id
	made := w.manager.ok("POST", path, importBody(importedRule("One"), loud))["rules"].([]any)
	if len(made) != 2 {
		t.Fatalf("%d rules were made, want 2", len(made))
	}
	for _, r := range made {
		rule := r.(map[string]any)
		if rule["enabled"] != false || rule["owner_id"] != w.manager.id || rule["account_id"] != w.manager.id {
			t.Fatalf("an imported rule is %v", rule)
		}
	}
	if got := e.auditActions("rule.created"); got != 2 {
		t.Fatalf("%d rules were recorded as made, want 2", got)
	}
}

func TestOnlyWhoManageRulesImportThemAndASizeIsEnforced(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	space := "/api/v1/spaces/" + w.space + "/rules/import"
	w.reader.want(403, "POST", space, importBody(importedRule("One")))
	w.manager.want(403, "POST", "/api/v1/admin/rules/import", importBody(importedRule("One")))
	w.manager.want(400, "POST", space, importBody())
	many := make([]map[string]any, 0, 101)
	for i := range 101 {
		many = append(many, importedRule(fmt.Sprintf("Rule %d", i)))
	}
	w.manager.want(400, "POST", space, importBody(many...))
	w.manager.want(400, "POST", space, "not json")
	made := w.admin.ok("POST", "/api/v1/admin/rules/import", importBody(importedRule("Everywhere")))["rules"].([]any)
	if len(made) != 1 || made[0].(map[string]any)["space_id"] != nil {
		t.Fatalf("the administration imported %v", made)
	}
}
