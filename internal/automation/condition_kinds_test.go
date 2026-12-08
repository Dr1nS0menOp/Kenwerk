// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The four conditions of wave AU6 (spec 121, D35 to D45): what a form must fix before the rule
// runs, and what the judgement answers, including when it cannot answer.

var (
	otherPerson = uuid.MustParse("0190a0a0-0000-7000-8000-000000000003")
)

func ruleWhen(c Condition) Definition {
	d := onPublish(Action{Type: ActArchive})
	d.Conditions = &c
	return d
}

func tooLong() string { return strings.Repeat("x", maxTextRunes+1) }

var conditionProblemCases = []struct {
	name string
	c    Condition
	code string
	// where is the place of the problem, "conditions" when empty.
	where string
}{
	{"a comparison without a first value", Condition{Kind: CondCompare, Compare: CmpContains, Second: "x"}, "needs_first", ""},
	{"a comparison with a text that is too long", Condition{Kind: CondCompare, First: tooLong(), Second: "x"}, "text_too_long", ""},
	{"a comparison that does not exist", Condition{Kind: CondCompare, First: "a", Compare: "resembles", Second: "x"}, "choose_comparison", ""},
	{"a comparison without a second value", Condition{Kind: CondCompare, First: "a", Compare: CmpContains}, "needs_second", ""},
	{"a pattern that cannot be read", Condition{Kind: CondCompare, First: "a", Compare: CmpHasPattern, Second: "(a"}, "pattern_not_valid", ""},
	{"a pattern that is too long", Condition{Kind: CondCompare, First: "a", Compare: CmpHasPattern, Second: strings.Repeat("a", maxPatternRunes+1)}, "pattern_too_long", ""},
	{"a page condition without rows", Condition{Kind: CondPage}, "needs_criteria", ""},
	{"a page condition with too many rows", Condition{Kind: CondPage, Criteria: make([]PageCriterion, maxCriteriaPerPage+1)}, "too_many_criteria", ""},
	{"a row without a field", Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldTitle, Value: "x"}, {Value: "x"}}}, "choose_field", "conditions/criterion/1"},
	{"a row with a comparison its field lacks", Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldAuthor, Compare: CmpContains, People: []uuid.UUID{somePerson}}}}, "choose_comparison", "conditions/criterion/0"},
	{"a date compared with a pattern", Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldCreated, Compare: CmpHasPattern, Value: "2026"}}}, "choose_comparison", "conditions/criterion/0"},
	{"a person field without people", Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldOwner}}}, "choose_people", "conditions/criterion/0"},
	{"a person field with too many people", Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldOwner, People: make([]uuid.UUID, maxPeoplePerSubject+1)}}}, "choose_people", "conditions/criterion/0"},
	{"a flag that is neither yes nor no", Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldArchived, Value: "maybe"}}}, "choose_flag", "conditions/criterion/0"},
	{"a date that is no day", Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldChanged, Compare: CmpLess, Value: "soon"}}}, "give_date", "conditions/criterion/0"},
	{"a date order without a day", Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldChanged, Compare: CmpGreater}}}, "give_date", "conditions/criterion/0"},
	{"a text row without a value", Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldTitle, Compare: CmpContains}}}, "needs_value", "conditions/criterion/0"},
	{"a text row with a pattern that cannot be read", Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldTitle, Compare: CmpMatchesPattern, Value: "["}}}, "pattern_not_valid", "conditions/criterion/0"},
	{"a person condition that tests nobody", Condition{Kind: CondPerson, People: []uuid.UUID{somePerson}}, "choose_who", ""},
	{"a person condition without people or groups", Condition{Kind: CondPerson, Who: WhoActor}, "choose_subjects", ""},
	{"a person condition with too many people", Condition{Kind: CondPerson, Who: WhoOwner, People: make([]uuid.UUID, maxPeoplePerSubject+1)}, "choose_subjects", ""},
	{"a person condition with too many groups", Condition{Kind: CondPerson, Who: WhoOwner, Groups: make([]uuid.UUID, maxPeoplePerSubject+1)}, "choose_subjects", ""},
	{"a query without a language", Condition{Kind: CondQuery, Value: "label:x"}, "choose_language", ""},
	{"a query in a language that does not exist", Condition{Kind: CondQuery, Language: "sql", Value: "label:x"}, "choose_language", ""},
	{"an empty query", Condition{Kind: CondQuery, Language: LanguageSearch, Value: "  "}, "needs_value", ""},
	{"a query that is too long", Condition{Kind: CondQuery, Language: LanguageSearch, Value: strings.Repeat("a ", maxQueryRunes)}, "query_too_long", ""},
	{"a query the search box would change", Condition{Kind: CondQuery, Language: LanguageSearch, Value: "label:"}, "query_not_understood", ""},
}

func TestAConditionOfWaveAU6SaysWhatIsWrongWithIt(t *testing.T) {
	for _, c := range conditionProblemCases {
		got := ruleWhen(c.c).Problems()
		if len(got) != 1 {
			t.Errorf("%s: %d problems: %+v", c.name, len(got), got)
			continue
		}
		where := c.where
		if where == "" {
			where = whereConditions
		}
		if got[0].Code != c.code || got[0].Where != where || got[0].Kind != kindInput || got[0].Step != stepConditions {
			t.Errorf("%s: got %+v, want code %s at %s", c.name, got[0], c.code, where)
		}
	}
}

func TestAQueryThatCannotBeUnderstoodSaysWhereAndWhy(t *testing.T) {
	got := ruleWhen(Condition{Kind: CondQuery, Language: LanguageSearch, Value: "plan label:"}).Problems()
	if len(got) != 1 || got[0].Reason == "" || got[0].At < 1 {
		t.Fatalf("got %+v", got)
	}
}

func TestAConditionOfWaveAU6IsReadyWhenItIsComplete(t *testing.T) {
	ready := []Condition{
		{Kind: CondCompare, First: "{page.title}", Second: ""},                                // equals, empty: the title is empty
		{Kind: CondCompare, First: "{page.title}", Compare: CmpMatchesPattern, Second: `\d+`}, // a pattern
		{Kind: CondCompare, First: "{page.title}", Compare: CmpLess, Second: "{page.author}"}, // read when it runs
		{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldLabel}, {Field: FieldReview, Compare: CmpLess, Value: "{rule.name}"}}},
		{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldCreated}}},
		{Kind: CondPerson, Who: WhoEditor, Groups: []uuid.UUID{someGroup}},
		{Kind: CondQuery, Language: LanguageSearch, Value: `"team plan" label:handbook`},
	}
	for _, c := range ready {
		if got := ruleWhen(c).Problems(); len(got) != 0 {
			t.Errorf("%s: %+v", c.Kind, got)
		}
	}
}

func TestARuleHoldsAtMostThreeQueries(t *testing.T) {
	query := func(text string) Condition { return Condition{Kind: CondQuery, Language: LanguageSearch, Value: text} }
	three := Condition{Kind: CondAll, Items: []Condition{query("a"), query("b"), query("c")}}
	if got := ruleWhen(three).Problems(); len(got) != 0 {
		t.Fatalf("three queries: %+v", got)
	}
	four := Condition{Kind: CondAll, Items: append(three.Items, query("d"))}
	got := ruleWhen(four).Problems()
	if len(got) != 1 || got[0].Code != "too_many_queries" {
		t.Fatalf("four queries: %+v", got)
	}
}

func TestAPersonConditionThatNeedsAnActorNeedsATriggerThatGivesOne(t *testing.T) {
	actor := Condition{Kind: CondPerson, Who: WhoActor, People: []uuid.UUID{somePerson}}
	for kind, wantProblem := range map[string]bool{TriggerSchedule: true, TriggerIncoming: true, TriggerManual: false, "page.published": false} {
		d := Definition{Trigger: Trigger{Kind: kind, Every: EveryDay, At: "09:00"}, Actions: []Action{{Type: ActFind}}}
		d.Actions = append(d.Actions, Action{Type: ActForEach, Set: &Set{Kind: SetOwnerDisabled}, When: &actor, Steps: []Action{{Type: ActArchive}}})
		got := d.Problems()
		if (len(got) > 0) != wantProblem {
			t.Errorf("%s: %+v", kind, got)
		}
		if wantProblem && got[0].Code != "person_needs_actor" {
			t.Errorf("%s: %+v", kind, got)
		}
	}
}

func TestAConditionThatCannotBeJudgedIsNeverTurnedIntoAYesByNot(t *testing.T) {
	notNumber := Condition{Kind: CondCompare, First: "abc", Compare: CmpLess, Second: "5"}
	for name, c := range map[string]Condition{
		"alone":     notNumber,
		"in not":    {Kind: CondNot, Items: []Condition{notNumber}},
		"in any":    {Kind: CondAny, Items: []Condition{notNumber, {Kind: CondTitle, Value: "plan"}}},
		"in all":    {Kind: CondAll, Items: []Condition{{Kind: CondTitle, Value: "plan"}, notNumber}},
		"in 2 nots": {Kind: CondNot, Items: []Condition{{Kind: CondNot, Items: []Condition{notNumber}}}},
	} {
		held, unjudged := c.holds(facts{title: "plan"}, time.Now())
		if held || unjudged != reasonNotComparable {
			t.Errorf("%s: held %v, unjudged %q", name, held, unjudged)
		}
	}
}

func TestACompareConditionFillsInTheValuesOfThePage(t *testing.T) {
	f := facts{values: map[string]string{"page.title": "Plan 42", "page.author": "Ada"}}
	cases := []struct {
		name string
		c    Condition
		want bool
	}{
		{"equals", Condition{Kind: CondCompare, First: "{page.author}", Second: "ada"}, true},
		{"not equals", Condition{Kind: CondCompare, First: "{page.author}", Compare: CmpNotEquals, Second: "ada"}, false},
		{"mixed text", Condition{Kind: CondCompare, First: "{page.author}: {page.title}", Compare: CmpStartsWith, Second: "Ada: plan"}, true},
		{"a number in a title", Condition{Kind: CondCompare, First: "42", Compare: CmpGreater, Second: "7"}, true},
		{"a pattern on a title", Condition{Kind: CondCompare, First: "{page.title}", Compare: CmpMatchesPattern, Second: `Plan \d+`}, true},
		{"a pattern with a value in it", Condition{Kind: CondCompare, First: "x {page.title} y", Compare: CmpHasPattern, Second: "{page.title}"}, true},
		{"an unknown placeholder stays as written", Condition{Kind: CondCompare, First: "{nothing}", Second: "{nothing}"}, true},
	}
	for _, c := range cases {
		if held, unjudged := c.c.holds(f, time.Now()); held != c.want || unjudged != "" {
			t.Errorf("%s: held %v, unjudged %q", c.name, held, unjudged)
		}
	}
}

func TestAPageConditionHoldsWhenEveryRowHolds(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	f := facts{
		title: "Team plan", text: "Some text", status: "Draft", labels: []string{"handbook", "team"},
		createdAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), updatedAt: time.Date(2026, 12, 6, 23, 0, 0, 0, time.UTC),
		authorID: somePerson, ownerID: otherPerson, archived: true,
	}
	cases := []struct {
		name string
		rows []PageCriterion
		want bool
	}{
		{"a title", []PageCriterion{{Field: FieldTitle, Compare: CmpContains, Value: "PLAN"}}, true},
		{"a status", []PageCriterion{{Field: FieldStatus, Value: "draft"}}, true},
		{"some label equals", []PageCriterion{{Field: FieldLabel, Value: "team"}}, true},
		{"some label does not equal", []PageCriterion{{Field: FieldLabel, Compare: CmpNotEquals, Value: "team"}}, false},
		{"no label contains a word", []PageCriterion{{Field: FieldLabel, Compare: CmpNotContains, Value: "secret"}}, true},
		{"a label that matches a pattern", []PageCriterion{{Field: FieldLabel, Compare: CmpMatchesPattern, Value: "hand.*"}}, true},
		{"a label that does not match a pattern", []PageCriterion{{Field: FieldLabel, Compare: CmpNotMatchesPattern, Value: "hand.*"}}, false},
		{"the day it was created", []PageCriterion{{Field: FieldCreated, Value: "2026-12-01"}}, true},
		{"created before a day", []PageCriterion{{Field: FieldCreated, Compare: CmpLess, Value: "2026-12-02"}}, true},
		{"changed on the day in UTC", []PageCriterion{{Field: FieldChanged, Value: "2026-12-06"}}, true},
		{"no review date", []PageCriterion{{Field: FieldReview}}, true},
		{"a review date is not none", []PageCriterion{{Field: FieldReview, Compare: CmpNotEquals}}, false},
		{"an author is one of", []PageCriterion{{Field: FieldAuthor, People: []uuid.UUID{otherPerson, somePerson}}}, true},
		{"an owner is none of", []PageCriterion{{Field: FieldOwner, Compare: CmpNotEquals, People: []uuid.UUID{somePerson}}}, true},
		{"an editor nobody is one of", []PageCriterion{{Field: FieldEditor, People: []uuid.UUID{somePerson}}}, false},
		{"archived", []PageCriterion{{Field: FieldArchived, Value: "yes"}}, true},
		{"not restricted", []PageCriterion{{Field: FieldRestricted, Value: "no"}}, true},
		{"comments not closed", []PageCriterion{{Field: FieldCommentsClosed, Value: "yes"}}, false},
		{"every row must hold", []PageCriterion{{Field: FieldArchived, Value: "yes"}, {Field: FieldTitle, Value: "other"}}, false},
	}
	for _, c := range cases {
		held, unjudged := (&Condition{Kind: CondPage, Criteria: c.rows}).holds(f, now)
		if held != c.want || unjudged != "" {
			t.Errorf("%s: held %v, unjudged %q", c.name, held, unjudged)
		}
	}
}

func TestAPageWithoutLabelsHasNoneAndMatchesNoLabelComparison(t *testing.T) {
	f := facts{}
	for how, want := range map[string]bool{CmpEquals: true, CmpNotEquals: false} {
		held, _ := (&Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldLabel, Compare: how}}}).holds(f, time.Now())
		if held != want {
			t.Errorf("an empty value with %s on no labels holds %v", how, held)
		}
	}
	held, _ := (&Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldLabel, Value: "x"}}}).holds(f, time.Now())
	if held {
		t.Error("a page with no label has a label")
	}
}

func TestARowThatNoLongerFitsItsFieldIsNotJudged(t *testing.T) {
	for name, row := range map[string]PageCriterion{
		"an unknown field":      {Field: "colour", Value: "x"},
		"a comparison it lacks": {Field: FieldArchived, Compare: CmpContains, Value: "yes"},
	} {
		held, unjudged := (&Condition{Kind: CondPage, Criteria: []PageCriterion{row}}).holds(facts{}, time.Now())
		if held || unjudged != reasonNotComparable {
			t.Errorf("%s: held %v, unjudged %q", name, held, unjudged)
		}
	}
}

func TestADateOrderOnAPageWithoutThatDateIsNotJudged(t *testing.T) {
	held, unjudged := (&Condition{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldReview, Compare: CmpLess, Value: "2026-12-07"}}}).holds(facts{}, time.Now())
	if held || unjudged != reasonNotComparable {
		t.Errorf("held %v, unjudged %q", held, unjudged)
	}
}

func TestAPersonConditionHoldsForThePeopleAndTheMembersOfTheGroups(t *testing.T) {
	f := facts{authorID: somePerson, ownerID: otherPerson, groupsOf: map[uuid.UUID][]uuid.UUID{somePerson: {someGroup}}}
	cases := []struct {
		name string
		c    Condition
		want bool
	}{
		{"a person", Condition{Kind: CondPerson, Who: WhoAuthor, People: []uuid.UUID{somePerson}}, true},
		{"another person", Condition{Kind: CondPerson, Who: WhoOwner, People: []uuid.UUID{somePerson}}, false},
		{"a member of a group", Condition{Kind: CondPerson, Who: WhoAuthor, Groups: []uuid.UUID{someGroup}}, true},
		{"not a member of a group", Condition{Kind: CondPerson, Who: WhoOwner, Groups: []uuid.UUID{someGroup}}, false},
		{"either", Condition{Kind: CondPerson, Who: WhoOwner, People: []uuid.UUID{otherPerson}, Groups: []uuid.UUID{someGroup}}, true},
		{"not the owner, with not", Condition{Kind: CondNot, Items: []Condition{{Kind: CondPerson, Who: WhoOwner, People: []uuid.UUID{somePerson}}}}, true},
	}
	for _, c := range cases {
		if held, unjudged := c.c.holds(f, time.Now()); held != c.want || unjudged != "" {
			t.Errorf("%s: held %v, unjudged %q", c.name, held, unjudged)
		}
	}
}

func TestAPersonWhoIsNotThereCannotBeJudged(t *testing.T) {
	for _, who := range []string{WhoActor, WhoEditor} {
		person := Condition{Kind: CondPerson, Who: who, People: []uuid.UUID{somePerson}}
		for name, c := range map[string]Condition{"alone": person, "in not": {Kind: CondNot, Items: []Condition{person}}} {
			if held, unjudged := c.holds(facts{authorID: somePerson}, time.Now()); held || unjudged != reasonNoPerson {
				t.Errorf("%s %s: held %v, unjudged %q", who, name, held, unjudged)
			}
		}
	}
}

func TestAQueryHoldsWhatTheSearchSaidAndNothingElse(t *testing.T) {
	c := Condition{Kind: CondQuery, Language: LanguageSearch, Value: "label:x"}
	cases := []struct {
		name         string
		queries      map[string]queryAnswer
		want         bool
		wantUnjudged string
	}{
		{"found", map[string]queryAnswer{"label:x": {found: true}}, true, ""},
		{"not found", map[string]queryAnswer{"label:x": {}}, false, ""},
		{"never asked", nil, false, reasonQueryNotClear},
		{"asked about another query", map[string]queryAnswer{"label:y": {found: true}}, false, reasonQueryNotClear},
		{"refused", map[string]queryAnswer{"label:x": {unjudged: reasonAuthorNotAllowed}}, false, reasonAuthorNotAllowed},
	}
	for _, k := range cases {
		held, unjudged := c.holds(facts{queries: k.queries}, time.Now())
		not := Condition{Kind: CondNot, Items: []Condition{c}}
		notHeld, notUnjudged := not.holds(facts{queries: k.queries}, time.Now())
		if held != k.want || unjudged != k.wantUnjudged {
			t.Errorf("%s: held %v, unjudged %q", k.name, held, unjudged)
		}
		if k.wantUnjudged != "" && (notHeld || notUnjudged != k.wantUnjudged) {
			t.Errorf("%s in not: held %v, unjudged %q", k.name, notHeld, notUnjudged)
		}
		if k.wantUnjudged == "" && notHeld == k.want {
			t.Errorf("%s in not: held %v", k.name, notHeld)
		}
	}
}

func TestEveryConditionTheRunReadsIsListedForItsFacts(t *testing.T) {
	tree := &Condition{Kind: CondAll, Items: []Condition{
		{Kind: CondQuery, Language: LanguageSearch, Value: "a"}, {Kind: CondQuery, Language: LanguageSearch, Value: "a"},
		{Kind: CondNot, Items: []Condition{{Kind: CondQuery, Language: LanguageSearch, Value: "b"}}},
		{Kind: CondPerson, Who: WhoActor, Groups: []uuid.UUID{someGroup}},
	}}
	if got := tree.queries(); len(got) != 2 {
		t.Errorf("queries %v", got)
	}
	if !tree.usesActor() || !tree.usesGroups() {
		t.Error("the actor and the groups were not found inside the tree")
	}
	var none *Condition
	if none.usesActor() || none.usesGroups() || len(none.queries()) != 0 {
		t.Error("no conditions read nothing")
	}
}

func TestAPageConditionWithoutRowsHoldsForNoPage(t *testing.T) {
	if held, unjudged := (&Condition{Kind: CondPage}).holds(facts{}, time.Now()); held || unjudged != "" {
		t.Errorf("a page condition with nothing to check held %v, unjudged %q", held, unjudged)
	}
}
