// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"testing"

	"github.com/google/uuid"
)

// The parts of wave AT2 (spec 127) that fit only some triggers.

func oneStep(trigger string, a Action) Definition {
	return Definition{Trigger: Trigger{Kind: trigger}, Actions: []Action{a}}
}

func TestAMessageWithoutAPageGoesOnlyToSomeoneNamedWithoutOne(t *testing.T) {
	id := uuid.New()
	for _, tc := range []struct {
		name string
		step Action
		want bool // needs_page
	}{
		{"a group", Action{Type: ActNotify, To: ToGroup, TargetID: &id, Text: "x"}, false},
		{"a person", Action{Type: ActMail, To: ToUser, TargetID: &id, Text: "x"}, false},
		{"the owner of no page", Action{Type: ActNotify, To: ToOwner, Text: "x"}, true},
		{"the author of no page", Action{Type: ActMail, To: ToAuthor, Text: "x"}, true},
		{"a task has a page", Action{Type: ActTask, To: ToGroup, TargetID: &id, Text: "x"}, true},
	} {
		if got := hasProblem(oneStep("space.archived", tc.step).Problems(), "needs_page"); got != tc.want {
			t.Errorf("%s: needs_page is %v", tc.name, got)
		}
	}
}

func TestOnlyATriggerThatNamesAPersonOffersThePerson(t *testing.T) {
	step := Action{Type: ActNotify, To: ToPerson, Text: "x"}
	if hasProblem(oneStep("page.commented", step).Problems(), "person_needs_person") != true {
		t.Error("a comment names no person")
	}
	if hasProblem(oneStep("group.member_added", step).Problems(), "person_needs_person") {
		t.Error("a new member is a person")
	}
}

func TestOnlyANewSpaceGivesTheSpaceOfTheNewPage(t *testing.T) {
	id := uuid.New()
	step := Action{Type: ActTemplate, Mode: ModeTriggerSpace, TargetID: &id, Title: "x"}
	if !hasProblem(oneStep("page.published", step).Problems(), "space_needs_new_space") {
		t.Error("a published page is in no new space")
	}
	if got := oneStep("space.created", step).Problems(); len(got) != 0 {
		t.Errorf("a new space: %v", got)
	}
	step.SpaceID = &id
	if !hasProblem(oneStep("space.created", step).Problems(), "choose_place") {
		t.Error("two places for one page")
	}
}

func TestWhichGroupIsAskedOnlyOfAChangeOfMembersAlone(t *testing.T) {
	group := Condition{Kind: CondGroupIs, Value: uuid.NewString()}
	label := Condition{Kind: CondLabel, Value: "x"}
	step := Action{Type: ActNotify, To: ToPerson, Text: "x"}
	with := func(trigger string, c Condition) []Problem {
		d := oneStep(trigger, step)
		d.Conditions = &c
		return d.Problems()
	}
	if got := with("group.member_added", group); len(got) != 0 {
		t.Errorf("a group alone: %v", got)
	}
	nested := Condition{Kind: CondNot, Items: []Condition{group}}
	if got := with("group.member_removed", nested); len(got) != 0 {
		t.Errorf("not that group: %v", got)
	}
	for name, got := range map[string][]Problem{
		"another trigger":  with("page.published", group),
		"with a label":     with("group.member_added", Condition{Kind: CondAll, Items: []Condition{group, label}}),
		"an empty set too": with("group.member_added", Condition{Kind: CondAll, Items: []Condition{group, {Kind: CondAny}}}),
	} {
		if !hasProblem(got, "group_needs_group") {
			t.Errorf("%s: %v", name, got)
		}
	}
	if !hasProblem(with("group.member_added", Condition{Kind: CondGroupIs, Value: "everyone"}), "choose_subject") {
		t.Error("a group that is no id")
	}
}

func TestTheNewPartsAreFormatThreeSoAnOldNodeRunsNothing(t *testing.T) {
	id := uuid.New()
	for name, d := range map[string]Definition{
		"the person": oneStep("group.member_added", Action{Type: ActNotify, To: ToPerson, Text: "x"}),
		// A trigger with a page: nothing but the recipient is new.
		"a person of a page": oneStep("page.published", Action{Type: ActNotify, To: ToPerson, Text: "x"}),
		"the new space":      oneStep("space.created", Action{Type: ActTemplate, Mode: ModeTriggerSpace, TargetID: &id, Title: "x"}),
		"the day":            oneStep("page.published", Action{Type: ActNotify, To: ToOwner, Text: "{run.date}"}),
	} {
		if got := d.Format(); got != formatThree {
			t.Errorf("%s: format %d", name, got)
		}
	}
}

func TestAMessageWithoutAPageIsFormatThreeWhateverItsTrigger(t *testing.T) {
	id := uuid.New()
	tell := Action{Type: ActNotify, To: ToGroup, TargetID: &id, Text: "x"}
	after := func(trigger string, steps ...Action) int {
		return Definition{Trigger: Trigger{Kind: trigger}, Actions: steps}.Format()
	}
	mail := Action{Type: ActMail, To: ToUser, TargetID: &id, Text: "x"}
	for name, got := range map[string]int{
		"a trigger without a page": after("space.archived", tell),
		"a mail to one person":     after("group.member_added", mail),
		"after a For each step":    after(TriggerSchedule, forEachOf(Set{Kind: "inactive", Months: 6}, Action{Type: ActArchive}), tell),
		"before a Find pages step": after(TriggerIncoming, tell, Action{Type: ActFind}),
	} {
		if got != formatThree {
			t.Errorf("%s: format %d", name, got)
		}
	}
	for name, got := range map[string]int{
		"a trigger with a page":   after("page.published", tell),
		"after a Find pages step": after("space.archived", Action{Type: ActFind}, tell),
	} {
		if got != formatOne {
			t.Errorf("%s: format %d, and the previous release reads it", name, got)
		}
	}
	if got := after(TriggerSchedule, forEachOf(Set{Kind: "inactive", Months: 6}, tell)); got != 2 {
		t.Errorf("inside a For each step the message has a page: format %d", got)
	}
}

func TestWhichGroupIsNotAskedOfThePagesOfAForEachStep(t *testing.T) {
	group := Condition{Kind: CondGroupIs, Value: uuid.NewString()}
	step := forEachOf(Set{Kind: "inactive", Months: 6}, Action{Type: ActAddLabel, Label: "x"})
	step.When = &Condition{Kind: CondNot, Items: []Condition{group}}
	d := oneStep("group.member_added", step)
	d.Conditions = &group
	if got := d.Problems(); !hasProblem(got, "group_needs_group") {
		t.Errorf("%v", got)
	}
}

func TestOnlyARuleThatOnlyTellsReadsAPageInTheTrash(t *testing.T) {
	notify := Action{Type: ActNotify, To: ToOwner, Text: "x"}
	with := func(change func(*Definition)) bool {
		d := oneStep("page.deleted", notify)
		change(&d)
		return d.onlyTells()
	}
	if !with(func(*Definition) {}) {
		t.Fatal("a rule that only tells")
	}
	for name, change := range map[string]func(*Definition){
		"another trigger": func(d *Definition) { d.Trigger.Kind = "page.published" },
		"a condition":     func(d *Definition) { d.Conditions = &Condition{Kind: CondLabel, Value: "x"} },
		"another step":    func(d *Definition) { d.Actions = append(d.Actions, Action{Type: ActWebhook}) },
		"a mail":          func(d *Definition) { d.Actions[0].Type = ActMail },
	} {
		if with(change) {
			t.Errorf("%s reads the trash", name)
		}
	}
}

func TestNobodyStartedAPageDueForReviewOrARefusedFile(t *testing.T) {
	when := &Condition{Kind: CondPerson, Who: WhoActor, People: []uuid.UUID{uuid.New()}}
	for _, trigger := range []string{TriggerReviewDue, TriggerScanRejected} {
		step := forEachOf(Set{Kind: "inactive", Months: 6}, Action{Type: ActAddLabel, Label: "x"})
		step.When = when
		d := oneStep(trigger, step)
		if !hasProblem(d.Problems(), "person_needs_actor") {
			t.Errorf("%s: %v", trigger, d.Problems())
		}
	}
}
