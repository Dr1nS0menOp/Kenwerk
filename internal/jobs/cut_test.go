// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// settlingKind registers kind on s with a handler that works until its context ends, and a
// settlement that records the jobs it was told of.
type settlingKind struct {
	mu      sync.Mutex
	told    []uuid.UUID
	running chan uuid.UUID
}

func newSettlingKind(s *Service, kind string) *settlingKind {
	k := &settlingKind{running: make(chan uuid.UUID, 1)}
	s.Register(kind, func(ctx context.Context, j Job) (any, error) {
		k.running <- j.ID
		<-ctx.Done()
		return nil, ctx.Err()
	})
	s.OnInterrupted(kind, func(_ context.Context, _ pgx.Tx, j Job) error {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.told = append(k.told, j.ID)
		return nil
	})
	return k
}

func (k *settlingKind) toldOf() []uuid.UUID {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]uuid.UUID{}, k.told...)
}

func enqueue(t *testing.T, s *Service, kind string) {
	t.Helper()
	ctx := context.Background()
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := s.Enqueue(ctx, tx, kind, map[string]any{}, ids.New())
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func errorOf(t *testing.T, s *Service, id uuid.UUID) string {
	t.Helper()
	var message string
	if err := s.pool.QueryRow(context.Background(), "SELECT coalesce(result->>'error', '') FROM jobs WHERE id = $1", id).Scan(&message); err != nil {
		t.Fatal(err)
	}
	return message
}

// A job that its worker stops, as at a graceful stop of the process, is settled by its kind at
// once, as a job a stopped worker left would be, instead of ending failed with what it was for
// left running.
func TestAJobStoppedWithItsWorkerIsSettledByItsKind(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	kind := newSettlingKind(s, "stopped")
	enqueue(t, s, "stopped")
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := s.RunOnce(ctx); done <- err }()
	id := <-kind.running
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if told := kind.toldOf(); len(told) != 1 || told[0] != id {
		t.Fatalf("the kind was told of %v, want the stopped job %s", told, id)
	}
	if got := statusOf(t, tdb.Pool, id); got != StatusFailed {
		t.Fatalf("the stopped job is %s", got)
	}
	if got := errorOf(t, s, id); got != stoppedWorker {
		t.Fatalf("the stopped job says %q", got)
	}
}

// A job that runs past its time limit is settled by its kind as well, with a reason that says so.
func TestAJobPastItsTimeLimitIsSettledByItsKind(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	s.timeout = 200 * time.Millisecond
	kind := newSettlingKind(s, "slow")
	enqueue(t, s, "slow")
	if _, err := s.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	id := <-kind.running
	if told := kind.toldOf(); len(told) != 1 || told[0] != id {
		t.Fatalf("the kind was told of %v, want the slow job %s", told, id)
	}
	if got := errorOf(t, s, id); got != pastTimeLimit {
		t.Fatalf("the slow job says %q", got)
	}
}

// A job that fails by itself, before any stop, ends failed with its own error, and its kind
// settles it in the same transaction: what the job was for must not stay unfinished either.
func TestAJobThatFailsByItselfIsSettledByItsKind(t *testing.T) {
	for name, handler := range map[string]Handler{
		"an error": func(context.Context, Job) (any, error) { return nil, errors.New("broken") },
		"a panic":  func(context.Context, Job) (any, error) { panic("broken") },
	} {
		t.Run(name, func(t *testing.T) {
			tdb := testutil.Database(t)
			s := worker(tdb.Pool)
			kind := newSettlingKind(s, "fails")
			s.Register("fails", handler)
			enqueue(t, s, "fails")
			if _, err := s.RunOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			told := kind.toldOf()
			if len(told) != 1 {
				t.Fatalf("the kind was told of %v, want the job that failed", told)
			}
			if got := statusOf(t, tdb.Pool, told[0]); got != StatusFailed {
				t.Fatalf("the job is %s", got)
			}
			if got := errorOf(t, s, told[0]); got != "The job failed." {
				t.Fatalf("the job says %q, want its own failure", got)
			}
		})
	}
}

// A failed job whose kind cannot settle it stays running, so the look for left jobs settles it
// later, rather than ending failed with what it was for unfinished.
func TestAFailedJobItsKindCannotSettleStaysForTheLookForLeftJobs(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	s.Register("fails", func(context.Context, Job) (any, error) { return nil, errors.New("broken") })
	var asked uuid.UUID
	s.OnInterrupted("fails", func(_ context.Context, _ pgx.Tx, j Job) error {
		asked = j.ID
		return errors.New("cannot settle now")
	})
	enqueue(t, s, "fails")
	if _, err := s.RunOnce(context.Background()); err == nil {
		t.Fatal("a failed job its kind could not settle was not reported")
	}
	if got := statusOf(t, tdb.Pool, asked); got != StatusRunning {
		t.Fatalf("the job is %s", got)
	}
}

// A kind that keeps failing to settle a left job holds up the other left jobs for a few rounds
// at most: after that the job is failed without its kind, and the next round goes on.
func TestALeftJobItsKindCannotSettleIsFailedAfterAFewRounds(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	s := worker(tdb.Pool)
	s.OnInterrupted("refuses", func(context.Context, pgx.Tx, Job) error { return errors.New("cannot settle now") })
	refuses := runningJob(t, tdb.Pool, "refuses", 3*time.Minute, ago(3*time.Minute))
	const tries = 3 // spec 121: a kind gets three tries
	for round := 1; round <= tries; round++ {
		if got := statusOf(t, tdb.Pool, refuses); got != StatusRunning {
			t.Fatalf("failed after %d rounds, before its kind had %d tries", round-1, tries)
		}
		// The rounds of FailStale come a minute apart; the test moves the back-off of the last
		// round into the past instead of waiting.
		if _, err := tdb.Pool.Exec(ctx, "UPDATE jobs SET heartbeat_at = now() - interval '3 minutes' WHERE id = $1", refuses); err != nil {
			t.Fatal(err)
		}
		if err := s.FailStale(ctx); err == nil {
			t.Fatal("a kind that could not settle its job was not reported")
		}
	}
	if got := statusOf(t, tdb.Pool, refuses); got != StatusFailed {
		t.Fatalf("after %d tries the job is %s", tries, got)
	}
}

// A left job whose kind could not settle it waits before the next try, so the next round takes
// the other left jobs first.
func TestALeftJobItsKindCouldNotSettleWaitsBeforeTheNextTry(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	s := worker(tdb.Pool)
	calls := 0
	s.OnInterrupted("refuses", func(context.Context, pgx.Tx, Job) error {
		calls++
		return errors.New("cannot settle now")
	})
	runningJob(t, tdb.Pool, "refuses", 3*time.Minute, ago(3*time.Minute))
	// A job that started before the bound of a release without a heartbeat waits all the same.
	runningJob(t, tdb.Pool, "refuses", 2*time.Hour, ago(3*time.Minute))
	_ = s.FailStale(ctx)
	_ = s.FailStale(ctx)
	if calls != 2 {
		t.Fatalf("the kind was asked %d times for two jobs in two rounds right after each other", calls)
	}
}
