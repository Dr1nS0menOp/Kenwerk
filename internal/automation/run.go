// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/notify"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Step is one line of a run. It holds ids and codes: what a page is called is looked
// up for whoever reads it, so the log never tells someone a title they may not see.
type Step struct {
	Key    string     `json:"key"`
	Action string     `json:"action"`
	State  string     `json:"state"`
	Note   string     `json:"note,omitempty"`
	PageID *uuid.UUID `json:"page_id,omitempty"`
	// TookMs is how long the step took, for the run log (PLT-118). A step stored before this field
	// existed has none, so the log shows no time for it rather than a false one.
	TookMs *int64 `json:"took_ms,omitempty"`
}

// since is the time from a start to now, as a step stores it.
func (s *Service) since(start time.Time) *int64 {
	took := s.now().Sub(start).Milliseconds()
	return &took
}

// The states of a step.
const (
	stepDone    = "done"
	stepSkipped = "skipped"
	stepFailed  = "failed"
	stepWould   = "would"
	// stepStarted is a step under way that would leave a second result if it were done twice.
	stepStarted = "started"
	// stepInterrupted is a step that was under way when its worker stopped. It may have been
	// done, so the run did not do it again.
	stepInterrupted = "interrupted"
)

// secondResults says for every kind of action whether doing it twice leaves two results, such as
// two comments, two copies or two chat messages, so a retry must not do it again when it may
// have been done. Every type of actionKinds is here
// (TestEveryActionTypeSaysWhetherDoingItTwiceLeavesTwoResults). It is logically constant data,
// never changed after start.
var secondResults = map[string]bool{
	ActForEach:   false,
	ActFind:      false,
	ActTemplate:  true,
	ActCopy:      true,
	ActMove:      false,
	ActArchive:   false,
	ActDelete:    false,
	ActRestrict:  false,
	ActAddLabel:  false,
	ActDropLabel: false,
	ActStatus:    false,
	ActOwner:     false,
	ActComment:   true,
	ActWatch:     false,
	ActUnwatch:   false,
	ActNotify:    false,
	ActMail:      false,
	ActTask:      true,
	// A webhook carries its call id, so its receiver can drop the second call; a chat cannot.
	ActWebhook:        false,
	ActChat:           true,
	ActRename:         false,
	ActUnarchive:      false,
	ActSetReview:      false,
	ActAskApproval:    true,
	ActCommentsClosed: false,
}

// leavesASecondResult says whether an action done twice leaves two results.
func leavesASecondResult(action string) bool {
	return secondResults[action]
}

// interruptedEarlier marks the step of key as interrupted when a worker that stopped had it under
// way, and says whether it did: the step may have been done, so the run does not do it again.
func (r *run) interruptedEarlier(key string) bool {
	for i := range r.steps {
		if r.steps[i].Key == key && r.steps[i].State == stepStarted {
			r.steps[i].State = stepInterrupted
			return true
		}
	}
	return false
}

// begin logs a step that leaves a second result when done twice as under way, and stores the
// log, before the step is done.
func (s *Service) begin(ctx context.Context, r *run, key string, a Action, page *uuid.UUID) error {
	if r.dry || !leavesASecondResult(a.Type) {
		return nil
	}
	r.steps = append(r.steps, Step{Key: key, Action: a.Type, State: stepStarted, PageID: page})
	return s.saveSteps(ctx, r)
}

// record puts the line of a step that ended in the log, in place of its line as under way.
func (r *run) record(st Step) {
	for i := range r.steps {
		if r.steps[i].Key == st.Key && r.steps[i].State == stepStarted {
			r.steps[i] = st
			return
		}
	}
	r.steps = append(r.steps, st)
}

// reportNoPage says that a run had conditions and no page to judge them on, so it did
// nothing (spec 092 D5).
const reportNoPage = "conditions_need_page"

// cannotJudge says whether the conditions of a rule cannot be judged for a run: they
// look at a page and the run has none. A condition that cannot be judged does not hold.
func cannotJudge(d Definition, pageID *uuid.UUID) bool {
	return d.Conditions != nil && pageID == nil && !d.judgesWithoutPage()
}

// run is one execution of a rule.
type run struct {
	id      uuid.UUID
	rule    Rule
	context runContext
	steps   []Step
	caller  identity.Caller
	dry     bool
	// actions counts what really ran, against the limit of 50.
	actions int
	found   []uuid.UUID
	// mayName says whether the person the run reads as may look at profiles; asked once, for the
	// queries of the conditions.
	mayName *bool
	// started is when the run was made: run.date is its day, also for a step done later.
	started time.Time
	// trashed says that the page of the trigger is in the trash (see trash.go).
	trashed bool
}

func (r *run) finished(key string) bool {
	for _, st := range r.steps {
		if st.Key == key && st.State == stepDone {
			return true
		}
	}
	return false
}

// runJobInput is what a job of a run carries. Retried marks the one more try of a run that a
// stopped worker left; the previous release reads only the run.
type runJobInput struct {
	RunID   uuid.UUID `json:"run_id"`
	Retried bool      `json:"retried,omitempty"`
}

func (s *Service) runJob(ctx context.Context, j jobs.Job) (any, error) {
	var in runJobInput
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return nil, fmt.Errorf("automation: read job: %v", err)
	}
	return nil, s.Execute(ctx, in.RunID)
}

func (s *Service) loadRun(ctx context.Context, id uuid.UUID) (*run, string, error) {
	r := &run{id: id}
	var state string
	var rawContext, rawSteps []byte
	var ruleID uuid.UUID
	var event *uuid.UUID
	err := s.Pool.QueryRow(ctx, "SELECT rule_id, state, context, steps, created_at, event_id FROM automation_runs WHERE id = $1", id).
		Scan(&ruleID, &state, &rawContext, &rawSteps, &r.started, &event)
	if errors.Is(err, pgx.ErrNoRows) {
		// The run went with its rule, which was deleted while the run waited.
		return nil, "", fmt.Errorf("automation: run %s: %w", id, jobs.ErrCancelled)
	}
	if err != nil {
		return nil, "", err
	}
	if err := json.Unmarshal(rawContext, &r.context); err != nil {
		return nil, "", err
	}
	if err := json.Unmarshal(rawSteps, &r.steps); err != nil {
		return nil, "", err
	}
	if err := s.restore(ctx, &r.context, event); err != nil {
		return nil, "", err
	}
	if r.rule, err = s.load(ctx, s.Pool, ruleID); err != nil {
		return nil, "", err
	}
	return r, state, nil
}

func (r *run) callerFor() identity.Caller {
	return identity.Caller{UserID: r.rule.AccountID, Rule: &identity.RuleRef{ID: r.rule.ID, Name: r.rule.Name,
		Chain: append(append([]uuid.UUID{}, r.context.Chain...), r.rule.ID)}}
}

// Execute does one run. It can run again after a crash: steps that finished are stored
// and are not repeated.
func (s *Service) Execute(ctx context.Context, id uuid.UUID) error {
	r, state, err := s.loadRun(ctx, id)
	if err != nil {
		return err
	}
	if !isUnderWay(state) {
		return nil
	}
	r.caller = r.callerFor()
	tag, err := s.Pool.Exec(ctx, "UPDATE automation_runs SET state = 'running' WHERE id = $1 AND "+runUnderWay, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil // it ended meanwhile
	}
	report, err := s.perform(ctx, r)
	switch {
	case err == nil:
		return s.finish(ctx, r, report)
	case errors.Is(err, errHandedOff):
		return nil // a job of the sweep goes on with the run, and ends it
	case errors.Is(err, errRunEnded):
		return nil // settled without this worker, which leaves it as it ended
	}
	return s.fail(ctx, r, err)
}

// runUnderWay is the condition of a run that has not ended. Every write of a run asks it, so a
// worker that comes back late, after its run was settled without it, writes over nothing.
const runUnderWay = "state IN ('queued', 'running')"

func isUnderWay(state string) bool { return state == "queued" || state == "running" }

func (s *Service) finish(ctx context.Context, r *run, report string) error {
	state := "done"
	if report != "" {
		state = "skipped"
	}
	// The words of a body leave the run with its end (spec 121, D174): the log keeps only that a call
	// started it and the call's id.
	_, err := s.Pool.Exec(ctx, `UPDATE automation_runs SET state = $2, report = $3, steps = $4, finished_at = now(),
		context = context - 'hook' WHERE id = $1 AND `+runUnderWay, r.id, state, report, stepsJSON(r.steps))
	return err
}

func stepsJSON(steps []Step) []byte {
	if steps == nil {
		return []byte("[]")
	}
	raw, err := json.Marshal(steps)
	if err != nil {
		return []byte("[]") // a Step holds strings and ids, which always marshal
	}
	return raw
}

// fail records what went wrong without its wording, which can hold a title, and tells
// the owner at most once an hour.
func (s *Service) fail(ctx context.Context, r *run, cause error) error {
	code := "failed"
	if e, ok := apperr.As(cause); ok {
		code = e.Code
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE automation_runs SET state = 'failed', report = $2, steps = $3, finished_at = now(),
			context = context - 'hook' WHERE id = $1 AND `+runUnderWay, r.id, code, stepsJSON(r.steps))
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		tell, err := s.mustTellFailure(ctx, tx, r)
		if err != nil || !tell {
			return err
		}
		return s.tellOwner(ctx, tx, r.rule, "failed", r.context.PageID)
	})
}

// mustTellFailure decides whether the owner is told of a failed run, by what the rule says it
// wants (PLT-080): never, only the first failure after a run that went well, or every one. Only
// "every" is held to at most once an hour, so a rule that fails on every page cannot flood its owner;
// the hour is claimed by the update that says so, so two runs that fail together tell once. The first
// failure after a run that went well is always told, because the run that went well is what ends the
// failures that were told before.
func (s *Service) mustTellFailure(ctx context.Context, tx pgx.Tx, r *run) (bool, error) {
	switch r.rule.FailureNotice {
	case NoticeNever:
		return false, nil
	case NoticeEvery:
		tag, err := tx.Exec(ctx, `UPDATE automation_rules SET told_at = $2 WHERE id = $1 AND (told_at IS NULL OR told_at <= $3)`,
			r.rule.ID, s.now(), s.now().Add(-failureNoticeSpacer))
		return tag.RowsAffected() == 1, err
	}
	failedBefore, err := s.failedBefore(ctx, tx, r)
	return !failedBefore, err
}

// failedBefore says whether the run before this one that ended in a failure or in success ended in
// a failure: then the owner was told, or chose not to be, and this is no first failure. Runs that
// were skipped say nothing about whether the rule works.
func (s *Service) failedBefore(ctx context.Context, tx pgx.Tx, r *run) (bool, error) {
	var state string
	err := tx.QueryRow(ctx, `SELECT state FROM automation_runs WHERE rule_id = $1 AND id <> $2 AND state IN ('done', 'failed')
		ORDER BY created_at DESC LIMIT 1`, r.rule.ID, r.id).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return state == "failed", err
}

// reportInterrupted is the reason of a run that a stopped worker left twice.
const reportInterrupted = "interrupted"

// runInterrupted settles a run whose job a stopped worker left running, in the transaction that
// fails the job. The first time the run is queued once more: its steps are stored as they finish,
// so it goes on where it stopped and repeats no finished step (spec 015, H6). The second time it ends failed as
// interrupted, and the owner is told as of any failed run, as the rule says it wants. A run that is gone, as with a rule that
// was deleted, or that ended meanwhile, needs nothing.
func (s *Service) runInterrupted(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
	var in runJobInput
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return fmt.Errorf("automation: read the left job %s: %v", j.ID, err)
	}
	var ruleID uuid.UUID
	var rawContext []byte
	err := tx.QueryRow(ctx, "SELECT rule_id, context FROM automation_runs WHERE id = $1 AND state IN ('queued', 'running') FOR UPDATE",
		in.RunID).Scan(&ruleID, &rawContext)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !in.Retried {
		if _, err := tx.Exec(ctx, "UPDATE automation_runs SET state = 'queued' WHERE id = $1", in.RunID); err != nil {
			return err
		}
		_, err := s.Jobs.Enqueue(ctx, tx, JobRun, runJobInput{RunID: in.RunID, Retried: true}, j.CreatedBy)
		return err
	}
	return s.failInterrupted(ctx, tx, in.RunID, ruleID, rawContext)
}

// failInterrupted ends a run that a stopped worker left twice failed as interrupted, and tells the
// owner when the rule wants to hear of this failure.
func (s *Service) failInterrupted(ctx context.Context, tx pgx.Tx, runID, ruleID uuid.UUID, rawContext []byte) error {
	// The words of a body leave the run with its end (spec 121, D174), as in finish and fail.
	if _, err := tx.Exec(ctx, "UPDATE automation_runs SET state = 'failed', report = $2, finished_at = now(), context = context - 'hook' WHERE id = $1",
		runID, reportInterrupted); err != nil {
		return err
	}
	var rc runContext
	if err := json.Unmarshal(rawContext, &rc); err != nil {
		return fmt.Errorf("automation: read the context of run %s: %v", runID, err)
	}
	rule, err := s.load(ctx, tx, ruleID)
	if err != nil {
		return err
	}
	r := &run{id: runID, rule: rule, context: rc}
	tell, err := s.mustTellFailure(ctx, tx, r)
	if err != nil || !tell {
		return err
	}
	return s.tellOwner(ctx, tx, rule, "failed", rc.PageID)
}

// tellOwner leaves a notification with the owner of the rule. It hangs on a page when there is
// one: the given one, or the home page of the space. A rule of the instance, or a page that went
// away, gives none, and the notice has no page: it is in the person's list and points at the rule
// (spec 121, D136).
func (s *Service) tellOwner(ctx context.Context, tx pgx.Tx, r Rule, what string, pageID *uuid.UUID) error {
	row := notify.Row{UserID: r.OwnerID, Type: notify.TypeRule, Reason: what, NoCheck: true,
		Event: uuid.NewSHA1(r.ID, []byte(what+s.now().Format(time.RFC3339))),
		Data:  map[string]any{"rule": r.Name, "rule_id": r.ID.String(), "what": what}}
	var err error
	if row.PageID, row.SpaceID, err = pageOfNotice(ctx, tx, r, pageID); err != nil {
		return err
	}
	return s.Notify.Deliver(ctx, tx, row)
}

// pageOfNotice finds the page a notice about a rule hangs on and the space of that page: the given
// page, or the home page of the rule's space. It gives the zero ids when there is none.
func pageOfNotice(ctx context.Context, tx pgx.Tx, r Rule, pageID *uuid.UUID) (page, space uuid.UUID, err error) {
	if pageID == nil && r.SpaceID != nil {
		var home *uuid.UUID
		if err := tx.QueryRow(ctx, "SELECT home_page_id FROM spaces WHERE id = $1", *r.SpaceID).Scan(&home); err != nil {
			return uuid.Nil, uuid.Nil, err
		}
		pageID = home
	}
	if pageID == nil {
		return uuid.Nil, uuid.Nil, nil
	}
	// A page in the trash is no place for a notice: nobody can open it there.
	err = tx.QueryRow(ctx, "SELECT space_id FROM pages WHERE id = $1 AND status <> 'trashed'", *pageID).Scan(&space)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, uuid.Nil, nil // the page went with the run
	}
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	return *pageID, space, nil
}

// perform checks what must hold before anything happens, and answers with a reason
// when the run does nothing.
func (s *Service) perform(ctx context.Context, r *run) (string, error) {
	if !r.rule.Enabled {
		return "rule_off", nil
	}
	// Before the problems, which hold the same, so the log says the precise reason.
	if cannotJudge(r.rule.Definition, r.context.PageID) {
		return reportNoPage, nil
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
	if reason, err := s.judgeTrigger(ctx, r); err != nil || reason != "" {
		return reason, err
	}
	if r.rule.Definition.sweepStep() >= 0 {
		return s.startSweep(ctx, r)
	}
	return "", s.runSteps(ctx, r)
}

// judgeTrigger checks what the trigger of a run is about, as the account of the rule sees it, and
// the conditions of the rule. It answers with the reason the run does nothing, or "".
func (s *Service) judgeTrigger(ctx context.Context, r *run) (string, error) {
	if reason, err := s.mayUseTriggerFile(ctx, r); err != nil || reason != "" {
		return reason, err
	}
	if r.context.PageID == nil {
		if !r.rule.Definition.judgesWithoutPage() {
			return "", nil
		}
		f := facts{}
		if r.context.GroupID != nil {
			f.eventGroup = *r.context.GroupID
		}
		return verdict(r.rule.Definition.Conditions.holds(f, s.now())), nil
	}
	if reason, err := s.readTrashed(ctx, r); err != nil || reason != "" || r.trashed {
		return reason, err
	}
	f, reason, err := s.factsFor(ctx, r, *r.context.PageID)
	if err != nil || reason != "" {
		return reason, err
	}
	return verdict(r.rule.Definition.Conditions.holds(f, s.now())), nil
}

func (s *Service) accountActive(ctx context.Context, rule Rule) (bool, error) {
	var active bool
	err := s.Pool.QueryRow(ctx, `SELECT count(*) = 2 FROM users WHERE id = ANY($1) AND status = 'active'`,
		[]uuid.UUID{rule.OwnerID, rule.AccountID}).Scan(&active)
	if rule.OwnerID == rule.AccountID {
		err = s.Pool.QueryRow(ctx, "SELECT status = 'active' FROM users WHERE id = $1", rule.OwnerID).Scan(&active)
	}
	return active, err
}

// stopForDisabledOwner turns the rule off, and tells those who look after the automation of
// the space (H5, spec 036).
func (s *Service) stopForDisabledOwner(ctx context.Context, rule Rule) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE automation_rules SET enabled = false, updated_at = now() WHERE id = $1", rule.ID); err != nil {
			return err
		}
		if err := s.recordSystem(ctx, tx, "rule.stopped", rule, map[string]any{"reason": "account_disabled"}); err != nil {
			return err
		}
		if rule.SpaceID == nil {
			return nil
		}
		rows, err := tx.Query(ctx, `SELECT DISTINCT g.subject_id FROM space_grants g JOIN users u ON u.id = g.subject_id
			WHERE g.space_id = $1 AND g.permission = $2 AND g.subject_type = 'user' AND u.status = 'active'`, *rule.SpaceID, permissions.SpaceAutomation)
		if err != nil {
			return err
		}
		admins, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		for _, admin := range admins {
			told := rule
			told.OwnerID = admin
			if err := s.tellOwner(ctx, tx, told, "stopped", nil); err != nil {
				return err
			}
		}
		return nil
	})
}

// factsFor loads the page of the trigger as the account sees it (D11). A page the account
// cannot see ends the run, so a rule can never learn about a page through a condition.
func (s *Service) factsFor(ctx context.Context, r *run, pageID uuid.UUID) (facts, string, error) {
	return s.loadFacts(ctx, r, pageID, r.rule.Definition.Conditions, func(kind string) bool { return wantsKind(r.context.Trigger, kind) })
}

// loadFacts loads a page as the caller of the run sees it, for the conditions of tree; a page of a
// kind that wanted refuses gives the reason other_kind.
func (s *Service) loadFacts(ctx context.Context, r *run, pageID uuid.UUID, tree *Condition, wanted func(kind string) bool) (facts, string, error) {
	var f facts
	d, err := s.Pages.Get(ctx, r.caller, pageID)
	if apperr.IsNotFound(err) {
		var exists bool
		if err := s.Pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pages WHERE id = $1 AND status <> 'trashed')", pageID).Scan(&exists); err != nil {
			return f, "", err
		}
		if !exists {
			return f, "gone", nil
		}
		return f, "not_visible", nil
	}
	if e, ok := apperr.As(err); ok && e.Code == apperr.Forbidden().Code {
		return f, "not_visible", nil
	}
	if err != nil {
		return f, "", err
	}
	if !wanted(d.Kind) {
		return f, "other_kind", nil
	}
	f = facts{spaceID: d.SpaceID, labels: d.Labels, status: d.StageText, title: d.Title, authorID: d.CreatedBy, createdAt: d.CreatedAt}
	f.text, err = plainText(d.Document)
	if err != nil {
		return f, "", err
	}
	if err := s.relations(ctx, &f, pageID); err != nil {
		return f, "", err
	}
	return f, "", s.moreFacts(ctx, r, &f, d, tree)
}

func (s *Service) relations(ctx context.Context, f *facts, pageID uuid.UUID) error {
	rows, err := s.Pool.Query(ctx, "SELECT ancestor_id FROM page_tree WHERE descendant_id = $1 AND depth > 0", pageID)
	if err != nil {
		return err
	}
	if f.ancestors, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
		return err
	}
	rows, err = s.Pool.Query(ctx, "SELECT group_id FROM group_members WHERE user_id = $1", f.authorID)
	if err != nil {
		return err
	}
	f.groups, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	return err
}

func plainText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	n, err := document.Parse(raw)
	if err != nil {
		return "", err
	}
	text := ""
	document.Walk(n, func(node document.Node) { text += node.Text + " " })
	return text, nil
}

func (s *Service) runSteps(ctx context.Context, r *run) error {
	page := r.context.PageID
	for i, a := range r.rule.Definition.Actions {
		switch a.Type {
		case ActFind:
			begun := s.now()
			if err := s.find(ctx, r, a); err != nil {
				return err
			}
			r.note(Step{Key: strconv.Itoa(i), Action: a.Type, State: stepDone, Note: strconv.Itoa(len(r.found)) + " found", TookMs: s.since(begun)})
			continue
		case ActForEach:
			// Once, at its place: its pages go to the steps inside it, never to those after it.
			if err := s.forEach(ctx, r, i, a); err != nil {
				return err
			}
			continue
		}
		for _, target := range r.targetsOf(a, page) {
			if err := s.oneStep(ctx, r, i, a, target); err != nil {
				return err
			}
		}
	}
	return nil
}

// targetsOf gives the pages a step outside a For each step acts on: each page Find pages found,
// for a step that needs a page, or else the page of the trigger.
func (r *run) targetsOf(a Action, page *uuid.UUID) []*uuid.UUID {
	if r.found == nil || !needsPage(a.Type) {
		return []*uuid.UUID{page}
	}
	targets := make([]*uuid.UUID, 0, len(r.found))
	for k := range r.found {
		targets = append(targets, &r.found[k])
	}
	return targets
}

func (r *run) note(st Step) {
	if r.finished(st.Key) {
		return
	}
	r.steps = append(r.steps, st)
}

// noteOnce adds a line to the log unless it holds one with that key, for what could repeat for
// every page of a set.
func (r *run) noteOnce(st Step) {
	if !slices.ContainsFunc(r.steps, func(have Step) bool { return have.Key == st.Key }) {
		r.steps = append(r.steps, st)
	}
}

// errRunEnded says that the run ended while this worker had it, as when it was settled without a
// worker that came back late: the worker stops, and changes nothing more.
var errRunEnded = errors.New("automation: the run ended without this worker")

func (s *Service) saveSteps(ctx context.Context, r *run) error {
	if r.dry {
		return nil
	}
	tag, err := s.Pool.Exec(ctx, "UPDATE automation_runs SET steps = $2 WHERE id = $1 AND "+runUnderWay, r.id, stepsJSON(r.steps))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errRunEnded
	}
	return nil
}

// outcomeTimeout bounds the write of how a step ended, which goes on past a stop of the worker.
const outcomeTimeout = 10 * time.Second

// saveOutcome stores the log once a step ended, also when the worker is stopping: a step left in
// it as under way counts as maybe done, and the run that goes on would not do it.
func (s *Service) saveOutcome(ctx context.Context, r *run) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outcomeTimeout)
	defer cancel()
	return s.saveSteps(ctx, r)
}

func stepKey(index int, page *uuid.UUID) string {
	if page == nil {
		return strconv.Itoa(index)
	}
	return strconv.Itoa(index) + ":" + page.String()
}

// oneStep does an action on one page, and stores that it did before going on, so a
// retry knows where it was.
func (s *Service) oneStep(ctx context.Context, r *run, index int, a Action, page *uuid.UUID) error {
	key := stepKey(index, page)
	if r.finished(key) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err // the worker stops between steps
	}
	if r.interruptedEarlier(key) {
		return s.saveSteps(ctx, r)
	}
	r.actions++
	if r.actions > maxActions {
		r.note(Step{Key: key, Action: a.Type, State: stepSkipped, Note: "limit_of_actions", PageID: page})
		return s.saveSteps(ctx, r)
	}
	if err := s.begin(ctx, r, key, a, page); err != nil {
		return err
	}
	st, err := s.doStep(ctx, r, key, a, page)
	r.record(st)
	if saveErr := s.saveOutcome(ctx, r); saveErr != nil {
		return saveErr
	}
	return err
}

// doStep does one action, or says what it would do in a test run, and gives the line of the log
// that says how it went.
func (s *Service) doStep(ctx context.Context, r *run, key string, a Action, page *uuid.UUID) (Step, error) {
	st := Step{Key: key, Action: a.Type, State: stepDone, PageID: page}
	begun := s.now()
	note, err := s.act(ctx, r, doing{key: key, action: a, page: page})
	st.TookMs = s.since(begun)
	switch {
	case err == nil && r.dry:
		st.State, st.Note = stepWould, note
	case err == nil && note != "":
		st.State, st.Note = stepSkipped, note
	case err != nil:
		st.State = stepFailed
		if e, ok := apperr.As(err); ok {
			st.Note = e.Code
		}
	}
	return st, err
}

// spacesOf gives the chosen spaces as a list SQL can take, never nil.
func spacesOf(d Definition) []uuid.UUID {
	if d.Spaces == nil {
		return []uuid.UUID{}
	}
	return d.Spaces
}

// find runs a lookup as the caller of the run: pages it cannot see do not exist for it, and a
// rule of the instance looks only in its chosen spaces.
func (s *Service) find(ctx context.Context, r *run, a Action) error {
	var before *time.Time
	if a.OlderDays > 0 {
		at := s.now().AddDate(0, 0, -a.OlderDays)
		before = &at
	}
	rows, err := s.Pool.Query(ctx, `SELECT p.id FROM pages p JOIN perm_visible_pages($1, $8) v ON v.page_id = p.id
		WHERE p.status = 'published' AND ($2::uuid IS NULL OR p.space_id = $2)
			AND ($3 = '' OR EXISTS (SELECT 1 FROM page_labels l WHERE l.page_id = p.id AND l.label = lower($3)))
			AND ($4 = '' OR p.title ILIKE '%' || $4 || '%')
			AND ($5::timestamptz IS NULL OR p.updated_at < $5)
			AND (cardinality($7::uuid[]) = 0 OR p.space_id = ANY($7))
		ORDER BY p.updated_at, p.id LIMIT $6`, r.caller.UserID, r.rule.SpaceID, a.Label, a.Title, before, maxLookupPages, spacesOf(r.rule.Definition), permissions.CredentialSpaces(ctx))
	if err != nil {
		return err
	}
	r.found, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if r.found == nil {
		r.found = []uuid.UUID{}
	}
	return err
}

// TestResult is what a test run would do.
type TestResult struct {
	Outcome string `json:"outcome"`
	Steps   []Step `json:"steps"`
	// Warnings say what a person should think about, such as a rule that writes into
	// a page others can read (GAP-016).
	Warnings []string `json:"warnings"`
	// Hash is what a confirmation names (PLT-178): the steps and who holds the rule.
	Hash string `json:"hash"`
	// Touches says, for each dangerous step, how many pages the test would act on.
	Touches []Touch `json:"touches"`
	// Counted says that this test is the dry run of a person who holds the rule, which the guard
	// accepts for a day. A test by an assistant, a script or a service account is never counted.
	// A test of someone else, or one that stopped at a condition, is never counted.
	Counted bool `json:"counted"`
	// Scope says how far the dry run of a sweep went through its scope; it is there only for one.
	Scope *ScopeTally `json:"scope,omitempty"`
}

// Test says what a rule would do for a page, and changes nothing. It reads pages as the
// caller, unless the caller holds the rule: a test is a question of whoever asks it, and
// must not answer with the rights of someone else (spec 092 D4).
func (s *Service) Test(ctx context.Context, c identity.Caller, id uuid.UUID, pageID *uuid.UUID) (TestResult, error) {
	rule, err := s.Get(ctx, c, id)
	out := TestResult{Steps: []Step{}, Warnings: []string{}, Touches: []Touch{}}
	if err != nil {
		return out, err
	}
	if cannotJudge(rule.Definition, pageID) {
		out.Outcome = reportNoPage
		return out, nil
	}
	if len(rule.Problems) > 0 {
		out.Outcome = "rule_has_problems"
		return out, nil
	}
	if rule.Definition.sweepStep() >= 0 {
		// A sweep is tried over its whole scope, in the background (TestScope); a try on one page
		// would say nothing about the pages it acts on.
		out.Outcome = outcomeTestTheScope
		return out, nil
	}
	held, err := s.holds(ctx, c, rule)
	if err != nil {
		return out, err
	}
	// No event happened, so the person who tests stands in as the one who caused it, and the test
	// says so when the answer depends on it.
	r := &run{rule: rule, dry: true, context: runContext{PageID: pageID, ActorID: &c.UserID, Chain: nil, Trigger: rule.Definition.Trigger.Kind}}
	if rule.Definition.Conditions.usesActor() && rule.Definition.Trigger.Kind != TriggerManual {
		out.Warnings = append(out.Warnings, "actor_is_tester")
	}
	r.caller = r.callerFor()
	if !held {
		r.caller.UserID = c.UserID
	}
	if pageID != nil && !rule.Definition.judgesWithoutPage() {
		f, reason, err := s.factsFor(ctx, r, *pageID)
		if err != nil {
			return out, err
		}
		if reason == "" {
			reason = verdict(rule.Definition.Conditions.holds(f, s.now()))
		}
		if reason != "" {
			out.Outcome = reason
			return out, nil
		}
	}
	if err := s.runSteps(ctx, r); err != nil {
		return out, err
	}
	out.Outcome, out.Steps = "would_run", r.steps
	if writesIntoPages(rule.Definition) {
		out.Warnings = append(out.Warnings, "writes_into_page")
	}
	out.Hash, out.Touches = rule.DefinitionHash, touchesOf(rule.Definition, rule.SpaceID, r.steps)
	if held {
		// Only a person holding the rule counts (recordDryRun says who): the test read as the account that will run the steps.
		out.Counted, err = s.recordDryRun(ctx, c, rule, out.Touches)
	}
	return out, err
}
