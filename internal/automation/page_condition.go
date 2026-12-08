// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// The page condition (spec 121, wave AU6; PLT-067): rows about one page that must all match. Each
// row picks a field of the page with its comparison, and takes a value. This is the study of the
// fields of a page and their comparisons that PLT-067 asked for (decisions D36 to D40).

// The fields of a page a row may pick, by the kind of value they hold.
const (
	FieldTitle          = "title"
	FieldText           = "text"
	FieldStatus         = "status"
	FieldLabel          = "label"
	FieldCreated        = "created"
	FieldChanged        = "changed"
	FieldReview         = "review"
	FieldAuthor         = "author"
	FieldOwner          = "owner"
	FieldEditor         = "editor"
	FieldArchived       = "archived"
	FieldRestricted     = "restricted"
	FieldCommentsClosed = "comments_closed"
)

// family is the sort of value a field holds, which decides its comparisons.
type family int

const (
	familyText   family = iota + 1 // the comparisons for text, on one text
	familyLabels                   // the same, on a list: a positive one holds for some label, a negative one for none
	familyDate                     // equals and not equals on the day, and the four that put days in order
	familyPeople                   // is one of, is none of, the chosen people
	familyFlag                     // yes or no
)

var pageFields = map[string]family{
	FieldTitle: familyText, FieldText: familyText, FieldStatus: familyText, FieldLabel: familyLabels,
	FieldCreated: familyDate, FieldChanged: familyDate, FieldReview: familyDate,
	FieldAuthor: familyPeople, FieldOwner: familyPeople, FieldEditor: familyPeople,
	FieldArchived: familyFlag, FieldRestricted: familyFlag, FieldCommentsClosed: familyFlag,
}

var (
	sameOrNot = []string{CmpEquals, CmpNotEquals}
	// opposite maps a negative comparison to the positive one it denies.
	opposite = map[string]string{CmpNotEquals: CmpEquals, CmpNotContains: CmpContains, CmpNotMatchesPattern: CmpMatchesPattern}
)

// comparisonsOf are the comparisons a field of this family has.
func comparisonsOf(f family) []string {
	switch f {
	case familyText, familyLabels:
		return textComparisons
	case familyDate:
		return append(slices.Clone(sameOrNot), orderComparisons...)
	}
	return sameOrNot
}

// PageCriterion is one row of a page condition. Which fields count depends on the field it picks:
// Value for text, labels, dates and flags, and People for the fields that name a person.
type PageCriterion struct {
	Field   string      `json:"field"`
	Compare string      `json:"compare,omitempty"`
	Value   string      `json:"value,omitempty"`
	People  []uuid.UUID `json:"people,omitempty"`
}

func (c Condition) pageProblem() fault {
	if len(c.Criteria) == 0 {
		return fault{code: "needs_criteria", message: "Add a row of criteria."}
	}
	if len(c.Criteria) > maxCriteriaPerPage {
		return fault{code: "too_many_criteria", message: "A page condition holds at most 10 rows."}
	}
	for k, row := range c.Criteria {
		if f := row.problem(); f.code != "" {
			f.within = "criterion/" + strconv.Itoa(k)
			return f
		}
	}
	return fault{}
}

func (p PageCriterion) problem() fault {
	kind, ok := pageFields[p.Field]
	if !ok {
		return fault{code: "choose_field", message: "Choose what the row looks at."}
	}
	how := comparisonOf(p.Compare)
	if !slices.Contains(comparisonsOf(kind), how) {
		return fault{code: "choose_comparison", message: "Choose how to compare."}
	}
	switch kind {
	case familyPeople:
		if len(p.People) == 0 || len(p.People) > maxPeoplePerSubject {
			return fault{code: "choose_people", message: "Choose between 1 and 20 people."}
		}
	case familyFlag:
		if p.Value != "yes" && p.Value != "no" {
			return fault{code: "choose_flag", message: "Choose yes or no."}
		}
	case familyDate:
		return p.dateProblem(how)
	default:
		return p.textProblem(how)
	}
	return fault{}
}

// textProblem judges a row on a text or on labels: a value, which may be empty only for equals
// and does not equal, where it tests for nothing; and a pattern that can be read.
func (p PageCriterion) textProblem(how string) fault {
	if len([]rune(p.Value)) > maxTextRunes {
		return fault{code: "text_too_long", message: "This text is too long."}
	}
	if strings.TrimSpace(p.Value) == "" && !slices.Contains(sameOrNot, how) {
		return fault{code: "needs_value", message: "This row needs a value."}
	}
	return patternProblem(how, p.Value)
}

// dateProblem judges a row on a date: ordering needs a day, written 2026-12-07 or with a time, and
// equals may be empty, which asks whether there is no date. A value with a placeholder in it is
// read when the rule runs.
func (p PageCriterion) dateProblem(how string) fault {
	value := strings.TrimSpace(p.Value)
	switch {
	case value == "" && slices.Contains(sameOrNot, how):
		return fault{}
	case strings.Contains(value, "{"):
		return fault{}
	}
	if _, ok := readDay(value); !ok {
		return fault{code: "give_date", message: "Give a day as 2026-12-07."}
	}
	return fault{}
}

// comparisonOf gives the comparison of a row or a condition, where empty means equals.
func comparisonOf(how string) string {
	if how == "" {
		return CmpEquals
	}
	return how
}

func (j *judging) page(c Condition) bool {
	for _, row := range c.Criteria {
		held, reason := row.holds(j.f, c.MatchCase)
		if reason != "" {
			return j.cannot(reason)
		}
		if !held {
			return false
		}
	}
	return len(c.Criteria) > 0
}

// holds judges one row against the facts of the page. A stored row that no longer fits its
// field cannot be judged.
func (p PageCriterion) holds(f facts, matchCase bool) (held bool, unjudged string) {
	kind, ok := pageFields[p.Field]
	how := comparisonOf(p.Compare)
	if !ok || !slices.Contains(comparisonsOf(kind), how) {
		return false, reasonNotComparable
	}
	switch kind {
	case familyPeople:
		in := slices.Contains(p.People, p.person(f))
		return in == (how == CmpEquals), ""
	case familyFlag:
		is := p.flag(f) == (p.Value == "yes")
		return is == (how == CmpEquals), ""
	case familyDate:
		return p.dateHolds(f, how)
	case familyLabels:
		return p.labelsHold(f, how, matchCase)
	}
	return comparisonHolds(how, p.text(f), p.fill(how, f), matchCase)
}

// fill gives the value of the row with its placeholders filled in, escaped as plain letters when it
// is a pattern.
func (p PageCriterion) fill(how string, f facts) string {
	if isPattern(how) {
		return expand(p.Value, quotePlaceholders(f.values))
	}
	return expand(p.Value, f.values)
}

func (p PageCriterion) text(f facts) string {
	switch p.Field {
	case FieldTitle:
		return f.title
	case FieldText:
		return f.text
	}
	return f.status
}

func (p PageCriterion) person(f facts) uuid.UUID {
	switch p.Field {
	case FieldAuthor:
		return f.authorID
	case FieldOwner:
		return f.ownerID
	}
	return f.editorID
}

func (p PageCriterion) flag(f facts) bool {
	switch p.Field {
	case FieldArchived:
		return f.archived
	case FieldRestricted:
		return f.restricted
	}
	return f.commentsClosed
}

// labelsHold judges a text comparison on the labels of a page. A comparison that says yes holds
// when some label meets it; one that denies holds when no label does. An empty value with equals
// asks whether the page has no label at all.
func (p PageCriterion) labelsHold(f facts, how string, matchCase bool) (held bool, unjudged string) {
	if strings.TrimSpace(p.Value) == "" && slices.Contains(sameOrNot, how) {
		return (len(f.labels) == 0) == (how == CmpEquals), ""
	}
	positive, denied := opposite[how]
	if !denied {
		positive = how
	}
	for _, label := range f.labels {
		some, reason := comparisonHolds(positive, label, p.fill(positive, f), matchCase)
		if reason != "" {
			return false, reason
		}
		if some {
			return !denied, ""
		}
	}
	return denied, ""
}

// dateHolds judges a date field. Dates are compared by their day in UTC. Equals asks for the same
// day, and an empty value asks whether there is no date; the others put two days in order.
func (p PageCriterion) dateHolds(f facts, how string) (held bool, unjudged string) {
	var subject string
	switch p.Field {
	case FieldCreated:
		subject = f.createdAt.UTC().Format(time.RFC3339)
	case FieldChanged:
		subject = f.updatedAt.UTC().Format(time.RFC3339)
	default:
		subject = f.review
	}
	value := strings.TrimSpace(expand(p.Value, f.values))
	if slices.Contains(sameOrNot, how) {
		same := subject == "" && value == ""
		if subject != "" && value != "" {
			a, aOK := readDay(subject)
			b, bOK := readDay(value)
			if !aOK || !bOK {
				return false, reasonNotComparable
			}
			same = a.Equal(b)
		}
		return same == (how == CmpEquals), ""
	}
	return orderHolds(how, subject, value)
}
