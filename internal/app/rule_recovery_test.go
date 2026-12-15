// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// leaveRunsRunning stands in for a worker that stopped while it ran every queued run of a rule:
// the jobs are running with a heartbeat minutes old, and their runs are running.
func (e *env) leaveRunsRunning() {
	e.t.Helper()
	e.sql(`UPDATE jobs SET status = 'running', started_at = now() - interval '3 minutes', heartbeat_at = now() - interval '3 minutes'
		WHERE kind = 'automation.run' AND status = 'queued'`)
	e.sql("UPDATE automation_runs SET state = 'running' WHERE state = 'queued'")
}

func (e *env) failStaleJobs() {
	e.t.Helper()
	if err := e.app.Jobs().FailStale(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

// A run that a stopped worker left is run once more: its steps are stored as they finish, so the
// run goes on where it stopped and repeats nothing.
func TestARunAStoppedWorkerLeftRunsOnceMore(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "discussed"}))
	reader.comment(page, "hello")
	if err := e.app.DeliverEvents(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.leaveRunsRunning()
	e.failStaleJobs()
	e.settle()
	runs := owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)
	if len(runs) != 1 || runs[0].(map[string]any)["state"] != "done" {
		t.Fatalf("runs %v", runs)
	}
	if got := labelsOf(owner, page); len(got) != 1 || got[0] != "discussed" {
		t.Fatalf("labels %v", got)
	}
}

// hangingFirstCall is a receiver whose first call hangs until its caller gives it up, or the test
// ends; it says on calling when that call came, and counts the calls.
func hangingFirstCall(t *testing.T) (slow *httptest.Server, calling <-chan struct{}, calls *atomic.Int32) {
	t.Helper()
	came, released := make(chan struct{}, 1), make(chan struct{})
	calls = new(atomic.Int32)
	slow = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 1 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body) // only then does the server notice that the caller hung up
		came <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-released:
		}
	}))
	t.Cleanup(slow.Close)
	t.Cleanup(func() { close(released) }) // runs first, so Close does not wait for the hanging call
	return slow, came, calls
}

// workUntilStopped delivers the events and runs the jobs, as settle does, until stopping ends,
// and then says how it ended.
func (e *env) workUntilStopped(stopping context.Context) <-chan error {
	ran := make(chan error, 1)
	go func() {
		for range 20 {
			// The events go out whether or not the worker stops.
			if err := e.app.DeliverEvents(context.WithoutCancel(stopping)); err != nil {
				ran <- err
				return
			}
			for {
				more, err := e.app.Jobs().RunOnce(stopping)
				if stopping.Err() != nil || err != nil {
					ran <- err
					return
				}
				if !more {
					break
				}
			}
		}
		ran <- nil
	}()
	return ran
}

// A run whose worker stops gracefully while a step is under way, as at an upgrade, is queued
// once more at once, and the next worker finishes it.
func TestARunWhoseWorkerStopsGracefullyIsQueuedOnceMore(t *testing.T) {
	e, owner, space, page, _ := hookTeam(t)
	slow, calling, calls := hangingFirstCall(t)
	id := owner.ruleOn(space, "Call", onComment(map[string]any{"type": "webhook", "address": slow.URL + "/rule", "body": `{"title":"{page.title}"}`}), page)
	owner.comment(page, "hello")
	stopping, stop := context.WithCancel(context.Background())
	ran := e.workUntilStopped(stopping)
	select {
	case <-calling:
	case err := <-ran:
		t.Fatalf("the jobs ended without the call of the run: %v", err)
	}
	stop()
	if err := <-ran; err != nil {
		t.Fatal(err)
	}
	run := owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)[0].(map[string]any)
	if run["state"] != "queued" {
		t.Fatalf("after the stop the run is %v", run["state"])
	}
	e.settle()
	run = owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)[0].(map[string]any)
	if run["state"] != "done" || calls.Load() != 2 {
		t.Fatalf("the run is %v after %d calls", run["state"], calls.Load())
	}
}

// A step that cannot be done twice without a second result, such as a comment, and that was
// under way when its worker stopped, is not done again when the run goes on: it may have been
// done already. The log says it was interrupted, and the steps after it run.
func TestARetriedRunDoesNotRepeatAStepThatWasUnderWay(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Echo", onComment(map[string]any{"type": "add_comment", "text": "again"},
		map[string]any{"type": "add_label", "label": "discussed"}))
	reader.comment(page, "hello")
	if err := e.app.DeliverEvents(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.leaveRunsRunning()
	// The worker had begun the comment when it stopped.
	e.sql(`UPDATE automation_runs SET steps = jsonb_build_array(jsonb_build_object(
		'key', '0:' || (context->>'page_id'), 'action', 'add_comment', 'state', 'started', 'page_id', context->>'page_id'))`)
	e.failStaleJobs()
	e.settle()
	run := owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)[0].(map[string]any)
	if run["state"] != "done" {
		t.Fatalf("run %v", run)
	}
	if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", page); n != 1 {
		t.Fatalf("%d comments: the step under way was done again", n)
	}
	if got := labelsOf(owner, page); len(got) != 1 || got[0] != "discussed" {
		t.Fatalf("the step after it did not run: labels %v", got)
	}
	if n := e.count("SELECT count(*) FROM automation_runs, jsonb_array_elements(steps) s WHERE s->>'state' = 'interrupted'"); n != 1 {
		t.Fatalf("%d steps are told as interrupted", n)
	}
}

// A step that a graceful stop cuts off before it is done is logged as it ended, not as under way,
// so the run that goes on does it: it was never done.
func TestAStepAGracefulStopCutOffIsDoneWhenTheRunGoesOn(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Echo", onComment(map[string]any{"type": "add_comment", "text": "again"}))
	reader.comment(page, "hello")
	e.cutOffTheFirstCommentAndGoOn()
	if run := firstRunOf(owner, id); run["state"] != "done" {
		t.Fatalf("run %v", run)
	}
	if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", page); n != 2 {
		t.Fatalf("%d comments: the step the stop cut off was not done when the run went on", n)
	}
}

// The same holds for a step inside a For each step.
func TestAStepOfAForEachAGracefulStopCutOffIsDoneWhenTheRunGoesOn(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	child := owner.page(space, page, "Child", "x")
	id := owner.rule(space, "Echo below", onComment(forEachStep(map[string]any{"kind": "related", "related": "children"},
		map[string]any{"type": "add_comment", "text": "again"})))
	reader.comment(page, "hello")
	e.cutOffTheFirstCommentAndGoOn()
	if run := firstRunOf(owner, id); run["state"] != "done" {
		t.Fatalf("run %v", run)
	}
	if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", child); n != 1 {
		t.Fatalf("%d comments: the step the stop cut off was not done when the run went on", n)
	}
}

// cutOffTheFirstCommentAndGoOn has the next comment written, the one of a rule, wait until a
// graceful stop of the worker cuts it off, and then lets the next worker finish the runs.
func (e *env) cutOffTheFirstCommentAndGoOn() {
	e.t.Helper()
	e.sql("CREATE SEQUENCE slow_once")
	e.sql(`CREATE FUNCTION slow_once() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF nextval('slow_once') = 1 THEN
				PERFORM pg_sleep(30);
			END IF;
			RETURN NEW;
		END $$`)
	e.sql("CREATE TRIGGER slow_once BEFORE INSERT ON comments FOR EACH ROW EXECUTE FUNCTION slow_once()")
	stopping, stop := context.WithCancel(context.Background())
	ran := e.workUntilStopped(stopping)
	e.waitForASleepingStatement()
	stop()
	if err := <-ran; err != nil {
		e.t.Fatal(err)
	}
	e.settle()
}

// firstRunOf is the first run of a rule: the comment of a rule starts a run of its own.
func firstRunOf(owner *user, rule string) map[string]any {
	runs := owner.ok("GET", "/api/v1/rules/"+rule+"/runs", nil)["runs"].([]any)
	return runs[len(runs)-1].(map[string]any)
}

// waitForASleepingStatement waits until a statement of the test's database sleeps in pg_sleep.
func (e *env) waitForASleepingStatement() {
	e.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if e.count("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event = 'PgSleep'") > 0 {
			return
		}
	}
	e.t.Fatal("no statement came to sleep")
}

// A step that cannot be done twice is written to the log as under way before it is done, so a
// worker that stops in between leaves a trace of it.
func TestAStepThatCannotBeDoneTwiceIsLoggedBeforeItIsDone(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.rule(space, "Echo", onComment(map[string]any{"type": "add_comment", "text": "again"}))
	// As the comment of the rule is written, a trigger checks that the log already holds the step
	// as under way, and refuses the comment when it does not.
	e.sql(`CREATE FUNCTION stop_the_worker() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NOT EXISTS (SELECT 1 FROM automation_runs, jsonb_array_elements(steps) s WHERE s->>'state' = 'started') THEN
				RAISE EXCEPTION 'the step was not logged before it was done';
			END IF;
			RETURN NEW;
		END $$`)
	reader.comment(page, "hello")
	e.sql("CREATE TRIGGER stop_the_worker BEFORE INSERT ON comments FOR EACH ROW EXECUTE FUNCTION stop_the_worker()")
	e.settle()
	if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", page); n != 2 {
		t.Fatalf("%d comments: the comment of the rule was refused, as it was not logged before it was done", n)
	}
}

// A run that ended while a late job of it waited, as a run failed as interrupted, stays as it
// ended: a late worker neither runs it again nor writes over its end.
func TestARunThatEndedStaysAsItEndedWhenALateJobRunsIt(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "discussed"}))
	reader.comment(page, "hello")
	if err := e.app.DeliverEvents(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.sql("UPDATE automation_runs SET state = 'failed', report = 'interrupted', finished_at = now()")
	e.settle()
	run := owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)[0].(map[string]any)
	if run["state"] != "failed" || run["report"] != "interrupted" {
		t.Fatalf("the late job changed the ended run: %v", run)
	}
	if got := labelsOf(owner, page); len(got) != 0 {
		t.Fatalf("the late job ran the ended run: labels %v", got)
	}
}

// A worker whose run ends without it while it works, as when the run was settled as left, stops
// at its next write: it does none of the steps after it.
func TestALateWorkerStopsOnceItsRunEnded(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Echo", onComment(map[string]any{"type": "add_comment", "text": "again"},
		map[string]any{"type": "add_label", "label": "discussed"}))
	reader.comment(page, "hello")
	// As the comment of the rule is written, its run is settled without the worker.
	e.sql(`CREATE FUNCTION settle_the_run() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			UPDATE automation_runs SET state = 'failed', report = 'interrupted', finished_at = now();
			RETURN NEW;
		END $$`)
	e.sql("CREATE TRIGGER settle_the_run AFTER INSERT ON comments FOR EACH ROW EXECUTE FUNCTION settle_the_run()")
	e.settle()
	if got := labelsOf(owner, page); len(got) != 0 {
		t.Fatalf("the worker went on after its run ended: labels %v", got)
	}
	run := firstRunOf(owner, id)
	if run["state"] != "failed" || run["report"] != "interrupted" {
		t.Fatalf("the late worker changed the ended run: %v", run)
	}
}

// A run left a second time ends failed as interrupted, so it never stays running and never loops.
func TestARunLeftTwiceEndsFailedAsInterrupted(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "discussed"}))
	reader.comment(page, "hello")
	if err := e.app.DeliverEvents(context.Background()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		e.leaveRunsRunning()
		e.failStaleJobs()
	}
	run := owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)[0].(map[string]any)
	if run["state"] != "failed" || run["report"] != "interrupted" {
		t.Fatalf("run %v", run)
	}
	if n := e.count("SELECT count(*) FROM jobs WHERE kind = 'automation.run' AND status IN ('queued', 'running')"); n != 0 {
		t.Fatalf("%d jobs of the run are left", n)
	}
}

// A queued run of a rule that was deleted went with the rule; its job ends quietly as cancelled,
// and never counts as a job that failed.
func TestTheQueuedJobOfARuleThatWasDeletedEndsAsCancelled(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "discussed"}))
	reader.comment(page, "hello")
	if err := e.app.DeliverEvents(context.Background()); err != nil {
		t.Fatal(err)
	}
	owner.ok("DELETE", "/api/v1/rules/"+id, nil)
	e.settle()
	if n := e.count("SELECT count(*) FROM jobs WHERE kind = 'automation.run' AND status = 'failed'"); n != 0 {
		t.Fatalf("%d jobs of the deleted rule failed", n)
	}
	if n := e.count("SELECT count(*) FROM jobs WHERE kind = 'automation.run' AND status = 'done' AND result ? 'cancelled'"); n != 1 {
		t.Fatalf("%d jobs of the deleted rule ended as cancelled", n)
	}
}

// A job whose run is gone, such as the run of a rule that was deleted, is settled without
// complaint.
func TestAJobLeftForARunThatIsGoneIsSettled(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "discussed"}))
	reader.comment(page, "hello")
	if err := e.app.DeliverEvents(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.leaveRunsRunning()
	e.sql("DELETE FROM automation_rules WHERE id = $1", id)
	e.failStaleJobs()
	if n := e.count("SELECT count(*) FROM jobs WHERE kind = 'automation.run' AND status IN ('queued', 'running')"); n != 0 {
		t.Fatalf("%d jobs of the gone run are left", n)
	}
}
