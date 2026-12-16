// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// The fields of the body of a signed incoming call (spec 121, wave AU9, PLT-181).

func withFields(fields ...BodyField) Definition {
	return Definition{Trigger: Trigger{Kind: TriggerIncoming, Fields: fields},
		Actions: []Action{{Type: ActFind}, {Type: ActAddLabel, Label: "{hook.label}"}}}
}

func TestAPathThatIsNoJSONPointerIsRefused(t *testing.T) {
	for _, path := range []string{"", "title", "/a~", "/a~2", "/" + strings.Repeat("a", maxHookPathBytes)} {
		if _, ok := pointerTokens(path); ok {
			t.Errorf("%q was taken as a path", path)
		}
	}
}

func TestAPointerReadsItsEscapesInTheOrderOfTheRFC(t *testing.T) {
	got, ok := pointerTokens("/a~1b/m~0n/~01/")
	if !ok || !slices.Equal(got, []string{"a/b", "m~n", "~1", ""}) {
		t.Fatalf("tokens %q", got)
	}
}

func TestAPointerNamesNothingThatIsNotThere(t *testing.T) {
	values, err := bodyValues([]BodyField{
		{Name: "missing", Path: "/nope"},
		{Name: "past_the_end", Path: "/list/2"},
		{Name: "leading_zero", Path: "/list/01"},
		{Name: "dash", Path: "/list/-"},
		{Name: "through_text", Path: "/text/x"},
		{Name: "huge_index", Path: "/list/99999999999999999999999"},
	}, []byte(`{"list":["a","b"],"text":"t"}`))
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range values {
		if v != "" {
			t.Errorf("%s is %q", name, v)
		}
	}
}

func TestABodyValueIsTextNumberOrWordAndAnythingElseIsEmpty(t *testing.T) {
	values, err := bodyValues([]BodyField{
		{Name: "text", Path: "/text"}, {Name: "number", Path: "/number"}, {Name: "big", Path: "/big"},
		{Name: "yes", Path: "/yes"}, {Name: "none", Path: "/none"}, {Name: "object", Path: "/object"},
		{Name: "list", Path: "/list"}, {Name: "second", Path: "/list/1"}, {Name: "slash", Path: "/a~1b"},
	}, []byte(`{"text":"hello","number":1.50,"big":12345678901234567890,"yes":true,"none":null,
		"object":{"x":1},"list":["a","b"],"a/b":"slashed"}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"text": "hello", "number": "1.50", "big": "12345678901234567890", "yes": "true",
		"none": "", "object": "", "list": "", "second": "b", "slash": "slashed"}
	for name, w := range want {
		if values[name] != w {
			t.Errorf("%s is %q, not %q", name, values[name], w)
		}
	}
}

func TestABodyValueIsCutToTheLengthOfAValue(t *testing.T) {
	values, err := bodyValues([]BodyField{{Name: "long", Path: "/long"}}, []byte(`{"long":"`+strings.Repeat("é", 5000)+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(values["long"]); n > maxValueRunes {
		t.Fatalf("a value of %d characters", n)
	}
}

func TestABodyThatIsNotJSONGivesNoValues(t *testing.T) {
	if _, err := bodyValues([]BodyField{{Name: "a", Path: "/a"}}, []byte(`a=b`)); err == nil {
		t.Fatal("a body that is not JSON was read")
	}
	if values, err := bodyValues(nil, []byte(`a=b`)); err != nil || values != nil {
		t.Fatalf("a rule that names no fields read the body: %v %v", values, err)
	}
}

func TestOnlyTheFieldsTheTriggerNamesAreValues(t *testing.T) {
	d := withFields(BodyField{Name: "label", Path: "/label"})
	offered := names(d.valuesAt(1, true))
	if !slices.Contains(offered, "hook.label") {
		t.Fatalf("the field named is not offered: %v", offered)
	}
	if got := d.valueProblems(true); len(got) != 0 {
		t.Fatalf("a named field is a problem: %+v", got)
	}
	d.Actions[1].Label = "{hook.other}"
	if got := d.valueProblems(true); len(got) != 1 || got[0].Code != "unknown_value" {
		t.Fatalf("a field that is not named: %+v", got)
	}
	for _, v := range d.valuesAt(1, true) {
		if strings.HasPrefix(v.Name, hookValuePrefix) && (v.From != FromHook || v.Kind != KindHook) {
			t.Errorf("%s comes from %q as %q", v.Name, v.From, v.Kind)
		}
	}
}

func TestAnotherTriggerGivesNoValuesOfABody(t *testing.T) {
	d := withFields(BodyField{Name: "label", Path: "/label"})
	d.Trigger.Kind = "page.commented"
	if slices.Contains(names(d.valuesAt(1, true)), "hook.label") {
		t.Fatal("a comment offers a value of a body")
	}
	codes := []string{}
	for _, p := range d.Problems() {
		codes = append(codes, p.Code)
	}
	if !slices.Contains(codes, "fields_need_incoming") {
		t.Fatalf("fields of a body on a comment: %v", codes)
	}
}

// A condition does not judge a value of a body (D177).
func TestAConditionIsNotOfferedAValueOfABody(t *testing.T) {
	d := withFields(BodyField{Name: "label", Path: "/label"})
	// -1 is the conditions of the rule, 0 those of the arm of a step.
	for _, arm := range []int{-1, 0} {
		if _, ok := d.conditionOutlook(arm, true).named("hook.label"); ok {
			t.Fatalf("a condition at %d may judge a value of a body", arm)
		}
	}
}

func TestARuleWithFieldsOfABodyIsOfTheSecondFormat(t *testing.T) {
	if got := withFields().Format(); got != 1 && got != 0 {
		t.Fatalf("a rule without fields is format %d", got)
	}
	if got := withFields(BodyField{Name: "label", Path: "/label"}).Format(); got < hookFieldsFormat {
		t.Fatalf("a rule with fields is format %d", got)
	}
}

func TestNoPlaceholderInTheAddressOfACall(t *testing.T) {
	d := Definition{Trigger: Trigger{Kind: TriggerIncoming, Fields: []BodyField{{Name: "host", Path: "/host"}}},
		Actions: []Action{{Type: ActWebhook, Address: "https://{hook.host}/x", Body: "{}"}}}
	found := false
	for _, p := range d.valueProblems(true) {
		found = found || (p.Code == "value_in_address" && p.Field == "address")
	}
	if !found {
		t.Fatalf("a value in an address: %+v", d.valueProblems(true))
	}
}
