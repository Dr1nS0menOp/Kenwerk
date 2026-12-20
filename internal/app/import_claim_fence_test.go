// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// A job writes a run only under the claim that started it, page by page and in its hand-over: a holder
// that froze, whose job was failed as left behind and claimed again, finds the run is no longer its own
// even though the run still names its job (spec 119, D49; spec 122, D50).

// confluenceRunInItsSecondJob starts an import from Confluence of three pages that hands over after
// every page, and runs its first job, which writes one page and queues the next job.
func confluenceRunInItsSecondJob(t *testing.T, key string) (e *env, admin *user, id string) {
	t.Helper()
	e, admin = confluenceSetup(t)
	e.app.Exchange().SetHandOverAfter(time.Nanosecond)
	s := newSyntheticSpace()
	s.b.Page("Extra", s.home, 1, "key-1", "<p>more</p>")
	id = admin.confluenceRead(s.b)["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": key})
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	if ran, err := e.app.Jobs().RunOnce(context.Background()); err != nil || !ran {
		t.Fatalf("%v %v", ran, err)
	}
	return e, admin, id
}

// runNextJob runs the next job in the background, and answers when it is done.
func (e *env) runNextJob() <-chan int {
	return inBackground(func() int {
		if _, err := e.app.Jobs().RunOnce(context.Background()); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
}

// moveClaimOf moves the start of the running carry-out job of a run back in tx and commits, as a new
// claim of the job after it was failed as left behind and retried does.
func (e *env) moveClaimOf(tx pgx.Tx, id string) {
	e.t.Helper()
	ctx := context.Background()
	if _, err := tx.Exec(ctx, `UPDATE jobs SET started_at = started_at - interval '1 second', heartbeat_at = now()
		WHERE kind = 'markdown_import' AND payload->>'run_id' = $1 AND status = 'running'`, id); err != nil {
		e.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		e.t.Fatal(err)
	}
}

// queuedCarryOuts counts the carry-out jobs of a run that wait.
func (e *env) queuedCarryOuts(id string) int {
	e.t.Helper()
	return e.count(`SELECT count(*) FROM jobs WHERE kind = 'markdown_import' AND payload->>'run_id' = $1 AND status = 'queued'`, id)
}

// The second job waits for the run in the transaction of its page, and meanwhile its claim is taken
// over. When it gets the run, the run still names its job, but the page is not written.
func TestAPageOfAJobWhoseClaimWasTakenOverIsNotWritten(t *testing.T) {
	e, _, id := confluenceRunInItsSecondJob(t, "STALEPG")
	items := `SELECT count(*) FROM import_items WHERE run_id = $1`
	written := e.count(items, id)
	tx, pid := e.holder()
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM import_runs WHERE id = $1 FOR NO KEY UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	next := e.runNextJob()
	e.blockedBy(pid)
	e.moveClaimOf(tx, id)
	awaitStatus(t, next, "the next job", http.StatusOK)
	if n := e.count(items, id); n != written {
		t.Fatalf("a job whose claim was taken over wrote %d pages", n-written)
	}
	if n := e.queuedCarryOuts(id); n != 0 {
		t.Fatalf("a job whose claim was taken over handed the run over to %d jobs", n)
	}
}

// A transaction of the test holds the space as its purge does. The page of the import waits for the
// space before it holds the run, as the purge takes the space before the run, so the two never wait for
// each other in a circle: while the page waits, the run is free.
func TestAPageWaitsForItsSpaceBeforeItHoldsTheRun(t *testing.T) {
	e, _, id := confluenceRunInItsSecondJob(t, "SPACEFIRST")
	ctx := context.Background()
	tx, pid := e.holder()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM spaces WHERE id = (SELECT space_id FROM import_runs WHERE id = $1) FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	next := e.runNextJob()
	e.blockedBy(pid)
	err := pgx.BeginFunc(ctx, e.app.Pool(), func(probe pgx.Tx) error {
		_, err := probe.Exec(ctx, `SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE NOWAIT`, id)
		return err
	})
	if err != nil {
		t.Fatalf("a page that waits for its space already holds the run: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, next, "the next job", http.StatusOK)
}

// The second job writes its page and hands the rest over, but waits for the run in its hand-over while
// another job takes the run. It queues no job and leaves the run to the job that took it.
func TestAHandOverAfterAnotherJobTookTheRunQueuesNothing(t *testing.T) {
	e, admin, id := confluenceRunInItsSecondJob(t, "TAKENHO")
	items := `SELECT count(*) FROM import_items WHERE run_id = $1`
	written := e.count(items, id)
	tx, pid := e.holder()
	// A share of the run lets the page through, but not the hand-over, which changes the run.
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM import_runs WHERE id = $1 FOR SHARE`, id); err != nil {
		t.Fatal(err)
	}
	next := e.runNextJob()
	e.blockedBy(pid)
	e.takeRunOver(tx, id, admin)
	awaitStatus(t, next, "the next job", http.StatusOK)
	if n := e.count(items, id); n != written+1 {
		t.Fatalf("the job wrote %d pages before its hand-over, want 1", n-written)
	}
	if n := e.queuedCarryOuts(id); n != 0 {
		t.Fatalf("a hand-over after another job took the run queued %d jobs", n)
	}
	if n := e.count(`SELECT count(*) FROM import_runs r JOIN jobs j ON j.id = r.job_id WHERE r.id = $1 AND j.kind = 'fx22_other'`, id); n != 1 {
		t.Fatal("a hand-over after another job took the run named a job of its own")
	}
}

// The second job writes its page and hands the rest over, but its hand-over waits for its job while
// the claim of the job is taken over. It queues no job, and the run still names the job.
func TestAHandOverWhoseClaimWasTakenOverQueuesNothing(t *testing.T) {
	e, _, id := confluenceRunInItsSecondJob(t, "STALEHO")
	ctx := context.Background()
	items := `SELECT count(*) FROM import_items WHERE run_id = $1`
	written := e.count(items, id)
	run, runPID := e.holder()
	if _, err := run.Exec(ctx, `SELECT 1 FROM import_runs WHERE id = $1 FOR NO KEY UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	next := e.runNextJob()
	e.blockedBy(runPID)
	job, jobPID := e.holder()
	if _, err := job.Exec(ctx, `SELECT 1 FROM jobs WHERE kind = 'markdown_import' AND payload->>'run_id' = $1 AND status = 'running' FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	if err := run.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	e.waitsFor(jobPID, "FOR SHARE")
	e.moveClaimOf(job, id)
	awaitStatus(t, next, "the next job", http.StatusOK)
	if n := e.count(items, id); n != written+1 {
		t.Fatalf("the job wrote %d pages before its hand-over, want 1", n-written)
	}
	if n := e.queuedCarryOuts(id); n != 0 {
		t.Fatalf("a hand-over whose claim was taken over queued %d jobs", n)
	}
}

// waitsFor waits until a statement that holds fragment waits for the transaction with process id pid.
func (e *env) waitsFor(pid int, fragment string) {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		var waiting int
		err := e.app.Pool().QueryRow(context.Background(), `SELECT pid FROM pg_stat_activity
			WHERE $1 = ANY(pg_blocking_pids(pid)) AND strpos(query, $2) > 0 LIMIT 1`, pid, fragment).Scan(&waiting)
		if err == nil {
			return
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			e.t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("no statement with %q waited for %d", fragment, pid)
}
