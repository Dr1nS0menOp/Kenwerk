// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// The catalogue of templates of rules (spec 127, part 3, wave AT1): one list on the server, which
// the screen, the API and MCP all read.

func codeOf(err error) string {
	if e, ok := apperr.As(err); ok {
		return e.Code
	}
	return ""
}

func hasProblem(problems []Problem, code string) bool {
	return slices.ContainsFunc(problems, func(p Problem) bool { return p.Code == code })
}

func actionTypes(d Definition) []string {
	out := []string{}
	d.walkSteps(func(at stepAt) { out = append(out, at.action.Type) })
	return out
}

// everyCapability is an installation that has whatever a template needs.
func everyCapability(string) bool { return true }

// firstPlace is a place where the template may be made.
func (t Template) firstPlace() TemplatePlace {
	if t.Place == ForInstance {
		return ForInstance
	}
	return ForSpace
}

// testChoices fills every choice of a template with a value of the kind it takes.
func testChoices(t *testing.T, tpl Template) Choices {
	t.Helper()
	pairs := map[string]any{}
	for _, slot := range tpl.Slots {
		pairs[slot.Name] = testChoice(t, tpl, slot)
	}
	return choicesOf(t, pairs)
}

// testChoice is a value of the kind one slot of a template takes.
func testChoice(t *testing.T, tpl Template, slot Slot) any {
	t.Helper()
	switch slot.Kind {
	case SlotText, SlotLabel:
		return "chosen"
	case SlotID:
		return uuid.New().String()
	case SlotIDs:
		return []string{uuid.New().String()}
	case SlotDays:
		return 30
	}
	t.Fatalf("%s: the slot %s has no kind", tpl.Key, slot.Name)
	return nil
}

func TestEveryTemplateHasAKeySectionAndWordsOfItsOwn(t *testing.T) {
	keys, titles := map[string]bool{}, map[string]bool{}
	for _, tpl := range ruleTemplates {
		if !templateKey.MatchString(tpl.Key) {
			t.Errorf("%s is not a key a rule can keep in from_template", tpl.Key)
		}
		if keys[tpl.Key] || titles[tpl.Title] {
			t.Errorf("%s: a key or a title is used twice", tpl.Key)
		}
		keys[tpl.Key], titles[tpl.Title] = true, true
		if !slices.Contains(TemplateSections, tpl.Section) {
			t.Errorf("%s: the section %q does not exist", tpl.Key, tpl.Section)
		}
		if strings.TrimSpace(tpl.Title) == "" || strings.TrimSpace(tpl.Description) == "" {
			t.Errorf("%s: words are missing", tpl.Key)
		}
	}
}

func TestTheCatalogueKeepsTheKeysOfTheTemplatesOfBefore(t *testing.T) {
	// A rule keeps the key it was made from (migration 0105), so a key never goes.
	for _, key := range []string{"remindOwner", "labelNew", "tellOnPost", "askReview", "manyComments", "newOwner", "archiveInactive",
		"replaceLabel", "ownerOnMove", "restrictOnMove", "labelByPeople"} {
		if _, ok := templateByKey(key); !ok {
			t.Errorf("the template %s is gone", key)
		}
	}
}

func TestEveryTemplateIsARuleOnceItsChoicesAreMade(t *testing.T) {
	for _, tpl := range ruleTemplates {
		for _, place := range tpl.places() {
			d, err := BuildFromTemplate(tpl.Key, place, everyCapability, testChoices(t, tpl))
			if err != nil {
				t.Errorf("%s in %s: %v", tpl.Key, place, err)
				continue
			}
			if problems := d.Problems(); len(problems) > 0 {
				t.Errorf("%s in %s: %v", tpl.Key, place, problems)
			}
		}
	}
}

func TestATemplateLacksOnlyWhatItsChoicesGive(t *testing.T) {
	// Every problem a bare template has is one a choice would settle: its card says "choose", and
	// no other thing is open. A template whose slots are all optional has no problem at all.
	for _, tpl := range ruleTemplates {
		d, err := BuildFromTemplate(tpl.Key, tpl.firstPlace(), everyCapability, nil)
		if err != nil {
			t.Errorf("%s: %v", tpl.Key, err)
			continue
		}
		required := slices.ContainsFunc(tpl.Slots, func(s Slot) bool { return !s.Optional })
		if got := len(d.Problems()) > 0; got != required {
			t.Errorf("%s: has problems %v, has a required choice %v: %v", tpl.Key, got, required, d.Problems())
		}
	}
}

func TestNoTemplateNeedsAnythingThatDoesNotExistYet(t *testing.T) {
	// The triggers, steps and values of the templates are all of today's catalogue (wave AT1): a
	// template that needs a new one waits for its wave.
	for _, tpl := range ruleTemplates {
		d := tpl.build()
		if !slices.Contains(append([]string{TriggerSchedule, TriggerManual, TriggerIncoming}, eventTriggers...), d.Trigger.Kind) {
			t.Errorf("%s: the trigger %s does not exist", tpl.Key, d.Trigger.Kind)
		}
		for _, kind := range actionTypes(d) {
			if _, ok := actionKinds[kind]; !ok && kind != ActForEach {
				t.Errorf("%s: the step %s does not exist", tpl.Key, kind)
			}
		}
	}
}

func TestTheDangerousMarkIsWorkedOutFromTheStepsNeverWritten(t *testing.T) {
	want := map[string]bool{"archiveInactive": true, "archiveLabelled": true, "fileMeetingNotes": true, "newOwner": true, "ownerOnMove": true,
		"restrictOnMove": true, "restrictConfidential": true, "sendPublished": true, "chatOnBranch": true, "sendToChatByHand": true,
		"labelNew": false, "remindOwner": false, "markOutdated": false, "labelByPeople": false}
	for key, dangerous := range want {
		tpl, ok := templateByKey(key)
		if !ok {
			t.Fatalf("%s is missing", key)
		}
		if got := tpl.Info().Dangerous; got != dangerous {
			t.Errorf("%s: dangerous is %v", key, got)
		}
	}
}

func TestAToolIsNamedForEveryTemplateAndWebhooksForThoseThatCallOrAreCalled(t *testing.T) {
	for _, tpl := range ruleTemplates {
		info := tpl.Info()
		if !slices.Contains(info.Tools, ToolKenwerk) {
			t.Errorf("%s is not a Kenwerk template", tpl.Key)
		}
		d := tpl.build()
		talks := d.Trigger.Kind == TriggerIncoming || slices.ContainsFunc(actionTypes(d), func(k string) bool { return k == ActWebhook || k == ActChat })
		if slices.Contains(info.Tools, ToolWebhooks) != talks {
			t.Errorf("%s: webhooks is %v, but it talks to another system: %v", tpl.Key, slices.Contains(info.Tools, ToolWebhooks), talks)
		}
	}
}

func TestTheListOfASpaceHoldsNoTemplateOfTheInstanceAndTheOtherWayAround(t *testing.T) {
	for _, tpl := range ruleTemplates {
		for _, place := range []TemplatePlace{ForSpace, ForInstance} {
			_, err := BuildFromTemplate(tpl.Key, place, nil, nil)
			listed := slices.ContainsFunc(TemplatesFor(place, nil), func(i TemplateInfo) bool { return i.Key == tpl.Key })
			if listed != (err == nil) {
				t.Errorf("%s in %s: listed %v, built with %v", tpl.Key, place, listed, err)
			}
		}
	}
}

const templateFixture = "testdata/templates.json"

// The screen's tests read the catalogue from a file, so they test the templates the server really has.
// UPDATE_TEMPLATE_FIXTURE=1 writes the file again after a template changed.
func TestTheFixtureOfTheScreenTestsIsTheCatalogue(t *testing.T) {
	seen := map[string]bool{}
	all := []TemplateInfo{}
	for _, place := range []TemplatePlace{ForSpace, ForInstance} {
		for _, info := range TemplatesFor(place, nil) {
			if !seen[info.Key] {
				seen[info.Key] = true
				all = append(all, info)
			}
		}
	}
	want, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	if os.Getenv("UPDATE_TEMPLATE_FIXTURE") != "" {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(templateFixture, want, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(templateFixture)
	if err != nil {
		t.Fatalf("the fixture is missing: run with UPDATE_TEMPLATE_FIXTURE=1: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("%s is not the catalogue: run with UPDATE_TEMPLATE_FIXTURE=1", templateFixture)
	}
}

// The words of a template are written once in the screen's file of texts and once here, for the
// clients that have no screen; this keeps them equal.
func TestTheWordsOfEveryTemplateAreTheWordsOfTheScreen(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/locales/en.json")
	if err != nil {
		t.Skipf("the file of texts is not here: %v", err)
	}
	var file struct {
		Rules2 map[string]string `json:"rules2"`
		Auto   map[string]string `json:"automation"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for _, tpl := range ruleTemplates {
		if got := file.Rules2["template_"+tpl.Key]; got != tpl.Title {
			t.Errorf("%s: the title of the screen is %q, the catalogue's %q", tpl.Key, got, tpl.Title)
		}
		if got := file.Rules2["templateHelp_"+tpl.Key]; got != tpl.Description {
			t.Errorf("%s: the line of the screen is %q, the catalogue's %q", tpl.Key, got, tpl.Description)
		}
	}
	for _, section := range TemplateSections {
		if file.Auto["category_"+section] == "" {
			t.Errorf("the section %s has no heading on the screen", section)
		}
	}
}
