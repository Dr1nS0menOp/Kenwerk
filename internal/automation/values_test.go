// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"strings"
	"testing"
)

// names lists the names of values, for a comparison that reads well.
func names(list []Value) []string {
	out := make([]string, 0, len(list))
	for _, v := range list {
		out = append(out, v.Name)
	}
	return out
}

func notifyOn(trigger, text string, before ...Action) Definition {
	return Definition{Trigger: Trigger{Kind: trigger}, Actions: append(before, Action{Type: ActNotify, To: ToOwner, Text: text})}
}

func TestEveryValueHasAKindAndAUniqueNameOfItsOwnKind(t *testing.T) {
	seen := map[string]bool{}
	for _, v := range catalogue {
		if seen[v.name] {
			t.Errorf("the value %s is in the catalogue twice", v.name)
		}
		seen[v.name] = true
		kind, property, ok := strings.Cut(v.name, ".")
		if !ok || property == "" {
			t.Errorf("%s is not written kind.property", v.name)
		}
		if v.kind == "" || (kind != v.kind && kind != "found") {
			t.Errorf("%s says it is about %q", v.name, v.kind)
		}
	}
}

func TestEveryValueFilledBeforeStillExists(t *testing.T) {
	// Rules that are on use these today: dropping one would stop them at their next run.
	for _, name := range []string{"page.title", "page.url", "page.author", "page.owner", "page.text", "found.title", "rule.name"} {
		if _, ok := byName(name); !ok {
			t.Errorf("the value %s of earlier releases is not in the catalogue", name)
		}
	}
}

func TestOnlyAWordWithADotIsAPlaceholder(t *testing.T) {
	got := placeholdersIn(`{"text":"{page.title} and {page.title} then {rule.name}", "n": {1}} {title} {Comment.text} {}`)
	want := []string{"page.title", "rule.name", "Comment.text"}
	if !slices.Equal(got, want) {
		t.Fatalf("placeholders %v, want %v", got, want)
	}
}

func TestAValueThatDoesNotExistIsAProblemBesideItsField(t *testing.T) {
	d := notifyOn("page.published", "See {page.titel}")
	got := d.valueProblems(true)
	if len(got) != 1 {
		t.Fatalf("problems %+v", got)
	}
	p := got[0]
	if p.Code != "unknown_value" || p.Field != "text" || p.Value != "page.titel" || p.Where != "step/0" || p.Step != 0 || p.Kind != kindInput {
		t.Errorf("the problem does not say where it is: %+v", p)
	}
	if !strings.Contains(p.Message, "{page.titel}") {
		t.Errorf("the words do not name the value: %q", p.Message)
	}
}

func TestAValueNothingGivesAtThatStepIsAProblem(t *testing.T) {
	for _, c := range []struct {
		name    string
		d       Definition
		inSpace bool
		want    string
	}{
		{"a schedule gives no page", notifyOn(TriggerSchedule, "{page.title}"), true, "page.title"},
		{"a schedule gives no comment", notifyOn(TriggerSchedule, "{comment.text}"), true, "comment.text"},
		{"a page event gives no task", notifyOn("page.published", "{task.text}"), true, "task.text"},
		{"a comment gives no attachment", notifyOn("page.commented", "{attachment.name}"), true, "attachment.name"},
		{"the lookup comes after the step", notifyOn(TriggerSchedule, "{found.title}", Action{Type: ActNotify, To: ToOwner, Text: "{found.title}"}, Action{Type: ActFind}), true, "found.title"},
		{"a rule of the instance has no space of its own", notifyOn(TriggerSchedule, "{space.name}"), false, "space.name"},
		{"nobody started a scheduled rule", notifyOn(TriggerSchedule, "{starter.name}"), true, "starter.name"},
		{"the text of a page is only given when asked for", notifyOn("page.published", "{page.text}"), true, "page.text"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []Problem
			for _, p := range c.d.valueProblems(c.inSpace) {
				if p.Code == "value_not_given" && p.Value == c.want {
					got = append(got, p)
				}
			}
			if len(got) == 0 {
				t.Fatalf("no problem for {%s}: %+v", c.want, c.d.valueProblems(c.inSpace))
			}
		})
	}
}

func TestAValueTheStepMayUseIsNoProblem(t *testing.T) {
	withText := Definition{Trigger: Trigger{Kind: "page.published"}, Actions: []Action{{Type: ActNotify, To: ToOwner, Text: "{page.text}", WithText: true}}}
	find := Action{Type: ActFind, Label: "old"}
	for name, d := range map[string]Definition{
		"the page of a page event":           notifyOn("page.published", "{page.title} {page.url} {page.author} {page.owner} {page.status} {page.labels}"),
		"the rule's own name anywhere":       notifyOn(TriggerSchedule, "{rule.name}"),
		"the space of a rule of a space":     notifyOn(TriggerSchedule, "{space.name} {space.key} {space.url}"),
		"a comment of a comment event":       notifyOn("page.commented", "{comment.text} {comment.author} {comment.words} {comment.url} {starter.name}"),
		"the task that was ticked":           notifyOn("task.ticked", "{task.text} {task.person} {task.due} {task.state}"),
		"the file of a file event":           notifyOn("attachment.added", "{attachment.name} {attachment.type} {attachment.size} {attachment.url}"),
		"the label that was put on":          notifyOn("page.labelled", "{label.name}"),
		"the person mentioned":               notifyOn("person.mentioned", "{person.name} {person.profile}"),
		"the page found, after the lookup":   notifyOn(TriggerSchedule, "{found.title} {found.url} {found.author} {found.owner}", find),
		"the old name of the page found":     notifyOn(TriggerSchedule, "{page.title}", find),
		"the text of a page when asked for":  withText,
		"words that are no placeholder":      notifyOn(TriggerSchedule, "Use {braces} or {\"json\":1}"),
		"a webhook body that is only braces": {Trigger: Trigger{Kind: TriggerSchedule}, Actions: []Action{{Type: ActWebhook, Address: "https://x.example", Body: `{"a":{"b":[1,2]}}`}}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := d.valueProblems(true); len(got) != 0 {
				t.Fatalf("problems %+v", got)
			}
		})
	}
}

func TestEveryFieldThatTakesValuesIsJudged(t *testing.T) {
	for _, c := range []struct {
		action Action
		field  string
	}{
		{Action{Type: ActAddLabel, Label: "{nope.x}"}, "label"},
		{Action{Type: ActDropLabel, Label: "{nope.x}"}, "label"},
		{Action{Type: ActStatus, Text: "{nope.x}"}, "text"},
		{Action{Type: ActComment, Text: "{nope.x}"}, "text"},
		{Action{Type: ActNotify, To: ToOwner, Text: "{nope.x}"}, "text"},
		{Action{Type: ActMail, To: ToOwner, Text: "{nope.x}"}, "text"},
		{Action{Type: ActTask, To: ToOwner, Text: "{nope.x}"}, "text"},
		{Action{Type: ActChat, Text: "{nope.x}", Address: "https://x.example"}, "text"},
		{Action{Type: ActTemplate, Title: "{nope.x}"}, "title"},
		{Action{Type: ActWebhook, Body: `{"a":"{nope.x}"}`, Address: "https://x.example"}, "body"},
	} {
		d := Definition{Trigger: Trigger{Kind: "page.published"}, Actions: []Action{c.action}}
		got := d.valueProblems(true)
		if len(got) != 1 || got[0].Field != c.field || got[0].Code != "unknown_value" {
			t.Errorf("%s: %+v", c.action.Type, got)
		}
	}
	// A step that takes no words has no field to look in.
	if got := (Definition{Trigger: Trigger{Kind: "page.published"}, Actions: []Action{{Type: ActArchive, Text: "{nope.x}"}}}).valueProblems(true); len(got) != 0 {
		t.Errorf("an archive step was judged for words: %+v", got)
	}
}

func TestAProblemIsNamedOnceForEachValueAndField(t *testing.T) {
	d := notifyOn("page.published", "{nope.x} {nope.x} {nope.y}")
	if got := d.valueProblems(true); len(got) != 2 {
		t.Fatalf("problems %+v", got)
	}
}

func TestTheValuesOfAStepFollowTheTriggerAndTheLookup(t *testing.T) {
	find := Action{Type: ActFind}
	notify := Action{Type: ActNotify, To: ToOwner, Text: "x"}
	d := Definition{Trigger: Trigger{Kind: "page.commented"}, Actions: []Action{notify, find, notify}}
	before := names(d.valuesAt(0, true))
	after := names(d.valuesAt(2, true))
	if slices.Contains(before, "found.title") || !slices.Contains(after, "found.title") {
		t.Errorf("the lookup gives its values to later steps only: %v then %v", before, after)
	}
	if !slices.Contains(before, "comment.text") || !slices.Contains(before, "rule.name") || !slices.Contains(before, "page.title") {
		t.Errorf("a comment event gives its page, its comment and the rule's name: %v", before)
	}
	// The old names of the page found are still understood after a lookup, but are not offered a second time.
	if slices.Contains(after, "found.title") && slices.Index(after, "page.title") > slices.Index(after, "found.title") {
		t.Errorf("the trigger's values come before those of the lookup: %v", after)
	}
}

func TestEveryValueOfferedHasItsSourceAndKind(t *testing.T) {
	d := notifyOn("page.commented", "x", Action{Type: ActFind})
	for _, v := range d.valuesAt(1, true) {
		switch v.From {
		case FromTrigger, FromRule, "step/0":
		default:
			t.Errorf("%s comes from %q", v.Name, v.From)
		}
		if v.Kind == "" {
			t.Errorf("%s has no kind", v.Name)
		}
	}
}

func TestEveryTriggerSaysWhatItGives(t *testing.T) {
	for _, trigger := range eventTriggers {
		if _, ok := triggerSubjects[trigger]; !ok {
			t.Errorf("the trigger %s does not say what it gives", trigger)
		}
	}
	for _, trigger := range []string{TriggerSchedule, TriggerManual, TriggerIncoming} {
		if _, ok := triggerSubjects[trigger]; !ok {
			t.Errorf("the trigger %s does not say what it gives", trigger)
		}
	}
}

func TestAStepThatActsOnNoPageIsNotOfferedThePagesFound(t *testing.T) {
	call := func(trigger, body string) Definition {
		return Definition{Trigger: Trigger{Kind: trigger}, Actions: []Action{{Type: ActFind}, {Type: ActWebhook, Body: body}, {Type: ActNotify, To: ToOwner, Text: "x"}}}
	}
	d := call("schedule", "{}")
	if slices.Contains(names(d.valuesAt(1, true)), "found.title") {
		t.Error("a call out runs once, so it has no page found")
	}
	if !slices.Contains(names(d.valuesAt(2, true)), "found.title") {
		t.Error("a step that acts on a page is offered the page found")
	}
	if got := call("schedule", `{"t": "{found.title}", "u": "{page.title}"}`).valueProblems(true); len(got) != 2 {
		t.Errorf("both names would never be filled in a call out under a schedule: %v", got)
	}
	if got := call("manual", `{"t": "{page.title}"}`).valueProblems(true); len(got) != 0 {
		t.Errorf("the page of the trigger is still the page of a call out: %v", got)
	}
}

func TestAFileRemovedGivesNoValuesOfTheFile(t *testing.T) {
	d := notifyOn("attachment.removed", "x")
	if slices.ContainsFunc(names(d.valuesAt(0, true)), func(name string) bool { return strings.HasPrefix(name, "attachment.") }) {
		t.Error("a file in the trash is offered as a value")
	}
	if !slices.Contains(names(d.valuesAt(0, true)), "page.title") {
		t.Error("the page of the file is given")
	}
}
