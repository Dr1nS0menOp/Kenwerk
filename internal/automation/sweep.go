// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/pages"
)

// A sweep is a For each step whose set is a scope: every page of the rule's space, the pages below
// a page, the pages that meet criteria, or the pages a query finds (spec 121, wave AU13; PLT-172 to
// PLT-174). It runs in batches across jobs, with limits of its own (sweep_run.go).

// SetScope is the kind of a set that is a scope. It is a kind of its own, never a new meaning of
// an old kind, so a node of the previous release reads it as unknown, finds a problem and runs
// nothing, and a stored criteria set keeps its 100 pages (spec 121, D150).
const SetScope = "scope"

// What a scope holds, in Set.Of.
const (
	ScopeSpace    = "space"
	ScopeBelow    = "below"
	ScopeCriteria = "criteria"
	ScopeQuery    = "query"
)

// The limits of a sweep (PLT-173, D3). They replace the 100 pages of a set and the 50 actions of
// a run for the steps of a sweep only.
const (
	sweepBatchPages   = 100
	sweepMaxPages     = 10000
	sweepMaxActions   = 1000
	sweepMaxFailures  = 20
	sweepSlots        = 2
	sweepFirstNamed   = 20
	sweepMaxResumes   = 3
	sweepGroupName    = "automation.sweep"
	reportSweepActive = "sweep_running"
)

// SweepLimits are the numbers of a sweep: the pages of a batch, the pages and the actions of a run,
// and the pages in a row on which a step failed that end it.
type SweepLimits struct {
	Batch, Pages, Actions, Failures int
}

// defaultSweepLimits are the numbers of PLT-173 and D3.
var defaultSweepLimits = SweepLimits{Batch: sweepBatchPages, Pages: sweepMaxPages, Actions: sweepMaxActions, Failures: sweepMaxFailures}

// LimitSweeps sets smaller numbers for a sweep, so a test can reach each limit with a few pages.
// A number that is not positive keeps its default; none can be raised above it.
func (s *Service) LimitSweeps(l SweepLimits) {
	pick := func(want, limit int) int {
		if want <= 0 || want > limit {
			return limit
		}
		return want
	}
	s.sweep = SweepLimits{Batch: pick(l.Batch, sweepBatchPages), Pages: pick(l.Pages, sweepMaxPages),
		Actions: pick(l.Actions, sweepMaxActions), Failures: pick(l.Failures, sweepMaxFailures)}
}

// isScope says whether a set is a scope, which makes its step a sweep.
func (s *Set) isScope() bool { return s != nil && s.Kind == SetScope }

// scopeProblem judges a scope on its own.
func (s *Set) scopeProblem() fault {
	switch s.Of {
	case ScopeSpace:
		return fault{}
	case ScopeBelow:
		if s.PageID == nil {
			return fault{code: "choose_page", message: "Choose the page whose pages below it this step goes through."}
		}
		return fault{}
	case ScopeCriteria:
		return criteriaProblem(s.Criteria)
	case ScopeQuery:
		return Condition{Kind: CondQuery, Language: s.Language, Value: s.Query}.queryProblem()
	}
	return fault{code: "choose_scope", message: "Choose which pages of the space this step goes through."}
}

// sweepStep gives the place of the For each step over a scope, or -1 when the rule sweeps nothing.
// A rule holds at most one (sweepProblems).
func (d Definition) sweepStep() int {
	return slices.IndexFunc(d.Actions, func(a Action) bool { return a.Type == ActForEach && a.Set.isScope() })
}

// sweepProblems judges what a sweep asks of the whole rule (D151, D152): one sweep a rule, because
// a run keeps the place of one, and no Find pages beside it, because the pages a Find pages step
// found are not kept from one batch to the next.
func (d Definition) sweepProblems() []Problem {
	out := []Problem{}
	first := d.sweepStep()
	if first < 0 {
		return out
	}
	for i, a := range d.Actions {
		switch {
		case i > first && a.Type == ActForEach && a.Set.isScope():
			out = append(out, fault{code: "second_sweep", message: "A rule goes through the pages of one scope. Put these steps in the other For each step, or in a rule of their own."}.at(i, whereInArm(i, "set")))
		case a.Type == ActFind:
			out = append(out, fault{code: "find_beside_sweep", message: "Find pages cannot be in a rule that goes through every page of a scope. Put its steps inside the For each step."}.at(i, whereStep(i)))
		}
	}
	return out
}

// inSweep says whether a step runs for every page of a scope, which makes a page step dangerous
// (PLT-177): a step that acts on a page, inside the arm of a For each step over a scope. The guard,
// the check and the screen count it through dangerousSteps.
func (d Definition) inSweep(at stepAt) bool {
	return at.inArm && needsPage(at.action.Type) && d.Actions[at.index].Set.isScope()
}

// sweepMaxRest is the longest a batch put back in the queue rests before it is tried again.
const sweepMaxRest = 5 * time.Minute

// sweepRest is how long a batch put back in the queue rests: as long as it has waited since it was
// queued, at least a second and at most sweepMaxRest. Each rest so adds as much as all before it,
// so the waits double while the machine stays busy.
func sweepRest(waited time.Duration) time.Duration {
	return min(max(waited, time.Second), sweepMaxRest)
}

// pushdownFor is what the listing of the scope answers of the conditions of the arm. The search that
// lists a query scope takes no filter, so each of its pages is judged whole.
func pushdownFor(set *Set, when *Condition, now time.Time) pushdown {
	if set.Of == ScopeQuery {
		return pushdown{}
	}
	return pushed(when, now)
}

// pushdown is what the listing of a sweep can answer of the conditions of its arm: the filter,
// and whether the filter is the whole of them, so no page needs loading to judge them (D153).
type pushdown struct {
	filter pages.SweepFilter
	whole  bool
}

// pushed works out the pushdown of the conditions of an arm. Only the leaves of an all group, at any
// depth of all groups, are pushed, and only of the kinds whose page column holds exactly what
// Condition.holds reads: the space, the page above, a label, the author, the age and a group of the
// author. A title or a status is compared in Go with case rules PostgreSQL does not share, and any,
// not and the kinds of wave AU6 are judged page by page; a tree that holds any of them is still
// judged whole on each page the filter lets through, so the filter only leaves out pages that could
// never hold.
func pushed(when *Condition, now time.Time) pushdown {
	if when == nil {
		return pushdown{whole: true}
	}
	p := pushdown{whole: true}
	p.add(*when, now)
	return p
}

func (p *pushdown) add(c Condition, now time.Time) {
	f := &p.filter
	switch c.Kind {
	case CondAll:
		for _, item := range c.Items {
			p.add(item, now)
		}
	case CondSpace:
		f.Spaces = p.addID(f.Spaces, c.Value, asWritten)
	case CondBelow:
		f.Below = p.addID(f.Below, c.Value, asParsed)
	case CondAuthor:
		f.Authors = p.addID(f.Authors, c.Value, asWritten)
	case CondInGroup:
		f.Groups = p.addID(f.Groups, c.Value, asParsed)
	case CondLabel:
		f.Labels = append(f.Labels, strings.ToLower(strings.TrimSpace(c.Value)))
	case CondOlder:
		addOlderThan(f, now.Add(-time.Duration(c.Days)*24*time.Hour))
	default:
		p.whole = false
	}
}

// addOlderThan keeps the moment before which a page must have been made. holds asks for more time
// than the days since the page was made, so of two such conditions the earlier moment counts.
func addOlderThan(f *pages.SweepFilter, before time.Time) {
	if f.CreatedBefore == nil || before.Before(*f.CreatedBefore) {
		f.CreatedBefore = &before
	}
}

// idReading says how holds reads the id of a condition: in_space and created_by compare its text
// with the id as Go writes it, below_page and member_of parse it.
type idReading int

const (
	asWritten idReading = iota + 1
	asParsed
)

// addID adds the id a condition names. A value that holds would never match can never hold, so the
// all group holds for no page.
func (p *pushdown) addID(list []uuid.UUID, value string, reading idReading) []uuid.UUID {
	id, err := uuid.Parse(value)
	if err != nil || (reading == asWritten && id.String() != value) {
		p.filter.Never = true
		return list
	}
	return append(list, id)
}
