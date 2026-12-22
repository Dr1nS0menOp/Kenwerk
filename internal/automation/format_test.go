// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The format of a rule, and the release before this one (spec 091, "The format of a rule";
// spec 121, D21 and D33). A node of the previous release reads the same rows during a rolling
// upgrade: it drops every field it does not know, and judges an unknown kind as a problem, so
// it runs nothing it does not understand. These tests keep it that way.

// previousRelease is what the release before this one knows, frozen in testdata. Refresh it with
// each release, from the code of the release before: then the kinds that release brought count
// as known, and only what is newer still needs a format above 1.
type previousRelease struct {
	FrozenAt   string              `json:"frozen_at"`
	Triggers   []string            `json:"triggers"`
	Conditions []string            `json:"conditions"`
	Actions    []string            `json:"actions"`
	Fields     map[string][]string `json:"fields"`
}

func loadPrevious(t *testing.T) previousRelease {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "previous-release.json"))
	if err != nil {
		t.Fatal(err)
	}
	var p previousRelease
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// newFields are the fields the previous release does not know, each with the reason why that
// release may drop it safely. A field that changed what an existing kind does would be a new
// meaning under an old name, which the previous release would run with the old meaning.
var newFields = map[string]string{
	"action.set":   "only a for_each step reads it, a type the previous release refuses as a problem",
	"action.when":  "only a for_each step reads it, a type the previous release refuses as a problem",
	"action.steps": "only a for_each step reads it, a type the previous release refuses as a problem",
	// The page steps of wave AU8: each field is read by types the previous release refuses.
	"action.mode": "only a set_review or comments_closed step reads it, types the previous release refuses as a problem",
	"action.days": "only a set_review step reads it, a type the previous release refuses as a problem",
	// The conditions of wave AU6: each field is read by kinds the previous release refuses.
	"condition.first":      "only a compare condition reads it, a kind the previous release refuses as a problem",
	"condition.compare":    "only a compare condition reads it, a kind the previous release refuses as a problem",
	"condition.second":     "only a compare condition reads it, a kind the previous release refuses as a problem",
	"condition.match_case": "only a compare or page condition reads it, kinds the previous release refuses as a problem",
	"condition.criteria":   "only a page condition reads it, a kind the previous release refuses as a problem",
	"condition.who":        "only a person condition reads it, a kind the previous release refuses as a problem",
	"condition.people":     "only a person condition reads it, a kind the previous release refuses as a problem",
	"condition.groups":     "only a person condition reads it, a kind the previous release refuses as a problem",
	"condition.language":   "only a query condition reads it, a kind the previous release refuses as a problem",
	// The signed incoming calls of wave AU9.
	"trigger.fields": "only a signed call fills its values, which the previous release never receives, and it refuses a {hook.…} value as unknown",
}

// kindsInSource reads the string constants of this package whose names start with prefix, so a
// kind added to the code is seen here without a list to keep by hand.
func kindsInSource(t *testing.T, prefix string) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if spec, ok := n.(*ast.ValueSpec); ok {
				out = append(out, stringConstants(t, spec, prefix)...)
			}
			return true
		})
	}
	return out
}

// stringConstants gives the values of the string constants of one declaration whose names start
// with prefix.
func stringConstants(t *testing.T, spec *ast.ValueSpec, prefix string) []string {
	t.Helper()
	out := []string{}
	for i, id := range spec.Names {
		if !strings.HasPrefix(id.Name, prefix) || i >= len(spec.Values) {
			continue
		}
		lit, ok := spec.Values[i].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			continue
		}
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, value)
	}
	return out
}

func TestEveryNewKindHasAFormatAboveOne(t *testing.T) {
	previous := loadPrevious(t)
	sorts := []struct {
		prefix  string
		known   []string
		formats map[string]int
	}{
		{"Act", previous.Actions, actionFormats},
		{"Cond", previous.Conditions, conditionFormats},
	}
	for _, sort := range sorts {
		current := kindsInSource(t, sort.prefix)
		if len(current) == 0 {
			t.Fatalf("no constants start with %s", sort.prefix)
		}
		for _, kind := range current {
			format, marked := sort.formats[kind]
			switch {
			case slices.Contains(sort.known, kind) && marked:
				t.Errorf("%s is a kind of the previous release, so it keeps format 1, not %d", kind, format)
			case !slices.Contains(sort.known, kind) && format < 2:
				t.Errorf("%s is new since %s: give it the format of this release in the table", kind, previous.FrozenAt)
			}
		}
		for kind := range sort.formats {
			if !slices.Contains(current, kind) {
				t.Errorf("the format table names %s, which no constant holds", kind)
			}
		}
	}
}

// jsonFields gives the JSON names of the fields of a type.
func jsonFields(v any) []string {
	out := []string{}
	typ := reflect.TypeOf(v)
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			out = append(out, name)
		}
	}
	return out
}

func TestEveryNewFieldIsListedWithItsReason(t *testing.T) {
	previous := loadPrevious(t)
	types := map[string]any{"definition": Definition{}, "trigger": Trigger{}, "condition": Condition{}, "action": Action{}}
	for sort, v := range types {
		for _, field := range jsonFields(v) {
			if slices.Contains(previous.Fields[sort], field) {
				continue
			}
			if newFields[sort+"."+field] == "" {
				t.Errorf("%s.%s is new since %s: list it with the reason the previous release may drop it", sort, field, previous.FrozenAt)
			}
		}
		for _, field := range previous.Fields[sort] {
			if !slices.Contains(jsonFields(v), field) {
				t.Errorf("%s.%s of the previous release is gone: a stored rule would lose it", sort, field)
			}
		}
	}
	for key := range newFields {
		sort, field, _ := strings.Cut(key, ".")
		if !slices.Contains(jsonFields(types[sort]), field) {
			t.Errorf("newFields lists %s, which no type holds", key)
		}
	}
}

// everyStep is one ready step of every type of this release.
func everyStep() []Action {
	group, person, template := uuid.New(), uuid.New(), uuid.New()
	when := Condition{Kind: CondAll, Items: []Condition{{Kind: CondLabel, Value: "archive"}}}
	return []Action{
		{Type: ActFind, Label: "x", OlderDays: 30}, {Type: ActTemplate, TargetID: &template, Title: "x"}, {Type: ActCopy},
		{Type: ActMove, SpaceID: &someSpace}, {Type: ActArchive}, {Type: ActDelete},
		{Type: ActRestrict, Restricted: "view", TargetID: &group}, {Type: ActAddLabel, Label: "x"}, {Type: ActDropLabel, Label: "x"},
		{Type: ActStatus, Text: "x"}, {Type: ActOwner, TargetID: &person}, {Type: ActComment, Text: "x"},
		{Type: ActWatch, To: ToOwner}, {Type: ActUnwatch, To: ToGroup, TargetID: &group}, {Type: ActNotify, To: ToAuthor, Text: "x"},
		{Type: ActMail, To: ToUser, TargetID: &person, Text: "x"}, {Type: ActTask, To: ToOwner, Text: "x"},
		{Type: ActWebhook, Address: "https://example.com/x", Body: "{}"}, {Type: ActChat, Address: "https://example.com/x", Text: "x"},
		{Type: ActRename, Title: "x"}, {Type: ActUnarchive}, {Type: ActSetReview, Mode: ModeSet, Days: 30},
		{Type: ActAskApproval}, {Type: ActCommentsClosed, Mode: ModeClose},
		{Type: ActForEach, Set: &Set{Kind: SetInactive, Months: 6}, When: &when, Steps: []Action{{Type: ActArchive}}},
	}
}

func TestEveryTypeHasAReadyFixture(t *testing.T) {
	types := []string{}
	for _, a := range everyStep() {
		types = append(types, a.Type)
		if got := onPublish(a).Problems(); len(got) != 0 {
			t.Errorf("the fixture of %s is not ready: %+v", a.Type, got)
		}
	}
	for _, kind := range kindsInSource(t, "Act") {
		if !slices.Contains(types, kind) {
			t.Errorf("%s has no fixture in everyStep", kind)
		}
	}
}

// unknownToPrevious says whether the previous release meets a kind it does not know in a
// definition, as it reads it: then it judges the rule as a problem and runs nothing.
func unknownToPrevious(p previousRelease, d Definition) bool {
	unknown := !slices.Contains(p.Triggers, d.Trigger.Kind)
	if d.Conditions != nil {
		d.Conditions.walk(func(c Condition) { unknown = unknown || !slices.Contains(p.Conditions, c.Kind) })
	}
	for _, a := range d.Actions {
		unknown = unknown || !slices.Contains(p.Actions, a.Type)
	}
	return unknown
}

// fieldsBeyond lists the fields set in a stored definition that the previous release would drop.
func fieldsBeyond(t *testing.T, p previousRelease, d Definition) []string {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Trigger    map[string]any   `json:"trigger"`
		Conditions map[string]any   `json:"conditions"`
		Actions    []map[string]any `json:"actions"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	out := []string{}
	beyond := func(sort string, fields map[string]any) {
		for field := range fields {
			if !slices.Contains(p.Fields[sort], field) {
				out = append(out, sort+"."+field)
			}
		}
	}
	beyond("trigger", stored.Trigger)
	beyond("condition", stored.Conditions)
	for _, a := range stored.Actions {
		beyond("action", a)
	}
	return out
}

func TestThePreviousReleaseNeverRunsWhatItCannotRead(t *testing.T) {
	previous := loadPrevious(t)
	for _, a := range everyStep() {
		for _, d := range []Definition{onPublish(a), onSchedule(Action{Type: ActFind}, a)} {
			if d.Format() > formatOne {
				// The previous release must see a kind it does not know, so it runs nothing,
				// whatever it dropped.
				if !unknownToPrevious(previous, d) {
					t.Errorf("%s is format %d, and the previous release would read it as one it knows", a.Type, d.Format())
				}
				continue
			}
			// Format 1: the previous release reads it whole, with nothing dropped.
			if unknownToPrevious(previous, d) {
				t.Errorf("%s is format 1, and the previous release does not know it", a.Type)
			}
			if beyond := fieldsBeyond(t, previous, d); len(beyond) > 0 {
				t.Errorf("%s is format 1, and the previous release would drop %v", a.Type, beyond)
			}
		}
	}
}

func TestANewFieldOnAnOldTypeChangesNothing(t *testing.T) {
	previous := loadPrevious(t)
	set := Set{Kind: SetInactive, Months: 6}
	when := Condition{Kind: CondLabel, Value: "x"}
	for _, a := range everyStep() {
		if !slices.Contains(previous.Actions, a.Type) {
			continue
		}
		plain := onPublish(a)
		with := a
		with.Set, with.When, with.Steps = &set, &when, []Action{{Type: ActForEach, Set: &set, Steps: []Action{{Type: ActDelete}}}}
		carrying := onPublish(with)
		if carrying.Format() != formatOne {
			t.Errorf("%s with the fields of for_each is format %d", a.Type, carrying.Format())
		}
		if got, want := carrying.Problems(), plain.Problems(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s with the fields of for_each is judged %+v, not %+v", a.Type, got, want)
		}
		if got, want := carrying.references(), plain.references(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s with the fields of for_each names %+v, not %+v", a.Type, got, want)
		}
	}
}

// everyCondition is one ready condition of every kind of this release.
func everyCondition() []Condition {
	person, group := uuid.New(), uuid.New()
	return []Condition{
		{Kind: CondAll, Items: []Condition{{Kind: CondLabel, Value: "x"}}}, {Kind: CondAny, Items: []Condition{{Kind: CondLabel, Value: "x"}}},
		{Kind: CondNot, Items: []Condition{{Kind: CondLabel, Value: "x"}}}, {Kind: CondSpace, Value: someGroup.String()},
		{Kind: CondBelow, Value: someGroup.String()}, {Kind: CondLabel, Value: "x"}, {Kind: CondStatus, Value: "x"},
		{Kind: CondTitle, Value: "x"}, {Kind: CondText, Value: "x"}, {Kind: CondAuthor, Value: someGroup.String()},
		{Kind: CondOlder, Days: 3}, {Kind: CondInGroup, Value: someGroup.String()},
		{Kind: CondCompare, First: "{page.title}", Compare: CmpContains, Second: "draft"},
		{Kind: CondPage, Criteria: []PageCriterion{{Field: FieldTitle, Value: "x"}}},
		{Kind: CondPerson, Who: WhoAuthor, People: []uuid.UUID{person}, Groups: []uuid.UUID{group}},
		{Kind: CondQuery, Language: LanguageSearch, Value: "label:archive"},
		{Kind: CondGroupIs, Value: someGroup.String()},
	}
}

func TestEveryConditionHasAReadyFixture(t *testing.T) {
	kinds := []string{}
	for _, c := range everyCondition() {
		kinds = append(kinds, c.Kind)
		d := onPublish(Action{Type: ActArchive})
		if c.Kind == CondGroupIs {
			d = Definition{Trigger: Trigger{Kind: "group.member_added"},
				Actions: []Action{{Type: ActNotify, To: ToPerson, Text: "x"}}}
		}
		d.Conditions = &c
		if got := d.Problems(); len(got) != 0 {
			t.Errorf("the fixture of %s is not ready: %+v", c.Kind, got)
		}
	}
	for _, kind := range kindsInSource(t, "Cond") {
		if !slices.Contains(kinds, kind) {
			t.Errorf("%s has no fixture in everyCondition", kind)
		}
	}
}

func TestThePreviousReleaseNeverRunsAConditionItCannotRead(t *testing.T) {
	previous := loadPrevious(t)
	for _, c := range everyCondition() {
		d := onPublish(Action{Type: ActArchive})
		d.Conditions = &c
		if d.Format() > formatOne {
			if !unknownToPrevious(previous, d) {
				t.Errorf("%s is format %d, and the previous release would read it as one it knows", c.Kind, d.Format())
			}
			continue
		}
		if unknownToPrevious(previous, d) {
			t.Errorf("%s is format 1, and the previous release does not know it", c.Kind)
		}
		if beyond := fieldsBeyond(t, previous, d); len(beyond) > 0 {
			t.Errorf("%s is format 1, and the previous release would drop %v", c.Kind, beyond)
		}
	}
}

// A kind of the previous release that carries the new fields is judged and read as before, so a
// field of AU6 is never a second meaning under an old name.
func TestANewConditionFieldOnAnOldKindChangesNothing(t *testing.T) {
	previous := loadPrevious(t)
	person := uuid.New()
	for _, c := range everyCondition() {
		if !slices.Contains(previous.Conditions, c.Kind) {
			continue
		}
		with := c
		with.First, with.Compare, with.Second, with.MatchCase = "x", CmpContains, "y", true
		with.Criteria = []PageCriterion{{Field: FieldTitle, Value: "x"}}
		with.Who, with.People, with.Groups, with.Language = WhoOwner, []uuid.UUID{person}, []uuid.UUID{person}, LanguageSearch
		plain, carrying := onPublish(Action{Type: ActArchive}), onPublish(Action{Type: ActArchive})
		plain.Conditions, carrying.Conditions = &c, &with
		if carrying.Format() != formatOne {
			t.Errorf("%s with the fields of AU6 is format %d", c.Kind, carrying.Format())
		}
		if got, want := carrying.Problems(), plain.Problems(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s with the fields of AU6 is judged %+v, not %+v", c.Kind, got, want)
		}
		f := facts{labels: []string{"x"}, status: "x", title: "x", text: "x", createdAt: time.Now().Add(-100 * time.Hour)}
		wantHeld, _ := c.holds(f, time.Now())
		if gotHeld, _ := with.holds(f, time.Now()); gotHeld != wantHeld {
			t.Errorf("%s with the fields of AU6 holds %v, not %v", c.Kind, gotHeld, wantHeld)
		}
	}
}

// TestEveryNewTriggerHasAFormatAboveOne is TestEveryNewKindHasAFormatAboveOne for triggers, which
// are listed rather than named by constants.
func TestEveryNewTriggerHasAFormatAboveOne(t *testing.T) {
	previous := loadPrevious(t)
	for _, kind := range eventTriggers {
		format, marked := triggerFormats[kind]
		switch {
		case slices.Contains(previous.Triggers, kind) && marked:
			t.Errorf("%s is a trigger of the previous release, so it keeps format 1, not %d", kind, format)
		case !slices.Contains(previous.Triggers, kind) && format < 2:
			t.Errorf("%s is new since %s: give it the format of this release in the table", kind, previous.FrozenAt)
		}
	}
	for kind := range triggerFormats {
		if !slices.Contains(eventTriggers, kind) {
			t.Errorf("the format table names the trigger %s, which no rule can have", kind)
		}
	}
}

func TestARuleWithANewTriggerHasItsFormatSoAnOldNodeRunsNothing(t *testing.T) {
	previous := loadPrevious(t)
	for kind, format := range triggerFormats {
		d := Definition{Trigger: Trigger{Kind: kind}, Actions: []Action{{Type: ActArchive}}}
		if d.Format() != format || format <= formatOne || !unknownToPrevious(previous, d) {
			t.Errorf("%s: format %d, unknown to the previous release: %v", kind, d.Format(), unknownToPrevious(previous, d))
		}
	}
	d := Definition{Trigger: Trigger{Kind: "attachment.added"}, Actions: []Action{{Type: ActArchive}}}
	if d.Format() != formatOne {
		t.Errorf("a trigger the previous release knows made a rule format %d", d.Format())
	}
}

func TestARuleStaysFormatOneWheneverItCan(t *testing.T) {
	deep := Condition{Kind: CondAny, Items: []Condition{{Kind: CondNot, Items: []Condition{{Kind: CondLabel, Value: "x"}}}}}
	d := onPublish(Action{Type: ActFind}, Action{Type: ActArchive})
	d.Conditions = &deep
	if d.Format() != formatOne {
		t.Fatalf("a rule without a new kind is format %d", d.Format())
	}
	if got := onSchedule(forEach(inactive(6), Action{Type: ActArchive})).Format(); got != 2 {
		t.Fatalf("a rule with a For each step is format %d", got)
	}
	if formatNewest < 2 {
		t.Fatalf("this release knows format %d", formatNewest)
	}
}
