// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The guard for dangerous steps (PLT-177, PLT-178) holds for the rows the Automation screen lists and
// for the rules it imports: neither is a way round the try and the confirmation.

// listedRule is the row of a rule in the list of a space.
func listedRule(u *user, space, id string) map[string]any {
	u.e.t.Helper()
	row := rulesByID(get(u, "/api/v1/spaces/"+space+"/rules", nil)["rules"])[id]
	if row == nil {
		u.e.t.Fatalf("rule %s is not in the list of the space", id)
	}
	return row
}

// flipFromList saves a row of the list as the switch of the list does: as it stands, switched on.
func flipFromList(u *user, row map[string]any, confirm string) (int, string) {
	u.e.t.Helper()
	body := map[string]any{
		"name": row["name"], "enabled": true, "definition": row["definition"], "account_id": row["account_id"],
	}
	if confirm != "" {
		body["confirm_dangerous"] = confirm
	}
	return u.do("PUT", "/api/v1/rules/"+row["id"].(string), body)
}

func TestSwitchingOnADangerousRuleFromTheListNeedsATryAndAConfirmation(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	row := listedRule(owner, space, id)
	steps, _ := row["dangerous_steps"].([]any)
	hash, _ := row["definition_hash"].(string)
	if len(steps) != 1 || hash == "" || row["dry_run_fresh"] != false {
		t.Fatalf("the row does not say what the switch must ask first: %v", row)
	}
	status, out := flipFromList(owner, row, "")
	wantRuleRefusal(t, "the list switch without a try", status, out, http.StatusConflict, "rule_needs_dry_run")
	status, out = flipFromList(owner, row, hash)
	wantRuleRefusal(t, "the list switch with a confirmation and no try", status, out, http.StatusConflict, "rule_needs_dry_run")
	if got := owner.dryRun(id, page)["hash"]; got != hash {
		t.Fatalf("the try is of %v, the row says the confirmation names %v", got, hash)
	}
	if fresh := listedRule(owner, space, id)["dry_run_fresh"]; fresh != true {
		t.Fatalf("the list does not say the try counts: %v", fresh)
	}
	status, out = flipFromList(owner, row, "")
	wantRuleRefusal(t, "the list switch with a try and no confirmation", status, out, http.StatusConflict, "rule_needs_confirmation")
	if owner.enabled(id) {
		t.Fatal("the rule went on without a confirmation")
	}
	if status, out := flipFromList(owner, row, hash); status != http.StatusOK {
		t.Fatalf("the list switch with a try and a confirmation: %d %s", status, out)
	}
}

func TestStartingAPausedDangerousRuleAgainFromTheListAsksLikeSwitchingItOn(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.ruleOn(space, "Archive", archiveByHand(), page)
	// The rule hit its limit and was paused, and the try it went on with is a day old.
	e.sql("UPDATE automation_rules SET paused_at = now(), dry_run_at = now() - interval '25 hours' WHERE id = $1", id)
	row := listedRule(owner, space, id)
	if row["paused_at"] == nil {
		t.Fatalf("the row of a paused rule does not say so: %v", row)
	}
	status, out := flipFromList(owner, row, row["definition_hash"].(string))
	wantRuleRefusal(t, "starting a paused rule on an old try", status, out, http.StatusConflict, "rule_needs_dry_run")
	hash := owner.dryRun(id, page)["hash"].(string)
	status, out = flipFromList(owner, row, "")
	wantRuleRefusal(t, "starting a paused rule with a try and no confirmation", status, out, http.StatusConflict, "rule_needs_confirmation")
	if status, out := flipFromList(owner, row, hash); status != http.StatusOK {
		t.Fatalf("starting a paused rule with a try and a confirmation: %d %s", status, out)
	}
	if e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NULL", id) != 1 {
		t.Fatal("the rule is still paused")
	}
}

func TestTakingOverADangerousRuleNeverSwitchesItOnInTheSameStep(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	hash := owner.dryRun(id, page)["hash"].(string)
	body := ruleBody("Archive", true, archiveByHand())
	body["take_over"], body["confirm_dangerous"], body["take_over_reason"] = true, hash, "the owner is away"
	// A take-over leaves the rule off, with the try of the previous holder gone: the new holder
	// tries it and confirms, as for any rule that is switched on.
	second.ok("PUT", "/api/v1/rules/"+id, body)
	if second.enabled(id) {
		t.Fatal("the rule went on for someone who never tried it")
	}
	if e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND dry_run_at IS NULL AND dry_run_hash IS NULL", id) != 1 {
		t.Fatal("the try of the previous holder is kept")
	}
	status, out := flipFromList(second, listedRule(second, space, id), hash)
	wantRuleRefusal(t, "switching on with the previous holder's try", status, out, http.StatusConflict, "rule_needs_dry_run")
}

func TestARuleOfTheInstanceCannotBeSwitchedOnFromTheListOfASpace(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	id := w.admin.instanceRule("Archive everywhere", archiveByHand())
	row := listedRule(w.manager, w.space, id)
	if steps, _ := row["dangerous_steps"].([]any); row["read_only"] != true || len(steps) != 0 || row["definition_hash"] != "" {
		t.Fatalf("a read-only row offers what only its holder may use: %v", row)
	}
	body := ruleBody("Archive everywhere", true, archiveByHand())
	if status, out := w.manager.do("PUT", "/api/v1/rules/"+id, body); status == http.StatusOK {
		t.Fatalf("a space manager switched an instance rule on: %s", out)
	}
	if w.admin.enabled(id) {
		t.Fatal("the instance rule went on")
	}
}

func TestAnImportedDangerousRuleCannotBeSwitchedOnWithoutATryAndAConfirmation(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	asked := importedRule("Archive")
	asked["definition"], asked["enabled"] = archiveByHand(), true
	made := w.manager.ok("POST", "/api/v1/spaces/"+w.space+"/rules/import", importBody(asked))["rules"].([]any)
	row := made[0].(map[string]any)
	id, hash := row["id"].(string), row["definition_hash"].(string)
	if steps, _ := row["dangerous_steps"].([]any); row["enabled"] != false || len(steps) != 1 || hash == "" {
		t.Fatalf("the answer of the import does not say the rule is off and dangerous: %v", row)
	}
	status, out := flipFromList(w.manager, row, "")
	wantRuleRefusal(t, "switching on an imported rule with no try", status, out, http.StatusConflict, "rule_needs_dry_run")
	status, out = flipFromList(w.manager, row, hash)
	wantRuleRefusal(t, "switching on an imported rule with a confirmation and no try", status, out, http.StatusConflict, "rule_needs_dry_run")
	if got := w.manager.dryRun(id, w.page)["hash"]; got != hash {
		t.Fatalf("the try of an imported rule is of %v, the answer of the import named %v", got, hash)
	}
	status, out = flipFromList(w.manager, row, "")
	wantRuleRefusal(t, "switching on an imported rule with a try and no confirmation", status, out, http.StatusConflict, "rule_needs_confirmation")
	if status, out := flipFromList(w.manager, row, hash); status != http.StatusOK {
		t.Fatalf("switching on an imported rule with a try and a confirmation: %d %s", status, out)
	}
}

func TestAnImportIntoTheInstanceMakesDangerousRulesThatAreOffToo(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	asked := importedRule("Delete")
	asked["definition"], asked["enabled"] = deleteByHand(), true
	made := w.admin.ok("POST", "/api/v1/admin/rules/import", importBody(asked))["rules"].([]any)
	id := made[0].(map[string]any)["id"].(string)
	if w.admin.enabled(id) {
		t.Fatal("an imported rule that deletes came in switched on")
	}
	status, out := w.admin.switchOn(id, "Delete", deleteByHand(), "")
	wantRuleRefusal(t, "switching on an imported instance rule with no try", status, out, http.StatusConflict, "rule_needs_dry_run")
}

func TestTheOwnerFilterOfASpaceNeverShowsWhoOwnsAnInstanceRuleToWhoMayNotSeeThem(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	everywhere := w.admin.instanceRule("Everywhere", onComment(map[string]any{"type": "add_label", "label": "x"}))
	own := w.manager.rule(w.space, "Mine", onComment(map[string]any{"type": "add_label", "label": "y"}))
	path := "/api/v1/spaces/" + w.space + "/rules"
	owned := func(by *user) map[string]map[string]any {
		return rulesByID(get(w.manager, path, url.Values{"owner": {by.id}})["rules"])
	}
	if _, found := owned(w.admin)[everywhere]; found {
		t.Fatal("filtering by the administrator found their rule, though the manager may not see the administrator")
	}
	if _, found := owned(w.manager)[own]; !found {
		t.Fatal("filtering by oneself lost one's own rule")
	}
	// Sharing a space makes the person visible, and then the filter may name them.
	w.manager.grant(w.space, "user", w.admin.id, permissions.TemplateViewer)
	if _, found := owned(w.admin)[everywhere]; !found {
		t.Fatal("filtering by a person the manager may see lost their rule")
	}
}
