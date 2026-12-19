// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/metrics"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// timingText is what /metrics shows of the waits and the run times of the jobs.
func timingText(t *testing.T, s *Service) string {
	t.Helper()
	var b strings.Builder
	if err := metrics.NewRequests().Write(&b, nil, s.Timings()...); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func wantTiming(t *testing.T, got string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(got, line) {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
}

func setAge(t *testing.T, s *Service, id uuid.UUID, column, ago string) {
	t.Helper()
	if _, err := s.pool.Exec(context.Background(), "UPDATE jobs SET "+column+" = now() - $2::interval WHERE id = $1", id, ago); err != nil {
		t.Fatal(err)
	}
}

func queuedID(t *testing.T, s *Service, kind string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := s.pool.QueryRow(context.Background(), "SELECT id FROM jobs WHERE kind = $1", kind).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// The wait is the time a job spent in the queue, read from the database's own clock, so a node
// whose clock is off does not skew it (spec 122, M1).
func TestAJobWaitIsTimedFromItsQueuingToItsFirstClaim(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	s.RegisterRule("timed.rule", func(context.Context, Job) (any, error) { return nil, nil })
	enqueue(t, s, "timed.rule")
	setAge(t, s, queuedID(t, s, "timed.rule"), "created_at", "90 seconds")
	if _, err := s.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := timingText(t, s)
	wantTiming(t, got,
		`kenwerk_job_wait_seconds_bucket{kind="timed.rule",le="60"} 0`,
		`kenwerk_job_wait_seconds_bucket{kind="timed.rule",le="120"} 1`,
		`kenwerk_job_wait_seconds_count{kind="timed.rule"} 1`)
}

// A job that goes back to the queue because its handler said it was too early keeps its old
// creation time, so timing it again would count the time it ran as waiting.
func TestAJobPutBackBecauseItWasTooEarlyIsNotTimedAsWaitingAgain(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	calls := 0
	s.Register("timed.again", func(context.Context, Job) (any, error) {
		calls++
		if calls == 1 {
			return nil, ErrNotYet
		}
		return nil, nil
	})
	enqueue(t, s, "timed.again")
	id := queuedID(t, s, "timed.again")
	if _, err := s.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The job rests for a second before it is taken again; the test does not wait for it.
	setAge(t, s, id, "created_at", "10 minutes")
	setAge(t, s, id, "started_at", "5 seconds")
	if _, err := s.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("the handler ran %d times, want 2", calls)
	}
	got := timingText(t, s)
	// One wait, of the first claim; and one run, since the one that said "too early" is not a run.
	wantTiming(t, got,
		`kenwerk_job_wait_seconds_count{kind="timed.again"} 1`,
		`kenwerk_job_run_seconds_count{kind="timed.again"} 1`)
}

// An administrator who retries a failed job puts it back with its old creation time as well, so
// the retry is a second run and no second wait.
func TestAJobAnAdministratorRetriesIsNotTimedAsWaitingAgain(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	calls := 0
	s.Register("timed.retried", func(context.Context, Job) (any, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("no")
		}
		return nil, nil
	})
	enqueue(t, s, "timed.retried")
	id := queuedID(t, s, "timed.retried")
	if _, err := s.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Retry(context.Background(), identity.Caller{}, id); err != nil {
		t.Fatal(err)
	}
	setAge(t, s, id, "created_at", "10 minutes")
	setAge(t, s, id, "started_at", "5 seconds")
	if _, err := s.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("the handler ran %d times, want 2", calls)
	}
	wantTiming(t, timingText(t, s),
		`kenwerk_job_wait_seconds_count{kind="timed.retried"} 1`,
		`kenwerk_job_run_seconds_count{kind="timed.retried"} 2`)
}

// A job that fails ran as long as one that does not, and a run time without the failures would
// hide the jobs that take a connection for the longest and then give up.
func TestAFailedJobIsTimedToo(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	s.RegisterLong("timed.fails", func(context.Context, Job) (any, error) { return nil, errors.New("no") })
	enqueue(t, s, "timed.fails")
	if _, err := s.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantTiming(t, timingText(t, s), `kenwerk_job_run_seconds_count{kind="timed.fails"} 1`)
}

// A job whose handler panics is still a run that took time.
func TestAJobThatPanicsIsTimedToo(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	s.Register("timed.panics", func(context.Context, Job) (any, error) { panic("boom") })
	enqueue(t, s, "timed.panics")
	if _, err := s.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantTiming(t, timingText(t, s), `kenwerk_job_run_seconds_count{kind="timed.panics"} 1`)
}
