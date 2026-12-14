// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// A rule that someone else changed is looked at by its holder before it runs again (spec 121,
// PLT-082, D24, D125): the change leaves a mark, and while it is set the holder switches the rule on
// only with a confirmation that names the hash of all its steps, from a person.

// changedByAManager makes a rule its holder opened to managers and a manager then changed: it is off
// and marked, whatever its steps are.
func changedByAManager(t *testing.T) (e *env, owner, second *user, id string) {
	t.Helper()
	e, owner, second, id = openedToManagers(t)
	second.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", false, tagDefinition("y")))
	return e, owner, second, id
}

// definitionHash reads the hash a confirmation of the rule must name.
func definitionHash(u *user, id string) string {
	u.e.t.Helper()
	return u.ok("GET", "/api/v1/rules/"+id, nil)["definition_hash"].(string)
}

func TestAHolderSwitchesOnARuleAManagerChangedOnlyByConfirmingItsSteps(t *testing.T) {
	e, owner, _, id := changedByAManager(t)
	if got := owner.ok("GET", "/api/v1/rules/"+id, nil); got["changed_by_other_at"] == nil || got["enabled"] != false {
		t.Fatalf("the change by a manager left no mark: %v", got)
	}
	status, out := owner.switchOn(id, "Tag", tagDefinition("y"), "")
	wantRuleRefusal(t, "switching on a changed rule without a confirmation", status, out, http.StatusConflict, "rule_needs_review")
	status, out = owner.switchOn(id, "Tag", tagDefinition("y"), "the hash of other steps")
	wantRuleRefusal(t, "switching on a changed rule with another hash", status, out, http.StatusConflict, "rule_needs_review")
	if !strings.Contains(out, `"type":"add_label"`) || owner.enabled(id) {
		t.Fatalf("the refusal must name the steps, and the rule stays off: %s", out)
	}
	if status, out := owner.switchOn(id, "Tag", tagDefinition("y"), definitionHash(owner, id)); status != http.StatusOK {
		t.Fatalf("switching on with the hash of the steps: %d %s", status, out)
	}
	got := owner.ok("GET", "/api/v1/rules/"+id, nil)
	if got["enabled"] != true || got["changed_by_other_at"] != nil {
		t.Fatalf("a confirmed switch-on must go on and clear the mark: %v", got)
	}
	if e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.changed' AND payload LIKE '%confirmed_review%'`) != 1 {
		t.Fatal("the confirmation of a changed rule is not in the audit log")
	}
	// Once confirmed, the rule is switched off and on again as any other.
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", false, tagDefinition("y")))
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", true, tagDefinition("y")))
}

func TestARuleSavedOffByItsHolderKeepsTheMarkUntilTheStepsAreConfirmed(t *testing.T) {
	_, owner, _, id := changedByAManager(t)
	owner.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag, renamed", false, tagDefinition("y")), map[string]any{"description": "Looked at."}))
	if owner.ok("GET", "/api/v1/rules/"+id, nil)["changed_by_other_at"] == nil {
		t.Fatal("saving a changed rule off cleared the mark")
	}
	status, out := owner.switchOn(id, "Tag, renamed", tagDefinition("y"), "")
	wantRuleRefusal(t, "switching on after saving it off", status, out, http.StatusConflict, "rule_needs_review")
}

func TestAManagersSecondChangeKeepsTheMarkOfTheFirst(t *testing.T) {
	_, owner, second, id := changedByAManager(t)
	second.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", false, tagDefinition("z")))
	status, out := owner.switchOn(id, "Tag", tagDefinition("z"), "")
	wantRuleRefusal(t, "switching on after two changes", status, out, http.StatusConflict, "rule_needs_review")
}

func TestARuleNobodyElseChangedNeedsNoConfirmationWhenItHasNoDangerousStep(t *testing.T) {
	_, owner, _, id := openedToManagers(t)
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", false, tagDefinition("y")))
	if status, out := owner.switchOn(id, "Tag", tagDefinition("y"), ""); status != http.StatusOK {
		t.Fatalf("the holder's own change was asked to be confirmed: %d %s", status, out)
	}
}

func TestAnAssistantSwitchesOnAChangedRuleOnlyWhenItsHolderApproves(t *testing.T) {
	w := newRuleWorld(t)
	second := secondManager(t, w.e, w.space, w.owner)
	id := w.owner.rule(w.space, "Tag", tagDefinition("x"))
	w.owner.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", true, tagDefinition("x")), map[string]any{"who_may_change": "managers"}))
	second.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", false, tagDefinition("y")))

	// The refusal of the save answers first, as it does for anyone, and keeps nothing.
	status, out := w.saveWith(w.assistant, id, "Tag", tagDefinition("y"), "")
	wantRuleRefusal(t, "an assistant switching on a changed rule without confirming", status, out, http.StatusConflict, "rule_needs_review")
	if w.pendingCount() != 0 {
		t.Fatal("a request the save would refuse was kept for approval")
	}
	// A request the save would carry out waits for the person.
	hash := definitionHash(w.owner, id)
	asked := w.e.ask(w.assistant, "PUT", "/api/v1/rules/"+id, asJSON(t, map[string]any{
		"name": "Tag", "enabled": true, "definition": tagDefinition("y"), "confirm_dangerous": hash}))
	if w.owner.enabled(id) || w.pendingCount() != 1 {
		t.Fatalf("a changed rule went on without approval: on %v, %d waiting", w.owner.enabled(id), w.pendingCount())
	}
	if status, out := w.owner.approve(asked.ID, map[string]any{}); status != http.StatusOK || !w.owner.enabled(id) {
		t.Fatalf("approving: %d %s", status, out)
	}
	if w.owner.ok("GET", "/api/v1/rules/"+id, nil)["changed_by_other_at"] != nil {
		t.Fatal("the approved switch-on did not clear the mark")
	}
}

func TestAnAppConnectedThroughAGrantSwitchesOnAChangedRuleOnlyWithAPersonsApproval(t *testing.T) {
	e, owner, _, id := changedByAManager(t)
	var definition automation.Definition
	raw, err := json.Marshal(tagDefinition("y"))
	if err == nil {
		err = json.Unmarshal(raw, &definition)
	}
	if err != nil {
		t.Fatal(err)
	}
	in := automation.Input{Name: "Tag", Enabled: true, Definition: definition, ConfirmDangerous: definitionHash(owner, id)}
	update := func(via *audit.Via) error {
		c := identity.Caller{UserID: uuid.MustParse(owner.id), Meta: identity.RequestMeta{Via: via}}
		_, err := e.app.Automation().Update(context.Background(), c, uuid.MustParse(id), in)
		return err
	}
	refused, ok := apperr.As(update(&audit.Via{Kind: audit.ViaGrant}))
	if !ok || refused.Code != "rule_needs_review" || owner.enabled(id) {
		t.Fatalf("an app switching on a changed rule on its own: %v, on %v", refused, owner.enabled(id))
	}
	if err := update(&audit.Via{Kind: audit.ViaGrant, PendingActionID: "p", ApprovedInSession: "s"}); err != nil || !owner.enabled(id) {
		t.Fatalf("an app whose request a person approved: %v, on %v", err, owner.enabled(id))
	}
}

func TestATakeOverGivesTheNewHolderTheDefaultsOfWhatOnlyTheHolderChooses(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	tag := tagDefinition("x")
	id := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Tag", false, tag),
		map[string]any{"who_may_change": "managers", "failure_notice": "never"}))["id"].(string)
	take := func(extra map[string]any) map[string]any {
		return withDetails(map[string]any{"name": "Tag", "enabled": false, "definition": tag, "take_over": true, "take_over_reason": "The owner left."}, extra)
	}
	got := second.ok("PUT", "/api/v1/rules/"+id, take(nil))
	if got["owner_id"] != second.id || got["who_may_change"] != "owner" || got["failure_notice"] != "first" {
		t.Fatalf("the previous holder's choices went to the new holder: %v", got)
	}
	// The new holder says what they choose, when they take it over.
	owner.ok("PUT", "/api/v1/rules/"+id, take(map[string]any{"who_may_change": "managers", "failure_notice": "every"}))
	if got := owner.ok("GET", "/api/v1/rules/"+id, nil); got["who_may_change"] != "managers" || got["failure_notice"] != "every" {
		t.Fatalf("a take-over that names its choices: %v", got)
	}
}
