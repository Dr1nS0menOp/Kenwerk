// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// facts are what conditions look at, loaded as the account sees them.
type facts struct {
	spaceID   uuid.UUID
	ancestors []uuid.UUID
	labels    []string
	status    string
	title     string
	text      string
	authorID  uuid.UUID
	createdAt time.Time
	groups    []uuid.UUID // of the author
	// eventGroup is the group whose membership started the run.
	eventGroup uuid.UUID

	// The rest is for the conditions of wave AU6, and is loaded only when the conditions of the
	// run use it, so a rule without them costs what it did before (spec 121, "Load budget").
	ownerID, editorID, actorID uuid.UUID
	updatedAt                  time.Time
	review                     string
	archived, restricted       bool
	commentsClosed             bool
	// values fill the placeholders of a comparison, as a step's are filled (D13).
	values map[string]string
	// groupsOf holds the groups of the people a person condition may test, for those who are
	// tested against groups.
	groupsOf map[uuid.UUID][]uuid.UUID
	// queries holds what each query of the conditions said about this page.
	queries map[string]queryAnswer
}

// queryAnswer is what one query said about a page: whether the page is among its results, or why
// that cannot be told.
type queryAnswer struct {
	found    bool
	unjudged string
}

func containsFold(text, part string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(part))
}

func hasID(list []uuid.UUID, value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && slices.Contains(list, id)
}

// judging is one judgement of a tree of conditions. A condition that cannot be judged, for a
// reason the log names, makes the whole tree unjudged: it never becomes an answer that not could
// turn around into a yes, because a rule that cannot tell must not act (spec 092 D5).
type judging struct {
	f        facts
	now      time.Time
	unjudged string
}

// cannot records that something could not be judged, and answers no for the leaf.
func (j *judging) cannot(reason string) bool {
	if j.unjudged == "" {
		j.unjudged = reason
	}
	return false
}

// holds evaluates a condition. Nil means no conditions, so everything passes. The second answer is
// the reason the tree could not be judged, or empty; the first is then no.
func (c *Condition) holds(f facts, now time.Time) (held bool, unjudged string) {
	if c == nil {
		return true, ""
	}
	j := &judging{f: f, now: now}
	held = j.holds(*c)
	if j.unjudged != "" {
		return false, j.unjudged
	}
	return held, ""
}

// verdict is the reason a run stops at its conditions, or empty when they hold: they did not
// hold, or they could not be judged, which the log says in its own words.
func verdict(held bool, unjudged string) string {
	switch {
	case unjudged != "":
		return unjudged
	case !held:
		return "conditions_not_met"
	}
	return ""
}

func (j *judging) holds(c Condition) bool {
	f := j.f
	switch c.Kind {
	case CondAll:
		return !slices.ContainsFunc(c.Items, func(i Condition) bool { return !j.holds(i) })
	case CondAny:
		return slices.ContainsFunc(c.Items, j.holds)
	case CondNot:
		return len(c.Items) == 1 && !j.holds(c.Items[0])
	case CondSpace:
		return c.Value == f.spaceID.String()
	case CondBelow:
		return hasID(f.ancestors, c.Value)
	case CondLabel:
		return slices.Contains(f.labels, strings.ToLower(strings.TrimSpace(c.Value)))
	case CondStatus:
		return strings.EqualFold(c.Value, f.status)
	case CondTitle:
		return containsFold(f.title, c.Value)
	case CondText:
		return containsFold(f.text, c.Value)
	case CondAuthor:
		return c.Value == f.authorID.String()
	case CondOlder:
		return j.now.Sub(f.createdAt) > time.Duration(c.Days)*24*time.Hour
	case CondInGroup:
		return hasID(f.groups, c.Value)
	case CondGroupIs:
		return f.eventGroup != uuid.Nil && c.Value == f.eventGroup.String()
	}
	return j.valueCondition(c)
}

// valueCondition judges the kinds of wave AU6.
func (j *judging) valueCondition(c Condition) bool {
	switch c.Kind {
	case CondCompare:
		return j.compare(c)
	case CondPage:
		return j.page(c)
	case CondPerson:
		return j.person(c)
	case CondQuery:
		return j.query(c)
	}
	return false
}
