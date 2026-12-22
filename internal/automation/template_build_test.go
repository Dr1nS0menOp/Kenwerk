// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Building a rule from a template (spec 127, wave AT1; D17, D35 to D44). A choice may fill only a
// field the template marks as choosable. These tests try every way of reaching a field that is not
// marked, and see each refused.

var someChoicePerson = uuid.MustParse("0190a0a0-0000-7000-8000-0000000000aa")

func choicesOf(t *testing.T, pairs map[string]any) Choices {
	t.Helper()
	out := Choices{}
	for name, value := range pairs {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = raw
	}
	return out
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, wanted %s", code)
	}
	if got := codeOf(err); got != code {
		t.Fatalf("error %q, wanted the code %s", err, code)
	}
}

// The Input of a rule from a template is built from what is allowed. A field that Input gains later
// is not carried over from the request unless this list, and the code, are changed on purpose.
func TestARuleFromATemplateTakesOnlyTheFieldsOfTheRequestThatAreAllowed(t *testing.T) {
	name, description, notice, who := "Mine", "About it", "every", "managers"
	labels := []string{"a"}
	key := "labelNew"
	in, err := inputFromTemplate(Request{Input: Input{Name: name, Description: &description, Labels: &labels,
		WhoMayChange: &who, FailureNotice: &notice, FromTemplate: &key}}, ForSpace, nil)
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"Name", "Definition", "Description", "Labels", "WhoMayChange", "FailureNotice", "FromTemplate", "builtFromTemplate"}
	got := reflect.ValueOf(in)
	for i := 0; i < got.NumField(); i++ {
		field := got.Type().Field(i).Name
		if !got.Field(i).IsZero() && !slices.Contains(allowed, field) {
			t.Errorf("the Input of a rule from a template carries %s, which no request may set", field)
		}
	}
	for _, field := range allowed {
		if got.FieldByName(field).IsZero() {
			t.Errorf("the Input of a rule from a template lost %s", field)
		}
	}
}

func TestAChoiceCannotNameAField(t *testing.T) {
	// Every name that would reach what a template does not offer: a step, a trigger, an account, a
	// scope of spaces, the whole definition, and the fields of the request that a rule is made from.
	forbidden := []string{
		"actions", "action", "steps", "step", "type", "trigger", "trigger.kind", "kind", "every", "at", "conditions", "condition",
		"definition", "account", "account_id", "accountId", "spaces", "space_id", "space", "owner_id", "enabled", "take_over",
		"confirm_dangerous", "format", "from_template", "name", "description", "labels", "restricted", "address ", " label",
		"Label", "LABEL", "label\x00", "label/0", "actions[0].type", "actions.0.type", "/actions/0/type", "__proto__", "constructor", "",
	}
	for _, name := range forbidden {
		t.Run(name, func(t *testing.T) {
			// The rule that has the most choosable fields, so a name that is only wrong by its spelling is
			// not saved by an accident of the template.
			_, err := BuildFromTemplate("replaceLabel", ForSpace, nil, choicesOf(t, map[string]any{name: "archive"}))
			wantCode(t, err, "unknown_choice")
		})
	}
}

func TestAChoiceCannotFillAFieldOfAnotherTemplate(t *testing.T) {
	// "group" is a choice of restrictOnMove, and not of labelNew, which has none.
	_, err := BuildFromTemplate("labelNew", ForSpace, nil, choicesOf(t, map[string]any{"group": someChoicePerson.String()}))
	wantCode(t, err, "unknown_choice")
	_, err = BuildFromTemplate("restrictOnMove", ForSpace, nil, choicesOf(t, map[string]any{"label": "x"}))
	wantCode(t, err, "unknown_choice")
}

func TestAChoiceCannotCarryAStepATriggerAnAccountOrAScope(t *testing.T) {
	// The value is a piece of a definition that a client wanted to smuggle in through a choosable field.
	smuggled := []any{
		map[string]any{"type": "delete"},
		map[string]any{"trigger": map[string]any{"kind": "page.edited"}},
		map[string]any{"account_id": someChoicePerson.String()},
		map[string]any{"spaces": []string{someChoicePerson.String()}},
		[]any{map[string]any{"type": "delete"}},
		[]any{"a", "b"},
		true,
		12,
		nil,
	}
	for _, value := range smuggled {
		raw, _ := json.Marshal(value)
		t.Run(string(raw), func(t *testing.T) {
			for _, name := range []string{"from", "to"} {
				_, err := BuildFromTemplate("replaceLabel", ForSpace, nil, choicesOf(t, map[string]any{name: value}))
				wantCode(t, err, "choice_not_valid")
			}
		})
	}
}

func TestATextChoiceThatLooksLikeADefinitionStaysText(t *testing.T) {
	// JSON inside a string is a string: it lands in the word and nowhere else.
	smuggle := `{"type":"delete"}`
	d, err := BuildFromTemplate("labelMeetingNotes", ForSpace, nil, choicesOf(t, map[string]any{"word": smuggle}))
	if err != nil {
		t.Fatal(err)
	}
	reference, err := BuildFromTemplate("labelMeetingNotes", ForSpace, nil, choicesOf(t, map[string]any{"word": "old"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := actionTypes(d); !reflect.DeepEqual(got, actionTypes(reference)) {
		t.Fatalf("the steps changed: %v", got)
	}
	if d.Conditions.Value != smuggle {
		t.Fatalf("the text is not kept as text: %q", d.Conditions.Value)
	}
}

func TestAnIdChoiceMustBeAnIdOfThePersonOrThingAsked(t *testing.T) {
	// The other forms a UUID parser reads (no dashes, braces, a prefix) are not the form the API writes.
	plain := someChoicePerson.String()
	otherForms := []any{strings.ReplaceAll(plain, "-", ""), "{" + plain + "}", "urn:uuid:" + plain, strings.ToUpper(plain) + " "}
	for _, bad := range append(otherForms, "", "not-an-id", "00000000-0000-0000-0000-000000000000", "0190a0a0-0000-7000-8000-0000000000aa/../x",
		strings.Repeat("a", 5000), []string{someChoicePerson.String()}, 3) {
		_, err := BuildFromTemplate("restrictOnMove", ForSpace, nil, choicesOf(t, map[string]any{"group": bad}))
		wantCode(t, err, "choice_not_valid")
	}
}

func TestAListChoiceHoldsOneToTwentyDistinctIds(t *testing.T) {
	ids := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = uuid.New().String()
		}
		return out
	}
	for name, bad := range map[string]any{"none": []string{}, "21": ids(21), "twice": []string{someChoicePerson.String(), someChoicePerson.String()},
		"text": "one", "a bad id": []string{"x"}, "no dashes": []string{strings.ReplaceAll(someChoicePerson.String(), "-", "")}, "an object": map[string]any{"id": someChoicePerson.String()}} {
		_, err := BuildFromTemplate("labelByPeople", ForSpace, nil, choicesOf(t, map[string]any{"people": bad}))
		if codeOf(err) != "choice_not_valid" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := BuildFromTemplate("labelByPeople", ForSpace, nil, choicesOf(t, map[string]any{"people": ids(20)})); err != nil {
		t.Fatalf("twenty people are allowed: %v", err)
	}
}

func TestATextChoiceIsOneLineOfPlainTextOfALimitedLength(t *testing.T) {
	for name, bad := range map[string]string{"empty": "", "blank": "   ", "a line break": "a\nb", "a control character": "a\x07b",
		"a text direction mark": "ab\u202ecd", "too long": strings.Repeat("a", 201)} {
		_, err := BuildFromTemplate("labelMeetingNotes", ForSpace, nil, choicesOf(t, map[string]any{"word": bad}))
		if codeOf(err) != "choice_not_valid" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := BuildFromTemplate("labelMeetingNotes", ForSpace, nil, choicesOf(t, map[string]any{"word": strings.Repeat("a", 200)})); err != nil {
		t.Fatalf("a text of 200 characters is allowed: %v", err)
	}
}

func TestADaysChoiceIsAWholeNumberOfDays(t *testing.T) {
	for _, bad := range []any{0, -1, 3651, 1.5, "30", true, []int{30}} {
		_, err := BuildFromTemplate("archiveInactive", ForSpace, nil, choicesOf(t, map[string]any{"days": bad}))
		wantCode(t, err, "choice_not_valid")
	}
	d, err := BuildFromTemplate("archiveInactive", ForSpace, nil, choicesOf(t, map[string]any{"days": 90}))
	if err != nil {
		t.Fatal(err)
	}
	if d.Actions[0].OlderDays != 90 {
		t.Fatalf("days: %d", d.Actions[0].OlderDays)
	}
}

func TestAnUnknownTemplateIsRefused(t *testing.T) {
	for _, key := range []string{"", "nope", "labelnew", "LabelNew", " labelNew", "labelNew ", "../labelNew", "labelNew\x00"} {
		_, err := BuildFromTemplate(key, ForSpace, nil, nil)
		wantCode(t, err, "unknown_template")
	}
}

func TestATemplateIsBuiltOnlyWhereItsTriggerIsHeard(t *testing.T) {
	// archiveLabelled goes through the pages of one space, so it has no meaning for the instance.
	_, err := BuildFromTemplate("archiveLabelled", ForInstance, nil, nil)
	wantCode(t, err, "template_not_for_place")
	if _, err := BuildFromTemplate("archiveLabelled", ForSpace, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, err = BuildFromTemplate("labelNew", TemplatePlace("elsewhere"), nil, nil)
	wantCode(t, err, "template_not_for_place")
}

func TestChoicesLeftOutAreProblemsOfTheRuleNotRefusals(t *testing.T) {
	d, err := BuildFromTemplate("restrictOnMove", ForSpace, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !hasProblem(d.Problems(), "choose_group") {
		t.Fatalf("a restriction without its group is a problem of the rule: %v", d.Problems())
	}
}

func TestEachBuildGivesADefinitionOfItsOwn(t *testing.T) {
	// A definition is changed after it is built (checkSpaces sorts its spaces, a screen edits it): no
	// two builds may share a step, a condition or a list, or one rule would change another.
	for _, tpl := range ruleTemplates {
		first, second := tpl.build(), tpl.build()
		if len(first.Actions) > 0 {
			first.Actions[0].Label = "changed"
			first.Actions[0].Text = "changed"
			if len(first.Actions[0].Steps) > 0 {
				first.Actions[0].Steps[0].Text = "changed"
			}
		}
		if first.Conditions != nil {
			first.Conditions.Value = "changed"
			first.Conditions.Items = append(first.Conditions.Items, Condition{Kind: CondLabel})
		}
		first.Trigger.Fields = append(first.Trigger.Fields, BodyField{Name: "x", Path: "/x"})
		if !reflect.DeepEqual(second, tpl.build()) {
			t.Errorf("%s: a build changed another", tpl.Key)
		}
	}
}

func TestOnlyTheFieldsAChoiceNamesChange(t *testing.T) {
	// For every template, filling every choice changes no step type, no trigger, no number of steps
	// and no scope: a choice fills a value, never the shape of the rule.
	for _, tpl := range ruleTemplates {
		bare, err := BuildFromTemplate(tpl.Key, tpl.firstPlace(), everyCapability, nil)
		if err != nil {
			t.Fatalf("%s: %v", tpl.Key, err)
		}
		filled, err := BuildFromTemplate(tpl.Key, tpl.firstPlace(), everyCapability, testChoices(t, tpl))
		if err != nil {
			t.Fatalf("%s: %v", tpl.Key, err)
		}
		if !reflect.DeepEqual(bare.Trigger, filled.Trigger) {
			t.Errorf("%s: a choice changed the trigger", tpl.Key)
		}
		if !reflect.DeepEqual(bare.Spaces, filled.Spaces) || len(filled.Spaces) != 0 {
			t.Errorf("%s: a choice reached the spaces", tpl.Key)
		}
		if !reflect.DeepEqual(shapeOf(bare), shapeOf(filled)) {
			t.Errorf("%s: a choice changed the shape of the rule: %v, then %v", tpl.Key, shapeOf(bare), shapeOf(filled))
		}
	}
}

// structuralKeys are the parts of a definition that say what a rule does: its trigger, its kinds of
// condition, its steps, and the sets and ways they go through. Everything else is a value.
var structuralKeys = []string{"trigger", "kind", "every", "at", "conditions", "items", "who", "actions", "type", "steps", "set", "when",
	"of", "criteria", "restricted", "mode", "to", "related", "months", "compare"}

// shapeOf is a definition with every value a person may choose left out: what is left is the steps,
// their types, their order and the kinds of condition, which no choice may change.
func shapeOf(d Definition) string {
	raw, _ := json.Marshal(d)
	var tree any
	_ = json.Unmarshal(raw, &tree)
	out, _ := json.Marshal(structure(tree))
	return string(out)
}

func structure(node any) any {
	switch v := node.(type) {
	case map[string]any:
		kept := map[string]any{}
		for _, key := range structuralKeys {
			if value, ok := v[key]; ok {
				kept[key] = structure(value)
			}
		}
		return kept
	case []any:
		kept := make([]any, len(v))
		for i, item := range v {
			kept[i] = structure(item)
		}
		return kept
	}
	return node
}
