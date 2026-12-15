// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/tasks"
)

// Running a For each step (spec 121, wave AU4). Its set lists only pages the caller of the run
// may see: the rule's account, or whoever tests a rule they do not hold (spec 092 D4). Each step
// inside goes through the method a person uses, with that caller, so a set never lends a right.

// forEach goes through the pages of a set, once, at the step's place: it judges the arm's
// conditions on each page as the caller sees it, and does the arm's steps on each page that
// meets them. The actions of every round count against the 50 of a run (PLT-072).
func (s *Service) forEach(ctx context.Context, r *run, index int, a Action) error {
	items, err := s.setItems(ctx, r, a.Set)
	if err != nil {
		return err
	}
	key := strconv.Itoa(index)
	r.note(Step{Key: key, Action: ActForEach, State: stepDone, Note: strconv.Itoa(len(items)) + " found"})
	for _, page := range items {
		// Stop once, rather than note a skipped step for every page that is left.
		if r.actions >= maxActions {
			r.note(Step{Key: key + ".limit", Action: ActForEach, State: stepSkipped, Note: "limit_of_actions"})
			break
		}
		holds, unjudged, err := s.itemHolds(ctx, r, a.When, page)
		if err != nil {
			return err
		}
		if unjudged != "" {
			// Once, with the first reason, rather than a line for every page.
			r.noteOnce(Step{Key: key + ".unjudged", Action: ActForEach, State: stepSkipped, Note: unjudged})
		}
		if !holds {
			continue
		}
		for j, inner := range a.Steps {
			if err := s.armStep(ctx, r, armKey(index, j, page), inner, page); err != nil {
				return err
			}
		}
	}
	return s.saveSteps(ctx, r)
}

// armKey names a step inside an arm for one page, so a run tried again after a crash finds the
// steps it did and does none of them twice.
func armKey(index, inner int, page uuid.UUID) string {
	return strconv.Itoa(index) + "." + strconv.Itoa(inner) + ":" + page.String()
}

// itemHolds judges the conditions of an arm on one page, loaded as the caller of the run sees
// it. A page it no longer sees, or that went since the listing, does not hold: a condition that
// cannot be judged does not hold (spec 092 D5).
//
// The second answer is the reason the conditions could not be judged for this page, such as a
// value that is no number: the page is then passed over, like one that is not seen, and the run
// says so once (spec 121, D41).
func (s *Service) itemHolds(ctx context.Context, r *run, when *Condition, page uuid.UUID) (held bool, unjudged string, err error) {
	if when == nil {
		return true, "", nil
	}
	// The set chose the page, so any kind of page counts, whatever the trigger was.
	f, reason, err := s.loadFacts(ctx, r, page, when, func(string) bool { return true })
	if err != nil || reason != "" {
		return false, "", err
	}
	held, unjudged = when.holds(f, s.now())
	return held, unjudged, nil
}

// armStep does one step of an arm on one page. A refusal is that page's alone (spec 121, D31):
// the step is noted as skipped and the run goes on; any other failure fails the run.
func (s *Service) armStep(ctx context.Context, r *run, key string, a Action, page uuid.UUID) error {
	// A step done before a crash still counts against the limit of the run.
	r.actions++
	if r.finished(key) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err // the worker stops between steps
	}
	if r.interruptedEarlier(key) {
		return s.saveSteps(ctx, r)
	}
	if r.actions > maxActions {
		r.note(Step{Key: key, Action: a.Type, State: stepSkipped, Note: "limit_of_actions", PageID: &page})
		return s.saveSteps(ctx, r)
	}
	if err := s.begin(ctx, r, key, a, &page); err != nil {
		return err
	}
	st, err := s.doStep(ctx, r, key, a, &page)
	if note := refusal(err); note != "" {
		st.State, st.Note, err = stepSkipped, note, nil
	}
	r.record(st)
	if saveErr := s.saveOutcome(ctx, r); saveErr != nil {
		return saveErr
	}
	return err
}

// refusal names a failure that refuses one page to the caller of the run, or nothing.
func refusal(err error) string {
	e, ok := apperr.As(err)
	switch {
	case !ok:
		return ""
	case e.Kind == apperr.KindForbidden:
		return "account_may_not"
	case e.Kind == apperr.KindNotFound:
		return "not_visible"
	}
	return ""
}

// setItems lists the pages of a set, as the caller of the run sees them, in the rule's space or in
// the chosen spaces of a rule of the instance, at most 100 (PLT-072). The owner of each table
// lists it: pages through the pages module, pages with tasks through the tasks module.
func (s *Service) setItems(ctx context.Context, r *run, set *Set) ([]uuid.UUID, error) {
	if set == nil {
		// A rule without a set has a problem and never runs; nothing to list.
		return []uuid.UUID{}, nil
	}
	spaces := spacesOf(r.rule.Definition)
	if set.Kind == SetWithTasks {
		return s.Tasks.PagesWithOpenTasks(ctx, r.caller, tasks.PagesQuery{SpaceID: r.rule.SpaceID, Spaces: spaces,
			Overdue: set.Overdue, Kinds: pages.TreeKinds(), Limit: maxLookupPages})
	}
	q := pages.RuleQuery{SpaceID: r.rule.SpaceID, Spaces: spaces, Limit: maxLookupPages}
	switch set.Kind {
	case SetInactive:
		q.InactiveMonths, q.WithParents = set.Months, set.WithParents
	case SetOwnerDisabled:
		q.OwnerDisabled = true
	case SetRelated:
		if r.context.PageID == nil {
			return []uuid.UUID{}, nil
		}
		q.Related, q.RelatedTo = set.Related, r.context.PageID
	case SetCriteria:
		criteriaQuery(&q, set.Criteria)
	default:
		return []uuid.UUID{}, nil
	}
	return s.Pages.PagesForRule(ctx, r.caller, q)
}

// criteriaQuery puts the rows of criteria into the query, each in the field of its filter on the
// Content screen, so a set and that screen find the same pages (PLT-073).
func criteriaQuery(q *pages.RuleQuery, rows []Criterion) {
	for _, row := range rows {
		switch row.Kind {
		case CritAuthors:
			q.Authors = row.People
		case CritOwners:
			q.Owners = row.People
		case CritOwnerDisabled:
			q.OwnerDisabled = true
		case CritStatus:
			q.Stage = strings.TrimSpace(row.Value)
		case CritLabel:
			q.Label = strings.ToLower(strings.TrimSpace(row.Value))
		case CritInactive:
			q.InactiveMonths, q.WithParents = row.Months, row.WithParents
		case CritChanged:
			q.ChangedFrom, q.ChangedUntil, _ = row.days()
		case CritCreated:
			q.CreatedFrom, q.CreatedUntil, _ = row.days()
		}
	}
}
