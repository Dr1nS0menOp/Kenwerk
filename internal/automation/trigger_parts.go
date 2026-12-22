// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"strings"
)

// The parts of wave AT2 (spec 127) that only fit some triggers, and the problems that say so.

// tellsWithoutPage says whether a step tells people something and needs no page to know who:
// the owner and the author are those of a page, the others are not.
func (a Action) tellsWithoutPage() bool {
	return isMessage(a.Type) && slices.Contains([]string{ToUser, ToGroup, ToPerson}, a.To)
}

// hasPageAt says whether the step at i of the list has a page: the trigger brings one, or a Find
// pages step stands at or before it.
func (d Definition) hasPageAt(i int) bool {
	return d.Trigger.bringsPage() || slices.ContainsFunc(d.Actions[:i+1], func(a Action) bool { return a.Type == ActFind })
}

// tellsWithoutAPage says whether a step of the list tells people something and has no page. A step
// inside For each has the page of each item.
func (d Definition) tellsWithoutAPage() bool {
	for i, a := range d.Actions {
		if a.tellsWithoutPage() && !d.hasPageAt(i) {
			return true
		}
	}
	return false
}

// givesPersonToTell says whether a run of this trigger names one person, such as the new owner.
func (t Trigger) givesPersonToTell() bool { return triggerSubjects[t.Kind]&subjectPerson != 0 }

// aboutGroup says whether the trigger is a change of the members of a group.
func (t Trigger) aboutGroup() bool { return strings.HasPrefix(t.Kind, "group.") }

// judgesWithoutPage says whether the conditions of the rule are judged by what the event itself
// says: a rule about a group asks only which group it was.
func (d Definition) judgesWithoutPage() bool {
	return d.Conditions != nil && d.Trigger.aboutGroup() && d.Conditions.asksOnlyTheGroup(0)
}

func (c Condition) asksOnlyTheGroup(depth int) bool {
	switch c.Kind {
	case CondGroupIs:
		return true
	case CondAll, CondAny, CondNot:
		return depth < maxCondDepth && len(c.Items) > 0 &&
			!slices.ContainsFunc(c.Items, func(i Condition) bool { return !i.asksOnlyTheGroup(depth + 1) })
	}
	return false
}

// triggerPartProblems judges the parts that fit only some triggers.
func (d Definition) triggerPartProblems() []Problem {
	return append(d.stepPartProblems(), d.groupProblems()...)
}

// stepPartProblems judges the steps that only some triggers give what they need.
func (d Definition) stepPartProblems() []Problem {
	out := []Problem{}
	fit := func(step int, where, code, message string) {
		out = append(out, Problem{Step: step, Where: where, Kind: kindFit, Code: code, Message: message})
	}
	d.walkSteps(func(s stepAt) {
		a := s.action
		if isMessage(a.Type) && a.To == ToPerson && !d.Trigger.givesPersonToTell() {
			fit(s.index, s.where, "person_needs_person",
				"This trigger names no person. Choose a trigger that does, or another recipient.")
		}
		if a.Type == ActTemplate && a.Mode == ModeTriggerSpace && d.Trigger.Kind != "space.created" {
			fit(s.index, s.where, "space_needs_new_space",
				"Only a new space gives the space of the new page. Choose a space.")
		}
	})
	return out
}

// groupProblems judges where a rule asks which group it is.
func (d Definition) groupProblems() []Problem {
	out := []Problem{}
	fit := func(step int, where string) {
		out = append(out, Problem{Step: step, Where: where, Kind: kindFit, Code: "group_needs_group",
			Message: "Which group it is can be asked only of a change of group members, without other conditions."})
	}
	if d.Conditions != nil && d.Conditions.asksTheGroup() && !d.judgesWithoutPage() {
		fit(stepConditions, whereConditions)
	}
	// The conditions of a For each step are judged on each page, which is no change of a group.
	for i, a := range d.Actions {
		if a.Type == ActForEach && a.When != nil && a.When.asksTheGroup() {
			fit(i, whereInArm(i, whereConditions))
		}
	}
	return out
}

func (c Condition) asksTheGroup() bool {
	asks := false
	c.walk(func(one Condition) { asks = asks || one.Kind == CondGroupIs })
	return asks
}
