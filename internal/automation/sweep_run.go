// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/search"
)

// Running a sweep (spec 121, PLT-173). A run of a rule with a scope hands its work to jobs of the
// kind JobSweep, one after another: the steps before the For each step, then one batch of at most
// 100 pages a job, then the steps after it. Each job owns the run while its id is the one the run
// names (sweepState.Job), and hands it on by naming the next job in the same transaction that
// queues it, so a late or second copy of a job finds itself no longer named and does nothing. A
// worker that stops halfway leaves its job failed; ResumeSweeps names a new job, which goes on from
// the last place stored. Every step done is stored before the next, under the key of its page, so
// nothing is done twice.

// JobSweep is the job kind of one part of a sweep. A node of the previous release has no handler
// for it, so it never claims one (jobs.Service only claims the kinds it has).
const JobSweep = "automation.sweep"

// The phases of a sweep.
const (
	phaseBefore = "before"
	phaseSweep  = "sweep"
	phaseAfter  = "after"
)

// Why a sweep stopped before the end of its scope. The two limits leave the run done: the next run
// goes on where it stopped. The rest end the run where it is.
const (
	stopPages       = "limit_of_pages"
	stopActions     = "limit_of_actions"
	stopFailures    = "failures_in_a_row"
	stopNotWorking  = "sweep_stopped_working"
	stopRuleOff     = "rule_off"
	stopRuleChanged = "rule_changed"
)

// sweepState is the place of a sweep, kept in automation_runs.sweep: its phase, where it began and
// where it is, its counts, the job that owns it, and the lines of the batch in hand.
type sweepState struct {
	Phase string `json:"phase"`
	// Step is the place of the For each step over the scope.
	Step int `json:"step"`
	// Hash names the rule as the sweep began: its steps and who holds it. A batch that finds
	// another stops, because the keys of the steps it stored are places in that definition.
	Hash string `json:"hash"`
	// Start is the page after which the sweep began (nil: the first page), and After the last page
	// it finished. Past the end of the scope, a sweep that began after a page goes round to the
	// first page and on to Start (Wrapped).
	Start   *uuid.UUID `json:"start,omitempty"`
	After   *uuid.UUID `json:"after,omitempty"`
	Wrapped bool       `json:"wrapped,omitempty"`
	Looked  int        `json:"looked"`
	Acted   int        `json:"acted"`
	// FailedInARow counts the pages in a row on which a step failed.
	FailedInARow int `json:"failed_in_a_row"`
	// Outside counts the actions of the steps before the For each step, against the 50 of a run.
	Outside int       `json:"outside"`
	Job     uuid.UUID `json:"job"`
	// Resumes counts every new job ResumeSweeps named; ResumesInARow only those since the sweep last
	// handed a part on, which is what ends a sweep that never gets further.
	Resumes       int    `json:"resumes"`
	ResumesInARow int    `json:"resumes_in_a_row,omitempty"`
	Stopped       string `json:"stopped,omitempty"`
	// Noted says the run's log holds the note of a condition that could not be judged, which it
	// holds once however many batches meet it.
	Noted bool `json:"noted,omitempty"`
	// Lines are the steps of the batch in hand, moved to the run's steps when the batch ends, so a
	// step stored costs one small write rather than a rewrite of every line of the run.
	Lines []Step `json:"lines"`
}

// errHandedOff says the run went on in a job of a sweep, so Execute leaves it as it is.
var errHandedOff = errors.New("automation: run handed to a sweep")

// errNotOwner says another job owns the sweep now: this one stops and changes nothing more.
var errNotOwner = errors.New("automation: sweep owned by another job")

// startSweep hands a run of a rule with a scope to its first job, unless the rule has a sweep going
// on: then the run is skipped (PLT-173). The check and the hand-off are one transaction under the
// lock of the rule's row, so two runs that start together on two nodes never both sweep.
func (s *Service) startSweep(ctx context.Context, r *run) (string, error) {
	hash, err := guardHash(r.rule.Definition, r.rule.OwnerID, r.rule.AccountID)
	if err != nil {
		return "", err
	}
	busy := false
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var after *uuid.UUID
		if err := tx.QueryRow(ctx, "SELECT sweep_after FROM automation_rules WHERE id = $1 FOR UPDATE", r.rule.ID).Scan(&after); err != nil {
			return err
		}
		// A run started again after it was handed on, by a worker that stopped before it said so,
		// is a job of its sweep already.
		var handed bool
		if err := tx.QueryRow(ctx, "SELECT sweep IS NOT NULL FROM automation_runs WHERE id = $1", r.id).Scan(&handed); err != nil || handed {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE rule_id = $1 AND id <> $2
			AND sweep IS NOT NULL AND state IN ('queued', 'running'))`, r.rule.ID, r.id).Scan(&busy); err != nil || busy {
			return err
		}
		job, err := s.Jobs.Enqueue(ctx, tx, JobSweep, map[string]any{"run_id": r.id}, r.rule.AccountID)
		if err != nil {
			return err
		}
		st := sweepState{Phase: phaseBefore, Step: r.rule.Definition.sweepStep(), Hash: hash, Start: after, After: after, Job: job, Lines: []Step{}}
		_, err = tx.Exec(ctx, "UPDATE automation_runs SET sweep = $2 WHERE id = $1", r.id, mustJSON(st))
		return err
	})
	if err != nil {
		return "", err
	}
	if busy {
		return reportSweepActive, nil
	}
	return "", errHandedOff
}

func mustJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("automation: marshal %T: %v", v, err)) // the state holds ids, numbers and strings, which always marshal
	}
	return raw
}

// sweepJob does one part of a sweep: the steps before it, one batch, or the steps after it.
func (s *Service) sweepJob(ctx context.Context, j jobs.Job) (any, error) {
	var in struct {
		RunID uuid.UUID `json:"run_id"`
	}
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return nil, fmt.Errorf("automation: read job: %v", err)
	}
	r, st, err := s.loadSweep(ctx, in.RunID, j.ID)
	if r == nil || err != nil {
		// The run is gone with its rule, has ended, or belongs to another job: nothing to do.
		return nil, err
	}
	if reason, err := s.sweepMayGoOn(ctx, r, st); err != nil || reason != "" {
		if err != nil {
			return nil, err
		}
		return nil, s.endSweep(ctx, r, st, endOfSweep{state: "done", report: reason})
	}
	err = s.sweepPart(ctx, r, st)
	switch {
	case errors.Is(err, errNotOwner):
		return nil, nil
	case errors.Is(err, jobs.ErrNotYet):
		// Busy or shutting down: the same job goes back to the queue and rests longer each time.
		return nil, jobs.NotYetFor(sweepRest(s.now().Sub(j.CreatedAt)))
	}
	return nil, err
}

// sweepPart does the part of the sweep its phase says, and hands the run on.
func (s *Service) sweepPart(ctx context.Context, r *run, st *sweepState) error {
	switch st.Phase {
	case phaseBefore:
		if err := s.runStepsBetween(ctx, r, 0, st.Step); err != nil {
			return s.failOrRetry(ctx, r, st, err)
		}
		st.Outside, st.Phase = r.actions, phaseSweep
		return s.handOn(ctx, r, st, nil)
	case phaseSweep:
		ended, err := s.sweepBatch(ctx, r, st, s.keepLine(ctx, r, st))
		var unjudged scopeUnjudged
		if errors.As(err, &unjudged) {
			return s.endSweep(ctx, r, st, endOfSweep{state: "failed", report: unjudged.reason})
		}
		if err != nil {
			return s.failOrRetry(ctx, r, st, err)
		}
		if st.Stopped == stopFailures {
			return s.endSweep(ctx, r, st, endOfSweep{state: "failed", report: stopFailures})
		}
		if !ended {
			return s.handOn(ctx, r, st, nil)
		}
		st.Phase = phaseAfter
		return s.handOn(ctx, r, st, &sweepEnd{after: st.cursorForNextRun()})
	case phaseAfter:
		r.actions = st.Outside
		if err := s.runStepsBetween(ctx, r, st.Step+1, len(r.rule.Definition.Actions)); err != nil {
			return s.failOrRetry(ctx, r, st, err)
		}
		return s.endSweep(ctx, r, st, endOfSweep{state: "done", report: st.Stopped})
	}
	return fmt.Errorf("automation: sweep in phase %q", st.Phase)
}

// cursorForNextRun is where the next run of the rule begins: after the last page this one looked at
// when it stopped at a limit, or at the first page when it went through the whole scope.
func (st *sweepState) cursorForNextRun() *uuid.UUID {
	if st.Stopped == "" {
		return nil
	}
	return st.After
}

// failOrRetry ends the run as failed for a failure of the rule, as a run outside a sweep ends. A
// machine that is busy, or a worker that shuts down, puts the job back in the queue, to go on from
// the place stored. Another failure of the machine (the database) fails the job, and ResumeSweeps
// goes on from the place last stored.
func (s *Service) failOrRetry(ctx context.Context, r *run, st *sweepState, err error) error {
	if errors.Is(err, errNotOwner) || errors.Is(err, jobs.ErrNotYet) {
		return err
	}
	if ctx.Err() != nil {
		return jobs.ErrNotYet
	}
	e, ok := apperr.As(err)
	switch {
	case !ok:
		return err
	case e.Kind == apperr.KindBusy:
		return jobs.ErrNotYet
	}
	return s.endSweep(ctx, r, st, endOfSweep{state: "failed", report: e.Code})
}

// loadSweep reads the run of a sweep for the job that owns it. A run that is gone, has ended, or is
// owned by another job gives no run.
func (s *Service) loadSweep(ctx context.Context, runID, job uuid.UUID) (*run, *sweepState, error) {
	var raw []byte
	var state string
	err := s.Pool.QueryRow(ctx, "SELECT state, sweep FROM automation_runs WHERE id = $1", runID).Scan(&state, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil || state != "running" || raw == nil {
		return nil, nil, err
	}
	st := &sweepState{}
	if err := json.Unmarshal(raw, st); err != nil {
		return nil, nil, err
	}
	if st.Job != job {
		return nil, nil, nil
	}
	r, _, err := s.loadRun(ctx, runID)
	if apperr.IsNotFound(err) || errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	r.caller = r.callerFor()
	return r, st, nil
}

// sweepMayGoOn reads the rule again before each part, as every run does, and says why the sweep
// stops: the rule went off or paused (a take-over switches it off too), its steps or who holds it
// changed, automation went off, or the account was disabled. Empty means go on.
func (s *Service) sweepMayGoOn(ctx context.Context, r *run, st *sweepState) (string, error) {
	if stop, err := ruleAsSwept(r, st); stop != "" || err != nil {
		return stop, err
	}
	return s.runMayGoOn(ctx, r)
}

// ruleAsSwept says whether the rule is still on and still the rule the sweep began with: the same
// steps, holder and account. Empty means it is.
func ruleAsSwept(r *run, st *sweepState) (string, error) {
	if !r.rule.Enabled || r.rule.PausedAt != nil {
		return stopRuleOff, nil
	}
	hash, err := guardHash(r.rule.Definition, r.rule.OwnerID, r.rule.AccountID)
	if err != nil {
		return "", err
	}
	if hash != st.Hash {
		return stopRuleChanged, nil
	}
	return "", nil
}

// runMayGoOn says why the rule may not run now, as any run checks: automation went off, the rule
// has problems, or its account was disabled. Empty means it may.
func (s *Service) runMayGoOn(ctx context.Context, r *run) (string, error) {
	allowed, err := s.spaceAllowsRules(ctx, s.Pool, r.context)
	if err != nil || !allowed {
		return "automation_off", err
	}
	checked, err := s.withProblems(ctx, r.rule)
	if err != nil {
		return "", err
	}
	if len(checked.Problems) > 0 {
		return "rule_has_problems", nil
	}
	active, err := s.accountActive(ctx, r.rule)
	if err != nil {
		return "", err
	}
	if !active {
		return "account_disabled", s.stopForDisabledOwner(ctx, r.rule)
	}
	return "", nil
}

// runStepsBetween does the steps of the rule from one place up to another, outside the sweep.
func (s *Service) runStepsBetween(ctx context.Context, r *run, from, to int) error {
	for i := from; i < to; i++ {
		a := r.rule.Definition.Actions[i]
		if a.Type == ActForEach {
			if err := s.forEach(ctx, r, i, a); err != nil {
				return err
			}
			continue
		}
		if err := s.oneStep(ctx, r, i, a, r.context.PageID); err != nil {
			return err
		}
	}
	return nil
}

// sweepBatch goes through one batch of the scope from the place of st, and moves the place on. It
// says whether the sweep has ended: the scope is done, or a limit was reached (st.Stopped). keep
// stores each line of a step, or counts it in a dry run.
func (s *Service) sweepBatch(ctx context.Context, r *run, st *sweepState, keep func(Step) error) (bool, error) {
	a := r.rule.Definition.Actions[st.Step]
	pd := pushdownFor(a.Set, a.When, s.now())
	list, err := s.sweepPages(ctx, r, a.Set, st, pd.filter)
	if err != nil {
		return false, err
	}
	lines := sweepLines{stored: st.storedKeys(), keep: keep}
	for _, page := range list {
		if stop := st.limitBefore(len(a.Steps), s.sweep); stop != "" {
			st.Stopped = stop
			return true, nil
		}
		failed, err := s.sweepPage(ctx, r, sweepRound{st: st, step: a, page: page, pd: pd, lines: lines})
		if err != nil {
			return false, err
		}
		// The page counts once it is done, with the place: the lines stored halfway through it
		// carry the count before it, so a batch that goes on with the page counts it once.
		st.Looked, st.After = st.Looked+1, &page
		if failed {
			st.FailedInARow++
		}
		if st.FailedInARow >= s.sweep.Failures {
			st.Stopped = stopFailures
			return true, nil
		}
	}
	return st.endOfBatch(len(list) == s.sweep.Batch), nil
}

// storedKeys are the keys of the lines the batch already stored, with the state of each, which a
// batch that starts again passes over as they ended.
func (st *sweepState) storedKeys() map[string]string {
	stored := map[string]string{}
	for _, line := range st.Lines {
		stored[line.Key] = line.State
	}
	return stored
}

// limitBefore says which limit the next page would pass: the pages, or the actions its steps take.
// Empty means the page may be looked at.
func (st *sweepState) limitBefore(steps int, limits SweepLimits) string {
	switch {
	case st.Looked >= limits.Pages:
		return stopPages
	case st.Acted+steps > limits.Actions:
		return stopActions
	}
	return ""
}

// endOfBatch says whether the sweep ended with a batch that was not full. A sweep that began after a
// page goes round to the first one instead.
func (st *sweepState) endOfBatch(full bool) bool {
	if full {
		return false
	}
	if !st.Wrapped && st.Start != nil {
		st.Wrapped, st.After = true, nil
		return false
	}
	return true
}

// sweepLines are the lines a batch already stored, and how to store another.
type sweepLines struct {
	stored map[string]string
	keep   func(Step) error
}

// sweepRound is one page of a batch: the state of the sweep, its For each step, the page, what the
// listing answered of the conditions, and the lines stored.
type sweepRound struct {
	st    *sweepState
	step  Action
	page  uuid.UUID
	pd    pushdown
	lines sweepLines
}

// sweepPage judges the conditions of the arm on one page and does its steps there. It says whether
// a step failed on the page. A refusal is the page's alone, as in any For each step; a failure of
// another kind of the rule fails the step for this page and the sweep goes on, up to 20 pages in a
// row (D3). A failure of the machine ends the batch, to be tried again from the place stored.
func (s *Service) sweepPage(ctx context.Context, r *run, p sweepRound) (bool, error) {
	holds, err := s.sweepPageHolds(ctx, r, p)
	if err != nil || !holds {
		return false, err
	}
	for j := range p.step.Steps {
		failed, err := s.sweepStep(ctx, r, p, j)
		if err != nil || failed {
			return failed, err
		}
	}
	p.st.FailedInARow = 0
	return false, nil
}

// sweepPageHolds judges the conditions of the arm on the page, unless the listing answered them all.
// A condition that cannot be judged is noted once in the log of the run.
func (s *Service) sweepPageHolds(ctx context.Context, r *run, p sweepRound) (bool, error) {
	if p.pd.whole {
		return true, nil
	}
	holds, unjudged, err := s.itemHolds(ctx, r, p.step.When, p.page)
	if err != nil || unjudged == "" || p.st.Noted {
		return holds, err
	}
	p.st.Noted = true
	return holds, p.lines.keep(Step{Key: armKeyNote(p.st.Step, "unjudged"), Action: ActForEach, State: stepSkipped, Note: unjudged})
}

// sweepStep does one step of the arm on the page, unless a batch before it already stored its line,
// and stores the line. It says whether the step failed for a reason of the rule or the page; a step
// stored as failed failed, so the steps after it stay off the page.
func (s *Service) sweepStep(ctx context.Context, r *run, p sweepRound, j int) (bool, error) {
	key := armKey(p.st.Step, j, p.page)
	if state, stored := p.lines.stored[key]; stored {
		return state == stepFailed, nil
	}
	p.st.Acted++
	page := p.page
	line, err := s.doStep(ctx, r, key, p.step.Steps[j], &page)
	failed := false
	switch note := refusal(err); {
	case note != "":
		line.State, line.Note, err = stepSkipped, note, nil
	case err != nil && isRuleFailure(err):
		failed, err = true, nil
	case err != nil:
		p.st.Acted--
		return false, err
	}
	p.lines.stored[key] = line.State
	if err := p.lines.keep(line); err != nil {
		return false, err
	}
	return failed, nil
}

// isRuleFailure says whether a step failed for a reason of the rule or the page, such as a conflict,
// rather than of the machine. Being busy is the machine's: failOrRetry puts the batch back in the
// queue, to try again from the place stored.
func isRuleFailure(err error) bool {
	e, ok := apperr.As(err)
	return ok && e.Kind != apperr.KindBusy
}

// armKeyNote names a note the For each step at index puts once in the log.
func armKeyNote(index int, note string) string { return whereKey(index) + "." + note }

func whereKey(index int) string { return strconv.Itoa(index) }

// keepLine stores a line of a step in the run, before the next step, as long as this job owns the
// run, with the counts and the place as they are.
func (s *Service) keepLine(ctx context.Context, r *run, st *sweepState) func(Step) error {
	return func(line Step) error {
		st.Lines = append(st.Lines, line)
		tag, err := s.Pool.Exec(ctx, `UPDATE automation_runs SET sweep = $2 WHERE id = $1 AND state = 'running' AND sweep->>'job' = $3`,
			r.id, mustJSON(st), st.Job.String())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotOwner
		}
		return nil
	}
}

// sweepPages lists the next batch of the scope as the caller of the run sees it, in the rule's space
// or the chosen spaces of a rule of the instance, by page id from the place of the sweep.
func (s *Service) sweepPages(ctx context.Context, r *run, set *Set, st *sweepState, filter pages.SweepFilter) ([]uuid.UUID, error) {
	var upto *uuid.UUID
	if st.Wrapped {
		upto = st.Start
	}
	spaces := spacesOf(r.rule.Definition)
	if set.Of == ScopeQuery {
		mayName, err := s.mayNamePeople(ctx, r)
		if err != nil {
			return nil, err
		}
		list, err := s.Search.SweepBatch(ctx, r.caller.UserID, search.SweepQuery{Text: set.Query, MayNamePeople: mayName,
			SpaceID: r.rule.SpaceID, Spaces: spaces, Kinds: pages.TreeKinds(), After: st.After, Upto: upto, Limit: s.sweep.Batch})
		var syntax *search.SyntaxError
		switch e, busy := apperr.As(err); {
		case busy && e.Kind == apperr.KindBusy:
			return nil, jobs.ErrNotYet
		case errors.As(err, &syntax):
			return nil, scopeUnjudged{reason: reasonQueryNotClear}
		case errors.Is(err, search.ErrCannotNamePeople):
			// The account may not look at profiles: an author: it could not name must not widen the
			// scope, as it would in the search box, so the sweep does not go on at all.
			return nil, scopeUnjudged{reason: reasonAuthorNotAllowed}
		}
		return list, err
	}
	q := pages.RuleQuery{SpaceID: r.rule.SpaceID, Spaces: spaces, Limit: s.sweep.Batch}
	switch set.Of {
	case ScopeBelow:
		q.Related, q.RelatedTo = pages.RelatedBelow, set.PageID
	case ScopeCriteria:
		criteriaQuery(&q, set.Criteria)
	}
	return s.Pages.SweepBatch(ctx, r.caller, pages.SweepQuery{RuleQuery: q, After: st.After, Upto: upto, Filter: filter})
}

// scopeUnjudged says that the scope of a sweep cannot be listed for a reason of the rule, such as
// a query the account may not run: trying again would not help, so the sweep ends with the reason.
type scopeUnjudged struct {
	reason string
}

func (e scopeUnjudged) Error() string { return "automation: the scope cannot be listed: " + e.reason }

// handOn stores the place of the sweep and queues the job of its next part, in one transaction,
// only while this job owns the run: the lines of the batch move to the run's steps, and the next
// job becomes the owner. At the end of the scope it also keeps, on the rule, where the next run
// begins, and says in the audit log when a limit stopped it.
func (s *Service) handOn(ctx context.Context, r *run, st *sweepState, end *sweepEnd) error {
	owner := st.Job
	lines := st.Lines
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		job, err := s.Jobs.Enqueue(ctx, tx, JobSweep, map[string]any{"run_id": r.id}, r.rule.AccountID)
		if err != nil {
			return err
		}
		// A part handed on is a sweep that gets further, so the resumes before it no longer count
		// towards ending it.
		st.Job, st.Lines, st.ResumesInARow = job, []Step{}, 0
		tag, err := tx.Exec(ctx, `UPDATE automation_runs SET sweep = $2, steps = steps || $4::jsonb
			WHERE id = $1 AND state = 'running' AND sweep->>'job' = $3`, r.id, mustJSON(st), owner.String(), stepsJSON(lines))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotOwner
		}
		if end == nil {
			return nil
		}
		return s.recordEndOfScope(ctx, tx, r, st, end.after)
	})
}

// sweepEnd is what the end of the scope keeps on the rule: where its next run begins.
type sweepEnd struct {
	after *uuid.UUID
}

// recordEndOfScope keeps where the next run begins, and writes rule.sweep_stopped when a limit or
// the failures stopped the sweep (spec 121, "Permissions and audit").
func (s *Service) recordEndOfScope(ctx context.Context, tx pgx.Tx, r *run, st *sweepState, after *uuid.UUID) error {
	if _, err := tx.Exec(ctx, "UPDATE automation_rules SET sweep_after = $2 WHERE id = $1", r.rule.ID, after); err != nil {
		return err
	}
	switch st.Stopped {
	case stopPages, stopActions, stopFailures, stopNotWorking:
		return s.recordSystem(ctx, tx, "rule.sweep_stopped", r.rule, map[string]any{"reason": st.Stopped, "pages_looked_at": st.Looked, "actions": st.Acted})
	}
	return nil
}

// endOfSweep is how a run of a sweep ends: its state and its report.
type endOfSweep struct {
	state, report string
}

// endSweep ends the run of a sweep, while this job owns it: the lines of the batch join its steps,
// and the place of a sweep stopped before the end of its scope stays on the rule for the next run.
// A failed run tells the owner as any failed run does.
func (s *Service) endSweep(ctx context.Context, r *run, st *sweepState, end endOfSweep) error {
	owner := st.Job
	lines := st.Lines
	if st.Stopped == "" && end.report != "" {
		st.Stopped = end.report
	}
	st.Lines = []Step{}
	// The words of a body leave the run with its end (spec 121, D174), as in finish and fail.
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE automation_runs SET state = $3, report = $4, sweep = $5, steps = steps || $6::jsonb, finished_at = now(),
			context = context - 'hook'
			WHERE id = $1 AND state = 'running' AND sweep->>'job' = $2`, r.id, owner.String(), end.state, end.report, mustJSON(st), stepsJSON(lines))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotOwner
		}
		if st.Phase != phaseAfter {
			// The scope was not done: the next run goes on from here.
			if err := s.recordEndOfScope(ctx, tx, r, st, st.After); err != nil {
				return err
			}
		}
		if end.state != "failed" {
			return nil
		}
		return s.tellSweepFailed(ctx, tx, r)
	})
	if errors.Is(err, errNotOwner) {
		return nil
	}
	return err
}

// tellSweepFailed tells the owner that the run of a sweep failed, as the failure notice of the rule
// says.
func (s *Service) tellSweepFailed(ctx context.Context, tx pgx.Tx, r *run) error {
	tell, err := s.mustTellFailure(ctx, tx, r)
	if err != nil || !tell {
		return err
	}
	return s.tellOwner(ctx, tx, r.rule, "failed", r.context.PageID)
}

// ResumeSweeps goes on with each sweep whose job stopped without handing the run on: a worker that
// crashed, shut down or ran out of time leaves its job failed, and the run would wait for ever,
// keeping its rule from sweeping again. A new job takes the run over from the place last stored. A
// sweep that stopped this way more than three times ends as failed, so a batch that brings its
// worker down every time cannot go round for ever. Each sweep is its own: one that cannot be read or
// taken over is reported with the others, and the others go on.
func (s *Service) ResumeSweeps(ctx context.Context) error {
	list, failures, err := s.goingSweeps(ctx)
	if err != nil {
		return err
	}
	owners := make([]uuid.UUID, 0, len(list))
	for _, g := range list {
		owners = append(owners, g.st.Job)
	}
	statuses, err := s.Jobs.Statuses(ctx, owners)
	if err != nil {
		return err
	}
	for _, g := range list {
		switch statuses[g.st.Job] {
		case jobs.StatusQueued, jobs.StatusRunning:
			continue
		}
		if err := s.resumeSweep(ctx, g.id, g.st); err != nil {
			failures = append(failures, fmt.Errorf("automation: resume the sweep of run %s: %w", g.id, err))
		}
	}
	return errors.Join(failures...)
}

// goingSweep is a run of a sweep that is going on, with its place as stored.
type goingSweep struct {
	id uuid.UUID
	st sweepState
}

// goingSweeps reads the runs of the sweeps that are going on. A run whose place cannot be read is
// left out and said in failures, so it keeps no other sweep from going on.
func (s *Service) goingSweeps(ctx context.Context) ([]goingSweep, []error, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, sweep FROM automation_runs WHERE sweep IS NOT NULL AND state IN ('queued', 'running')`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var list []goingSweep
	var failures []error
	for rows.Next() {
		var g goingSweep
		var raw []byte
		if err := rows.Scan(&g.id, &raw); err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(raw, &g.st); err != nil {
			failures = append(failures, fmt.Errorf("automation: read the sweep of run %s: %v", g.id, err))
			continue
		}
		list = append(list, g)
	}
	return list, failures, rows.Err()
}

// resumeSweep names a new job as the owner of a sweep whose job stopped, or ends the sweep when it
// stopped too often without getting further.
func (s *Service) resumeSweep(ctx context.Context, runID uuid.UUID, st sweepState) error {
	if st.ResumesInARow >= sweepMaxResumes {
		return s.endStoppedSweep(ctx, runID, st.Job)
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var account uuid.UUID
		err := tx.QueryRow(ctx, "SELECT r.account_id FROM automation_runs x JOIN automation_rules r ON r.id = x.rule_id WHERE x.id = $1", runID).Scan(&account)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		job, err := s.Jobs.Enqueue(ctx, tx, JobSweep, map[string]any{"run_id": runID}, account)
		if err != nil {
			return err
		}
		// Only the owner and the counts change: the place and the lines stay as the run holds them
		// now, also what the stopped job stored after the run was read.
		tag, err := tx.Exec(ctx, `UPDATE automation_runs SET sweep = sweep || jsonb_build_object('job', $2::text,
				'resumes', COALESCE((sweep->>'resumes')::int, 0) + 1, 'resumes_in_a_row', COALESCE((sweep->>'resumes_in_a_row')::int, 0) + 1)
			WHERE id = $1 AND state IN ('queued', 'running') AND sweep->>'job' = $3`, runID, job.String(), st.Job.String())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			// The run moved on meanwhile: the job queued above goes back with the transaction.
			return errNotOwner
		}
		return nil
	})
	if errors.Is(err, errNotOwner) {
		return nil
	}
	return err
}

// endStoppedSweep ends as failed a sweep whose jobs kept stopping, from its place as the run holds
// it now, as long as the stopped job still owns it.
func (s *Service) endStoppedSweep(ctx context.Context, runID, owner uuid.UUID) error {
	r, st, err := s.loadSweep(ctx, runID, owner)
	if r == nil || err != nil {
		return err
	}
	st.Stopped = stopNotWorking
	return s.endSweep(ctx, r, st, endOfSweep{state: "failed", report: stopNotWorking})
}
