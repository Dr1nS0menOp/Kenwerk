// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"
)

// The guard for dangerous steps (spec 121, wave AU8, PLT-177 and PLT-178): a rule with a
// dangerous step goes on only for its holder, after the holder's own dry run of the very same
// steps in the last 24 hours, and with a confirmation that names them.

// archiveByHand is a rule that archives the page it is started on: dangerous.
func archiveByHand() map[string]any {
	return map[string]any{"trigger": map[string]any{"kind": "manual"}, "actions": []map[string]any{{"type": "archive"}}}
}

// deleteByHand is another dangerous rule, for a change of steps.
func deleteByHand() map[string]any {
	return map[string]any{"trigger": map[string]any{"kind": "manual"}, "actions": []map[string]any{{"type": "delete"}}}
}

// ruleOff makes a rule that is switched off, as a rule that was never tested has to be.
func (u *user) ruleOff(space, name string, definition map[string]any) string {
	u.e.t.Helper()
	return u.ok("POST", "/api/v1/spaces/"+space+"/rules", ruleBody(name, false, definition))["id"].(string)
}

// dryRun tests a rule on a page, and returns what the test said.
func (u *user) dryRun(id, page string) map[string]any {
	u.e.t.Helper()
	return u.ok("POST", "/api/v1/rules/"+id+"/test", map[string]any{"page_id": page})
}

// switchOn saves a rule as on, with a confirmation.
func (u *user) switchOn(id, name string, definition map[string]any, confirm string) (int, string) {
	u.e.t.Helper()
	body := ruleBody(name, true, definition)
	if confirm != "" {
		body["confirm_dangerous"] = confirm
	}
	return u.do("PUT", "/api/v1/rules/"+id, body)
}

// ruleOn makes a rule that is on the way the guard asks: made off, tried on a page by its
// holder, then switched on with the confirmation the try gave.
func (u *user) ruleOn(space, name string, definition map[string]any, page string) string {
	u.e.t.Helper()
	id := u.ruleOff(space, name, definition)
	hash := u.dryRun(id, page)["hash"].(string)
	if status, out := u.switchOn(id, name, definition, hash); status != http.StatusOK {
		u.e.t.Fatalf("switching on %q: %d %s", name, status, out)
	}
	return id
}

// wantRuleRefusal says that a request was refused with this code and status.
func wantRuleRefusal(t *testing.T, what string, status int, out string, wantStatus int, wantCode string) {
	t.Helper()
	if status != wantStatus || errorCode(t, out) != wantCode {
		t.Fatalf("%s: %d %s, want %d %s", what, status, out, wantStatus, wantCode)
	}
}

// enabled says whether a rule is on.
func (u *user) enabled(id string) bool {
	u.e.t.Helper()
	return u.ok("GET", "/api/v1/rules/"+id, nil)["enabled"] == true
}

func TestADangerousRuleCannotBeMadeSwitchedOn(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	status, out := owner.do("POST", "/api/v1/spaces/"+space+"/rules", ruleBody("Archive", true, archiveByHand()))
	wantRuleRefusal(t, "a new rule that archives, switched on", status, out, http.StatusConflict, "rule_needs_dry_run")
	if n := e.count("SELECT count(*) FROM automation_rules"); n != 0 {
		t.Fatalf("%d rules were stored by a refused request", n)
	}
	// Off it is made, and it says which steps are dangerous.
	id := owner.ruleOff(space, "Archive", archiveByHand())
	rule := owner.ok("GET", "/api/v1/rules/"+id, nil)
	steps, _ := rule["dangerous_steps"].([]any)
	if len(steps) != 1 || steps[0].(map[string]any)["type"] != "archive" || steps[0].(map[string]any)["where"] != "step/0" || rule["dry_run_fresh"] != false {
		t.Fatalf("the rule says %v", rule)
	}
	// The dialog asks for a page to try on only when the trigger gives one.
	if rule["gives"] != "page" {
		t.Fatalf("a rule started by hand gives %v, want page", rule["gives"])
	}
}

func TestADangerousStepInsideAForEachAsksLikeOneAtTheTop(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	ageing(e, page)
	definition := weekly(forEachStep(map[string]any{"kind": "inactive", "months": 6}, map[string]any{"type": "archive"}))
	id := owner.ruleOff(space, "Archive the old", definition)
	steps, _ := owner.ok("GET", "/api/v1/rules/"+id, nil)["dangerous_steps"].([]any)
	if len(steps) != 1 || steps[0].(map[string]any)["where"] != "step/0/step/0" {
		t.Fatalf("the archive inside the For each is named %v, want one at step/0/step/0", steps)
	}
	status, out := owner.switchOn(id, "Archive the old", definition, "anything")
	wantRuleRefusal(t, "switching on without a try", status, out, http.StatusConflict, "rule_needs_dry_run")
	tried := owner.ok("POST", "/api/v1/rules/"+id+"/test", map[string]any{})
	touches, _ := tried["touches"].([]any)
	if tried["counted"] != true || len(touches) != 1 || touches[0].(map[string]any)["where"] != "step/0/step/0" {
		t.Fatalf("the try says %v, want a counted one that names step/0/step/0", tried)
	}
	if status, out := owner.switchOn(id, "Archive the old", definition, tried["hash"].(string)); status != http.StatusOK {
		t.Fatalf("switching on after the try: %d %s", status, out)
	}
}
func TestADangerousRuleNeedsADryRunBeforeItIsSwitchedOn(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	status, out := owner.switchOn(id, "Archive", archiveByHand(), "anything")
	wantRuleRefusal(t, "switching on without a dry run", status, out, http.StatusConflict, "rule_needs_dry_run")
	if owner.enabled(id) {
		t.Fatal("the rule went on")
	}
	if !strings.Contains(out, `"type":"archive"`) {
		t.Fatalf("the refusal does not name the dangerous step: %s", out)
	}
}

func TestADryRunAloneIsNotAConfirmation(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	test := owner.dryRun(id, page)
	if test["counted"] != true || test["hash"] == "" {
		t.Fatalf("the holder's test was not counted: %v", test)
	}
	for _, confirm := range []string{"", "not the hash", strings.ToUpper(test["hash"].(string))} {
		status, out := owner.switchOn(id, "Archive", archiveByHand(), confirm)
		wantRuleRefusal(t, "switching on with confirmation "+confirm, status, out, http.StatusConflict, "rule_needs_confirmation")
	}
	if owner.enabled(id) {
		t.Fatal("the rule went on")
	}
}

func TestAConfirmedDryRunSwitchesTheRuleOnAndIsAudited(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	test := owner.dryRun(id, page)
	hash := test["hash"].(string)
	touches, _ := test["touches"].([]any)
	if len(touches) != 1 || touches[0].(map[string]any)["pages"] != float64(1) || touches[0].(map[string]any)["type"] != "archive" {
		t.Fatalf("the test says what would be touched: %v", test["touches"])
	}
	if status, out := owner.switchOn(id, "Archive", archiveByHand(), hash); status != http.StatusOK {
		t.Fatalf("switching on: %d %s", status, out)
	}
	if !owner.enabled(id) {
		t.Fatal("the rule is off")
	}
	if got := e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.dry_run' AND payload LIKE '%' || $1 || '%'`, hash); got != 1 {
		t.Fatalf("%d dry runs audited with the hash", got)
	}
	if got := e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.changed' AND payload LIKE '%confirmed_dangerous%' AND payload LIKE '%' || $1 || '%'`, hash); got != 1 {
		t.Fatalf("%d switch-ons audited as confirmed with the hash", got)
	}
	if got := e.count(`SELECT count(*) FROM audit_entries WHERE action IN ('rule.dry_run', 'rule.changed') AND payload LIKE '%Plan%'`); got != 0 {
		t.Fatal("a title of a page is in the audit of the guard")
	}
	// It runs: by hand on the page, it archives it.
	owner.want(202, "POST", "/api/v1/rules/"+id+"/run", map[string]any{"page_id": page})
	e.settle()
	if e.count("SELECT count(*) FROM pages WHERE id = $1 AND archived_at IS NOT NULL", page) != 1 {
		t.Fatal("the rule did not archive the page")
	}
}

func TestADryRunByAnotherDoesNotCount(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	test := second.dryRun(id, page)
	if test["counted"] != false {
		t.Fatalf("someone else's test was counted: %v", test)
	}
	if e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND dry_run_at IS NOT NULL", id) != 0 {
		t.Fatal("someone else's test is stored as the holder's")
	}
	if e.auditActions("rule.dry_run") != 0 {
		t.Fatal("someone else's test was audited as a dry run")
	}
	// Their hash is the same hash, and still no dry run of the holder's.
	status, out := owner.switchOn(id, "Archive", archiveByHand(), test["hash"].(string))
	wantRuleRefusal(t, "the holder switching on after another's test", status, out, http.StatusConflict, "rule_needs_dry_run")
}

func TestATestThatStoppedAtAConditionDoesNotCount(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	definition := archiveByHand()
	definition["conditions"] = map[string]any{"kind": "has_label", "value": "old"}
	id := owner.ruleOff(space, "Archive old", definition)
	test := owner.dryRun(id, page)
	if test["outcome"] != "conditions_not_met" || test["counted"] != false {
		t.Fatalf("a test that stopped at a condition: %v", test)
	}
	status, out := owner.switchOn(id, "Archive old", definition, test["hash"].(string))
	wantRuleRefusal(t, "switching on after a test that did nothing", status, out, http.StatusConflict, "rule_needs_dry_run")
}

func TestAChangeAfterTheDryRunAsksAgain(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	first := owner.dryRun(id, page)["hash"].(string)
	// The steps change before the rule goes on: the dry run was of the others.
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Archive", false, deleteByHand()))
	status, out := owner.switchOn(id, "Archive", deleteByHand(), first)
	wantRuleRefusal(t, "switching on changed steps with the old confirmation", status, out, http.StatusConflict, "rule_needs_dry_run")
	second := owner.dryRun(id, page)["hash"].(string)
	if second == first {
		t.Fatal("other steps have the same hash")
	}
	status, out = owner.switchOn(id, "Archive", deleteByHand(), first)
	wantRuleRefusal(t, "the old confirmation after a new dry run", status, out, http.StatusConflict, "rule_needs_confirmation")
	if status, out := owner.switchOn(id, "Archive", deleteByHand(), second); status != http.StatusOK {
		t.Fatalf("switching on the tested steps: %d %s", status, out)
	}
}

func TestChangingTheStepsOfADangerousRuleThatIsOnAsksAgain(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	hash := owner.dryRun(id, page)["hash"].(string)
	if status, out := owner.switchOn(id, "Archive", archiveByHand(), hash); status != http.StatusOK {
		t.Fatalf("switching on: %d %s", status, out)
	}
	// Saved with other steps and left on: the steps nobody tested must not go on.
	status, out := owner.switchOn(id, "Archive", deleteByHand(), hash)
	wantRuleRefusal(t, "changing the steps of a rule that is on", status, out, http.StatusConflict, "rule_needs_dry_run")
	// Renaming it, with the same steps, asks for nothing: it is on already.
	if status, out := owner.switchOn(id, "Archive, renamed", archiveByHand(), ""); status != http.StatusOK {
		t.Fatalf("renaming a rule that is on: %d %s", status, out)
	}
	// Switching off never asks.
	if status, out := owner.do("PUT", "/api/v1/rules/"+id, ruleBody("Archive, renamed", false, deleteByHand())); status != http.StatusOK {
		t.Fatalf("switching off: %d %s", status, out)
	}
}

func TestARuleThatWasOnBeforeTheGuardKeepsRunningAndIsNotAskedToStay(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	// A rule that went on before the guard existed.
	e.sql("UPDATE automation_rules SET enabled = true WHERE id = $1", id)
	if status, out := owner.switchOn(id, "Archive, renamed", archiveByHand(), ""); status != http.StatusOK {
		t.Fatalf("renaming a rule that was on before the guard: %d %s", status, out)
	}
	owner.want(202, "POST", "/api/v1/rules/"+id+"/run", map[string]any{"page_id": page})
	e.settle()
	if e.count("SELECT count(*) FROM pages WHERE id = $1 AND archived_at IS NOT NULL", page) != 1 {
		t.Fatal("a rule that was on stopped running")
	}
}

func TestADryRunOlderThanADayDoesNotCount(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	hash := owner.dryRun(id, page)["hash"].(string)
	e.sql("UPDATE automation_rules SET dry_run_at = now() - interval '25 hours' WHERE id = $1", id)
	status, out := owner.switchOn(id, "Archive", archiveByHand(), hash)
	wantRuleRefusal(t, "switching on with a dry run of 25 hours ago", status, out, http.StatusConflict, "rule_needs_dry_run")
	e.sql("UPDATE automation_rules SET dry_run_at = now() - interval '23 hours' WHERE id = $1", id)
	if status, out := owner.switchOn(id, "Archive", archiveByHand(), hash); status != http.StatusOK {
		t.Fatalf("switching on with a dry run of 23 hours ago: %d %s", status, out)
	}
}

func TestOnlyTheHolderSwitchesOnADangerousRule(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	hash := owner.dryRun(id, page)["hash"].(string)
	status, out := second.switchOn(id, "Archive", archiveByHand(), hash)
	wantRuleRefusal(t, "someone else switching on the holder's tested rule", status, out, http.StatusConflict, "rule_held")
	if owner.enabled(id) {
		t.Fatal("the rule went on")
	}
}

func TestATakeOverEndsTheDryRunOfThePreviousHolder(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	hash := owner.dryRun(id, page)["hash"].(string)
	second.ok("PUT", "/api/v1/rules/"+id, map[string]any{"name": "Archive", "enabled": false, "definition": archiveByHand(), "take_over": true, "take_over_reason": "the owner is away"})
	if e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND dry_run_at IS NULL AND dry_run_hash IS NULL", id) != 1 {
		t.Fatal("the dry run of the previous holder is kept")
	}
	status, out := second.switchOn(id, "Archive", archiveByHand(), hash)
	wantRuleRefusal(t, "the new holder switching on with the previous holder's hash", status, out, http.StatusConflict, "rule_needs_dry_run")
	own := second.dryRun(id, page)
	if own["counted"] != true || own["hash"] == hash {
		t.Fatalf("the new holder's own test: %v", own)
	}
	if status, out := second.switchOn(id, "Archive", archiveByHand(), own["hash"].(string)); status != http.StatusOK {
		t.Fatalf("the new holder switching on after their own test: %d %s", status, out)
	}
}

// A rule with only safe steps asks for nothing, as before.
func TestASafeRuleIsSwitchedOnAsBefore(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	id := owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	rule := owner.ok("GET", "/api/v1/rules/"+id, nil)
	if steps, _ := rule["dangerous_steps"].([]any); len(steps) != 0 || rule["enabled"] != true {
		t.Fatalf("a safe rule: %v", rule)
	}
}

// Every dangerous type of PLT-177, and a copy into another space, asks for the guard.
func TestEveryDangerousStepOfTheSpecIsGuardedByTheServer(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	other, _ := owner.space("OTH")
	group := owner.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Keepers"})["id"].(string)
	chosen := map[string]map[string]any{
		"delete":    {"type": "delete"},
		"archive":   {"type": "archive"},
		"move":      {"type": "move", "space_id": other},
		"copy":      {"type": "copy", "space_id": other},
		"restrict":  {"type": "restrict", "restricted": "view", "target_id": group},
		"set_owner": {"type": "set_owner", "target_id": owner.id},
		"email":     {"type": "email", "to": "owner", "text": "Hello"},
	}
	for name, action := range chosen {
		definition := map[string]any{"trigger": map[string]any{"kind": "manual"}, "actions": []map[string]any{action}}
		status, out := owner.do("POST", "/api/v1/spaces/"+space+"/rules", ruleBody(name, true, definition))
		wantRuleRefusal(t, name+" switched on at once", status, out, http.StatusConflict, "rule_needs_dry_run")
	}
	safe := map[string]any{"trigger": map[string]any{"kind": "manual"}, "actions": []map[string]any{{"type": "copy", "space_id": space}}}
	owner.want(201, "POST", "/api/v1/spaces/"+space+"/rules", ruleBody("copy at home", true, safe))
}
