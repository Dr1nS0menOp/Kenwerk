// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The runs of one rule, for the Runs tab of its screen (spec 121, wave AU2, PLT-170). The table of
// runs is the one of the Automation screen: these functions give it the same rows (LoggedRun), but
// read one rule only, and tell each step by its place with counts instead of a line for each page.
//
// Three rules hold for all of them. Only someone who manages the rule reads its runs
// (mayReadRunsOf). Every query holds the rule's id, so a cursor, a run's id or a step's place
// from another rule's log reaches nothing of it. And a page is named only through titleFor, as the
// reader may see it: a run holds ids, and an id turns into a name here, for whoever is reading
// (GAP-009).

// maxRunPlaceDigits bounds the digits of one number in the place of a step: a rule holds 50 steps.
const maxRunPlaceDigits = 3

// ruleRunsFilter is what every read of a rule's runs asks, after the arguments $1 (the rule) to $4:
// the status and the two ends of the period.
const ruleRunsFilter = ` WHERE x.rule_id = $1
	AND ($2::text = '' OR ` + runStatusSQL + ` = $2)
	AND ($3::timestamptz IS NULL OR x.created_at >= $3)
	AND ($4::timestamptz IS NULL OR x.created_at < $4)`

// RuleRunsQuery narrows the runs of one rule. Every field is optional.
type RuleRunsQuery struct {
	Status string
	Since  *time.Time
	// Until is the end of the period, which no run reaches.
	Until  *time.Time
	Cursor string
}

func (q RuleRunsQuery) validate() error {
	if q.Status != "" && !slices.Contains(RunStatuses, q.Status) {
		return apperr.Invalid("The status of a run is one of " + strings.Join(RunStatuses, ", ") + ".")
	}
	return nil
}

// RunStepPages is a page of the pages one step of a run acted on, in the order it did them.
// Total is how many there are, counted on every page, and Next is what to ask for the page after
// this one, or empty.
type RunStepPages struct {
	Pages []LoggedStep `json:"pages"`
	Total int          `json:"total"`
	Next  string       `json:"next"`
}

// mayReadRunsOf lets in whoever manages the rule: its space's managers, or an administrator for a
// rule of the instance. It reads one column, not the whole rule.
func (s *Service) mayReadRunsOf(ctx context.Context, c identity.Caller, ruleID uuid.UUID) error {
	var spaceID *uuid.UUID
	err := s.Pool.QueryRow(ctx, "SELECT space_id FROM automation_rules WHERE id = $1", ruleID).Scan(&spaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound()
	}
	if err != nil {
		return err
	}
	return s.mayManage(ctx, c, spaceID)
}

// Runs reads a page of the runs of one rule, newest first, 50 to a page. The first page also says
// how many runs match. A run names its own page as the caller may see it, and its steps name none.
func (s *Service) Runs(ctx context.Context, c identity.Caller, ruleID uuid.UUID, q RuleRunsQuery) (RunLog, error) {
	if err := s.mayReadRunsOf(ctx, c, ruleID); err != nil {
		return RunLog{}, err
	}
	if err := q.validate(); err != nil {
		return RunLog{}, err
	}
	after, err := parseRunCursor(q.Cursor)
	if err != nil {
		return RunLog{}, err
	}
	list, err := s.ruleRunsAfter(ctx, ruleID, q, after)
	if err != nil {
		return RunLog{}, err
	}
	out := RunLog{Runs: list}
	if len(list) > runsPerPage {
		out.Runs = list[:runsPerPage]
		last := out.Runs[runsPerPage-1]
		out.Next = runCursor{At: last.CreatedAt, ID: last.ID}.encode()
	}
	if err := s.tellRuns(ctx, c, out.Runs); err != nil {
		return RunLog{}, err
	}
	if after == nil {
		out.Total, out.TotalCapped, err = s.countRuleRuns(ctx, ruleID, q)
	}
	return out, err
}

// Run reads one run of the rule with every step, told by its place with counts. A run of another
// rule is not found, whatever its id.
func (s *Service) Run(ctx context.Context, c identity.Caller, ruleID, runID uuid.UUID) (LoggedRun, error) {
	if err := s.mayReadRunsOf(ctx, c, ruleID); err != nil {
		return LoggedRun{}, err
	}
	run, err := s.ruleRun(ctx, ruleID, runID)
	if err != nil {
		return LoggedRun{}, err
	}
	told := []LoggedRun{run}
	if err := s.tellRuns(ctx, c, told); err != nil {
		return LoggedRun{}, err
	}
	return told[0], nil
}

// RunPages reads the pages that one step of a run acted on, by the place of the step ("2", or "3.1"
// for step 1 inside step 3), 50 to a page. Each page is named as the caller may see it, or marked as
// one they may not.
func (s *Service) RunPages(ctx context.Context, c identity.Caller, ruleID, runID uuid.UUID, place, cursor string) (RunStepPages, error) {
	if err := s.mayReadRunsOf(ctx, c, ruleID); err != nil {
		return RunStepPages{}, err
	}
	if !validPlace(place) {
		return RunStepPages{}, apperr.Invalid("A step is named by its place, such as 2 or 3.1.")
	}
	offset, err := parseOffset(cursor)
	if err != nil {
		return RunStepPages{}, err
	}
	named, err := s.pageLinesOfStep(ctx, ruleID, runID, place)
	if err != nil {
		return RunStepPages{}, err
	}
	// The end itself is an empty page; past it is a cursor this run never gave, and would overflow below.
	if offset > len(named) {
		return RunStepPages{}, apperr.Invalid(badStepPagesCursor)
	}
	out := RunStepPages{Pages: []LoggedStep{}, Total: len(named)}
	if offset < len(named) {
		out.Pages = named[offset:min(offset+runsPerPage, len(named))]
	}
	if len(named)-offset > runsPerPage {
		out.Next = strconv.Itoa(offset + runsPerPage)
	}
	// The steps of a run that holds only these lines are named the way the lines of any run are.
	shown := []LoggedRun{{Steps: out.Pages}}
	if err := s.nameThePages(ctx, c, shown); err != nil {
		return RunStepPages{}, err
	}
	out.Pages = shown[0].Steps
	return out, nil
}

// pageLinesOfStep reads the stored lines of one step of a run that name a page, in the order they
// were done. A step the run never had is not found; a step without pages has none.
func (s *Service) pageLinesOfStep(ctx context.Context, ruleID, runID uuid.UUID, place string) ([]LoggedStep, error) {
	run, err := s.ruleRun(ctx, ruleID, runID)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(run.Steps, func(st LoggedStep) bool { return st.Place == place }) {
		return nil, apperr.NotFound()
	}
	return slices.DeleteFunc(run.Steps, func(st LoggedStep) bool { return st.Place != place || st.PageID == nil }), nil
}

// parseOffset reads where a page of a step's pages begins: a whole number, nothing for the start.
func parseOffset(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	offset, err := strconv.Atoi(cursor)
	if err != nil || offset < 0 {
		return 0, apperr.Invalid(badStepPagesCursor)
	}
	return offset, nil
}

// badStepPagesCursor is what a cursor of the pages of a step is told when it is not one a run gave.
const badStepPagesCursor = "That page of the pages of a step is not one this run gave."

// ruleRunsAfter reads one run more than a page holds, newest first, from the run the cursor names
// on (none: from the newest), so the caller can tell whether another page follows.
func (s *Service) ruleRunsAfter(ctx context.Context, ruleID uuid.UUID, q RuleRunsQuery, after *runCursor) ([]LoggedRun, error) {
	var at *time.Time
	var key *uuid.UUID
	if after != nil {
		at, key = &after.At, &after.ID
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+ruleRunColumns+runFrom+ruleRunsFilter+`
		AND ($5::timestamptz IS NULL OR (x.created_at, x.id) < ($5, $6::uuid))
		ORDER BY x.created_at DESC, x.id DESC LIMIT `+strconv.Itoa(runsPerPage+1),
		ruleID, q.Status, q.Since, q.Until, at, key)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanLoggedRun)
	if list == nil {
		list = []LoggedRun{}
	}
	return list, err
}

// ruleRun reads one run of one rule, steps as they were stored. It is not found when the run
// belongs to another rule.
func (s *Service) ruleRun(ctx context.Context, ruleID, runID uuid.UUID) (LoggedRun, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+ruleRunColumns+runFrom+` WHERE x.rule_id = $1 AND x.id = $2`, ruleID, runID)
	if err != nil {
		return LoggedRun{}, err
	}
	run, err := pgx.CollectOneRow(rows, scanLoggedRun)
	if errors.Is(err, pgx.ErrNoRows) {
		return LoggedRun{}, apperr.NotFound()
	}
	return run, err
}

// ruleRunColumns are the columns scanLoggedRun reads.
const ruleRunColumns = `x.id, x.number, x.rule_id, r.name, r.space_id, ` + runStatusSQL + `, x.state, x.report,
	x.context, x.steps, x.created_at, x.finished_at, x.sweep`

// countRuleRuns counts the runs that match, up to runsCountCap, so a long log costs one short scan.
func (s *Service) countRuleRuns(ctx context.Context, ruleID uuid.UUID, q RuleRunsQuery) (int, bool, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1`+runFrom+ruleRunsFilter+` LIMIT `+strconv.Itoa(runsCountCap+1)+`) counted`,
		ruleID, q.Status, q.Since, q.Until).Scan(&n)
	if n > runsCountCap {
		return runsCountCap, true, err
	}
	return n, false, err
}

// tellRuns turns runs as they were stored into the runs a reader is told: their steps told by
// place, so none holds the id of a page, and the page of each run named, in one query for all of
// them, as the reader may see it (nameThePages). A failed query is returned, never read as a page
// the reader may not see.
func (s *Service) tellRuns(ctx context.Context, c identity.Caller, runs []LoggedRun) error {
	for i := range runs {
		runs[i].Steps = tally(runs[i].Steps)
	}
	return s.nameThePages(ctx, c, runs)
}

// placeOfKey is the place of the step a stored key belongs to: "2" for "2" and "2:<page>", and
// "3.1" for "3.1:<page>", step 1 inside step 3 (armKey). The notes a step puts on its own, "3.limit",
// belong to step 3. A key that holds no number gives nothing, which no step has.
func placeOfKey(key string) string {
	head, _, _ := strings.Cut(key, ":")
	parts := strings.Split(head, ".")
	if !isPlaceNumber(parts[0]) {
		return ""
	}
	if len(parts) > 1 && isPlaceNumber(parts[1]) {
		return parts[0] + "." + parts[1]
	}
	return parts[0]
}

func isPlaceNumber(text string) bool {
	if text == "" || len(text) > maxRunPlaceDigits {
		return false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

var placePattern = regexp.MustCompile(`^[0-9]{1,` + strconv.Itoa(maxRunPlaceDigits) + `}(\.[0-9]{1,` + strconv.Itoa(maxRunPlaceDigits) + `})?$`)

// validPlace says whether a text is the place of a step.
func validPlace(place string) bool { return placePattern.MatchString(place) }

// placeOrder gives the numbers a place is sorted by: the outer step, then the step inside it, and
// before every inner one the outer step itself.
func placeOrder(place string) (outer, inner int) {
	head, tail, inArm := strings.Cut(place, ".")
	outer, _ = strconv.Atoi(head)
	if !inArm {
		return outer, -1
	}
	inner, _ = strconv.Atoi(tail)
	return outer, inner
}

// tally tells the steps of a run by place, state and note, each with how many lines it was and
// how many of them named a page, in the order of the places. A step that ran for 1,000 pages is one
// line here, and RunPages lists its pages.
func tally(steps []LoggedStep) []LoggedStep {
	type group struct {
		place, state, note string
	}
	at := map[group]int{}
	out := []LoggedStep{}
	for _, st := range steps {
		key := group{st.Place, st.State, st.Note}
		i, seen := at[key]
		if !seen {
			i = len(out)
			at[key] = i
			out = append(out, LoggedStep{Index: st.Index, Place: st.Place, Action: st.Action, State: st.State, Note: st.Note})
		}
		line := &out[i]
		line.Count++
		if st.PageID != nil {
			line.Pages++
		}
		if st.TookMs != nil {
			total := *st.TookMs
			if line.TookMs != nil {
				total += *line.TookMs
			}
			line.TookMs = &total
		}
	}
	slices.SortStableFunc(out, func(a, b LoggedStep) int {
		ao, ai := placeOrder(a.Place)
		bo, bi := placeOrder(b.Place)
		return cmp.Or(cmp.Compare(ao, bo), cmp.Compare(ai, bi))
	})
	return out
}
