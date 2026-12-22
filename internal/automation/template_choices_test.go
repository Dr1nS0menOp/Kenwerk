// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/labels"
)

// What a choice may be and what it may touch (spec 127, wave AT1): labels written as a page writes
// them, the fields each choice fills, the capability a template needs, and everything a request for a
// rule from a template may not bring.

func TestALabelChoiceIsWrittenAsAPageWritesALabel(t *testing.T) {
	d, err := BuildFromTemplate("replaceLabel", ForSpace, nil, choicesOf(t, map[string]any{"from": "Needs Review", "to": "  Done_2 "}))
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{d.Actions[0].Label, d.Actions[1].Label, d.Actions[2].Label}; !slices.Equal(got, []string{"needs-review", "needs-review", "done_2"}) {
		t.Fatalf("labels: %v", got)
	}
	people := choicesOf(t, map[string]any{"people": []string{someChoicePerson.String()}, "label": "Ünïcode Label"})
	d, err = BuildFromTemplate("labelByPeople", ForSpace, nil, people)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := labels.Clean(d.Actions[0].Label); err != nil || again != d.Actions[0].Label {
		t.Fatalf("the label %q is not the form a page keeps: %q, %v", d.Actions[0].Label, again, err)
	}
}

func TestALabelThatAPageCannotHaveIsRefusedWhenTheRuleIsMade(t *testing.T) {
	bad := []string{"", "   ", "Done!", strings.Repeat("a", 65), "a\u200bb", "a/b", "{page.title}", "a\x00b", "<b>", strings.Repeat("a", 201)}
	for _, tc := range []struct{ key, name string }{{"replaceLabel", "from"}, {"replaceLabel", "to"}, {"labelByPeople", "label"}} {
		for _, label := range bad {
			_, err := BuildFromTemplate(tc.key, ForSpace, nil, choicesOf(t, map[string]any{tc.name: label}))
			if codeOf(err) != "choice_not_valid" {
				t.Errorf("%s %s %q: %v", tc.key, tc.name, label, err)
			}
		}
		for _, raw := range []string{"null", "5", `["a"]`, `{"a":1}`, "true"} {
			_, err := BuildFromTemplate(tc.key, ForSpace, nil, Choices{tc.name: json.RawMessage(raw)})
			if codeOf(err) != "choice_not_valid" {
				t.Errorf("%s %s %s: %v", tc.key, tc.name, raw, err)
			}
		}
	}
	if _, err := BuildFromTemplate("replaceLabel", ForSpace, nil, choicesOf(t, map[string]any{"from": strings.Repeat("a", 64)})); err != nil {
		t.Fatalf("a label of 64 characters is allowed: %v", err)
	}
}

func TestEveryChoiceOfALabelIsOfTheLabelKind(t *testing.T) {
	for _, tpl := range ruleTemplates {
		for _, slot := range tpl.Slots {
			if (slot.About == "label") != (slot.Kind == SlotLabel) {
				t.Errorf("%s/%s: about %q, kind %q: a label is read as a label, and nothing else is", tpl.Key, slot.Name, slot.About, slot.Kind)
			}
		}
	}
}

// slotFields names, for every choice of the catalogue, the fields of the definition it fills, as the
// paths of the JSON of the definition. It is written by hand, apart from the code that fills them.
var slotFields = map[string][]string{
	"archiveInactive/days":       {"/actions/0/older_days"},
	"replaceLabel/from":          {"/actions/0/label", "/actions/1/label"},
	"replaceLabel/to":            {"/actions/2/label"},
	"labelMeetingNotes/word":     {"/conditions/value"},
	"fileMeetingNotes/page":      {"/actions/0/parent_id"},
	"newOwner/owner":             {"/actions/0/steps/0/target_id"},
	"ownerOnMove/owner":          {"/actions/0/target_id"},
	"labelByPeople/people":       {"/conditions/people"},
	"labelByPeople/label":        {"/actions/0/label"},
	"watchBranch/page":           {"/conditions/value"},
	"watchBranch/person":         {"/actions/0/target_id"},
	"readyForReview/group":       {"/actions/0/target_id"},
	"sendPublished/address":      {"/actions/0/address"},
	"chatOnBranch/page":          {"/conditions/value"},
	"chatOnBranch/address":       {"/actions/0/address"},
	"sendToChatByHand/address":   {"/actions/0/address"},
	"restrictOnMove/group":       {"/actions/0/target_id"},
	"restrictConfidential/group": {"/actions/0/target_id"},
	"guestEditTellsOwner/group":  {"/conditions/groups"},
	"weeklyMeetingPage/template": {"/actions/0/target_id"},
	"welcomeMember/group":        {"/conditions/value"},
	"mailSpaceArchived/group":    {"/actions/0/target_id"},
	"incomingNotice/group":       {"/actions/0/target_id"},
	"refusedFileAlert/group":     {"/actions/0/target_id"},

	"starterPagesInNewSpace/template": {"/actions/0/target_id"},
}

// leavesOf lists every value of the JSON of a definition by its path, the items of a list by their place.
func leavesOf(t *testing.T, d Definition) map[string]string {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	var walk func(path string, node any)
	walk = func(path string, node any) {
		switch v := node.(type) {
		case map[string]any:
			for key, child := range v {
				walk(path+"/"+key, child)
			}
		case []any:
			for i, child := range v {
				walk(path+"/"+strconv.Itoa(i), child)
			}
		default:
			leaf, _ := json.Marshal(v)
			out[path] = string(leaf)
		}
	}
	walk("", tree)
	return out
}

// changedBetween lists the paths where two definitions differ, or where only one has a value.
func changedBetween(before, after map[string]string) []string {
	changed := []string{}
	for path, value := range after {
		if old, ok := before[path]; !ok || old != value {
			changed = append(changed, path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			changed = append(changed, path)
		}
	}
	slices.Sort(changed)
	return changed
}

// lies says whether a changed path is the declared field or a part of it (an item of a list).
func lies(changed string, declared []string) bool {
	return slices.ContainsFunc(declared, func(field string) bool { return changed == field || strings.HasPrefix(changed, field+"/") })
}

func TestEachChoiceChangesTheFieldsItDeclaresAndNothingElse(t *testing.T) {
	seen := 0
	for _, tpl := range ruleTemplates {
		bare, err := BuildFromTemplate(tpl.Key, tpl.firstPlace(), everyCapability, nil)
		if err != nil {
			t.Fatalf("%s: %v", tpl.Key, err)
		}
		for _, slot := range tpl.Slots {
			name := tpl.Key + "/" + slot.Name
			declared, ok := slotFields[name]
			if !ok {
				t.Errorf("%s: the fields of this choice are not declared", name)
				continue
			}
			seen++
			checkFieldsFilled(t, name, declared, changedByOneChoice(t, tpl, slot, bare))
		}
	}
	if seen != len(slotFields) {
		t.Errorf("%d choices of the catalogue, %d declared: an entry names a choice that is gone", seen, len(slotFields))
	}
}

// changedByOneChoice lists the paths that differ from the bare template when only this choice is made.
func changedByOneChoice(t *testing.T, tpl Template, slot Slot, bare Definition) []string {
	t.Helper()
	filled, err := BuildFromTemplate(tpl.Key, tpl.firstPlace(), everyCapability, choicesOf(t, map[string]any{slot.Name: testChoice(t, tpl, slot)}))
	if err != nil {
		t.Fatalf("%s/%s: %v", tpl.Key, slot.Name, err)
	}
	return changedBetween(leavesOf(t, bare), leavesOf(t, filled))
}

// checkFieldsFilled sees that what changed is what was declared: no other path, and each declared one.
func checkFieldsFilled(t *testing.T, name string, declared, changed []string) {
	t.Helper()
	for _, path := range changed {
		if !lies(path, declared) {
			t.Errorf("%s changed %s, which it does not declare", name, path)
		}
	}
	for _, field := range declared {
		if !slices.ContainsFunc(changed, func(path string) bool { return lies(path, []string{field}) }) {
			t.Errorf("%s did not fill %s, which it declares", name, field)
		}
	}
}

// withTemplateNeeding adds a template to the catalogue for the length of a test: one that needs a capability.
func withTemplateNeeding(t *testing.T, need string) {
	t.Helper()
	saved := ruleTemplates
	ruleTemplates = append(slices.Clone(ruleTemplates), Template{Key: "needsOutside", Section: SectionAI, Title: "Needs outside", Description: "Needs something.", Needs: need,
		build: func() Definition { return eventRule("page.published", Action{Type: ActAddLabel, Label: "x"}) }})
	t.Cleanup(func() { ruleTemplates = saved })
}

func TestATemplateThatNeedsACapabilityIsRefusedAndNotListedWithoutIt(t *testing.T) {
	withTemplateNeeding(t, "ai")
	for name, have := range map[string]Capabilities{"nil": nil, "another": func(need string) bool { return need == "other" }, "nothing": func(string) bool { return false }} {
		_, err := BuildFromTemplate("needsOutside", ForSpace, have, nil)
		if codeOf(err) != "template_needs_ai" {
			t.Errorf("%s: %v", name, err)
		}
		if slices.ContainsFunc(TemplatesFor(ForSpace, have), func(i TemplateInfo) bool { return i.Key == "needsOutside" }) {
			t.Errorf("%s: the list shows a template the installation cannot make", name)
		}
	}
}

func TestATemplateThatNeedsACapabilityIsBuiltAndListedWithIt(t *testing.T) {
	withTemplateNeeding(t, "ai")
	have := Capabilities(func(need string) bool { return need == "ai" })
	if _, err := BuildFromTemplate("needsOutside", ForSpace, have, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(TemplatesFor(ForSpace, have), func(i TemplateInfo) bool { return i.Key == "needsOutside" && i.Needs == "ai" }) {
		t.Fatal("the list does not show a template the installation can make")
	}
}

func TestAnInstallationHasNoCapabilityUntilOneIsNamed(t *testing.T) {
	have, err := (*Service)(nil).Capabilities(context.Background())
	if err != nil || have("ai") {
		t.Fatal("a capability nobody gave is there")
	}
	if !Capabilities(nil).has("") {
		t.Fatal("a template that needs nothing is refused")
	}
}

func TestARequestForATemplateThatBringsAnythingMoreIsRefused(t *testing.T) {
	account, key := uuid.New(), "labelNew"
	definition := Definition{Trigger: Trigger{Kind: "page.edited"}}
	cases := map[string]struct {
		in   Input
		code string
	}{
		"an account":            {Input{AccountID: &account}, "template_request_only"},
		"a take-over":           {Input{TakeOver: true}, "template_request_only"},
		"a reason to take over": {Input{TakeOverReason: "because"}, "template_request_only"},
		"a confirmation":        {Input{ConfirmDangerous: "abc"}, "template_request_only"},
		"a format":              {Input{Format: 1}, "template_request_only"},
		"a switch-on":           {Input{Enabled: true}, "template_starts_off"},
		"a definition":          {Input{Definition: definition}, "template_with_definition"},
	}
	for name, tc := range cases {
		tc.in.FromTemplate = &key
		_, err := inputFromTemplate(Request{Input: tc.in}, ForSpace, nil)
		if codeOf(err) != tc.code {
			t.Errorf("%s: %v, wanted %s", name, err, tc.code)
		}
	}
	_, err := inputFromTemplate(Request{Choices: Choices{}}, ForSpace, nil)
	wantCode(t, err, "choices_need_template")
	blank := "  "
	_, err = inputFromTemplate(Request{Input: Input{FromTemplate: &blank}}, ForSpace, nil)
	wantCode(t, err, "choices_need_template")
}

func TestAnUnknownNameInARefusalIsShownWithoutWhatIsNotText(t *testing.T) {
	cases := map[string]string{
		"plain":                 "plain",
		"a b":                   "a b",
		"tab\tin":               "tabin",
		"a\x00b\x07c":           "abc",
		"del\x7fete":            "delete",
		"tilde~stays":           "tilde~stays",
		"bad\xffbyte":           "badbyte",
		"mark�here":             "markhere",
		strings.Repeat("a", 40): strings.Repeat("a", 40),
		strings.Repeat("a", 41): strings.Repeat("a", 40) + "...",
		strings.Repeat("é", 41): strings.Repeat("é", 40) + "...",
	}
	for in, want := range cases {
		if got := printable(in); got != want {
			t.Errorf("printable(%q) = %q, wanted %q", in, got, want)
		}
	}
}

func TestADaysChoiceIsOnlyDigits(t *testing.T) {
	for _, raw := range []string{"+30", "+1", "-30", "-0", "0", "1e2", "3.0", "0x1f", "३०", `"30"`, "true", "3650 1", "3651"} {
		_, err := BuildFromTemplate("archiveInactive", ForSpace, nil, Choices{"days": json.RawMessage(raw)})
		if codeOf(err) != "choice_not_valid" {
			t.Errorf("%s: %v", raw, err)
		}
	}
	for _, raw := range []string{"1", " 30 ", "3650"} {
		if _, err := BuildFromTemplate("archiveInactive", ForSpace, nil, Choices{"days": json.RawMessage(raw)}); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
}
