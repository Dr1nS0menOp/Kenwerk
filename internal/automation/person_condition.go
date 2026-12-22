// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"

	"github.com/google/uuid"
)

// The person condition (spec 121, wave AU6; PLT-068): one person tested against chosen people or
// the members of chosen groups. It holds when the person is one of the people, or is in one of
// the groups; denying it is the job of not.

// The people a person condition may test, all of them people a trigger gives.
const (
	// WhoActor is the person who caused the trigger. When one rule starts another, that is the
	// first rule's account (ARC-055). A schedule and an incoming call have none.
	WhoActor = "actor"
	// WhoAuthor made the page, WhoOwner owns it, and WhoEditor changed it last.
	WhoAuthor = "author"
	WhoOwner  = "owner"
	WhoEditor = "editor"
)

var whoKinds = []string{WhoActor, WhoAuthor, WhoOwner, WhoEditor}

func (c Condition) personProblem() fault {
	switch {
	case !slices.Contains(whoKinds, c.Who):
		return fault{code: "choose_who", message: "Choose which person is tested."}
	case len(c.People)+len(c.Groups) == 0 || len(c.People) > maxPeoplePerSubject || len(c.Groups) > maxPeoplePerSubject:
		return fault{code: "choose_subjects", message: "Choose people or groups: at most 20 of each."}
	}
	return fault{}
}

// givesActor says whether a run of this trigger has a person who caused it: everything but a
// schedule and an incoming call.
func (t Trigger) givesActor() bool {
	return !slices.Contains([]string{TriggerSchedule, TriggerIncoming, TriggerReviewDue, TriggerScanRejected}, t.Kind)
}

// usesActor says whether the condition, or one inside it, tests the person who caused the trigger.
func (c *Condition) usesActor() bool {
	found := false
	if c != nil {
		c.walk(func(item Condition) { found = found || (item.Kind == CondPerson && item.Who == WhoActor) })
	}
	return found
}

// personFor gives the person a person condition tests, or nobody when the facts hold none.
func (f facts) personFor(who string) uuid.UUID {
	switch who {
	case WhoActor:
		return f.actorID
	case WhoAuthor:
		return f.authorID
	case WhoOwner:
		return f.ownerID
	case WhoEditor:
		return f.editorID
	}
	return uuid.Nil
}

func (j *judging) person(c Condition) bool {
	id := j.f.personFor(c.Who)
	if id == uuid.Nil {
		return j.cannot(reasonNoPerson)
	}
	if slices.Contains(c.People, id) {
		return true
	}
	return slices.ContainsFunc(c.Groups, func(group uuid.UUID) bool { return slices.Contains(j.f.groupsOf[id], group) })
}
