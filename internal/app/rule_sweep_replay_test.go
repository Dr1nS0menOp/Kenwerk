// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jobs"
)

// Spec 121, wave AU13: a sweep that a worker left halfway goes on from the place it stored, as if
// it had never stopped.

// stopWorkerAtLine makes the database refuse the write of a sweep once its batch would hold this
// many lines, as a worker that stops halfway through a batch leaves it: the lines before are stored,
// the step of that line is not.
func stopWorkerAtLine(e *env, lines int) {
	e.t.Helper()
	e.sql(`CREATE FUNCTION stop_the_worker() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF jsonb_array_length(NEW.sweep->'lines') >= ` + strconv.Itoa(lines) + ` THEN
				RAISE EXCEPTION 'the worker stopped';
			END IF;
			RETURN NEW;
		END $$`)
	e.sql("CREATE TRIGGER stop_the_worker BEFORE UPDATE ON automation_runs FOR EACH ROW EXECUTE FUNCTION stop_the_worker()")
}

// workerBack lets the writes of a sweep through again.
func workerBack(e *env) {
	e.t.Helper()
	e.sql("DROP TRIGGER stop_the_worker ON automation_runs")
}

// resumeSweeps runs the task that goes on with stopped sweeps, and lets the workers finish.
func resumeSweeps(t *testing.T, e *env) {
	t.Helper()
	if err := e.app.Automation().ResumeSweeps(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.settle()
}

// failQueuedBatches leaves the queued jobs of sweeps failed, as the jobs queue leaves those of a
// worker that stopped.
func failQueuedBatches(e *env) {
	e.t.Helper()
	e.sql("UPDATE jobs SET status = 'failed' WHERE kind = $1 AND status = 'queued'", automation.JobSweep)
}

func TestAJobPutBackForLaterRestsAsLongAsItsHandlerAsked(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := ruleTeam(t, e)
	const kind = "test.later"
	node := jobs.NewService(e.app.Pool(), slog.New(slog.DiscardHandler))
	tries := 0
	node.Register(kind, func(context.Context, jobs.Job) (any, error) {
		tries++
		return nil, jobs.NotYetFor(time.Hour)
	})
	e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by) VALUES (gen_random_uuid(), $1, 'queued', '{}', $2)`, kind, owner.id)
	ctx := context.Background()
	if _, err := node.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// Two seconds pass: a job put back for the ordinary second of rest would be taken again.
	e.sql("UPDATE jobs SET started_at = started_at - interval '2 seconds' WHERE kind = $1", kind)
	if ran, err := node.RunOnce(ctx); err != nil || ran {
		t.Fatalf("a job put back for an hour was taken again after two seconds: %v %v", ran, err)
	}
	if tries != 1 || e.count("SELECT count(*) FROM jobs WHERE kind = $1 AND status = 'queued'", kind) != 1 {
		t.Fatalf("the job was tried %d times and is not waiting in the queue", tries)
	}
}

func TestAStepThatFailedBeforeTheWorkerStoppedKeepsTheStepsAfterItFromThePage(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	stranger := e.user("stranger@example.com", identity.PermUseProduct)
	manyPages(owner, space, 2)
	list := pagesOfSpace(e, space)
	// The new owner cannot see the pages, so the first step fails on each; the second must then
	// never run there.
	id := owner.sweepOn(space, "Hand over", sweepRule("", map[string]any{"type": "set_owner", "target_id": stranger.id}, labelStep("handed")))
	stopWorkerAtLine(e, 2)
	runNow(t, e, id)
	workerBack(e)
	resumeSweeps(t, e)
	if got := countLabelled(owner, list, "handed"); got != 0 {
		t.Fatalf("the step after a failed step ran on %d pages once the sweep went on", got)
	}
	state, _, sweep := sweepRun(e, id)
	if state != "done" || sweep["failed_in_a_row"] != float64(len(list)) {
		t.Fatalf("the run ended %s with %v, want %d failures in a row", state, sweep, len(list))
	}
}

func TestAPageThatWasHalfDoneWhenTheWorkerStoppedIsCountedOnce(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	manyPages(owner, space, 2)
	list := pagesOfSpace(e, space)
	id := owner.sweepOn(space, "Mark", sweepRule("", labelStep("first"), labelStep("second")))
	// The worker stops between the two steps of the first page.
	stopWorkerAtLine(e, 2)
	runNow(t, e, id)
	workerBack(e)
	resumeSweeps(t, e)
	wantSweep(t, e, id, sweepEnded{state: "done", looked: len(list)})
	if got := countLabelled(owner, list, "second"); got != len(list) {
		t.Fatalf("%d of %d pages got the second step", got, len(list))
	}
}

func TestASweepThatGoesOnAfterEachStopIsNotEndedAsStoppedWorking(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 1})
	manyPages(owner, space, 5)
	list := pagesOfSpace(e, space)
	id := owner.sweepOn(space, "Mark", sweepRule("", labelStep("seen")))
	startSweep(t, e, id, 1)
	// Four times the worker stops, and each time the next one does a batch before the next stop.
	for range 4 {
		failQueuedBatches(e)
		if err := e.app.Automation().ResumeSweeps(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := e.app.Jobs().RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	e.settle()
	state, report, sweep := sweepRun(e, id)
	if state != "done" || report != "" || sweep["resumes"] != float64(4) {
		t.Fatalf("a sweep that went on after each stop ended %s %q with %v", state, report, sweep)
	}
	if got := countLabelled(owner, list, "seen"); got != len(list) {
		t.Fatalf("%d of %d pages were marked", got, len(list))
	}
}

func TestASweepThatStopsFourTimesWithoutGoingOnEndsAsStoppedWorking(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 1})
	manyPages(owner, space, 3)
	id := owner.sweepOn(space, "Mark", sweepRule("", labelStep("seen")))
	startSweep(t, e, id, 1)
	for range 4 {
		failQueuedBatches(e)
		if err := e.app.Automation().ResumeSweeps(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	state, report, _ := sweepRun(e, id)
	if state != "failed" || report != "sweep_stopped_working" {
		t.Fatalf("a sweep whose every new job stopped at once ended %s %q", state, report)
	}
}

func TestTakingOverASweepKeepsWhatItsLastJobStoredMeanwhile(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 1})
	manyPages(owner, space, 2)
	id := owner.sweepOn(space, "Mark", sweepRule("", labelStep("seen")))
	run := startSweep(t, e, id, 1)
	failQueuedBatches(e)
	// The job the queue gave up on still stores a line, after the take-over read the run and before
	// it wrote it.
	e.sql(`CREATE FUNCTION a_late_line() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			UPDATE automation_runs SET sweep = jsonb_set(sweep, '{lines}', (sweep->'lines') || '[{"key": "late"}]'::jsonb)
				WHERE id = (NEW.payload->>'run_id')::uuid;
			RETURN NEW;
		END $$`)
	e.sql(`CREATE TRIGGER a_late_line AFTER INSERT ON jobs FOR EACH ROW WHEN (NEW.kind = 'automation.sweep') EXECUTE FUNCTION a_late_line()`)
	if err := e.app.Automation().ResumeSweeps(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.sql("DROP TRIGGER a_late_line ON jobs")
	if n := e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND sweep->'lines' @> '[{"key": "late"}]'`, run); n != 1 {
		t.Fatal("the take-over wrote over a line stored meanwhile")
	}
	if n := e.count("SELECT count(*) FROM automation_runs WHERE id = $1 AND (sweep->>'resumes')::int = 1", run); n != 1 {
		t.Fatal("the take-over did not count itself")
	}
}

func TestARunThatIsStartedTwiceHandsItsSweepOnOnce(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	id := owner.sweepOn(space, "Mark", sweepRule("", labelStep("seen")))
	ctx := context.Background()
	e.sql("UPDATE automation_rules SET next_run_at = now() - interval '1 minute' WHERE id = $1", id)
	if err := e.app.Automation().RunSchedules(ctx); err != nil {
		t.Fatal(err)
	}
	var run uuid.UUID
	if err := e.app.Pool().QueryRow(ctx, "SELECT id FROM automation_runs WHERE rule_id = $1", id).Scan(&run); err != nil {
		t.Fatal(err)
	}
	// A worker that stopped after it handed the run on gives it to another, which starts it again.
	for range 2 {
		if err := e.app.Automation().Execute(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count("SELECT count(*) FROM jobs WHERE kind = $1 AND payload->>'run_id' = $2", automation.JobSweep, run.String()); n != 1 {
		t.Fatalf("a run started twice queued %d first jobs of its sweep, want one", n)
	}
}

func TestOneRunWhoseSweepCannotBeReadDoesNotKeepTheOthersFromGoingOn(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 1})
	manyPages(owner, space, 2)
	good := owner.sweepOn(space, "Good", sweepRule("", labelStep("good")))
	bad := owner.sweepOn(space, "Bad", sweepRule("", labelStep("bad")))
	startSweep(t, e, good, 1)
	failQueuedBatches(e)
	badRun := startSweep(t, e, bad, 0)
	failQueuedBatches(e)
	e.sql(`UPDATE automation_runs SET sweep = '{"job": 5}' WHERE id = $1`, badRun)
	if err := e.app.Automation().ResumeSweeps(context.Background()); err == nil {
		t.Fatal("a sweep that cannot be read was passed over without a word")
	}
	e.settle()
	if state, report, _ := sweepRun(e, good); state != "done" || report != "" {
		t.Fatalf("beside a sweep that cannot be read, the other ended %s %q", state, report)
	}
}

func TestAConditionThatCannotBeJudgedIsNotedOnceInTheRun(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Batch: 1})
	manyPages(owner, space, 3)
	step := forEachStep(scopeOf("space"), labelStep("seen"))
	step["when"] = comparison("{page.title}", "greater", "5")
	id := owner.sweepOn(space, "Mark", weekly(step))
	runNow(t, e, id)
	if n := e.count(`SELECT count(*) FROM automation_runs r, jsonb_array_elements(r.steps) s
		WHERE r.rule_id = $1 AND s->>'key' LIKE '%.unjudged'`, id); n != 1 {
		t.Fatalf("a condition that cannot be judged is noted %d times in the run, want once", n)
	}
}
