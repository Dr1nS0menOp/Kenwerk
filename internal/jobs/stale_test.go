// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// runningJob writes a job of kind that a worker claimed started ago and last showed it was alive
// beat ago; a nil beat is a job of a release that kept no heartbeat.
func runningJob(t *testing.T, pool *pgxpool.Pool, kind string, started time.Duration, beat *time.Duration) uuid.UUID {
	t.Helper()
	id, now := ids.New(), time.Now()
	var beatAt *time.Time
	if beat != nil {
		at := now.Add(-*beat)
		beatAt = &at
	}
	if _, err := pool.Exec(context.Background(), `INSERT INTO jobs (id, kind, status, payload, created_by, started_at, heartbeat_at)
		VALUES ($1, $2, 'running', '{"run_id": "x"}', $3, $4, $5)`, id, kind, ids.New(), now.Add(-started), beatAt); err != nil {
		t.Fatal(err)
	}
	return id
}

func statusOf(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) string {
	t.Helper()
	var status string
	if err := pool.QueryRow(context.Background(), "SELECT status FROM jobs WHERE id = $1", id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

func ago(d time.Duration) *time.Duration { return &d }

// A job whose worker stopped showing it is alive is failed within minutes; one whose worker still
// shows it is alive runs on, however long it has run. A job of a release without a heartbeat
// keeps the bound of that release, so an upgrade fails none of them early.
func TestAJobWhoseWorkerStoppedIsFailedWithinMinutes(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	stopped := runningJob(t, tdb.Pool, "x", 3*time.Minute, ago(3*time.Minute))
	alive := runningJob(t, tdb.Pool, "x", 50*time.Minute, ago(10*time.Second))
	older := runningJob(t, tdb.Pool, "x", 3*time.Minute, nil)
	olderStopped := runningJob(t, tdb.Pool, "x", 71*time.Minute, nil)
	// A job a node of the earlier release claimed after a newer node had once run it.
	reclaimed := runningJob(t, tdb.Pool, "x", time.Minute, ago(5*time.Minute))
	if err := s.FailStale(context.Background()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uuid.UUID]string{stopped: StatusFailed, alive: StatusRunning, older: StatusRunning,
		olderStopped: StatusFailed, reclaimed: StatusRunning} {
		if got := statusOf(t, tdb.Pool, id); got != want {
			t.Errorf("job %s is %s, want %s", id, got, want)
		}
	}
}

// The module that queued a job is told when a stopped worker left it, in the transaction that
// fails it. When it cannot settle the job, the job stays as it was for the next round, and the
// other jobs are failed and settled all the same.
func TestTheKindOfAJobAStoppedWorkerLeftSettlesIt(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	s := worker(tdb.Pool)
	var told []uuid.UUID
	s.OnInterrupted("settled", func(ctx context.Context, tx pgx.Tx, j Job) error {
		told = append(told, j.ID)
		_, err := tx.Exec(ctx, "INSERT INTO job_leases (name) VALUES ($1)", "settled-"+j.ID.String())
		return err
	})
	s.OnInterrupted("refuses", func(context.Context, pgx.Tx, Job) error { return errors.New("cannot settle now") })
	settled := runningJob(t, tdb.Pool, "settled", 3*time.Minute, ago(3*time.Minute))
	refuses := runningJob(t, tdb.Pool, "refuses", 3*time.Minute, ago(3*time.Minute))
	if err := s.FailStale(ctx); err == nil {
		t.Fatal("a kind that could not settle its job was not reported")
	}
	if len(told) != 1 || told[0] != settled || statusOf(t, tdb.Pool, settled) != StatusFailed {
		t.Fatalf("told of %v; the settled job is %s", told, statusOf(t, tdb.Pool, settled))
	}
	var marks int
	if err := tdb.Pool.QueryRow(ctx, "SELECT count(*) FROM job_leases WHERE name = $1", "settled-"+settled.String()).Scan(&marks); err != nil || marks != 1 {
		t.Fatalf("what the kind wrote is not kept: %d %v", marks, err)
	}
	if statusOf(t, tdb.Pool, refuses) != StatusRunning {
		t.Fatal("a job its kind could not settle was failed without it")
	}
}

// A worker that runs a job shows that it is alive, so while the database answers the job is not
// taken for one a stopped worker left, however long it runs.
func TestARunningJobShowsItsWorkerIsAlive(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	s := worker(tdb.Pool)
	s.beat = roomyLeases
	running := make(chan struct{})
	s.Register("long", func(ctx context.Context, _ Job) (any, error) {
		close(running)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(roomyLeases.length * 3 / 2):
			return "ok", nil
		}
	})
	var id uuid.UUID
	if err := pgx.BeginFunc(ctx, tdb.Pool, func(tx pgx.Tx) (err error) {
		id, err = s.Enqueue(ctx, tx, "long", map[string]any{}, ids.New())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := s.RunOnce(ctx); done <- err }()
	<-running
	if err := lookForLeftJobs(ctx, tdb.Pool, roomyLeases, done); err != nil {
		t.Fatal(err)
	}
	if status := statusOf(t, tdb.Pool, id); status != StatusDone {
		t.Fatalf("the long job ended %s", status)
	}
}

// lookForLeftJobs has another worker look for left jobs every 200 ms until done gives the end
// of the run.
func lookForLeftJobs(ctx context.Context, pool *pgxpool.Pool, beat leaseTiming, done <-chan error) error {
	other := worker(pool)
	other.beat = beat
	for {
		select {
		case err := <-done:
			return err
		case <-time.After(200 * time.Millisecond):
			if err := other.FailStale(ctx); err != nil {
				return err
			}
		}
	}
}

// A job that another worker failed as left behind, while its own worker was cut off from the
// database, stops, and its late end does not overwrite how it was settled.
func TestAJobFailedAsLeftBehindStopsAndKeepsThatEnd(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	s := worker(tdb.Pool)
	s.beat = shortLeases
	running, stopped := make(chan uuid.UUID, 1), make(chan error, 1)
	s.Register("cut-off", func(ctx context.Context, j Job) (any, error) {
		running <- j.ID
		select {
		case <-ctx.Done():
			stopped <- ctx.Err()
		case <-time.After(10 * shortLeases.length):
			stopped <- nil
		}
		return "late", nil
	})
	if err := pgx.BeginFunc(ctx, tdb.Pool, func(tx pgx.Tx) error {
		_, err := s.Enqueue(ctx, tx, "cut-off", map[string]any{}, ids.New())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = s.RunOnce(ctx) }()
	id := <-running
	if _, err := tdb.Pool.Exec(ctx, "UPDATE jobs SET status = 'failed', finished_at = now() WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-stopped:
		if err == nil {
			t.Fatal("the job ran to its end after it was failed as left behind")
		}
	case <-time.After(5 * shortLeases.length):
		t.Fatal("the job did not stop after it was failed as left behind")
	}
	time.Sleep(200 * time.Millisecond) // its worker stores how it ended
	if got := statusOf(t, tdb.Pool, id); got != StatusFailed {
		t.Fatalf("the late end overwrote the settled job: %s", got)
	}
}
