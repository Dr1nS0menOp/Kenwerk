// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/permissions"
)

// An assistant that switches on a dangerous rule (spec 121, PLT-178, with spec 096): the guard
// of the rule answers first, as it does for anyone, and a request that would pass it waits for
// the person to approve it in Kenwerk. The person approving is the holder, who is the one the
// guard asks.

// ruleWorld is a holder, a space with a page, an assistant of the holder, and a script token.
type ruleWorld struct {
	e         *env
	owner     *user
	space     string
	page      string
	assistant string
	script    string
}

func newRuleWorld(t *testing.T) ruleWorld {
	t.Helper()
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	confirmedChange(e, "assistants", map[string]any{"mode": "on", "administration": true})
	return ruleWorld{e: e, owner: owner, space: space, page: page,
		assistant: assistantToken(owner, everyChoosableScope, ""), script: owner.scopedToken("spaces:manage")}
}

// asJSON writes a body the way a client sends it.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// saveWith saves a rule as a credential would, switched on and with a confirmation.
func (w ruleWorld) saveWith(token, id, name string, definition map[string]any, confirm string) (int, string) {
	w.e.t.Helper()
	body := ruleBody(name, true, definition)
	if confirm != "" {
		body["confirm_dangerous"] = confirm
	}
	return w.e.doToken(token, "PUT", "/api/v1/rules/"+id, body)
}

// pendingCount is how many requests wait for, or got, a person's decision.
func (w ruleWorld) pendingCount() int {
	w.e.t.Helper()
	return w.e.count("SELECT count(*) FROM pending_actions")
}

func TestAnAssistantIsRefusedAsAnyoneUntilTheDangerousRuleWasTried(t *testing.T) {
	w := newRuleWorld(t)
	id := w.owner.ruleOff(w.space, "Archive", archiveByHand())
	status, out := w.saveWith(w.assistant, id, "Archive", archiveByHand(), "any confirmation")
	wantRuleRefusal(t, "an assistant switching on an untested rule", status, out, http.StatusConflict, "rule_needs_dry_run")
	if w.pendingCount() != 0 || w.owner.enabled(id) {
		t.Fatal("a request the guard refused was kept for approval, or went on")
	}
}

func TestAnAssistantsSwitchOnOfATestedRuleWaitsForTheHolderAndIsAudited(t *testing.T) {
	w := newRuleWorld(t)
	id := w.owner.ruleOff(w.space, "Archive", archiveByHand())
	hash := w.owner.dryRun(id, w.page)["hash"].(string)
	asked := w.e.ask(w.assistant, "PUT", "/api/v1/rules/"+id, asJSON(t, map[string]any{
		"name": "Archive", "enabled": true, "definition": archiveByHand(), "confirm_dangerous": hash}))
	if w.owner.enabled(id) {
		t.Fatal("the rule went on before anyone approved it")
	}
	if status, out := w.owner.approve(asked.ID, map[string]any{}); status != http.StatusOK {
		t.Fatalf("approving: %d %s", status, out)
	}
	if !w.owner.enabled(id) {
		t.Fatal("the approved request did not switch the rule on")
	}
	if got := w.e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.changed'
		AND payload LIKE '%confirmed_dangerous%' AND payload LIKE '%' || $1 || '%'`, hash); got != 1 {
		t.Fatalf("%d switch-ons audited as confirmed with the hash", got)
	}
}

func TestAnAssistantsSwitchOnWithoutAConfirmationNamesTheStepsAndKeepsNothing(t *testing.T) {
	w := newRuleWorld(t)
	id := w.owner.ruleOff(w.space, "Archive", archiveByHand())
	w.owner.dryRun(id, w.page)
	status, out := w.saveWith(w.assistant, id, "Archive", archiveByHand(), "")
	wantRuleRefusal(t, "an assistant switching on without confirming", status, out, http.StatusConflict, "rule_needs_confirmation")
	if !strings.Contains(out, `"type":"archive"`) || w.pendingCount() != 0 {
		t.Fatalf("the refusal must name the step and keep nothing: %s", out)
	}
}

func TestAnApprovalAfterTheDryRunEndedSwitchesNothingOn(t *testing.T) {
	w := newRuleWorld(t)
	id := w.owner.ruleOff(w.space, "Archive", archiveByHand())
	hash := w.owner.dryRun(id, w.page)["hash"].(string)
	asked := w.e.ask(w.assistant, "PUT", "/api/v1/rules/"+id, asJSON(t, map[string]any{
		"name": "Archive", "enabled": true, "definition": archiveByHand(), "confirm_dangerous": hash}))
	w.e.sql("UPDATE automation_rules SET dry_run_at = now() - interval '25 hours' WHERE id = $1", id)
	w.owner.approve(asked.ID, map[string]any{})
	if w.owner.enabled(id) {
		t.Fatal("a rule went on on a dry run older than a day")
	}
	if _, out := w.e.bearer("GET", "/api/v1/pending-actions/"+asked.ID+"/result", w.assistant, ""); !strings.Contains(out, `"result_status":409`) {
		t.Fatalf("the assistant is not told the guard refused it: %s", out)
	}
}

func TestAnAssistantChangesASafeRuleAndSwitchesAnyRuleOffWithoutAsking(t *testing.T) {
	w := newRuleWorld(t)
	safe := onComment(map[string]any{"type": "add_label", "label": "x"})
	id := w.owner.rule(w.space, "Tag", safe)
	status, out := w.e.doToken(w.assistant, "PUT", "/api/v1/rules/"+id, ruleBody("Tag, renamed", true, safe))
	if status != http.StatusOK {
		t.Fatalf("an assistant changing a safe rule: %d %s", status, out)
	}
	dangerous := w.owner.ruleOff(w.space, "Archive", archiveByHand())
	hash := w.owner.dryRun(dangerous, w.page)["hash"].(string)
	w.owner.switchOn(dangerous, "Archive", archiveByHand(), hash)
	status, out = w.e.doToken(w.assistant, "PUT", "/api/v1/rules/"+dangerous, ruleBody("Archive", false, archiveByHand()))
	if status != http.StatusOK || w.owner.enabled(dangerous) {
		t.Fatalf("an assistant switching a dangerous rule off: %d %s", status, out)
	}
	if w.pendingCount() != 0 {
		t.Fatal("a safe change or a switch off waited for approval")
	}
}

func TestAnAssistantRenamingADangerousRuleThatIsOnIsNotAsked(t *testing.T) {
	w := newRuleWorld(t)
	id := w.owner.ruleOff(w.space, "Archive", archiveByHand())
	hash := w.owner.dryRun(id, w.page)["hash"].(string)
	w.owner.switchOn(id, "Archive", archiveByHand(), hash)
	if status, out := w.saveWith(w.assistant, id, "Archive, renamed", archiveByHand(), ""); status != http.StatusOK {
		t.Fatalf("an assistant renaming a rule that is on: %d %s", status, out)
	}
	if w.pendingCount() != 0 {
		t.Fatal("a rename of a rule that was on waited for approval")
	}
}

func TestAScriptTokenIsHeldToTheGuardButNeedsNoApproval(t *testing.T) {
	w := newRuleWorld(t)
	id := w.owner.ruleOff(w.space, "Archive", archiveByHand())
	status, out := w.saveWith(w.script, id, "Archive", archiveByHand(), "")
	wantRuleRefusal(t, "a script switching on an untested rule", status, out, http.StatusConflict, "rule_needs_dry_run")
	hash := w.owner.dryRun(id, w.page)["hash"].(string)
	if status, out := w.saveWith(w.script, id, "Archive", archiveByHand(), hash); status != http.StatusOK {
		t.Fatalf("a script switching on a tested rule: %d %s", status, out)
	}
	if w.pendingCount() != 0 || !w.owner.enabled(id) {
		t.Fatal("a script token waited for approval, or the rule is off")
	}
}

func TestAnAssistantSwitchingOnARuleItDoesNotHoldIsRefusedByTheHolderRule(t *testing.T) {
	w := newRuleWorld(t)
	second := secondManager(t, w.e, w.space, w.owner)
	id := second.ruleOff(w.space, "Archive", archiveByHand())
	hash := second.dryRun(id, w.page)["hash"].(string)
	status, out := w.saveWith(w.assistant, id, "Archive", archiveByHand(), hash)
	wantRuleRefusal(t, "an assistant of another person switching on", status, out, http.StatusConflict, "rule_held")
	if w.pendingCount() != 0 {
		t.Fatal("a request of someone who does not hold the rule was kept for approval")
	}
}

// What an assistant may not skip or fake (spec 121, decisions D82 to D86).

// tried makes a rule that is off and has been tried by its holder, and gives its id and hash.
func (w ruleWorld) tried() (id, hash string) {
	w.e.t.Helper()
	id = w.owner.ruleOff(w.space, "Archive", archiveByHand())
	return id, w.owner.dryRun(id, w.page)["hash"].(string)
}

func TestAnAssistantThatHoldsTheRuleCannotSkipApprovalWithTakeOver(t *testing.T) {
	w := newRuleWorld(t)
	id, hash := w.tried()
	asked := w.e.ask(w.assistant, "PUT", "/api/v1/rules/"+id, asJSON(t, map[string]any{
		"name": "Archive", "enabled": true, "take_over": true, "take_over_reason": "the owner is away", "definition": archiveByHand(), "confirm_dangerous": hash}))
	if w.owner.enabled(id) || w.pendingCount() != 1 {
		t.Fatalf("a switch-on with take_over went on without approval: on %v, %d waiting", w.owner.enabled(id), w.pendingCount())
	}
	if status, out := w.owner.approve(asked.ID, map[string]any{}); status != http.StatusOK || !w.owner.enabled(id) {
		t.Fatalf("approving: %d %s", status, out)
	}
}

func TestAnAssistantsTryDoesNotCountAndStoresNothing(t *testing.T) {
	w := newRuleWorld(t)
	id := w.owner.ruleOff(w.space, "Archive", archiveByHand())
	status, out := w.e.doToken(w.assistant, "POST", "/api/v1/rules/"+id+"/test", map[string]any{"page_id": w.page})
	if status != http.StatusOK || !strings.Contains(out, `"counted":false`) {
		t.Fatalf("an assistant's try: %d %s", status, out)
	}
	if w.e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND (dry_run_at IS NOT NULL OR dry_run_hash IS NOT NULL)", id) != 0 {
		t.Fatal("an assistant's try was stored")
	}
	var tried struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal([]byte(out), &tried); err != nil {
		t.Fatal(err)
	}
	status, out = w.saveWith(w.assistant, id, "Archive", archiveByHand(), tried.Hash)
	wantRuleRefusal(t, "an assistant switching on after its own try", status, out, http.StatusConflict, "rule_needs_dry_run")
	if w.pendingCount() != 0 || w.owner.enabled(id) {
		t.Fatal("a switch-on after an assistant's own try was kept for approval, or went on")
	}
}

func TestAServiceAccountsTryDoesNotCount(t *testing.T) {
	w := newRuleWorld(t)
	account, secret := serviceAccount(w.owner, map[string]any{"name": "robot", "scopes": []string{"spaces:manage", "content:read"}})
	w.owner.grant(w.space, "user", account, permissions.TemplateSpaceAdmin)
	status, out := w.e.doToken(secret, "POST", "/api/v1/spaces/"+w.space+"/rules", ruleBody("Archive", false, archiveByHand()))
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("a service account making a rule: %d %s", status, out)
	}
	var made struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &made); err != nil {
		t.Fatal(err)
	}
	status, out = w.e.doToken(secret, "POST", "/api/v1/rules/"+made.ID+"/test", map[string]any{"page_id": w.page})
	if status != http.StatusOK || !strings.Contains(out, `"counted":false`) {
		t.Fatalf("a service account's try: %d %s", status, out)
	}
	if w.e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND dry_run_at IS NOT NULL", made.ID) != 0 {
		t.Fatal("a service account's try was stored")
	}
}

func TestARequestTheSaveWouldRefuseIsNeverKeptForApproval(t *testing.T) {
	w := newRuleWorld(t)
	id, hash := w.tried()
	noName := asJSON(t, map[string]any{"name": " ", "enabled": true, "definition": archiveByHand(), "confirm_dangerous": hash})
	noTrigger := asJSON(t, map[string]any{"name": "Archive", "enabled": true, "confirm_dangerous": hash,
		"definition": map[string]any{"actions": []map[string]any{{"type": "archive"}}}})
	badDetails := asJSON(t, map[string]any{"name": "Archive", "enabled": true, "definition": archiveByHand(), "confirm_dangerous": hash, "who_may_change": "everyone"})
	for what, body := range map[string]string{"without a name": noName, "without a trigger": noTrigger, "with a choice that is unknown": badDetails} {
		status, out := w.e.bearer("PUT", "/api/v1/rules/"+id, w.assistant, body)
		// rule_not_ready would mean the save found the problem later, after the request was kept.
		if status != http.StatusBadRequest || errorCode(t, out) == "rule_not_ready" {
			t.Errorf("a switch-on %s: %d %s, want 400 from the first checks of the save", what, status, out)
		}
	}
	if w.pendingCount() != 0 {
		t.Fatal("a request the save would refuse was kept for approval")
	}
}

func TestAPausedDangerousRuleNeedsATryAndApprovalToStartAgain(t *testing.T) {
	w := newRuleWorld(t)
	id, hash := w.tried()
	w.owner.switchOn(id, "Archive", archiveByHand(), hash)
	w.e.sql("UPDATE automation_rules SET paused_at = now() WHERE id = $1", id)
	w.e.sql("UPDATE automation_rules SET dry_run_at = NULL, dry_run_hash = NULL WHERE id = $1", id)
	status, out := w.owner.switchOn(id, "Archive", archiveByHand(), "")
	wantRuleRefusal(t, "saving a paused dangerous rule untried", status, out, http.StatusConflict, "rule_needs_dry_run")
	hash = w.owner.dryRun(id, w.page)["hash"].(string)
	w.e.ask(w.assistant, "PUT", "/api/v1/rules/"+id, asJSON(t, map[string]any{
		"name": "Archive", "enabled": true, "definition": archiveByHand(), "confirm_dangerous": hash}))
	if w.pendingCount() != 1 || w.e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NOT NULL", id) != 1 {
		t.Fatal("an assistant ended the pause of a dangerous rule without approval")
	}
	if status, out := w.owner.switchOn(id, "Archive", archiveByHand(), hash); status != http.StatusOK {
		t.Fatalf("the holder ending the pause after a try: %d %s", status, out)
	}
	if w.e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NULL", id) != 1 {
		t.Fatal("the pause did not end")
	}
}

func TestABodyThatIsBrokenOrTooLargeIsAnsweredAndNeverPassedOn(t *testing.T) {
	w := newRuleWorld(t)
	id, _ := w.tried()
	status, out := w.e.bearer("PUT", "/api/v1/rules/"+id, w.assistant, `{"name": "Archive", "enabled": true`)
	if status != http.StatusBadRequest || errorCode(t, out) != "bad_request" {
		t.Errorf("a body that does not parse: %d %s, want 400 bad_request", status, out)
	}
	big := `{"name":"` + strings.Repeat("x", 70<<10) + `"}`
	if status, out = w.e.bearer("PUT", "/api/v1/rules/"+id, w.assistant, big); status != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over the limit: %d %.80s, want 413", status, out)
	}
	if w.pendingCount() != 0 || w.owner.enabled(id) {
		t.Fatal("a broken body changed something")
	}
}

func TestATryThatLostTheRuleToATakeOverWhileItRanDoesNotCount(t *testing.T) {
	for _, column := range []string{"owner_id", "account_id"} {
		w := newRuleWorld(t)
		second := secondManager(t, w.e, w.space, w.owner)
		id := w.owner.ruleOff(w.space, "Archive", archiveByHand())
		var out string
		statuses := w.e.approvingDuringChange("UPDATE automation_rules SET "+column+" = $1 WHERE id = '"+id+"'", second.id, 1,
			func() (int, string) {
				status, answer := w.owner.do("POST", "/api/v1/rules/"+id+"/test", map[string]any{"page_id": w.page})
				out = answer
				return status, answer
			})
		if statuses[0] != http.StatusOK || !strings.Contains(out, `"counted":false`) {
			t.Errorf("a try of a rule whose %s changed under it: %v %s", column, statuses, out)
		}
		if w.e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND dry_run_at IS NOT NULL", id) != 0 {
			t.Errorf("a try was stored for a rule whose %s changed under it", column)
		}
	}
}
