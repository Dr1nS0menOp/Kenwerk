// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"testing"

	"github.com/kenwerk/kenwerk/internal/pages"
)

func forEachWith(trigger string, inner ...Action) Definition {
	each := Action{Type: ActForEach, Set: &Set{Kind: SetWithTasks}, Steps: inner}
	return Definition{Trigger: Trigger{Kind: trigger}, Actions: []Action{each}}
}

func TestEveryValueAConditionMayUseIsOneTheConditionReads(t *testing.T) {
	// The facts of a condition hold the values of pageValues and the name of the rule: the catalogue
	// says the same, so the picker never offers a value the condition would leave as typed.
	held := pageValues("", pages.Detail{})
	held["rule.name"] = ""
	var marked []string
	for _, v := range catalogue {
		if v.inCondition {
			marked = append(marked, v.name)
		}
	}
	for name := range held {
		if !slices.Contains(marked, name) {
			t.Errorf("a condition reads %s but the catalogue does not offer it", name)
		}
	}
	for _, name := range marked {
		if _, ok := held[name]; !ok {
			t.Errorf("the catalogue offers %s to a condition, which does not read it", name)
		}
	}
}

func TestTheConditionsOfARuleAreOfferedTheValuesTheTriggerAndTheRuleGive(t *testing.T) {
	onPage := names(Definition{Trigger: Trigger{Kind: "page.commented"}}.valuesByStep(true)["conditions"])
	for _, name := range []string{"page.title", "page.url", "page.author", "page.owner", "rule.name"} {
		if !slices.Contains(onPage, name) {
			t.Errorf("a condition of a rule on a page is not offered %s: %v", name, onPage)
		}
	}
	if slices.Contains(onPage, "comment.text") || slices.Contains(onPage, "page.status") {
		t.Errorf("a condition is offered a value it does not read: %v", onPage)
	}
	if got := names(Definition{Trigger: Trigger{Kind: TriggerSchedule}}.valuesByStep(true)["conditions"]); !slices.Equal(got, []string{"rule.name"}) {
		t.Errorf("a schedule brings no page, so a condition has only the name of the rule: %v", got)
	}
}

func TestTheStepsOfAForEachStepAreOfferedThePageOfEachItem(t *testing.T) {
	notify := Action{Type: ActNotify, To: ToOwner, Text: "{page.title} {found.title}"}
	d := forEachWith(TriggerSchedule, notify)
	got := d.valuesByStep(true)
	inside := got["step/0/step/0"]
	if !slices.Contains(names(inside), "page.title") || slices.Contains(names(inside), "found.title") {
		t.Fatalf("inside the step the page is the page of the item and no lookup gave pages: %v", names(inside))
	}
	for _, v := range inside {
		if v.Name == "page.title" && v.From != "step/0" {
			t.Errorf("the page of an item comes from the For each step, not %q", v.From)
		}
	}
	if !slices.Contains(names(got["step/0/conditions"]), "page.title") {
		t.Errorf("the conditions of the step judge the page of each item: %v", got["step/0/conditions"])
	}
	if _, ok := got["step/0"]; ok {
		t.Error("a For each step has no text of its own that takes values")
	}
}

func TestAValueInsideAForEachStepIsJudgedAtItsPlaceInside(t *testing.T) {
	d := forEachWith(TriggerSchedule, Action{Type: ActNotify, To: ToOwner, Text: "{page.title} {found.title} {page.titel}"})
	got := d.valueProblems(true)
	if len(got) != 2 {
		t.Fatalf("problems %+v", got)
	}
	for _, p := range got {
		if p.Where != "step/0/step/0" || p.Step != 0 || p.Field != "text" {
			t.Errorf("the problem does not say where it is: %+v", p)
		}
	}
	if got[0].Code != "value_not_given" || got[1].Code != "unknown_value" {
		t.Errorf("codes %q and %q", got[0].Code, got[1].Code)
	}
}

func TestAWebhookInsideAForEachStepIsJudgedForItsValuesOutsideText(t *testing.T) {
	d := forEachWith(TriggerSchedule, Action{Type: ActWebhook, Body: `{"n": {page.title}}`})
	got := d.valueProblems(true)
	if len(got) != 1 || got[0].Code != "value_outside_text" || got[0].Where != "step/0/step/0" {
		t.Fatalf("problems %+v", got)
	}
}

func TestAStepOutsideAForEachStepKeepsItsOwnPlace(t *testing.T) {
	d := forEachWith(TriggerSchedule, Action{Type: ActNotify, To: ToOwner, Text: "x"})
	d.Actions = append(d.Actions, Action{Type: ActNotify, To: ToOwner, Text: "{page.title}"})
	got := d.valueProblems(true)
	if len(got) != 1 || got[0].Where != "step/1" || got[0].Step != 1 || got[0].Code != "value_not_given" {
		t.Fatalf("a schedule gives no page to a step after the For each step: %+v", got)
	}
}
