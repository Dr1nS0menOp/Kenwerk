// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"encoding/base64"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAPlaceThatTheListDoesNotKnowIsRefused(t *testing.T) {
	for _, tc := range []struct {
		place   string
		inSpace bool
	}{
		{"elsewhere", true},
		{"elsewhere", false},
		// A space is a place only in the administration, which lists across spaces.
		{uuid.NewString(), true},
		// The own rules of a space are a place only in the list of a space.
		{PlaceOwn, false},
	} {
		if _, err := (RuleFilter{Place: tc.place}).place(tc.inSpace); err == nil {
			t.Errorf("%q was taken, in a space: %v", tc.place, tc.inSpace)
		}
	}
	for _, place := range []string{"", PlaceInstance, uuid.NewString()} {
		if _, err := (RuleFilter{Place: place}).place(false); err != nil {
			t.Errorf("%q was refused in the administration: %v", place, err)
		}
	}
}

func rule(name string, change func(*Rule)) Rule {
	r := Rule{ID: uuid.New(), Name: name, Labels: []string{}, Definition: Definition{Trigger: Trigger{Kind: TriggerManual}}}
	if change != nil {
		change(&r)
	}
	return r
}

func TestAConditionNumbersItsArgumentsAfterThoseBeforeIt(t *testing.T) {
	q := &ruleQuery{}
	q.add(`a = {1}`, "x")
	q.add(`b = {2} OR c = {1}`, "y", "z")
	q.add(`d IS NULL`)
	want := []string{`a = $1`, `b = $3 OR c = $2`, `d IS NULL`}
	if !slices.Equal(q.conditions, want) {
		t.Errorf("conditions %q, want %q", q.conditions, want)
	}
	if len(q.args) != 3 || q.args[0] != "x" || q.args[2] != "z" {
		t.Errorf("arguments %v", q.args)
	}
}

// instanceRuleWithSecrets is a rule of the instance as the administration reads it: with an
// address, a body, a text, an account, a problem and the spaces it acts in.
func instanceRuleWithSecrets() Rule {
	return rule("Call out", func(r *Rule) {
		r.AccountID = uuid.New()
		r.Problems = []Problem{{Message: "host not allowed"}}
		r.YouHold = true
		r.Definition = Definition{
			Trigger: Trigger{Kind: "schedule", Every: "daily", At: "02:00"},
			Actions: []Action{{Type: ActWebhook, Address: "https://hooks.example.org/path", Body: `{"secret":1}`, Text: "words"}},
			Spaces:  []uuid.UUID{uuid.New()},
		}
	})
}

func TestASpaceListKeepsOfAnInstanceRuleWhatItShows(t *testing.T) {
	full := instanceRuleWithSecrets()
	cut := full.readOnly(true)
	if !cut.ReadOnly || cut.Name != full.Name || cut.ID != full.ID {
		t.Fatalf("the row lost what the list shows: %+v", cut)
	}
	if cut.Definition.Trigger.Kind != "schedule" || cut.Definition.Trigger.At != "02:00" {
		t.Fatalf("the trigger is not shown: %+v", cut.Definition.Trigger)
	}
	if got := cut.Definition.Actions; len(got) != 1 || got[0].Type != ActWebhook {
		t.Fatalf("the types of the actions are not shown: %+v", got)
	}
}

func TestASpaceListCutsOfAnInstanceRuleWhatItDoesNotShow(t *testing.T) {
	cut := instanceRuleWithSecrets().readOnly(true)
	if cut.AccountID != uuid.Nil || cut.YouHold || len(cut.Problems) != 0 || len(cut.Definition.Spaces) != 0 {
		t.Fatalf("the row kept what the list does not show: %+v", cut)
	}
	if got := cut.Definition.Actions[0]; !reflect.DeepEqual(got, Action{Type: ActWebhook}) {
		t.Fatalf("the actions kept more than their types: %+v", got)
	}
}

func TestASpaceListNamesTheOwnerOfAnInstanceRuleOnlyToWhoMaySeeThem(t *testing.T) {
	full := instanceRuleWithSecrets()
	full.OwnerID, full.OwnerName = uuid.New(), "Pat"
	if cut := full.readOnly(true); cut.OwnerID != full.OwnerID || cut.OwnerName != "Pat" {
		t.Errorf("a reader who may see the owner was not told who it is: %+v", cut)
	}
	if cut := full.readOnly(false); cut.OwnerID != uuid.Nil || cut.OwnerName != "" {
		t.Errorf("a reader who may not see the owner was told who it is: %+v", cut)
	}
}

// unsortedRules are three rules that differ in every column, in an order that is no column's.
func unsortedRules() []Rule {
	early, late := time.Now().Add(-time.Hour), time.Now()
	return []Rule{
		rule("b", func(r *Rule) {
			r.OwnerName, r.UpdatedAt, r.LastRunAt, r.Enabled = "Zed", late, &late, true
			r.Space = &RulePlace{Name: "Zebra"}
			r.Definition.Trigger.Kind = "schedule"
			r.Labels = []string{"x"}
		}),
		rule("A", func(r *Rule) {
			r.OwnerName, r.UpdatedAt = "amy", early
			r.Definition.Trigger.Kind = "page.published"
		}),
		rule("c", func(r *Rule) {
			r.OwnerName, r.UpdatedAt, r.LastRunAt = "Zed", late, &early
			r.Space = &RulePlace{Name: "apple"}
			r.Definition.Trigger.Kind = "manual"
		}),
	}
}

func namesOf(list []Rule) string {
	var names []string
	for _, r := range list {
		names = append(names, r.Name)
	}
	return strings.Join(names, ",")
}

// sortedBy is what each column gives, from its start and from its end. Rules that tie come by
// name from A either way.
var sortedBy = map[string][2]string{
	"name":     {"A,b,c", "c,b,A"},
	"owner":    {"A,b,c", "b,c,A"},
	"trigger":  {"c,A,b", "b,A,c"},
	"place":    {"A,c,b", "b,c,A"},
	"changed":  {"A,b,c", "b,c,A"},
	"last_run": {"A,c,b", "b,c,A"},
	"on":       {"A,c,b", "b,A,c"},
	"labels":   {"A,c,b", "b,A,c"},
}

func TestTheListSortsByEveryColumnBothWaysAndKeepsTiesInNameOrder(t *testing.T) {
	for column, want := range sortedBy {
		list := unsortedRules()
		sortRules(list, column, false)
		if got := namesOf(list); got != want[0] {
			t.Errorf("by %s: %s, want %s", column, got, want[0])
		}
		list = unsortedRules()
		sortRules(list, column, true)
		if got := namesOf(list); got != want[1] {
			t.Errorf("by %s reversed: %s, want %s", column, got, want[1])
		}
	}
}

func TestTheListSortsByNameWhenTheColumnIsNoneItKnows(t *testing.T) {
	list := unsortedRules()
	sortRules(list, "nonsense", false)
	if got := namesOf(list); got != "A,b,c" {
		t.Errorf("an unknown column sorts by name: %s", got)
	}
}
func TestACursorThatThisLogDidNotGiveIsRefused(t *testing.T) {
	good := runCursor{At: time.Now().UTC(), ID: uuid.New()}.encode()
	got, err := parseRunCursor(good)
	if err != nil || got == nil {
		t.Fatalf("a cursor it gave was refused: %v", err)
	}
	bad := []string{
		"not base64 !",
		base64.RawURLEncoding.EncodeToString([]byte("no separator")),
		base64.RawURLEncoding.EncodeToString([]byte("yesterday|" + uuid.NewString())),
		base64.RawURLEncoding.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano) + "|not an id")),
	}
	for _, raw := range bad {
		if _, err := parseRunCursor(raw); err == nil {
			t.Errorf("%q was taken", raw)
		}
	}
	if none, err := parseRunCursor(""); none != nil || err != nil {
		t.Errorf("no cursor is the first page: %v, %v", none, err)
	}
}

func TestARunQueryNamesOnlyAStatusTheLogKnows(t *testing.T) {
	for _, status := range []string{"nonsense", "Done", "queued"} {
		if err := (RunQuery{Status: status}).validate(); err == nil {
			t.Errorf("status %q was taken", status)
		}
	}
	if err := (RunQuery{Number: -1}).validate(); err == nil {
		t.Error("a negative run number was taken")
	}
	for _, status := range append([]string{""}, RunStatuses...) {
		if err := (RunQuery{Status: status}).validate(); err != nil {
			t.Errorf("status %q was refused: %v", status, err)
		}
	}
}

func TestTheNumberOfAStepIsTheActionItBelongsTo(t *testing.T) {
	for key, want := range map[string]int{"0": 0, "3": 3, "2:" + uuid.NewString(): 2, "": 0, "x": 0} {
		if got := actionIndex(key); got != want {
			t.Errorf("%q: %d, want %d", key, got, want)
		}
	}
}
