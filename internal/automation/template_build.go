// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/labels"
)

// Building a definition from a template and a person's choices (spec 127, wave AT1; D17, D35 to
// D44). This file is the whole of the one way a request reaches a template's fields, so it is read
// as a unit:
//
//   - a template builds a new definition of its own, with what is left to choose blank;
//   - a choice is named by a slot of that template, and only a slot can fill a field, through the
//     function the catalogue gave it: the request never names a field, a step, a trigger, an account
//     or a scope;
//   - a value is read by the reader of the slot's kind, which takes nothing but that kind;
//   - a name that is no slot of the template, and a value that is not of the slot's kind, are
//     refused, never ignored and never guessed at.

// maxChoiceIDs is how many people a choice of a list may name, as a criterion of a set does.
const maxChoiceIDs = maxCriterionPeople

// Choices are what a request gives for the choices of a template, each as the JSON the client sent.
type Choices map[string]json.RawMessage

func choiceRefusal(code, message string, args ...any) *apperr.Error {
	return &apperr.Error{Kind: apperr.KindInvalid, Code: code, Message: fmt.Sprintf(message, args...)}
}

// BuildFromTemplate makes the definition of a rule from the template with this key, for a rule in
// this place on an installation with these capabilities, and fills in the choices given. A choice left
// out stays blank, which is a problem of the rule as the screen shows it, never a refusal here.
func BuildFromTemplate(key string, place TemplatePlace, have Capabilities, choices Choices) (Definition, error) {
	tpl, ok := templateByKey(key)
	if !ok {
		return Definition{}, choiceRefusal("unknown_template", "There is no template with that key.")
	}
	if !tpl.usableIn(place) {
		return Definition{}, choiceRefusal("template_not_for_place", "This template cannot be used for a rule of the %s.", describePlace(place))
	}
	if !have.has(tpl.Needs) {
		return Definition{}, choiceRefusal("template_needs_"+tpl.Needs, "This template needs %s, which this installation does not have.", tpl.Needs)
	}
	if err := refuseUnknownChoices(tpl, choices); err != nil {
		return Definition{}, err
	}
	d := tpl.build()
	// In the order of the template's slots, never of the request's map, so a build is the same each time.
	for _, slot := range tpl.Slots {
		raw, given := choices[slot.Name]
		if !given {
			continue
		}
		value, err := readChoice(slot, raw)
		if err != nil {
			return Definition{}, err
		}
		slot.fill(&d, value)
	}
	return d, nil
}

func describePlace(place TemplatePlace) string {
	if place == ForInstance {
		return "instance"
	}
	return "space"
}

// refuseUnknownChoices refuses every name that is not a slot of the template, whatever its value.
func refuseUnknownChoices(tpl Template, choices Choices) error {
	for name := range choices {
		if !slices.ContainsFunc(tpl.Slots, func(s Slot) bool { return s.Name == name }) {
			return choiceRefusal("unknown_choice", "This template has no choice that is called %q.", printable(name))
		}
	}
	return nil
}

// printable shortens a name a client sent, and leaves out what is not text, before it goes into a message.
func printable(name string) string {
	out := strings.Map(func(r rune) rune {
		if r == utf8.RuneError || r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if utf8.RuneCountInString(out) > 40 {
		return string([]rune(out)[:40]) + "..."
	}
	return out
}

func notValid(slot Slot) *apperr.Error {
	return choiceRefusal("choice_not_valid", "The choice %q is not what this template asks for: %s.", slot.Name, slot.expects())
}

// expects says in words what a choice of this kind holds.
func (s Slot) expects() string {
	switch s.Kind {
	case SlotText:
		return fmt.Sprintf("one line of plain text of at most %d characters", s.limit())
	case SlotLabel:
		return "a label: letters, digits, dashes and underscores, at most 64 characters"
	case SlotID:
		return "the id of one " + s.About
	case SlotIDs:
		return fmt.Sprintf("a list of 1 to %d different ids of %s", maxChoiceIDs, s.About)
	case SlotDays:
		return fmt.Sprintf("a whole number of days, from 1 to %d", maxChoiceDays)
	}
	return "nothing"
}

func (s Slot) limit() int {
	if s.maxRunes > 0 {
		return s.maxRunes
	}
	return maxChoiceTextRunes
}

// readChoice reads the JSON of one choice as the kind of its slot, and as nothing else.
func readChoice(slot Slot, raw json.RawMessage) (choiceValue, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return choiceValue{}, notValid(slot)
	}
	switch slot.Kind {
	case SlotText:
		return readText(slot, raw)
	case SlotLabel:
		return readLabel(slot, raw)
	case SlotID:
		return readID(slot, raw)
	case SlotIDs:
		return readIDs(slot, raw)
	case SlotDays:
		return readDays(slot, raw)
	}
	// A slot whose kind is not read is a mistake of the catalogue, and it fills nothing.
	return choiceValue{}, notValid(slot)
}

func readText(slot Slot, raw json.RawMessage) (choiceValue, error) {
	var text string
	// null unmarshals to an empty string without an error, and an empty text is refused below.
	if json.Unmarshal(raw, &text) != nil {
		return choiceValue{}, notValid(slot)
	}
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > slot.limit() || holdsUnsafeCharacter(text, "") {
		return choiceValue{}, notValid(slot)
	}
	return choiceValue{text: text}, nil
}

// readLabel reads a label as a page keeps it, so what a rule finds, adds and drops is the label that was
// chosen: the label is written by labels.Clean now, and one that Clean refuses is refused here, not at
// the run of the rule. A long text is refused before it is cleaned.
func readLabel(slot Slot, raw json.RawMessage) (choiceValue, error) {
	var text string
	if json.Unmarshal(raw, &text) != nil || utf8.RuneCountInString(text) > slot.limit() {
		return choiceValue{}, notValid(slot)
	}
	label, err := labels.Clean(text)
	if err != nil {
		return choiceValue{}, notValid(slot)
	}
	return choiceValue{text: label}, nil
}

func readID(slot Slot, raw json.RawMessage) (choiceValue, error) {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return choiceValue{}, notValid(slot)
	}
	id, ok := parseChoiceID(text)
	if !ok {
		return choiceValue{}, notValid(slot)
	}
	return choiceValue{id: id}, nil
}

// parseChoiceID reads an id as it is written everywhere in the API: 36 characters, not the nil id.
func parseChoiceID(text string) (uuid.UUID, bool) {
	if len(text) != len(uuid.Nil.String()) {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(text)
	return id, err == nil && id != uuid.Nil
}

func readIDs(slot Slot, raw json.RawMessage) (choiceValue, error) {
	var texts []string
	if raw[0] != '[' || json.Unmarshal(raw, &texts) != nil || len(texts) == 0 || len(texts) > maxChoiceIDs {
		return choiceValue{}, notValid(slot)
	}
	ids := make([]uuid.UUID, 0, len(texts))
	for _, text := range texts {
		id, ok := parseChoiceID(text)
		if !ok || slices.Contains(ids, id) {
			return choiceValue{}, notValid(slot)
		}
		ids = append(ids, id)
	}
	return choiceValue{ids: ids}, nil
}

func readDays(slot Slot, raw json.RawMessage) (choiceValue, error) {
	// Only digits: no fraction, no exponent, no string, no flag, and no plus sign, which Atoi reads but
	// JSON does not write (a minus sign is a number below 1).
	days, err := strconv.Atoi(string(raw))
	if err != nil || raw[0] == '+' || days < 1 || days > maxChoiceDays {
		return choiceValue{}, notValid(slot)
	}
	return choiceValue{days: days}, nil
}
