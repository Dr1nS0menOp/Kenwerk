// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"

	"github.com/google/uuid"
)

// The templates of rules (spec 127, part 3, wave AT1; PLT-190 to PLT-194). The catalogue is one list
// in the binary, so the screen, the API and MCP read the same templates. A template is a function
// that makes a definition with what a person still has to choose left blank, and a list of the
// choices that may fill it: nothing else of a template can be changed by a request.

// The sections of the gallery, in the order they stand (PLT-191).
const (
	SectionOrder    = "order"
	SectionTogether = "together"
	SectionInformed = "informed"
	SectionTools    = "tools"
	SectionCare     = "care"
	// SectionAI is drawn only while an AI connection is set up (PLT-124).
	SectionAI = "ai"
)

// TemplateSections lists the sections in the order the gallery draws them.
var TemplateSections = []string{SectionOrder, SectionTogether, SectionInformed, SectionTools, SectionCare, SectionAI}

// The tools a template works with, for the filter of the gallery (PLT-193). Every template works with
// Kenwerk; those that call another system, or are called by one, work with webhooks too.
const (
	ToolKenwerk  = "kenwerk"
	ToolWebhooks = "webhooks"
)

// TemplatePlace says where a rule made from a template lives: in a space, or in the instance.
type TemplatePlace string

// The places of a rule. A template with no place of its own may be made in either.
const (
	ForSpace    TemplatePlace = "space"
	ForInstance TemplatePlace = "instance"
)

// SlotKind says what a choice holds, and so how its value is read.
type SlotKind string

// The kinds of choice. Each is read by one function that accepts nothing else (readChoice).
const (
	// SlotText is one line of plain text.
	SlotText SlotKind = "text"
	// SlotLabel is a label of a page, written the one way a label is written (labels.Clean), so a rule
	// finds, adds and drops the label that was chosen and not a spelling of it that never matches.
	SlotLabel SlotKind = "label"
	// SlotID is the id of one person, group or page.
	SlotID SlotKind = "id"
	// SlotIDs is a list of one to twenty ids of people.
	SlotIDs SlotKind = "ids"
	// SlotDays is a whole number of days.
	SlotDays SlotKind = "days"
)

// Slot is one choice a template leaves to the person: the only way a request reaches a field of the
// definition. It names the one place it fills, in its fill function, which no request can replace.
type Slot struct {
	// Name is what the request calls the choice.
	Name string   `json:"name"`
	Kind SlotKind `json:"kind"`
	// About says what the choice is about, in a word the screen translates: a label, a group, a page.
	About string `json:"about"`
	// Optional marks a choice that has a value already, which the person may change.
	Optional bool `json:"optional"`
	// maxRunes bounds a text choice.
	maxRunes int
	fill     func(d *Definition, v choiceValue)
}

// choiceValue is one choice after it was read: only the member of its kind is set.
type choiceValue struct {
	text string
	id   uuid.UUID
	ids  []uuid.UUID
	days int
}

// Capabilities says which capabilities of the installation are there: the name of one is what a
// template's Needs holds. A nil Capabilities has none, so a template that needs one is never offered
// and never made by accident.
type Capabilities func(need string) bool

// has is true for no need at all, and otherwise only for a capability that is there.
func (c Capabilities) has(need string) bool { return need == "" || (c != nil && c(need)) }

// Template is a rule a person may start from.
type Template struct {
	Key     string
	Section string
	// Title and Description are English, for clients that have no screen; the screen has them in its
	// own file of texts, and a test keeps the two equal.
	Title       string
	Description string
	// Place is where the template may be made: empty for both.
	Place TemplatePlace
	// Needs names the capability of the installation the template cannot work without; empty for none.
	// A template whose need is not there is left out of the list and refused with template_needs_<need>.
	Needs string
	Slots []Slot
	// build makes a new definition each time, so no two rules share a step or a list.
	build func() Definition
}

// TemplateInfo is a template as the list of templates tells it.
type TemplateInfo struct {
	Key         string `json:"key"`
	Section     string `json:"section"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Trigger and Steps are the kinds of the trigger and of every step, inside a For each step too, so a
	// card can draw its tiles and a search can find the words of them.
	Trigger string   `json:"trigger"`
	Steps   []string `json:"steps"`
	// Dangerous says that a step is hard to undo (PLT-177), worked out from the steps and never written.
	Dangerous bool `json:"dangerous"`
	// Tools names what the template works with (PLT-193).
	Tools []string `json:"tools"`
	// Needs names the capability of the installation the template cannot work without; empty for none.
	Needs string `json:"needs"`
	// Choices are the fields a request may fill; nothing else of the template can be changed.
	Choices []Slot `json:"choices"`
	// Definition is the rule as it starts, with each choice that is still open left blank.
	Definition Definition `json:"definition"`
}

func (t Template) places() []TemplatePlace {
	if t.Place != "" {
		return []TemplatePlace{t.Place}
	}
	return []TemplatePlace{ForSpace, ForInstance}
}

func (t Template) usableIn(place TemplatePlace) bool { return slices.Contains(t.places(), place) }

// Info tells a template as the list of templates does. Its dangerous steps are judged as those of a rule
// of the instance (no space), the strictest reading: a template holds no space of its own, so a step that
// copies into any space counts as dangerous, and the screen never promises less than the rule will ask.
func (t Template) Info() TemplateInfo {
	d := t.build()
	steps := []string{}
	d.walkSteps(func(at stepAt) { steps = append(steps, at.action.Type) })
	tools := []string{ToolKenwerk}
	if d.Trigger.Kind == TriggerIncoming || slices.ContainsFunc(steps, func(kind string) bool { return kind == ActWebhook || kind == ActChat }) {
		tools = append(tools, ToolWebhooks)
	}
	choices := slices.Clone(t.Slots)
	if choices == nil {
		choices = []Slot{}
	}
	return TemplateInfo{Key: t.Key, Section: t.Section, Title: t.Title, Description: t.Description, Trigger: d.Trigger.Kind, Steps: steps,
		Dangerous: len(d.dangerousSteps(nil)) > 0, Tools: tools, Needs: t.Needs, Choices: choices, Definition: d}
}

// TemplatesFor lists the templates that may be made in a place with what the installation has, in the
// order of the gallery: its sections in order, and the templates of a section as the catalogue holds them.
func TemplatesFor(place TemplatePlace, have Capabilities) []TemplateInfo {
	out := []TemplateInfo{}
	for _, section := range TemplateSections {
		for _, t := range ruleTemplates {
			if t.Section == section && t.usableIn(place) && have.has(t.Needs) {
				out = append(out, t.Info())
			}
		}
	}
	return out
}

func templateByKey(key string) (Template, bool) {
	i := slices.IndexFunc(ruleTemplates, func(t Template) bool { return t.Key == key })
	if i < 0 {
		return Template{}, false
	}
	return ruleTemplates[i], true
}
