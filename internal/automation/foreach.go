// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/pages"
)

// A For each step goes through a set of pages and does the steps inside it on each page that
// meets its conditions (spec 121, wave AU4; PLT-071 to PLT-073).

// ActForEach is the step that holds steps. It is of format 2: the previous release does not
// know it, judges it a problem, and runs nothing.
const ActForEach = "for_each"

// The sets a For each step goes through (spec 121, D26 to D29).
const (
	SetInactive      = "inactive"
	SetOwnerDisabled = "owner_disabled"
	SetRelated       = "related"
	SetWithTasks     = "pages_with_tasks"
	SetCriteria      = "criteria"
)

// How the pages of a related set hang together with the page of the trigger (D27). The pages
// module lists them, so the names are its own.
const (
	RelatedChildren   = pages.RelatedChildren
	RelatedBelow      = pages.RelatedBelow
	RelatedLinksTo    = pages.RelatedLinksTo
	RelatedLinkedFrom = pages.RelatedLinkedFrom
)

// The rows of criteria: the filters of the Content screen (SPC-061, D29).
const (
	CritAuthors       = "authors"
	CritOwners        = "owners"
	CritOwnerDisabled = "owner_disabled"
	CritStatus        = "status"
	CritLabel         = "label"
	CritInactive      = "inactive"
	CritChanged       = "changed"
	CritCreated       = "created"
)

// maxCriterionPeople bounds the people field of one row, so one row is one cheap test.
const maxCriterionPeople = 20

var (
	relatedKinds = []string{RelatedChildren, RelatedBelow, RelatedLinksTo, RelatedLinkedFrom}
	// inactiveMonths are the choices of "not active for", as the Content screen offers them.
	inactiveMonths = []int{1, 3, 6, 12}
)

// Set says which pages a For each step goes through. Which fields count depends on the kind.
type Set struct {
	Kind        string      `json:"kind"`
	Months      int         `json:"months,omitempty"`
	WithParents bool        `json:"with_parents,omitempty"`
	Related     string      `json:"related,omitempty"`
	Overdue     bool        `json:"overdue,omitempty"`
	Criteria    []Criterion `json:"criteria,omitempty"`
	// Of, PageID, Query and Language belong to a scope (SetScope) alone: which pages it holds, the
	// page whose pages below it a scope "below" holds, and the query of a scope "query" with its
	// language (spec 121, PLT-172). A scope "criteria" keeps its rows in Criteria.
	Of       string     `json:"of,omitempty"`
	PageID   *uuid.UUID `json:"page_id,omitempty"`
	Query    string     `json:"query,omitempty"`
	Language string     `json:"language,omitempty"`
}

// Criterion is one row of criteria; every row of a set must match. Which fields count depends
// on the kind.
type Criterion struct {
	Kind        string      `json:"kind"`
	People      []uuid.UUID `json:"people,omitempty"`
	Value       string      `json:"value,omitempty"`
	Months      int         `json:"months,omitempty"`
	WithParents bool        `json:"with_parents,omitempty"`
	// From and Until bound a day of change or of creation, as 2026-12-07; either may be left out.
	From  string `json:"from,omitempty"`
	Until string `json:"until,omitempty"`
}

func monthsProblem(months int) fault {
	if !slices.Contains(inactiveMonths, months) {
		return fault{code: "choose_months", message: "Choose 1, 3, 6 or 12 months."}
	}
	return fault{}
}

// problem judges a set on its own; whether it fits the trigger is judged with the rule.
func (s *Set) problem() fault {
	if s == nil {
		return fault{code: "choose_set", message: "Choose the pages this step goes through."}
	}
	switch s.Kind {
	case SetInactive:
		return monthsProblem(s.Months)
	case SetOwnerDisabled, SetWithTasks:
		return fault{}
	case SetRelated:
		if !slices.Contains(relatedKinds, s.Related) {
			return fault{code: "choose_related", message: "Choose how the pages hang together with the page of the trigger."}
		}
		return fault{}
	case SetCriteria:
		return criteriaProblem(s.Criteria)
	case SetScope:
		return s.scopeProblem()
	}
	return fault{code: "choose_set", message: "Choose the pages this step goes through."}
}

// criteriaProblem judges the rows of a set. Each kind has one row, as each filter of the Content
// screen has one field, so the rows are always one query.
func criteriaProblem(rows []Criterion) fault {
	if len(rows) == 0 {
		return fault{code: "needs_criteria", message: "Add a row of criteria."}
	}
	seen := []string{}
	for _, row := range rows {
		if slices.Contains(seen, row.Kind) {
			return fault{code: "criterion_twice", message: "Each kind of criterion has one row."}
		}
		seen = append(seen, row.Kind)
		if f := row.problem(); f.code != "" {
			return f
		}
	}
	return fault{}
}

func (c Criterion) problem() fault {
	switch c.Kind {
	case CritAuthors, CritOwners:
		if len(c.People) == 0 || len(c.People) > maxCriterionPeople {
			return fault{code: "choose_people", message: "Choose between 1 and 20 people."}
		}
	case CritOwnerDisabled:
	case CritStatus, CritLabel:
		if strings.TrimSpace(c.Value) == "" {
			return fault{code: "needs_value", message: "This row needs a value."}
		}
	case CritInactive:
		return monthsProblem(c.Months)
	case CritChanged, CritCreated:
		if _, _, ok := c.days(); !ok {
			return fault{code: "give_dates", message: "Give a first day, a last day or both, as 2026-12-07, the first not after the last."}
		}
	default:
		return fault{code: "not_a_criterion", message: "That is not a criterion."}
	}
	return fault{}
}

// days reads the first and last day of a row; at least one is given, each a real day, and the
// first is not after the last.
func (c Criterion) days() (from, until *time.Time, ok bool) {
	read := func(raw string) (*time.Time, bool) {
		if raw == "" {
			return nil, true
		}
		day, err := time.Parse(time.DateOnly, raw)
		return &day, err == nil
	}
	from, fromOK := read(c.From)
	until, untilOK := read(c.Until)
	switch {
	case !fromOK || !untilOK, from == nil && until == nil:
		return nil, nil, false
	case from != nil && until != nil && from.After(*until):
		return nil, nil, false
	}
	return from, until, true
}

func whereInArm(i int, part string) string { return whereStep(i) + "/" + part }

// forEachProblems judges a For each step at place i: its set, its conditions and its steps. The
// steps inside have the page of each item, so they need none from the trigger (D1, PLT-077).
func (a Action) forEachProblems(i int, t Trigger) []Problem {
	out := []Problem{}
	set := whereInArm(i, "set")
	if f := a.Set.problem(); f.code != "" {
		out = append(out, f.at(i, set))
	} else if a.Set.Kind == SetRelated && !t.bringsPage() {
		out = append(out, Problem{Step: i, Where: set, Kind: kindFit, Code: "set_needs_page",
			Message: "This set starts from the page of the trigger, and this trigger brings none. Choose a trigger that gives a page, or another set."})
	}
	if a.When != nil {
		out = append(out, a.When.conditionProblemsAt(i, whereStep(i)+"/")...)
		// A schedule and an incoming call have no person who caused them, so a condition that
		// tests that person could never be judged.
		if a.When.usesActor() && !t.givesActor() {
			out = append(out, Problem{Step: i, Where: whereInArm(i, whereConditions), Kind: kindFit, Code: "person_needs_actor",
				Message: "This condition tests the person who caused the trigger, and this trigger has none. Choose a trigger that has one, or another person."})
		}
	}
	if len(a.Steps) == 0 {
		out = append(out, fault{code: "no_steps", message: "A For each step needs a step inside it."}.at(i, whereInArm(i, "steps")))
	}
	for j, inner := range a.Steps {
		if f := inner.problemInArm(); f.code != "" {
			out = append(out, f.at(i, whereInArm(i, "step/"+strconv.Itoa(j))))
		}
	}
	return out
}

// problemInArm judges a step inside a For each step. An arm holds no arm and no Find pages
// (D30): either would make one run go through many sets.
func (a Action) problemInArm() fault {
	switch a.Type {
	case ActForEach:
		return fault{code: "nested_for_each", message: "A For each step cannot hold another For each step."}
	case ActFind:
		return fault{code: "find_in_for_each", message: "Find pages cannot go inside a For each step."}
	}
	return a.problem()
}

// stepAt is a step of a rule with its place: the number of its step at the top, and where it is.
type stepAt struct {
	index  int
	where  string
	action Action
	// inArm says the step is inside a For each step, which is the step at index.
	inArm bool
}

// walkSteps calls see for each step at the top and each step of an arm, in order. A rule holds no
// arm inside an arm (D30), so the walk goes no deeper, whatever a client sent: everything that
// looks at the steps of a rule goes through here, so nothing reads deeper than a rule may go.
func (d Definition) walkSteps(see func(stepAt)) {
	for i, a := range d.Actions {
		see(stepAt{index: i, where: whereStep(i), action: a})
		if a.Type != ActForEach {
			continue
		}
		for j, inner := range a.Steps {
			see(stepAt{index: i, where: whereInArm(i, "step/"+strconv.Itoa(j)), action: inner, inArm: true})
		}
	}
}

// walkConditions calls see for every condition of the rule and of its arms.
func (d Definition) walkConditions(see func(Condition)) {
	if d.Conditions != nil {
		d.Conditions.walk(see)
	}
	for _, a := range d.Actions {
		if a.Type == ActForEach && a.When != nil {
			a.When.walk(see)
		}
	}
}

// stepCount counts every step a rule holds, inside an arm or not, against the 50 steps of a rule.
func (d Definition) stepCount() int {
	n := 0
	d.walkSteps(func(stepAt) { n++ })
	return n
}

// What a trigger gives the steps after it (PLT-077).
const (
	givesPage    = "page"
	givesPost    = "post"
	givesSpace   = "space"
	givesPerson  = "person"
	givesNothing = "none"
)

// gives says what a trigger gives the steps after it. Events of tasks, files and mentions give
// the page they happen on.
func (t Trigger) gives() string {
	switch {
	case strings.HasPrefix(t.Kind, "blog."):
		return givesPost
	case t.bringsPage():
		return givesPage
	case strings.HasPrefix(t.Kind, "space."):
		return givesSpace
	case strings.HasPrefix(t.Kind, "group."):
		return givesPerson
	}
	return givesNothing
}
