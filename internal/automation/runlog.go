// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

const (
	runsPerPage = 50
	// runsCountCap bounds the count the log names as "out of", so a long log costs one short scan.
	runsCountCap = 10000
	// maxTitledPages bounds how many pages one answer names, so the one query that names them is short.
	maxTitledPages = 500
	// reportPaused is the report of the run a rule leaves when it pauses at its limit (PLT-032).
	reportPaused = "paused_at_limit"
)

// The statuses of a run, as the run log names and filters them (PLT-119, PLT-120). They are read
// from the state, the report and the steps of a run, so the table holds no second state.
const (
	RunDone       = "done"
	RunNothing    = "nothing_to_do"
	RunPartlyFail = "partly_failed"
	RunFailed     = "failed"
	RunPaused     = "paused"
	RunInProgress = "running"
	// A sweep that stopped at a limit is done for this run, and the next goes on where it stopped;
	// one that stopped because the rule went off or changed ended before the end of its scope
	// (spec 121, PLT-170, PLT-173).
	RunAtLimit = "stopped_at_limit"
	RunStopped = "stopped"
)

// RunStatuses are the values a status filter takes.
var RunStatuses = []string{RunDone, RunNothing, RunPartlyFail, RunFailed, RunPaused, RunInProgress, RunAtLimit, RunStopped}

// runStatusSQL turns the stored state of a run into its status. A failed run is partly failed
// when some step of it was done before it failed. A run is done with a report only when a sweep
// stopped before the end of its scope: every other run with a report was skipped.
const runStatusSQL = `(CASE
	WHEN x.state IN ('queued', 'running') THEN 'running'
	WHEN x.state = 'done' AND x.report IN ('limit_of_pages', 'limit_of_actions') THEN 'stopped_at_limit'
	WHEN x.state = 'done' AND x.report <> '' THEN 'stopped'
	WHEN x.state = 'done' THEN 'done'
	WHEN x.state = 'skipped' AND x.report = 'paused_at_limit' THEN 'paused'
	WHEN x.state = 'skipped' THEN 'nothing_to_do'
	WHEN x.steps @> '[{"state": "done"}]'::jsonb THEN 'partly_failed'
	ELSE 'failed' END)`

// The two heads of the scope of the run log: which runs the viewer may read at all. There are two,
// chosen in Go, so each is a plain condition the planner can use an index for.
//
// In a space it is the rules of that space (the caller has already checked the right to manage
// them). In the administration it is the rules of the spaces where the person holds the right to
// manage automation, which is what mayManage asks (perm_spaces gives the same answer as the
// evaluation, spec 036), and the rules of the instance. A credential limited to some spaces ($2)
// sees a run of an instance rule only when the page of the run lies in one of them, and one that
// names no page not at all, so it learns nothing of the other spaces.
const (
	runScopeOfSpace          = `WHERE r.space_id = $1`
	runScopeOfAdministration = `WHERE (r.space_id IN (SELECT ps.space_id FROM perm_spaces($1::uuid, 'space.automation', $2::uuid[]) ps)
		OR (r.space_id IS NULL AND ($2::uuid[] IS NULL
			OR (SELECT pg.space_id FROM pages pg WHERE pg.id = (x.context->>'page_id')::uuid) = ANY ($2::uuid[]))))`
)

// runFilters narrow the runs of the scope by what the log filters on. Each %[n]d is the number of
// the argument that follows the arguments of the head.
const runFilters = `
	AND ($%[1]d::uuid IS NULL OR x.rule_id = $%[1]d)
	AND ($%[2]d::text = '' OR ` + runStatusSQL + ` = $%[2]d)
	AND ($%[3]d::text = '' OR x.context->>'trigger' = $%[3]d)
	AND ($%[4]d::text = '' OR x.steps @> jsonb_build_array(jsonb_build_object('action', $%[4]d::text)))
	AND ($%[5]d::bigint = 0 OR x.number = $%[5]d)
	AND ($%[6]d::timestamptz IS NULL OR x.created_at >= $%[6]d)
	AND ($%[7]d::timestamptz IS NULL OR x.created_at < $%[7]d)`

const runFrom = ` FROM automation_runs x JOIN automation_rules r ON r.id = x.rule_id `

// runScope is the one place that decides whose runs a read returns, for the log and for the usage
// figures: a WHERE clause and its arguments, numbered from $1.
type runScope struct {
	where string
	args  []any
}

// next is the number of the argument that comes after the ones the scope holds.
func (s runScope) next() int { return len(s.args) + 1 }

// RunQuery says which runs of the rules a person may manage to read (PLT-118, PLT-119). Every
// field but SpaceID is optional.
type RunQuery struct {
	// SpaceID is the space whose log it is, or nil for the administration.
	SpaceID *uuid.UUID
	RuleID  *uuid.UUID
	Status  string
	Action  string
	Trigger string
	// Number is the run's own number, 0 for any.
	Number int64
	Since  *time.Time
	// Until is the end of the period, which no run reaches.
	Until  *time.Time
	Cursor string
}

func (q RunQuery) validate() error {
	if q.Status != "" && !slices.Contains(RunStatuses, q.Status) {
		return apperr.Invalid("The status of a run is one of " + strings.Join(RunStatuses, ", ") + ".")
	}
	if q.Trigger != "" && !KnownTrigger(q.Trigger) {
		return apperr.Invalid("That is not a kind of trigger.")
	}
	if q.Action != "" && !KnownAction(q.Action) {
		return apperr.Invalid("That is not a type of step.")
	}
	if q.Number < 0 {
		return apperr.Invalid("A run number is a whole number.")
	}
	return nil
}

// scope works out which runs the caller may read, narrowed by the filters of the query.
func (q RunQuery) scope(ctx context.Context, c identity.Caller) runScope {
	var head runScope
	if q.SpaceID != nil {
		head = runScope{where: runScopeOfSpace, args: []any{*q.SpaceID}}
	} else {
		head = runScope{where: runScopeOfAdministration, args: []any{c.UserID, permissions.CredentialSpaces(ctx)}}
	}
	n := head.next()
	return runScope{
		where: head.where + fmt.Sprintf(runFilters, n, n+1, n+2, n+3, n+4, n+5, n+6),
		args:  append(head.args, q.RuleID, q.Status, q.Trigger, q.Action, q.Number, q.Since, q.Until),
	}
}

// LoggedStep is a step of a run, with the page it acted on named for the person reading.
type LoggedStep struct {
	// Index is the number of the action in the rule, from 0; for a step inside the arm of another it
	// is the outer step. The stored key of a step also holds the id of its page, which the reader
	// may not be allowed to know.
	Index int `json:"index"`
	// Place names the step as the Runs tab of a rule asks for its pages: "2", or "3.1" for step 1
	// inside step 3.
	Place  string `json:"place,omitempty"`
	Action string `json:"action"`
	State  string `json:"state"`
	Note   string `json:"note,omitempty"`
	// Count and Pages are there on a step told by the Runs tab of a rule, which gathers the lines of
	// one place, state and note into one: how many lines, and how many of them named a page.
	Count int `json:"count,omitempty"`
	Pages int `json:"pages,omitempty"`
	// PageID and PageTitle are there only when the reader may see the page; PageHidden says that
	// the step names a page the reader may not see, or that is gone.
	PageID     *uuid.UUID `json:"page_id,omitempty"`
	PageTitle  *string    `json:"page_title,omitempty"`
	PageHidden bool       `json:"page_hidden,omitempty"`
	TookMs     *int64     `json:"took_ms,omitempty"`
}

// LoggedRun is one row of the run log.
type LoggedRun struct {
	ID uuid.UUID `json:"id"`
	// Number is the run's own number; a run from before the numbers began has none.
	Number      *int64       `json:"number"`
	RuleID      uuid.UUID    `json:"rule_id"`
	RuleName    string       `json:"rule_name"`
	RuleSpaceID *uuid.UUID   `json:"rule_space_id"`
	Status      string       `json:"status"`
	State       string       `json:"state"`
	Report      string       `json:"report"`
	Trigger     string       `json:"trigger"`
	PageID      *uuid.UUID   `json:"page_id,omitempty"`
	PageTitle   *string      `json:"page_title"`
	PageHidden  bool         `json:"page_hidden"`
	Steps       []LoggedStep `json:"steps"`
	CreatedAt   time.Time    `json:"created_at"`
	FinishedAt  *time.Time   `json:"finished_at"`
	TookMs      *int64       `json:"took_ms"`
	// Sweep says, for a run of a sweep, how many pages it looked at and how many steps it took on
	// them, and why it stopped before the end of its scope (PLT-170). It names no page.
	Sweep *SweepCounts `json:"sweep,omitempty"`
}

// SweepCounts are the counts of a run of a sweep.
type SweepCounts struct {
	LookedAt int    `json:"looked_at"`
	Acted    int    `json:"acted"`
	Stopped  string `json:"stopped,omitempty"`
}

// RunLog is a page of the run log. Total is how many runs match, counted only for the first
// page and up to a cap; Next is what to ask for the page after this one, or empty.
type RunLog struct {
	Runs        []LoggedRun `json:"runs"`
	Total       int         `json:"total"`
	TotalCapped bool        `json:"total_capped"`
	Next        string      `json:"next"`
}

// runCursor is where a page of the log ends: the keyset of its order.
type runCursor struct {
	At time.Time
	ID uuid.UUID
}

func (c runCursor) encode() string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.At.Format(time.RFC3339Nano) + "|" + c.ID.String()))
}

func parseRunCursor(raw string) (*runCursor, error) {
	if raw == "" {
		return nil, nil
	}
	bad := apperr.Invalid("That page of the run log is not one this log gave.")
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, bad
	}
	at, id, found := strings.Cut(string(decoded), "|")
	if !found {
		return nil, bad
	}
	moment, errAt := time.Parse(time.RFC3339Nano, at)
	key, errID := uuid.Parse(id)
	if errAt != nil || errID != nil {
		return nil, bad
	}
	return &runCursor{At: moment, ID: key}, nil
}

// RunLog reads a page of the runs of the rules the caller may manage, newest first. A page is
// named only as the caller may see it, and a rule the caller may not manage never shows.
func (s *Service) RunLog(ctx context.Context, c identity.Caller, q RunQuery) (RunLog, error) {
	if err := s.mayManageNarrowed(ctx, c, q.SpaceID); err != nil {
		return RunLog{}, err
	}
	if err := q.validate(); err != nil {
		return RunLog{}, err
	}
	after, err := parseRunCursor(q.Cursor)
	if err != nil {
		return RunLog{}, err
	}
	list, err := s.runsAfter(ctx, q.scope(ctx, c), after)
	if err != nil {
		return RunLog{}, err
	}
	out := RunLog{Runs: list}
	if len(list) > runsPerPage {
		out.Runs = list[:runsPerPage]
		last := out.Runs[runsPerPage-1]
		out.Next = runCursor{At: last.CreatedAt, ID: last.ID}.encode()
	}
	if err := s.nameThePages(ctx, c, out.Runs); err != nil {
		return RunLog{}, err
	}
	if after == nil {
		out.Total, out.TotalCapped, err = s.countRuns(ctx, c, q)
	}
	return out, err
}

// runsAfter reads one run more than a page holds, newest first, from the run the cursor names on
// (none: from the newest), so the caller can tell whether another page follows.
func (s *Service) runsAfter(ctx context.Context, scope runScope, after *runCursor) ([]LoggedRun, error) {
	var at *time.Time
	var key *uuid.UUID
	if after != nil {
		at, key = &after.At, &after.ID
	}
	n := scope.next()
	rows, err := s.Pool.Query(ctx, `SELECT x.id, x.number, x.rule_id, r.name, r.space_id, `+runStatusSQL+`, x.state, x.report,
		x.context, x.steps, x.created_at, x.finished_at, x.sweep`+runFrom+scope.where+fmt.Sprintf(`
		AND ($%[1]d::timestamptz IS NULL OR (x.created_at, x.id) < ($%[1]d, $%[2]d::uuid))`, n, n+1)+`
		ORDER BY x.created_at DESC, x.id DESC LIMIT `+strconv.Itoa(runsPerPage+1), append(scope.args, at, key)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanLoggedRun)
}

// countRuns counts the runs that match, up to runsCountCap, so a long log costs one short scan.
func (s *Service) countRuns(ctx context.Context, c identity.Caller, q RunQuery) (int, bool, error) {
	var n int
	scope := q.scope(ctx, c)
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1`+runFrom+scope.where+` LIMIT `+strconv.Itoa(runsCountCap+1)+`) counted`,
		scope.args...).Scan(&n)
	if n > runsCountCap {
		return runsCountCap, true, err
	}
	return n, false, err
}

// scanLoggedRun reads a row of the log. Its pages are still ids: nameThePages names them.
func scanLoggedRun(row pgx.CollectableRow) (LoggedRun, error) {
	var v LoggedRun
	var rawContext, rawSteps, rawSweep []byte
	// number may be NULL: a run from before the numbers began has none, and sweep is NULL for a
	// run that does not sweep.
	if err := row.Scan(&v.ID, &v.Number, &v.RuleID, &v.RuleName, &v.RuleSpaceID, &v.Status, &v.State, &v.Report,
		&rawContext, &rawSteps, &v.CreatedAt, &v.FinishedAt, &rawSweep); err != nil {
		return v, err
	}
	if rawSweep != nil {
		var st sweepState
		if err := json.Unmarshal(rawSweep, &st); err != nil {
			return v, err
		}
		v.Sweep = &SweepCounts{LookedAt: st.Looked, Acted: st.Acted, Stopped: st.Stopped}
	}
	var rc runContext
	if err := json.Unmarshal(rawContext, &rc); err != nil {
		return v, err
	}
	v.Trigger, v.PageID = rc.Trigger, rc.PageID
	var steps []Step
	if err := json.Unmarshal(rawSteps, &steps); err != nil {
		return v, err
	}
	v.Steps = make([]LoggedStep, 0, len(steps))
	for _, st := range steps {
		v.Steps = append(v.Steps, LoggedStep{Index: actionIndex(st.Key), Place: placeOfKey(st.Key), Action: st.Action, State: st.State, Note: st.Note, PageID: st.PageID, TookMs: st.TookMs})
	}
	if v.FinishedAt != nil {
		took := v.FinishedAt.Sub(v.CreatedAt).Milliseconds()
		v.TookMs = &took
	}
	return v, nil
}

// actionIndex is the number of the action a step key names: "2", "2:<page>", or for a step inside
// the arm of step 3, "3.1:<page>", which names step 3.
func actionIndex(key string) int {
	number, _, _ := strings.Cut(placeOfKey(key), ".")
	index, err := strconv.Atoi(number)
	if err != nil {
		return 0
	}
	return index
}

// pageIDs lists each page a log page names, once, up to maxTitledPages.
func pageIDs(runs []LoggedRun) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	add := func(id *uuid.UUID) {
		if id != nil && !seen[*id] && len(ids) < maxTitledPages {
			seen[*id] = true
			ids = append(ids, *id)
		}
	}
	for i := range runs {
		add(runs[i].PageID)
		for k := range runs[i].Steps {
			add(runs[i].Steps[k].PageID)
		}
	}
	return ids
}

// titlesFor reads, in one query, the title of each of these pages that the caller may see. A page
// that is missing from the answer is one the caller may not see, or that is gone: the log holds
// ids, and ids turn into names only here, for whoever is reading (GAP-009).
func (s *Service) titlesFor(ctx context.Context, c identity.Caller, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	titles := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return titles, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT pg.id, pg.title FROM pages pg JOIN perm_visible_pages($1, $3) v ON v.page_id = pg.id
		WHERE pg.id = ANY ($2)`, c.UserID, ids, permissions.CredentialSpaces(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var title string
		if err := rows.Scan(&id, &title); err != nil {
			return nil, err
		}
		titles[id] = title
	}
	return titles, rows.Err()
}

// nameThePages gives each run and step the title of its page, as the reader may see it, and
// leaves the id off a page they may not see. A page that was not asked about, because the answer
// already names maxTitledPages others, counts as one they may not see: an id is never let out
// without the check (GAP-009).
func (s *Service) nameThePages(ctx context.Context, c identity.Caller, runs []LoggedRun) error {
	titles, err := s.titlesFor(ctx, c, pageIDs(runs))
	if err != nil {
		return err
	}
	name := func(id **uuid.UUID, title **string, hidden *bool) {
		if *id == nil {
			return
		}
		if found, ok := titles[**id]; ok {
			*title = &found
			return
		}
		*hidden, *id = true, nil
	}
	for i := range runs {
		run := &runs[i]
		name(&run.PageID, &run.PageTitle, &run.PageHidden)
		for k := range run.Steps {
			step := &run.Steps[k]
			name(&step.PageID, &step.PageTitle, &step.PageHidden)
		}
	}
	return nil
}
