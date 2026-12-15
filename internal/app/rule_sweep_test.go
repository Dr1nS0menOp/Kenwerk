// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Spec 121, wave AU13: a sweep, a For each step over a scope, in batches across jobs (PLT-172,
// PLT-173), and its dry run over the whole scope.

func scopeOf(of string) map[string]any { return map[string]any{"kind": "scope", "of": of} }

// sweepRule is "every week, for each page of this space that has the label, do the steps".
func sweepRule(label string, steps ...map[string]any) map[string]any {
	step := forEachStep(scopeOf("space"), steps...)
	if label != "" {
		step["when"] = map[string]any{"kind": "has_label", "value": label}
	}
	return weekly(step)
}

func labelled(u *user, label string, pageIDs ...string) {
	for _, id := range pageIDs {
		u.ok("POST", "/api/v1/pages/"+id+"/labels", map[string]any{"label": label})
	}
}

// pagesOfSpace is every page of a space, its home page with it: a sweep goes through them all.
func pagesOfSpace(e *env, space string) []string {
	e.t.Helper()
	rows, err := e.app.Pool().Query(context.Background(), "SELECT id::text FROM pages WHERE space_id = $1", space)
	if err != nil {
		e.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func manyPages(u *user, space string, n int) []string {
	out := make([]string, 0, n)
	for i := range n {
		out = append(out, u.page(space, nil, "Page "+strconv.Itoa(i), "x"))
	}
	return out
}

// scopeTest asks for the dry run over the scope, lets the worker do it, and gives its result.
func (u *user) scopeTest(id string) map[string]any {
	u.e.t.Helper()
	status, out := u.do("POST", "/api/v1/rules/"+id+"/test", map[string]any{"scope": true})
	if status != http.StatusAccepted {
		u.e.t.Fatalf("the dry run over the scope was refused: %d %s", status, out)
	}
	var started struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal([]byte(out), &started); err != nil {
		u.e.t.Fatal(err)
	}
	u.e.settle()
	job := u.ok("GET", "/api/v1/jobs/"+started.JobID, nil)
	if job["status"] != jobs.StatusDone {
		u.e.t.Fatalf("the dry run ended %v: %v", job["status"], job["result"])
	}
	return job["result"].(map[string]any)
}

// sweepOn makes a rule that sweeps and switches it on as the guard asks: off, tried over its scope
// by its holder, then on with the confirmation the try gave.
func (u *user) sweepOn(space, name string, definition map[string]any) string {
	u.e.t.Helper()
	id := u.ruleOff(space, name, definition)
	tried := u.scopeTest(id)
	if tried["counted"] != true {
		u.e.t.Fatalf("the holder's dry run did not count: %v", tried)
	}
	if status, out := u.switchOn(id, name, definition, tried["hash"].(string)); status != http.StatusOK {
		u.e.t.Fatalf("switching on %q: %d %s", name, status, out)
	}
	return id
}

// sweepEnded is how a test expects the newest run of a sweep to have ended. An empty state is not
// checked.
type sweepEnded struct {
	state, report string
	looked        int
}

// wantSweep fails the test unless the newest run of the rule ended as want says.
func wantSweep(t *testing.T, e *env, id string, want sweepEnded) {
	t.Helper()
	state, report, sweep := sweepRun(e, id)
	if (want.state != "" && state != want.state) || report != want.report || sweep["looked"] != float64(want.looked) {
		t.Fatalf("the run ended %s %q with %v, want %+v", state, report, sweep, want)
	}
}

// sweepRun reads the state, the report and the sweep of the newest run of a rule.
func sweepRun(e *env, id string) (state, report string, sweep map[string]any) {
	e.t.Helper()
	var raw []byte
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT state, report, sweep FROM automation_runs WHERE rule_id = $1
		ORDER BY created_at DESC LIMIT 1`, id).Scan(&state, &report, &raw); err != nil {
		e.t.Fatal(err)
	}
	if raw != nil {
		if err := json.Unmarshal(raw, &sweep); err != nil {
			e.t.Fatal(err)
		}
	}
	return state, report, sweep
}

// runLater is runNow for a second run in the same second: its moment is another, so the schedule
// starts a run of its own.
func runLater(t *testing.T, e *env, id string) {
	t.Helper()
	e.sql("UPDATE automation_rules SET next_run_at = now() - interval '5 minutes' WHERE id = $1", id)
	if err := e.app.Automation().RunSchedules(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.settle()
}

func countLabelled(u *user, pageIDs []string, label string) int {
	n := 0
	for _, p := range pageIDs {
		if hasLabel(u, p, label) {
			n++
		}
	}
	return n
}

func TestASweepActsOnEveryMatchingPageOfTheSpaceOverSeveralBatches(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 3})
	list := manyPages(owner, space, 8)
	labelled(owner, "archive", list[:7]...)
	id := owner.sweepOn(space, "Mark", sweepRule("archive", labelStep("seen")))
	runNow(t, e, id)
	if got := countLabelled(owner, list, "seen"); got != 7 {
		t.Fatalf("%d of 7 labelled pages were marked", got)
	}
	if hasLabel(owner, list[7], "seen") {
		t.Fatal("a page without the label was marked")
	}
	state, report, sweep := sweepRun(e, id)
	if state != "done" || report != "" || sweep["looked"] != float64(7) || sweep["acted"] != float64(7) {
		t.Fatalf("the run ended %s %q with %v", state, report, sweep)
	}
	if n := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1", id); n != 1 {
		t.Fatalf("a sweep made %d runs, want one", n)
	}
	// The pushed condition kept the pages without the label from being listed at all.
	runs := owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)
	row := runs[0].(map[string]any)
	if row["status"] != "done" || row["sweep"].(map[string]any)["looked_at"] != float64(7) {
		t.Fatalf("the Runs tab says %v", row)
	}
}

func TestASweepStopsAtItsLimitAndGoesOnNextRun(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 2, Pages: 3})
	manyPages(owner, space, 3)
	list := pagesOfSpace(e, space)
	if len(list) != 5 {
		t.Fatalf("the space has %d pages, the test wants 5", len(list))
	}
	id := owner.sweepOn(space, "Mark", sweepRule("", labelStep("seen")))
	runNow(t, e, id)
	wantSweep(t, e, id, sweepEnded{state: "done", report: "limit_of_pages", looked: 3})
	if got := countLabelled(owner, list, "seen"); got != 3 {
		t.Fatalf("%d pages marked by the first run, want 3", got)
	}
	if n := e.count("SELECT count(*) FROM audit_entries WHERE action = 'rule.sweep_stopped' AND payload LIKE '%limit_of_pages%'"); n != 1 {
		t.Fatalf("%d audit entries say the sweep stopped at its limit", n)
	}
	runs := owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)
	if got := runs[0].(map[string]any)["status"]; got != automation.RunAtLimit {
		t.Fatalf("the Runs tab says %v", got)
	}
	// The next run goes on after the last page looked at, goes round to the first, and stops where
	// the first run began: every page is marked once.
	runLater(t, e, id)
	if got := countLabelled(owner, list, "seen"); got != 5 {
		t.Fatalf("%d pages marked after the second run, want 5", got)
	}
	wantSweep(t, e, id, sweepEnded{report: "limit_of_pages", looked: 3})
	if n := e.count("SELECT count(*) FROM audit_entries WHERE action = 'page.labelled' AND payload LIKE '%seen%'"); n != 5 {
		t.Fatalf("%d labellings over two runs, want each page once", n)
	}
}

func TestASweepStopsAtItsActionsBeforeAPage(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Actions: 5})
	manyPages(owner, space, 4)
	// Two steps a page: after two pages, a third would take the run past five actions.
	id := owner.sweepOn(space, "Mark", sweepRule("", labelStep("one"), labelStep("two")))
	runNow(t, e, id)
	_, report, sweep := sweepRun(e, id)
	if report != "limit_of_actions" || sweep["acted"] != float64(4) || sweep["looked"] != float64(2) {
		t.Fatalf("the run ended %q with %v", report, sweep)
	}
}

func TestASweepWhoseStepFailsOnPageAfterPageStopsAsFailed(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	stranger := e.user("stranger@example.com", identity.PermUseProduct)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 2, Failures: 3})
	manyPages(owner, space, 4)
	// The new owner cannot see the pages, so the step fails on every page for a reason of the rule.
	id := owner.sweepOn(space, "Hand over", sweepRule("", map[string]any{"type": "set_owner", "target_id": stranger.id}))
	runNow(t, e, id)
	state, report, sweep := sweepRun(e, id)
	if state != "failed" || report != "failures_in_a_row" || sweep["looked"] != float64(3) {
		t.Fatalf("the run ended %s %q with %v", state, report, sweep)
	}
}

func TestAPageOnWhichTheStepsWentWellStartsTheFailuresInARowAgain(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	stranger := e.user("stranger@example.com", identity.PermUseProduct)
	owner.grant(space, "user", stranger.id, permissions.TemplateViewer)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 2, Failures: 3})
	manyPages(owner, space, 5)
	rows, err := e.app.Pool().Query(context.Background(), `SELECT id::text FROM pages p WHERE space_id = $1
		ORDER BY (SELECT count(*) FROM pages c WHERE c.parent_id = p.id) = 0, id`, space)
	if err != nil {
		t.Fatal(err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	// The home page holds the others and comes first by id: the new owner sees it, and the third
	// page of the leaves; every other page is hidden from them, so the step fails there.
	home, leaves := list[0], list[1:]
	if len(leaves) != 6 || leaves[0] < home {
		t.Fatalf("the space holds %d pages below its home page, in an order the test did not expect", len(leaves))
	}
	for i, page := range leaves {
		if i != 2 {
			owner.restrict(page, "view", owner.id)
		}
	}
	id := owner.sweepOn(space, "Hand over", sweepRule("", map[string]any{"type": "set_owner", "target_id": stranger.id}))
	runNow(t, e, id)
	// Two failures, a page that went well, then three failures: only the last three are in a row.
	state, report, sweep := sweepRun(e, id)
	if state != "failed" || report != "failures_in_a_row" || sweep["looked"] != float64(7) {
		t.Fatalf("the run ended %s %q with %v", state, report, sweep)
	}
}

func TestOnlyOneSweepOfARuleRunsAtOnce(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	id := owner.sweepOn(space, "Mark", sweepRule("", labelStep("seen")))
	ctx := context.Background()
	start := func() string {
		e.sql("UPDATE automation_rules SET next_run_at = now() - interval '1 minute' WHERE id = $1", id)
		if err := e.app.Automation().RunSchedules(ctx); err != nil {
			t.Fatal(err)
		}
		var run string
		if err := e.app.Pool().QueryRow(ctx, "SELECT id FROM automation_runs WHERE rule_id = $1 ORDER BY created_at DESC LIMIT 1", id).Scan(&run); err != nil {
			t.Fatal(err)
		}
		if err := e.app.Automation().Execute(ctx, uuid.MustParse(run)); err != nil {
			t.Fatal(err)
		}
		return run
	}
	first := start()
	// Make the second moment of the schedule another event.
	e.sql("UPDATE automation_runs SET event_id = gen_random_uuid() WHERE id = $1", first)
	second := start()
	if n := e.count("SELECT count(*) FROM automation_runs WHERE id = $1 AND state = 'skipped' AND report = 'sweep_running'", second); n != 1 {
		t.Fatal("a second sweep of the rule started while the first was going on")
	}
	e.settle()
	if n := e.count("SELECT count(*) FROM automation_runs WHERE id = $1 AND state = 'done'", first); n != 1 {
		t.Fatal("the first sweep did not end")
	}
}

func TestSwitchingOffStopsASweep(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 2})
	manyPages(owner, space, 5)
	list := pagesOfSpace(e, space)
	definition := sweepRule("", labelStep("seen"))
	id := owner.sweepOn(space, "Mark", definition)
	e.sql("UPDATE automation_rules SET next_run_at = now() - interval '1 minute' WHERE id = $1", id)
	if err := e.app.Automation().RunSchedules(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The run, the steps before the sweep, and one batch.
	for range 3 {
		if _, err := e.app.Jobs().RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if status, out := owner.do("PUT", "/api/v1/rules/"+id, ruleBody("Mark", false, definition)); status != http.StatusOK {
		t.Fatalf("switching off: %d %s", status, out)
	}
	e.settle()
	state, report, _ := sweepRun(e, id)
	if state != "done" || report != "rule_off" {
		t.Fatalf("the run ended %s %q", state, report)
	}
	if got := countLabelled(owner, list, "seen"); got == 0 || got == len(list) {
		t.Fatalf("%d pages marked; the sweep should have stopped part of the way", got)
	}
	runs := owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)
	if got := runs[0].(map[string]any)["status"]; got != automation.RunStopped {
		t.Fatalf("the Runs tab says %v", got)
	}
}

func TestASweepSeesOnlyWhatItsAccountSees(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	hidden := owner.page(space, nil, "Hidden", "x")
	owner.restrict(hidden, "view", owner.id)
	id := second.sweepOn(space, "Mark", sweepRule("", labelStep("seen")))
	runNow(t, e, id)
	if !hasLabel(owner, page, "seen") {
		t.Fatal("the page the account sees was not marked")
	}
	if hasLabel(owner, hidden, "seen") {
		t.Fatal("a sweep reached a page its account may not see")
	}
	if n := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND (steps::text LIKE '%"+hidden+"%' OR sweep::text LIKE '%"+hidden+"%')", id); n != 0 {
		t.Fatal("the log of the sweep names a page its account may not see")
	}
}

func TestASweepWhoseWorkerStoppedGoesOnAndRepeatsNothing(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 2})
	manyPages(owner, space, 3)
	list := pagesOfSpace(e, space)
	id := owner.sweepOn(space, "Comment", sweepRule("", map[string]any{"type": "add_comment", "text": "Seen."}))
	ctx := context.Background()
	startSweep(t, e, id, 1)
	// The worker of the next batch stops the moment it starts: its job is left failed, as the
	// worker's own look for stopped jobs leaves it.
	e.sql("UPDATE jobs SET status = 'failed' WHERE kind = $1 AND status = 'queued'", automation.JobSweep)
	e.settle()
	if state, _, _ := sweepRun(e, id); state != "running" {
		t.Fatalf("with its job failed the run is %s; nothing goes on with it yet", state)
	}
	if err := e.app.Automation().ResumeSweeps(ctx); err != nil {
		t.Fatal(err)
	}
	e.settle()
	state, report, sweep := sweepRun(e, id)
	if state != "done" || report != "" || sweep["resumes"] != float64(1) {
		t.Fatalf("the run ended %s %q with %v", state, report, sweep)
	}
	wantCommentedOnce(t, e, list)
}

// wantCommentedOnce fails the test unless each page has one comment.
func wantCommentedOnce(t *testing.T, e *env, pageIDs []string) {
	t.Helper()
	for _, p := range pageIDs {
		if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", p); n != 1 {
			t.Fatalf("page %s has %d comments of the rule, want one", p, n)
		}
	}
}

func TestAStepStoredBeforeACrashIsNotDoneAgain(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.sweepOn(space, "Comment", sweepRule("", map[string]any{"type": "add_comment", "text": "Seen."}))
	ctx := context.Background()
	e.sql("UPDATE automation_rules SET next_run_at = now() - interval '1 minute' WHERE id = $1", id)
	if err := e.app.Automation().RunSchedules(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := e.app.Jobs().RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// A worker stored the comment on the page in the batch in hand, and stopped before the batch
	// was handed on.
	key := "0.0:" + page
	e.sql(`UPDATE automation_runs SET sweep = jsonb_set(sweep, '{lines}', jsonb_build_array(jsonb_build_object('key', $2::text,
		'action', 'add_comment', 'state', 'done', 'page_id', $3::text))) WHERE rule_id = $1`, id, key, page)
	e.settle()
	if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", page); n != 0 {
		t.Fatalf("a step stored as done was done again: %d comments", n)
	}
	if state, _, _ := sweepRun(e, id); state != "done" {
		t.Fatalf("the run is %s", state)
	}
}

func TestALateCopyOfABatchDoesNothing(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	manyPages(owner, space, 2)
	list := pagesOfSpace(e, space)
	id := owner.sweepOn(space, "Comment", sweepRule("", map[string]any{"type": "add_comment", "text": "Seen."}))
	runNow(t, e, id)
	var run string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT id FROM automation_runs WHERE rule_id = $1", id).Scan(&run); err != nil {
		t.Fatal(err)
	}
	// The run ended; a copy of one of its jobs comes back, as a retry of an old job would.
	e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by) VALUES (gen_random_uuid(), $1, 'queued', jsonb_build_object('run_id', $2::text), $3)`,
		automation.JobSweep, run, owner.id)
	e.settle()
	for _, p := range list {
		if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", p); n != 1 {
			t.Fatalf("page %s has %d comments after a late copy of a batch", p, n)
		}
	}
}

func TestAChangeOfTheStepsStopsASweep(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 1})
	manyPages(owner, space, 3)
	id := owner.sweepOn(space, "Mark", sweepRule("", labelStep("seen")))
	e.sql("UPDATE automation_rules SET next_run_at = now() - interval '1 minute' WHERE id = $1", id)
	if err := e.app.Automation().RunSchedules(context.Background()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := e.app.Jobs().RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// Changed under the sweep, as an older node or a script might write it.
	e.sql(`UPDATE automation_rules SET definition = jsonb_set(definition, '{actions,0,steps,0,label}', '"other"') WHERE id = $1`, id)
	e.settle()
	if state, report, _ := sweepRun(e, id); state != "done" || report != "rule_changed" {
		t.Fatalf("the run ended %s %q", state, report)
	}
}

func TestAtMostTwoSweepsRunAtOnceAndOtherJobsPassThem(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := ruleTeam(t, e)
	ctx := context.Background()
	for _, status := range []string{"running", "running", "queued"} {
		e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by, started_at) VALUES (gen_random_uuid(), $1, $2, '{"run_id": "00000000-0000-0000-0000-000000000000"}', $3, now() - interval '1 minute')`,
			automation.JobSweep, status, owner.id)
	}
	if ran, err := e.app.Jobs().RunOnce(ctx); err != nil || ran {
		t.Fatalf("a third sweep was claimed while two ran: %v %v", ran, err)
	}
	// A job of another kind behind it is not held up.
	e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by) VALUES (gen_random_uuid(), $1, 'queued', '{"run_id": "00000000-0000-0000-0000-000000000000"}', $2)`,
		automation.JobRun, owner.id)
	if ran, err := e.app.Jobs().RunOnce(ctx); err != nil || !ran {
		t.Fatalf("a job of another kind waited behind a full group: %v %v", ran, err)
	}
	if n := e.count("SELECT count(*) FROM jobs WHERE kind = $1 AND status = 'queued'", automation.JobSweep); n != 1 {
		t.Fatalf("%d sweeps queued, want the third still waiting", n)
	}
	e.sql("UPDATE jobs SET status = 'done' WHERE kind = $1 AND status = 'running'", automation.JobSweep)
	if ran, err := e.app.Jobs().RunOnce(ctx); err != nil || !ran {
		t.Fatalf("the waiting sweep was not claimed once a place was free: %v %v", ran, err)
	}
}

func TestANodeWithoutTheSweepHandlerNeverClaimsABatch(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := ruleTeam(t, e)
	e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by) VALUES (gen_random_uuid(), $1, 'queued', '{}', $2)`, automation.JobSweep, owner.id)
	older := jobs.NewService(e.app.Pool(), slog.New(slog.DiscardHandler))
	older.Register(automation.JobRun, func(context.Context, jobs.Job) (any, error) { return nil, nil })
	if ran, err := older.RunOnce(context.Background()); err != nil || ran {
		t.Fatalf("a node that does not know the job kind of a sweep claimed one: %v %v", ran, err)
	}
}

func TestTheDryRunOverTheScopeCountsWhatEachStepWouldDo(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, _ := ruleTeam(t, e)
	list := manyPages(owner, space, 3)
	labelled(owner, "archive", list[:2]...)
	definition := sweepRule("archive", map[string]any{"type": "archive"})
	id := owner.ruleOff(space, "Archive", definition)
	wantTriedOnTheScope(t, owner, id)
	tried := owner.scopeTest(id)
	touches := tried["touches"].([]any)
	if tried["outcome"] != "would_run" || len(touches) != 1 || touches[0].(map[string]any)["pages"] != float64(2) {
		t.Fatalf("the dry run says %v", tried)
	}
	if tried["scope"].(map[string]any)["looked_at"] != float64(2) {
		t.Fatalf("the dry run looked at %v", tried["scope"])
	}
	for _, p := range list {
		if owner.ok("GET", "/api/v1/pages/"+p, nil)["archived_at"] != nil {
			t.Fatal("a dry run archived a page")
		}
	}
	if status, out := owner.switchOn(id, "Archive", definition, tried["hash"].(string)); status != http.StatusOK {
		t.Fatalf("switching on after the dry run: %d %s", status, out)
	}
	// Someone who may not manage the rule may not try it.
	if status, _ := reader.do("POST", "/api/v1/rules/"+id+"/test", map[string]any{"scope": true}); status == http.StatusAccepted {
		t.Fatal("someone who may not manage the rule started its dry run")
	}
}

// wantTriedOnTheScope fails the test unless the page step of the sweep is dangerous and a try on one
// page says to try the scope.
func wantTriedOnTheScope(t *testing.T, owner *user, id string) {
	t.Helper()
	rule := owner.ok("GET", "/api/v1/rules/"+id, nil)
	if steps, _ := rule["dangerous_steps"].([]any); len(steps) != 1 {
		t.Fatalf("a page step of a sweep is not dangerous: %v", rule["dangerous_steps"])
	}
	if got := owner.ok("POST", "/api/v1/rules/"+id+"/test", map[string]any{})["outcome"]; got != "test_the_scope" {
		t.Fatalf("a try on one page of a sweep says %v", got)
	}
}

func TestADryRunOfTheScopeThatTheRuleOutranIsNotCounted(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	definition := sweepRule("", map[string]any{"type": "archive"})
	id := owner.ruleOff(space, "Archive", definition)
	status, out := owner.do("POST", "/api/v1/rules/"+id+"/test", map[string]any{"scope": true})
	if status != http.StatusAccepted {
		t.Fatalf("%d %s", status, out)
	}
	// The steps change before the worker tries them.
	changed := sweepRule("", map[string]any{"type": "delete"})
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Archive", false, changed))
	e.settle()
	var job string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT result->>'outcome' FROM jobs WHERE kind = $1", automation.JobSweepTest).Scan(&job); err != nil {
		t.Fatal(err)
	}
	if job != "rule_changed" {
		t.Fatalf("a dry run of steps that changed says %q", job)
	}
	if n := e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND dry_run_at IS NOT NULL", id); n != 0 {
		t.Fatal("a dry run of steps that changed was counted")
	}
}

func TestTheConditionsASweepPushesFindWhatJudgingEachPageFinds(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	other := e.user("other@example.com", identity.PermUseProduct)
	owner.grant(space, "user", other.id, "editor")
	parent := owner.page(space, nil, "Parent", "x")
	child := owner.page(space, parent, "Child", "x")
	byOther := other.page(space, nil, "By other", "x")
	labelled(owner, "archive", parent, byOther)
	e.sql("UPDATE pages SET created_at = now() - interval '30 days' WHERE id = $1", child)
	group := owner.groupWith("Writers", other)
	leaves := map[string]map[string]any{
		"label":        {"kind": "has_label", "value": "Archive "},
		"space":        {"kind": "in_space", "value": space},
		"space upper":  {"kind": "in_space", "value": upper(space)},
		"below":        {"kind": "below_page", "value": parent},
		"below upper":  {"kind": "below_page", "value": upper(parent)},
		"author":       {"kind": "created_by", "value": other.id},
		"older":        {"kind": "older_than", "days": 10},
		"group":        {"kind": "member_of", "value": group},
		"all of two":   {"kind": "all", "items": []any{map[string]any{"kind": "has_label", "value": "archive"}, map[string]any{"kind": "created_by", "value": other.id}}},
		"label and no": {"kind": "all", "items": []any{map[string]any{"kind": "has_label", "value": "archive"}, map[string]any{"kind": "not", "items": []any{map[string]any{"kind": "created_by", "value": other.id}}}}},
	}
	// The space holds its home page, Plan, Parent with Child below it, and By other.
	expected := map[string]float64{"label": 2, "space": 5, "space upper": 0, "below": 1, "below upper": 1, "author": 1,
		"older": 1, "group": 1, "all of two": 1, "label and no": 1}
	for name, leaf := range leaves {
		pushed, judged, ok := pushedAndJudged(owner, space, name, leaf)
		if !ok {
			t.Errorf("%s: a dry run did not run", name)
			continue
		}
		if pushed != judged || pushed != expected[name] {
			t.Errorf("%s: the pushed listing finds %v pages, judging each page finds %v, want %v", name, pushed, judged, expected[name])
		}
	}
	// The pushed condition is answered by the listing: the pages without the label are never looked at.
	tried := owner.scopeTest(owner.ruleOff(space, "Looked at", weekly(map[string]any{"type": "for_each", "set": scopeOf("space"),
		"when": map[string]any{"kind": "has_label", "value": "archive"}, "steps": []any{labelStep("x")}})))
	if got := tried["scope"].(map[string]any)["looked_at"]; got != float64(2) {
		t.Fatalf("a sweep with a pushed label looked at %v pages, want the 2 with the label", got)
	}
}

// pushedAndJudged counts the pages the dry run of a sweep with the condition would act on, once
// with the condition as it is, which the listing answers, and once inside an any group, which is
// judged on every page. ok is false when either dry run did not run.
func pushedAndJudged(owner *user, space, name string, leaf map[string]any) (pushed, judged float64, ok bool) {
	pushedRule := weekly(map[string]any{"type": "for_each", "set": scopeOf("space"), "when": leaf, "steps": []any{labelStep("x")}})
	judgedRule := weekly(map[string]any{"type": "for_each", "set": scopeOf("space"),
		"when": map[string]any{"kind": "any", "items": []any{leaf}}, "steps": []any{labelStep("x")}})
	// The test asks for more dry runs than a person may in an hour: the earlier ones are made older.
	owner.e.sql("UPDATE jobs SET created_at = now() - interval '2 hours' WHERE kind = $1", automation.JobSweepTest)
	pushed, pushedOK := touchedPages(owner, owner.ruleOff(space, "Pushed "+name, pushedRule))
	judged, judgedOK := touchedPages(owner, owner.ruleOff(space, "Judged "+name, judgedRule))
	return pushed, judged, pushedOK && judgedOK
}

// groupWith makes a group of the instance with these members, and gives its id.
func (u *user) groupWith(name string, members ...*user) string {
	u.e.t.Helper()
	group := u.ok("POST", "/api/v1/admin/groups", map[string]any{"name": name})["id"].(string)
	for _, m := range members {
		if status, out := u.do("PUT", "/api/v1/admin/groups/"+group+"/members/"+m.id, nil); status != http.StatusNoContent {
			u.e.t.Fatalf("adding a member: %d %s", status, out)
		}
	}
	return group
}

func upper(id string) string {
	out := []byte(id)
	for i, c := range out {
		if c >= 'a' && c <= 'f' {
			out[i] = c - 'a' + 'A'
		}
	}
	return string(out)
}

// touchedPages is how many pages the dry run over the scope says the step would act on, and
// whether the dry run ran at all.
func touchedPages(u *user, id string) (float64, bool) {
	u.e.t.Helper()
	tried := u.scopeTest(id)
	touches, _ := tried["touches"].([]any)
	if len(touches) != 1 {
		u.e.t.Logf("the dry run says %v; the rule has %v", tried, u.ok("GET", "/api/v1/rules/"+id, nil)["problems"])
		return 0, false
	}
	return touches[0].(map[string]any)["pages"].(float64), true
}

func TestEachScopeGoesThroughOnlyItsPagesThatItsAccountSees(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	parent := owner.page(space, nil, "Parent", "x")
	child := owner.page(space, parent, "Child", "x")
	budget := owner.page(space, nil, "Budget plan", "x")
	hidden := owner.page(space, parent, "Budget hidden", "x")
	labelled(owner, "policy", budget, hidden)
	owner.restrict(hidden, "view", owner.id)
	e.settle()
	scopes := map[string]struct {
		set  map[string]any
		want []string
	}{
		"below":    {map[string]any{"kind": "scope", "of": "below", "page_id": parent}, []string{child}},
		"criteria": {map[string]any{"kind": "scope", "of": "criteria", "criteria": []any{map[string]any{"kind": "label", "value": "policy"}}}, []string{budget}},
		"query":    {map[string]any{"kind": "scope", "of": "query", "language": "search", "query": "budget"}, []string{budget}},
	}
	for name, scope := range scopes {
		id := second.sweepOn(space, "Mark "+name, weekly(forEachStep(scope.set, labelStep(name))))
		runNow(t, e, id)
		got := []string{}
		for _, p := range pagesOfSpace(e, space) {
			if hasLabel(owner, p, name) {
				got = append(got, p)
			}
		}
		if len(got) != len(scope.want) || got[0] != scope.want[0] {
			t.Errorf("%s: the sweep marked %v, want %v", name, got, scope.want)
		}
		if state, report, _ := sweepRun(e, id); state != "done" || report != "" {
			t.Errorf("%s: the run ended %s %q", name, state, report)
		}
	}
}

func TestASweepOverAQueryThatNamesAnAuthorItsAccountMayNotNameDoesNotRun(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	if may, err := e.app.Identity().HasGlobalPermission(context.Background(), uuid.MustParse(second.id), identity.PermViewProfiles); err != nil || may {
		t.Fatalf("the test wants an account that may not look at profiles: %v %v", may, err)
	}
	set := map[string]any{"kind": "scope", "of": "query", "language": "search", "query": "author:owner"}
	id := second.ruleOff(space, "Mark", weekly(forEachStep(set, labelStep("seen"))))
	tried := second.scopeTest(id)
	if tried["outcome"] != "author_not_allowed" || tried["counted"] != false {
		t.Fatalf("the dry run says %v", tried)
	}
	// Switched on as a script with database access could: the run must still refuse the query.
	e.sql("UPDATE automation_rules SET enabled = true WHERE id = $1", id)
	runNow(t, e, id)
	state, report, _ := sweepRun(e, id)
	if state != "failed" || report != "author_not_allowed" {
		t.Fatalf("the run ended %s %q", state, report)
	}
}

func TestASweepThatBeganAfterAPageGoesRoundAndStopsWhereItBegan(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 2})
	manyPages(owner, space, 3)
	list := pagesOfSpace(e, space)
	id := owner.sweepOn(space, "Comment", sweepRule("", map[string]any{"type": "add_comment", "text": "Seen."}))
	var middle string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT id::text FROM pages WHERE space_id = $1 ORDER BY id OFFSET 2 LIMIT 1", space).Scan(&middle); err != nil {
		t.Fatal(err)
	}
	e.sql("UPDATE automation_rules SET sweep_after = $2 WHERE id = $1", id, middle)
	runNow(t, e, id)
	state, report, sweep := sweepRun(e, id)
	if state != "done" || report != "" || sweep["looked"] != float64(len(list)) {
		t.Fatalf("the run ended %s %q with %v", state, report, sweep)
	}
	for _, p := range list {
		if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", p); n != 1 {
			t.Fatalf("page %s has %d comments, want one", p, n)
		}
	}
	if n := e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND sweep_after IS NULL", id); n != 1 {
		t.Fatal("a sweep through its whole scope left a place for the next run")
	}
}

// startSweep starts a run of a rule that sweeps and does its first parts: the run, the steps before
// the sweep, and as many batches as asked.
func startSweep(t *testing.T, e *env, id string, batches int) string {
	t.Helper()
	ctx := context.Background()
	e.sql("UPDATE automation_rules SET next_run_at = now() - interval '1 minute' WHERE id = $1", id)
	if err := e.app.Automation().RunSchedules(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 + batches {
		if _, err := e.app.Jobs().RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var run string
	if err := e.app.Pool().QueryRow(ctx, "SELECT id::text FROM automation_runs WHERE rule_id = $1", id).Scan(&run); err != nil {
		t.Fatal(err)
	}
	return run
}

func TestAJobThatDoesNotOwnARunningSweepDoesNothing(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 1})
	manyPages(owner, space, 3)
	list := pagesOfSpace(e, space)
	id := owner.sweepOn(space, "Comment", sweepRule("", map[string]any{"type": "add_comment", "text": "Seen."}))
	run := startSweep(t, e, id, 1)
	// A copy of a batch of the running sweep, which it never handed on to. It is older than the job
	// the sweep handed on to, so a worker takes it first.
	e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by, created_at) VALUES (gen_random_uuid(), $1, 'queued',
		jsonb_build_object('run_id', $2::text), $3, now() - interval '1 hour')`, automation.JobSweep, run, owner.id)
	if _, err := e.app.Jobs().RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := e.count("SELECT count(*) FROM comments c JOIN pages p ON p.id = c.page_id WHERE p.space_id = $1", space); n != 1 {
		t.Fatalf("the job that does not own the sweep acted: %d comments after one batch", n)
	}
	e.settle()
	for _, p := range list {
		if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", p); n != 1 {
			t.Fatalf("page %s has %d comments with a second job of the sweep", p, n)
		}
	}
	if state, report, _ := sweepRun(e, id); state != "done" || report != "" {
		t.Fatalf("the run ended %s %q", state, report)
	}
}

func TestASweepWhoseOwnerIsGoneIsTakenOverOnce(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 1})
	manyPages(owner, space, 3)
	list := pagesOfSpace(e, space)
	id := owner.sweepOn(space, "Comment", sweepRule("", map[string]any{"type": "add_comment", "text": "Seen."}))
	run := startSweep(t, e, id, 1)
	// The run names a job that no longer exists: the queued job is not its owner.
	e.sql(`UPDATE automation_runs SET sweep = jsonb_set(sweep, '{job}', to_jsonb(gen_random_uuid()::text)) WHERE id = $1`, run)
	e.settle()
	if state, _, _ := sweepRun(e, id); state != "running" {
		t.Fatalf("a job that does not own the sweep moved it on: the run is %s", state)
	}
	ctx := context.Background()
	if err := e.app.Automation().ResumeSweeps(ctx); err != nil {
		t.Fatal(err)
	}
	// A second look finds the run owned by the job the first queued.
	if err := e.app.Automation().ResumeSweeps(ctx); err != nil {
		t.Fatal(err)
	}
	e.settle()
	state, report, sweep := sweepRun(e, id)
	if state != "done" || report != "" || sweep["resumes"] != float64(1) {
		t.Fatalf("the run ended %s %q with %v", state, report, sweep)
	}
	for _, p := range list {
		if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", p); n != 1 {
			t.Fatalf("page %s has %d comments after the take-over", p, n)
		}
	}
}

func TestTwoNodesThatClaimAtOnceNeverRunMoreOfAGroupThanItAllows(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := ruleTeam(t, e)
	const kind = "test.slow"
	// Many nodes at once, so that claims that are not taken one after the other overlap.
	const nodes = 24
	for range nodes {
		e.sql("INSERT INTO jobs (id, kind, status, created_by) VALUES (gen_random_uuid(), $1, 'queued', $2)", kind, owner.id)
	}
	slow := &slowNodes{release: make(chan struct{})}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range nodes {
		s := slow.node(e, kind)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			slow.claim(t, s)
		}()
	}
	close(start)
	deadline := time.Now().Add(20 * time.Second)
	for slow.idle.Load()+slow.inside.Load() < nodes && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	close(slow.release)
	wg.Wait()
	if most := slow.most.Load(); most != 2 || slow.idle.Load() != nodes-2 {
		t.Fatalf("%d ran at once and %d nodes found the group full; want 2 and %d", most, slow.idle.Load(), nodes-2)
	}
}

// slowNodes are nodes whose job of a group of two holds until it is released. They count the jobs
// running at once, the most that ever did, and the nodes that found nothing to claim.
type slowNodes struct {
	inside, most, idle atomic.Int32
	release            chan struct{}
}

// node is one node with the handler of the group and its limit.
func (n *slowNodes) node(e *env, kind string) *jobs.Service {
	s := jobs.NewService(e.app.Pool(), slog.New(slog.DiscardHandler))
	s.Register(kind, func(context.Context, jobs.Job) (any, error) {
		n.enter()
		<-n.release
		n.inside.Add(-1)
		return nil, nil
	})
	s.Limit(jobs.Group{Name: "test.slow", Kinds: []string{kind}, Max: 2})
	return s
}

// enter counts a job that starts, and keeps the most that ran at once.
func (n *slowNodes) enter() {
	now := n.inside.Add(1)
	for {
		m := n.most.Load()
		if now <= m || n.most.CompareAndSwap(m, now) {
			return
		}
	}
}

// claim lets the node claim one job, and counts it as idle when it found none.
func (n *slowNodes) claim(t *testing.T, s *jobs.Service) {
	ran, err := s.RunOnce(context.Background())
	if err != nil {
		t.Error(err)
	}
	if !ran {
		n.idle.Add(1)
	}
}
func TestAClaimOfAGroupWaitsWhileAnotherNodeCountsTheGroup(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := ruleTeam(t, e)
	ctx := context.Background()
	const kind = "test.slow"
	e.sql("INSERT INTO jobs (id, kind, status, created_by) VALUES (gen_random_uuid(), $1, 'queued', $2)", kind, owner.id)
	var entered atomic.Bool
	s := jobs.NewService(e.app.Pool(), slog.New(slog.DiscardHandler))
	s.Register(kind, func(context.Context, jobs.Job) (any, error) { entered.Store(true); return nil, nil })
	s.Limit(jobs.Group{Name: "test.slow", Kinds: []string{kind}, Max: 2})
	// Another node is between counting the group and claiming its job.
	other, err := e.app.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Ends the other node's transaction if the test stops early, so the pool can close. After the
	// commit, Rollback only says the transaction is closed, which is no error of the test.
	defer func() { _ = other.Rollback(ctx) }()
	if _, err := other.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('jobs-group:' || $1, 0))", "test.slow"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.RunOnce(ctx)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("a claim of the group did not wait for the other node's count: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := other.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || !entered.Load() {
		t.Fatalf("the claim did not go on once the other node was done: %v %v", err, entered.Load())
	}
}

func TestADryRunOfSomeoneWhoDoesNotHoldTheRuleReadsAsThemAndDoesNotCount(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	hidden := owner.page(space, nil, "Hidden", "x")
	owner.restrict(hidden, "view", owner.id)
	all := float64(len(pagesOfSpace(e, space)))
	id := owner.ruleOff(space, "Mark", sweepRule("", labelStep("seen")))
	tried := second.scopeTest(id)
	if tried["counted"] != false || tried["scope"].(map[string]any)["looked_at"] != all-1 {
		t.Fatalf("the dry run of someone who does not hold the rule says %v", tried)
	}
	if got := owner.scopeTest(id)["scope"].(map[string]any)["looked_at"]; got != all {
		t.Fatalf("the holder's dry run looked at %v pages, want %v", got, all)
	}
}
