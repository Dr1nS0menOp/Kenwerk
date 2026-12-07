// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"testing"

	"github.com/google/uuid"
)

// Spec 121, wave AU4: a For each step, its sets, and what each says when it is not ready.

var (
	somePerson = uuid.MustParse("0190a0a0-0000-7000-8000-000000000002")
	someSpace  = uuid.MustParse("0190a0a0-0000-7000-8000-000000000003")
	archiveTag = Condition{Kind: CondLabel, Value: "archive"}
)

// onSchedule is a rule that runs every day and gives no page.
func onSchedule(actions ...Action) Definition {
	return Definition{Trigger: Trigger{Kind: TriggerSchedule, Every: EveryDay, At: "02:00"}, Actions: actions}
}

func forEach(set Set, steps ...Action) Action {
	return Action{Type: ActForEach, Set: &set, Steps: steps}
}

func inactive(months int) Set { return Set{Kind: SetInactive, Months: months} }

// oneProblem fails unless a definition has exactly one problem, at where with code.
func oneProblem(t *testing.T, name string, d Definition, where, code string) {
	t.Helper()
	got := d.Problems()
	if len(got) != 1 || got[0].Where != where || got[0].Code != code || !complete(got[0]) {
		t.Errorf("%s: got %+v, want one %s at %s", name, got, code, where)
	}
}

func TestAForEachHoldsNoForEach(t *testing.T) {
	inner := forEach(inactive(6), Action{Type: ActArchive})
	oneProblem(t, "nested", onSchedule(forEach(inactive(6), inner)), "step/0/step/0", "nested_for_each")
	// Not deeper either, however deep a client sends it: the walk stops, and the step is a problem.
	deep := Action{Type: ActArchive}
	for range 20 {
		deep = forEach(inactive(6), deep)
	}
	if got := onSchedule(deep).Problems(); len(got) == 0 {
		t.Fatal("a deep nest of For each steps has no problem")
	}
}

func TestFindPagesCannotGoInsideAForEach(t *testing.T) {
	oneProblem(t, "find inside", onSchedule(forEach(inactive(6), Action{Type: ActFind}, Action{Type: ActArchive})), "step/0/step/0", "find_in_for_each")
}

func TestStepsInsideAForEachCountTowardTheFifty(t *testing.T) {
	inner := make([]Action, maxActions)
	for i := range inner {
		inner[i] = Action{Type: ActArchive}
	}
	// The For each step itself and its 50 inner steps are 51 steps.
	oneProblem(t, "51 steps", onSchedule(forEach(inactive(6), inner...)), "steps", "too_many_steps")
	if got := onSchedule(forEach(inactive(6), inner[1:]...)).Problems(); len(got) != 0 {
		t.Fatalf("50 steps in all are allowed: %+v", got)
	}
}

func TestAForEachNeedsASetAndAStep(t *testing.T) {
	oneProblem(t, "no set", onSchedule(Action{Type: ActForEach, Steps: []Action{{Type: ActArchive}}}), "step/0/set", "choose_set")
	oneProblem(t, "no steps", onSchedule(forEach(inactive(6))), "step/0/steps", "no_steps")
}

// setCases are sets with one problem each.
var setCases = []struct {
	name, code string
	set        Set
}{
	{"an unknown set", "choose_set", Set{Kind: "x"}},
	{"inactive for two months", "choose_months", inactive(2)},
	{"inactive for no time", "choose_months", inactive(0)},
	{"related how", "choose_related", Set{Kind: SetRelated, Related: "x"}},
	{"no criteria", "needs_criteria", Set{Kind: SetCriteria}},
	{"an unknown criterion", "not_a_criterion", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: "x"}}}},
	{"authors without people", "choose_people", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritAuthors}}}},
	{"owners without people", "choose_people", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritOwners}}}},
	{"too many people", "choose_people", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritOwners, People: make([]uuid.UUID, maxCriterionPeople+1)}}}},
	{"a label row without a label", "needs_value", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritLabel, Value: " "}}}},
	{"a status row without a status", "needs_value", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritStatus}}}},
	{"a row of months", "choose_months", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritInactive, Months: 5}}}},
	{"changed without dates", "give_dates", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritChanged}}}},
	{"created on no real day", "give_dates", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritCreated, From: "2026-13-01"}}}},
	{"until before from", "give_dates", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritChanged, From: "2026-12-07", Until: "2026-12-06"}}}},
	{"a kind in two rows", "criterion_twice", Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritOwnerDisabled}, {Kind: CritLabel, Value: "x"}, {Kind: CritOwnerDisabled}}}},
}

func TestEachSetSaysWhatItStillNeeds(t *testing.T) {
	for _, c := range setCases {
		oneProblem(t, c.name, onSchedule(forEach(c.set, Action{Type: ActArchive})), "step/0/set", c.code)
	}
}

func TestEveryReadySetHasNoProblem(t *testing.T) {
	rows := []Criterion{
		{Kind: CritAuthors, People: []uuid.UUID{somePerson}}, {Kind: CritOwners, People: []uuid.UUID{somePerson}},
		{Kind: CritOwnerDisabled}, {Kind: CritStatus, Value: "Draft"}, {Kind: CritLabel, Value: "x"},
		{Kind: CritInactive, Months: 12, WithParents: true}, {Kind: CritChanged, From: "2026-01-01"},
		{Kind: CritCreated, From: "2026-01-01", Until: "2026-01-01"},
	}
	sets := []Set{inactive(1), inactive(3), inactive(6), {Kind: SetInactive, Months: 12, WithParents: true}, {Kind: SetOwnerDisabled},
		{Kind: SetWithTasks}, {Kind: SetWithTasks, Overdue: true}, {Kind: SetCriteria, Criteria: rows}}
	for _, related := range []string{RelatedChildren, RelatedBelow, RelatedLinksTo, RelatedLinkedFrom} {
		sets = append(sets, Set{Kind: SetRelated, Related: related})
	}
	for _, set := range sets {
		if got := onPublish(forEach(set, Action{Type: ActArchive})).Problems(); len(got) != 0 {
			t.Errorf("%+v: %+v", set, got)
		}
	}
}

func TestARelatedSetNeedsATriggerThatGivesAPage(t *testing.T) {
	d := onSchedule(forEach(Set{Kind: SetRelated, Related: RelatedChildren}, Action{Type: ActArchive}))
	got := d.Problems()
	if len(got) != 1 || got[0].Kind != kindFit || got[0].Code != "set_needs_page" || got[0].Where != "step/0/set" || got[0].Step != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestAPageStepInsideAForEachFitsATriggerWithoutAPage(t *testing.T) {
	arm := forEach(inactive(6), Action{Type: ActAddLabel, Label: "stale"}, Action{Type: ActArchive})
	arm.When = &archiveTag
	for _, trigger := range []Trigger{{Kind: TriggerSchedule, Every: EveryHour}, {Kind: TriggerIncoming}, {Kind: "space.archived"}, {Kind: "group.member_added"}} {
		if got := (Definition{Trigger: trigger, Actions: []Action{arm}}).Problems(); len(got) != 0 {
			t.Errorf("%s: %+v", trigger.Kind, got)
		}
	}
}

func TestAForEachGivesNoPageToTheStepsAfterIt(t *testing.T) {
	d := onSchedule(forEach(inactive(6), Action{Type: ActArchive}), Action{Type: ActAddLabel, Label: "x"})
	got := d.Problems()
	if len(got) != 1 || got[0].Where != "step/1" || got[0].Code != "needs_page" || got[0].Kind != kindFit {
		t.Fatalf("got %+v", got)
	}
	// After a Find pages step, the page steps after a For each still act on the pages it found.
	d = onSchedule(Action{Type: ActFind}, forEach(inactive(6), Action{Type: ActArchive}), Action{Type: ActAddLabel, Label: "x"})
	if got := d.Problems(); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestEveryProblemInsideAnArmSaysWhereItIs(t *testing.T) {
	all := Condition{Kind: CondAll, Items: []Condition{{Kind: CondLabel, Value: "x"}, {Kind: CondLabel}}}
	arm := forEach(inactive(6), Action{Type: ActArchive}, Action{Type: ActAddLabel})
	arm.When = &all
	got := onSchedule(Action{Type: ActFind}, arm).Problems()
	want := map[string]string{"step/1/condition/1": "needs_value", "step/1/step/1": "give_label"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for _, p := range got {
		if want[p.Where] != p.Code || p.Step != 1 || !complete(p) {
			t.Errorf("got %+v", p)
		}
	}
	anyTree := Condition{Kind: CondAny, Items: []Condition{{Kind: CondLabel}}}
	arm.When, arm.Steps = &anyTree, []Action{{Type: ActArchive}}
	oneProblem(t, "an any tree", onSchedule(arm), "step/0/conditions", "needs_value")
}

func TestConditionsOfAnArmKeepTheLimitsOfTheRulesOwn(t *testing.T) {
	deep := Condition{Kind: CondLabel, Value: "x"}
	for range maxCondDepth + 1 {
		deep = Condition{Kind: CondNot, Items: []Condition{deep}}
	}
	arm := forEach(inactive(6), Action{Type: ActArchive})
	arm.When = &deep
	oneProblem(t, "deep", onSchedule(arm), "step/0/conditions", "too_deep")
}

func TestConditionsOfTheRuleStillNeedAPageFromTheTrigger(t *testing.T) {
	d := onSchedule(forEach(inactive(6), Action{Type: ActArchive}))
	d.Conditions = &archiveTag
	oneProblem(t, "top conditions", d, "conditions", "conditions_need_page")
}

func TestTheNamesOfARuleIncludeWhatItsArmsReferTo(t *testing.T) {
	group, page := uuid.New(), uuid.New()
	below := Condition{Kind: CondBelow, Value: page.String()}
	arm := forEach(Set{Kind: SetCriteria, Criteria: []Criterion{{Kind: CritAuthors, People: []uuid.UUID{somePerson}}}},
		Action{Type: ActRestrict, Restricted: "view", TargetID: &group}, Action{Type: ActMove, SpaceID: &someSpace})
	arm.When = &below
	got := onSchedule(arm).references()
	if !sameIDs(got.groups, []uuid.UUID{group}) || !sameIDs(got.pages, []uuid.UUID{page}) ||
		!sameIDs(got.spaces, []uuid.UUID{someSpace}) || !sameIDs(got.people, []uuid.UUID{somePerson}) {
		t.Fatalf("got %+v", got)
	}
}

func TestEveryStepIsWalkedOnceAndNoDeeperThanAnArm(t *testing.T) {
	deep := Action{Type: ActArchive}
	for range 20 {
		deep = forEach(inactive(6), deep)
	}
	d := onSchedule(Action{Type: ActFind}, deep)
	seen := []string{}
	d.walkSteps(func(at stepAt) { seen = append(seen, at.where) })
	// The top steps, and the steps of the one arm a rule may have; a deeper nest is a problem,
	// never walked.
	want := []string{"step/0", "step/1", "step/1/step/0"}
	if len(seen) != len(want) {
		t.Fatalf("walked %v", seen)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("walked %v", seen)
		}
	}
}

func TestWhatEachTriggerGives(t *testing.T) {
	cases := map[string]string{
		"page.published": givesPage, "page.commented": givesPage, "manual": givesPage, "task.created": givesPage,
		"attachment.added": givesPage, "person.mentioned": givesPage, "blog.published": givesPost, "blog.commented": givesPost,
		"space.archived": givesSpace, "space.created": givesSpace, "group.member_added": givesPerson,
		TriggerSchedule: givesNothing, TriggerIncoming: givesNothing, "": givesNothing,
	}
	for kind, want := range cases {
		if got := (Trigger{Kind: kind}).gives(); got != want {
			t.Errorf("%q gives %q, want %q", kind, got, want)
		}
	}
}
