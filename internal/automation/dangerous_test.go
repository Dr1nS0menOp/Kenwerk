// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The guard for dangerous steps (spec 121, PLT-177, PLT-178).

// everyActionType is each type of action there is, written out so that adding one fails the
// test below until its author has said whether it is safe or dangerous.
var everyActionType = []string{
	ActFind, ActTemplate, ActCopy, ActMove, ActArchive, ActDelete, ActRestrict, ActAddLabel, ActDropLabel,
	ActStatus, ActOwner, ActComment, ActWatch, ActUnwatch, ActNotify, ActMail, ActTask, ActWebhook, ActChat,
	ActRename, ActUnarchive, ActSetReview, ActAskApproval, ActCommentsClosed,
}

// dangerousTypes are the types of PLT-177 that are dangerous whatever their settings.
var dangerousTypes = []string{ActDelete, ActArchive, ActMove, ActRestrict, ActOwner, ActWebhook, ActChat, ActMail}

func TestEveryActionTypeIsSafeOrDangerous(t *testing.T) {
	if len(actionKinds) != len(everyActionType) {
		t.Fatalf("%d types are judged, and %d exist", len(actionKinds), len(everyActionType))
	}
	for _, kind := range everyActionType {
		if _, judged := actionKinds[kind]; !judged {
			t.Errorf("%s is neither safe nor dangerous", kind)
		}
	}
}

func TestExactlyTheDangerousTypesOfTheSpecAreDangerous(t *testing.T) {
	for _, kind := range everyActionType {
		want := slices.Contains(dangerousTypes, kind)
		if got := (Action{Type: kind}).dangerous(nil); got != want {
			t.Errorf("%s: dangerous is %v, want %v", kind, got, want)
		}
	}
}

// listInScreen reads a list of words, such as ACTIONS, from the file of the screen that has them.
func listInScreen(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile("../../web/src/views/rule-definition.ts")
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`(?s)export const ` + name + ` = \[(.*?)\];`).FindSubmatch(raw)
	if list == nil {
		t.Fatalf("rule-definition.ts has no list %s", name)
	}
	var words []string
	for _, word := range regexp.MustCompile(`'([a-z_]+)'`).FindAllSubmatch(list[1], -1) {
		words = append(words, string(word[1]))
	}
	slices.Sort(words)
	return words
}

func TestTheScreenOffersExactlyTheTypesTheServerKnows(t *testing.T) {
	if got, want := listInScreen(t, "ACTIONS"), slices.Sorted(maps.Keys(actionKinds)); !slices.Equal(got, want) {
		t.Fatalf("the screen offers %v, and the server knows %v", got, want)
	}
}

func TestTheScreenNamesTheDangerousTypesTheServerDoes(t *testing.T) {
	want := slices.Clone(dangerousTypes)
	slices.Sort(want)
	if got := listInScreen(t, "DANGEROUS_ACTIONS"); !slices.Equal(got, want) {
		t.Fatalf("the screen says %v are dangerous, and the server says %v", got, want)
	}
}

func TestATypeNobodyJudgedIsDangerous(t *testing.T) {
	for _, kind := range []string{"", "x", "Archive", "set_property"} {
		if !(Action{Type: kind}).dangerous(nil) {
			t.Errorf("%q counts as safe", kind)
		}
	}
}

func TestATypeNobodyJudgedIsNoAction(t *testing.T) {
	if got := (Action{Type: "set_property"}).problem(); got.code != "not_an_action" {
		t.Fatalf("an unknown type is %q", got.code)
	}
}

func TestACopyIsDangerousOnlyIntoAnotherSpace(t *testing.T) {
	here, there := uuid.MustParse("0190a0a0-0000-7000-8000-0000000000a1"), uuid.MustParse("0190a0a0-0000-7000-8000-0000000000a2")
	for _, c := range []struct {
		name  string
		a     Action
		space *uuid.UUID
		want  bool
	}{
		{"in its own space, by default", Action{Type: ActCopy}, &here, false},
		{"below a page, in its own space", Action{Type: ActCopy, ParentID: &there}, &here, false},
		{"into the rule's own space", Action{Type: ActCopy, SpaceID: &here}, &here, false},
		{"into another space", Action{Type: ActCopy, SpaceID: &there}, &here, true},
		{"by a rule of the instance, by default", Action{Type: ActCopy}, nil, false},
		{"by a rule of the instance, into a space", Action{Type: ActCopy, SpaceID: &here}, nil, true},
	} {
		if got := c.a.dangerous(c.space); got != c.want {
			t.Errorf("%s: dangerous is %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTheDangerousStepsAreListedInOrderWithTheirType(t *testing.T) {
	d := Definition{Trigger: Trigger{Kind: "page.published"}, Actions: []Action{
		{Type: ActAddLabel, Label: "x"}, {Type: ActArchive}, {Type: ActRename, Title: "y"}, {Type: ActWebhook, Address: "https://example.org"}}}
	got := d.dangerousSteps(nil)
	want := []DangerousStep{{Step: 1, Where: "step/1", Type: ActArchive}, {Step: 3, Where: "step/3", Type: ActWebhook}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if safe := (Definition{Actions: []Action{{Type: ActAddLabel}}}).dangerousSteps(nil); safe == nil || len(safe) != 0 {
		t.Fatalf("a rule without any must give an empty list, not %#v", safe)
	}
}

func TestAConfirmationNamesTheStepsAndWhoHoldsTheRule(t *testing.T) {
	owner, account, other := uuid.New(), uuid.New(), uuid.New()
	d := onPublish(Action{Type: ActArchive})
	hash := func(d Definition, o, a uuid.UUID) string {
		h, err := guardHash(d, o, a)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	base := hash(d, owner, account)
	if base != hash(onPublish(Action{Type: ActArchive}), owner, account) {
		t.Fatal("the same steps and holder must name the same thing")
	}
	for name, got := range map[string]string{
		"other steps":   hash(onPublish(Action{Type: ActDelete}), owner, account),
		"other owner":   hash(d, other, account),
		"other account": hash(d, owner, other),
	} {
		if got == base {
			t.Errorf("%s name the same thing", name)
		}
	}
}

func TestOnlyADryRunOfTheSameStepsWithinADayCounts(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	at := func(ago time.Duration) *time.Time { moment := now.Add(-ago); return &moment }
	later := now.Add(time.Hour)
	holder, someoneElse := uuid.New(), uuid.New()
	for _, c := range []struct {
		name string
		rule Rule
		want bool
	}{
		{"made a moment ago", Rule{OwnerID: holder, dryRunBy: holder, dryRunAt: at(time.Minute), dryRunHash: "h"}, true},
		{"made this very moment", Rule{OwnerID: holder, dryRunBy: holder, dryRunAt: at(0), dryRunHash: "h"}, true},
		{"just under a day old", Rule{OwnerID: holder, dryRunBy: holder, dryRunAt: at(dryRunLifetime - time.Second), dryRunHash: "h"}, true},
		{"a day old", Rule{OwnerID: holder, dryRunBy: holder, dryRunAt: at(dryRunLifetime), dryRunHash: "h"}, false},
		{"of other steps", Rule{OwnerID: holder, dryRunBy: holder, dryRunAt: at(time.Minute), dryRunHash: "other"}, false},
		{"made by someone who does not hold the rule", Rule{OwnerID: holder, dryRunBy: someoneElse, dryRunAt: at(time.Minute), dryRunHash: "h"}, false},
		{"never made", Rule{OwnerID: holder, dryRunBy: holder, dryRunHash: "h"}, false},
		{"dated in the future", Rule{OwnerID: holder, dryRunBy: holder, dryRunAt: &later, dryRunHash: "h"}, false},
	} {
		if got := c.rule.hasFreshDryRun("h", now); got != c.want {
			t.Errorf("%s: counts is %v, want %v", c.name, got, c.want)
		}
	}
}

func TestADangerousRuleAlreadyOnIsNotAskedAgainUnlessItsStepsOrHolderChange(t *testing.T) {
	owner, account := uuid.New(), uuid.New()
	was := Rule{Enabled: true, OwnerID: owner, AccountID: account, Definition: onPublish(Action{Type: ActArchive})}
	same := was
	renamed := was
	renamed.Name = "Another name"
	changed := was
	changed.Definition = onPublish(Action{Type: ActDelete})
	lent := was
	lent.AccountID = uuid.New()
	for _, c := range []struct {
		name string
		e    enabling
		asks bool
	}{
		{"unchanged and on", enabling{rule: same, was: &was}, false},
		{"only renamed", enabling{rule: renamed, was: &was}, false},
		{"other steps", enabling{rule: changed, was: &was}, true},
		{"another account", enabling{rule: lent, was: &was}, true},
		{"switched on from off", enabling{rule: same, was: &Rule{OwnerID: owner, AccountID: account, Definition: was.Definition}}, true},
		{"a new rule", enabling{rule: same}, true},
	} {
		so, err := c.e.switchOn()
		if err != nil {
			t.Fatal(err)
		}
		if got := len(so.steps) > 0; got != c.asks {
			t.Errorf("%s: asks is %v, want %v", c.name, got, c.asks)
		}
	}
}

func TestARuleWithoutDangerousStepsIsNeverAsked(t *testing.T) {
	so, err := (enabling{rule: Rule{Definition: onPublish(Action{Type: ActAddLabel, Label: "x"})}}).switchOn()
	if err != nil || len(so.steps) != 0 {
		t.Fatalf("asked %v, %v", so, err)
	}
}

func TestThePageStepsNeedWhatTheyNeed(t *testing.T) {
	for _, c := range []struct {
		name string
		a    Action
		code string
	}{
		{"a rename without a title", Action{Type: ActRename, Title: "  "}, "give_new_title"},
		{"a rename with a title", Action{Type: ActRename, Title: "New {page.title}"}, ""},
		{"a review without a way", Action{Type: ActSetReview}, "choose_review"},
		{"a review set for no days", Action{Type: ActSetReview, Mode: ModeSet}, "give_review_days"},
		{"a review set too far ahead", Action{Type: ActSetReview, Mode: ModeSet, Days: maxReviewDays + 1}, "give_review_days"},
		{"a review set for a month", Action{Type: ActSetReview, Mode: ModeSet, Days: 30}, ""},
		{"a review cleared", Action{Type: ActSetReview, Mode: ModeClear}, ""},
		{"comments without a way", Action{Type: ActCommentsClosed}, "choose_comments"},
		{"comments with a made-up way", Action{Type: ActCommentsClosed, Mode: "shut"}, "choose_comments"},
		{"comments closed", Action{Type: ActCommentsClosed, Mode: ModeClose}, ""},
		{"comments opened", Action{Type: ActCommentsClosed, Mode: ModeOpen}, ""},
		{"an unarchive", Action{Type: ActUnarchive}, ""},
		{"an approval without a message", Action{Type: ActAskApproval}, ""},
		{"an approval with a message that is too long", Action{Type: ActAskApproval, Text: string(make([]rune, maxTextRunes+1))}, "text_too_long"},
	} {
		if got := c.a.problem().code; got != c.code {
			t.Errorf("%s: problem %q, want %q", c.name, got, c.code)
		}
	}
}

func TestEveryPageStepNeedsAPage(t *testing.T) {
	for _, kind := range []string{ActRename, ActUnarchive, ActSetReview, ActAskApproval, ActCommentsClosed} {
		if !needsPage(kind) {
			t.Errorf("%s does not need a page", kind)
		}
	}
}

func TestADryRunCountsWhatEachDangerousStepWouldDo(t *testing.T) {
	page := uuid.New()
	d := onPublish(Action{Type: ActAddLabel, Label: "x"}, Action{Type: ActArchive}, Action{Type: ActWebhook, Address: "https://example.org"})
	steps := []Step{
		{Key: "0:" + page.String(), Action: ActAddLabel, State: stepWould, Note: "would_add_label", PageID: &page},
		{Key: "1:" + page.String(), Action: ActArchive, State: stepWould, Note: "would_archive", PageID: &page},
		{Key: "1:" + uuid.NewString(), Action: ActArchive, State: stepWould, Note: "account_may_not", PageID: &page},
		{Key: "2", Action: ActWebhook, State: stepWould, Note: "would_webhook"},
	}
	got := touchesOf(d, nil, steps)
	want := []Touch{{Step: 1, Where: "step/1", Type: ActArchive, Pages: 1, Runs: 1}, {Step: 2, Where: "step/2", Type: ActWebhook, Pages: 0, Runs: 1}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAStepKeyNamesItsPlace(t *testing.T) {
	for key, want := range map[string]string{"3": "step/3", "12:0190a0a0-0000-7000-8000-0000000000a1": "step/12",
		"2.1:0190a0a0-0000-7000-8000-0000000000a1": "step/2/step/1", "": "", "x:1": "", "2.x:1": "", ".1:1": ""} {
		if got := whereOfKey(key); got != want {
			t.Errorf("%q is at %q, want %q", key, got, want)
		}
	}
}

func TestADangerousStepInsideAForEachIsListedAtItsPlace(t *testing.T) {
	d := onSchedule(Action{Type: ActAddLabel, Label: "x"}, forEach(inactive(6), Action{Type: ActAddLabel, Label: "y"}, Action{Type: ActArchive}))
	got := d.dangerousSteps(nil)
	want := []DangerousStep{{Step: 1, Where: "step/1/step/1", Type: ActArchive}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestADryRunCountsTheStepsInsideAForEachAtTheirPlace(t *testing.T) {
	page, other := uuid.New(), uuid.New()
	d := onSchedule(forEach(inactive(6), Action{Type: ActArchive}))
	steps := []Step{
		{Key: "0.0:" + page.String(), Action: ActArchive, State: stepWould, Note: "would_archive", PageID: &page},
		{Key: "0.0:" + other.String(), Action: ActArchive, State: stepWould, Note: "would_archive", PageID: &other},
		{Key: "0.0:" + uuid.NewString(), Action: ActArchive, State: stepSkipped, Note: "not_visible", PageID: &page},
	}
	got := touchesOf(d, nil, steps)
	want := []Touch{{Step: 0, Where: "step/0/step/0", Type: ActArchive, Pages: 2, Runs: 2}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestTheGuardHashCoversTheConditionsAndTheArm(t *testing.T) {
	owner, account := uuid.New(), uuid.New()
	hashOf := func(d Definition) string {
		h, err := guardHash(d, owner, account)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	base := onPublish(Action{Type: ActArchive})
	withCondition := base
	withCondition.Conditions = &Condition{Kind: CondLabel, Value: "archive"}
	inArm := onSchedule(forEach(inactive(6), Action{Type: ActArchive}))
	inArmOther := onSchedule(forEach(inactive(7), Action{Type: ActArchive}))
	inArmWhen := onSchedule(forEach(inactive(6), Action{Type: ActArchive}))
	inArmWhen.Actions[0].When = &archiveTag
	hashes := map[string]bool{}
	for _, d := range []Definition{base, withCondition, inArm, inArmOther, inArmWhen} {
		hashes[hashOf(d)] = true
	}
	if len(hashes) != 5 {
		t.Fatalf("a change of conditions, set or arm must be another hash: %d different of 5", len(hashes))
	}
}
