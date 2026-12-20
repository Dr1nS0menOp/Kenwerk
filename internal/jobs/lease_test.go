// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// shortLeases is a lease of a second, renewed four times in it, so a test sees a take-over in
// about a second instead of minutes.
var shortLeases = leaseTiming{length: time.Second, renewEvery: 250 * time.Millisecond}

// roomyLeases are for the tests of a holder that keeps its lease while its task works. A renewal
// of shortLeases may take 83 ms, which a loaded runner under the race detector misses now and
// then, and three misses in a row stop the holder, as they should (wave FX21). Here a renewal
// may take 333 ms, so only a renewal that cannot be made stops the task.
var roomyLeases = leaseTiming{length: 4 * time.Second, renewEvery: time.Second}

// worker is one node's job service on the shared database, with short leases.
func worker(pool *pgxpool.Pool) *Service {
	s := NewService(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.lease = shortLeases
	return s
}

// countingTask counts its runs; it is due again a millisecond after its last run, so only its
// lease keeps a second worker from it.
func countingTask(runs *atomic.Int32, work func(context.Context)) Task {
	return Task{Name: "lease-test", Every: time.Millisecond, Run: func(ctx context.Context) error {
		runs.Add(1)
		work(ctx)
		return nil
	}}
}

func noWork(context.Context) {}

// The lease of a periodic task is short, so a stopped holder blocks a task for two minutes at
// most, and is renewed often enough that two failed renewals in a row still leave it held.
func TestTheLeaseOfAPeriodicTaskIsShortAndRenewedOften(t *testing.T) {
	got := NewService(nil, nil).lease
	if got.length > 2*time.Minute || got.renewEvery*3 > got.length {
		t.Fatalf("a lease of %s renewed every %s", got.length, got.renewEvery)
	}
}

// A worker that stops while it holds a lease, or cannot release it because the database is
// gone, leaves a lease that lapses within its length, so another worker takes the task over.
func TestALeaseOfAHolderThatStoppedIsTakenOverWithinItsLength(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	stopped, other := worker(tdb.Pool), worker(tdb.Pool)
	var runs atomic.Int32
	task := countingTask(&runs, noWork)
	// The holder claims and never runs or releases: it stopped right after the claim.
	if _, ok, err := stopped.claim(ctx, task); err != nil || !ok {
		t.Fatalf("the first claim: %v %v", ok, err)
	}
	other.Tick(ctx, []Task{task})
	if runs.Load() != 0 {
		t.Fatal("the task ran while the lease of another worker held")
	}
	deadline := time.Now().Add(shortLeases.length + 2*time.Second)
	for runs.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		other.Tick(ctx, []Task{task})
	}
	if runs.Load() != 1 {
		t.Fatalf("no worker took the task over within %s of the holder stopping", shortLeases.length+2*time.Second)
	}
}

// A task that runs longer than its lease keeps it: the holder renews it while the task works,
// so no other worker starts the same task beside it. Once the holder released the lease, the
// other worker may run the task again; only a run beside the first counts (wave FX21).
func TestALeaseIsRenewedWhileItsTaskWorks(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	holder, other := worker(tdb.Pool), worker(tdb.Pool)
	holder.lease, other.lease = roomyLeases, roomyLeases
	var besides atomic.Int32
	task, started, cutShort := firstRunWorks(&besides, roomyLeases.length*3/2)
	done := make(chan struct{})
	go func() { defer close(done); holder.Tick(ctx, []Task{task}) }()
	<-started
	for {
		select {
		case <-done:
			if besides.Load() != 0 {
				t.Fatalf("the task ran %d times beside itself", besides.Load())
			}
			if <-cutShort {
				t.Fatal("the holder stopped its task: its lease was not renewed while the task worked")
			}
			return
		case <-time.After(100 * time.Millisecond):
			other.Tick(ctx, []Task{task})
		}
	}
}

// firstRunWorks is a task whose first run works for d, unless it is stopped first, and then says
// on cutShort whether it was stopped; every later run ends at once. besides counts the runs that
// began while another was under way. started closes when the first run begins.
func firstRunWorks(besides *atomic.Int32, d time.Duration) (task Task, started <-chan struct{}, cutShort <-chan bool) {
	var runs, working atomic.Int32
	begun, stopped := make(chan struct{}), make(chan bool, 1)
	var first sync.Once
	task = countingTask(&runs, func(ctx context.Context) {
		if working.Add(1) > 1 {
			besides.Add(1)
		}
		defer working.Add(-1)
		isFirst := false
		first.Do(func() { isFirst = true })
		if !isFirst {
			return
		}
		close(begun)
		select {
		case <-ctx.Done():
			stopped <- true
		case <-time.After(d):
			stopped <- false
		}
	})
	return task, begun, stopped
}

// The tick of another worker that comes right after the holder released the lease runs the task
// again: it is due, and nobody holds it. A test that counts every run sees two, though they never
// ran side by side (wave FX21).
func TestATaskIsRunAgainByAnotherWorkerOnceItsHolderReleasedIt(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	holder, other := worker(tdb.Pool), worker(tdb.Pool)
	var runs atomic.Int32
	task := countingTask(&runs, noWork)
	holder.Tick(ctx, []Task{task})
	time.Sleep(10 * task.Every) // the task is due again
	other.Tick(ctx, []Task{task})
	if runs.Load() != 2 {
		t.Fatalf("%d runs, want the holder's and the other worker's after the release", runs.Load())
	}
}

// A holder whose lease another worker took over stops its task, so the two never run it side
// by side for long.
func TestAHolderThatLostItsLeaseStopsItsTask(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	holder := worker(tdb.Pool)
	var runs atomic.Int32
	working, stoppedBy := make(chan struct{}), make(chan error, 1)
	task := countingTask(&runs, func(ctx context.Context) {
		close(working)
		select {
		case <-ctx.Done():
			stoppedBy <- ctx.Err()
		case <-time.After(10 * shortLeases.length):
			stoppedBy <- nil
		}
	})
	go holder.Tick(ctx, []Task{task})
	<-working
	// Another worker's claim, as after a pause of the holder longer than its lease.
	if _, err := tdb.Pool.Exec(ctx, "UPDATE job_leases SET last_run = now(), lease_until = now() + interval '1 hour' WHERE name = $1", task.Name); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-stoppedBy:
		if err == nil {
			t.Fatal("the task ran to its end after its lease was taken over")
		}
	case <-time.After(5 * shortLeases.length):
		t.Fatal("the task did not stop after its lease was taken over")
	}
}

// A renewal that hangs is given up long before the next one is due, so one slow answer cannot
// carry the holder past its lease.
func TestARenewalThatHangsIsGivenUpLongBeforeTheNextIsDue(t *testing.T) {
	s := worker(nil)
	timing := leaseTiming{length: 4 * time.Second, renewEvery: time.Second}
	allowed := make(chan time.Duration, 1)
	ctx, lost := context.WithCancel(context.Background())
	defer lost()
	stop := s.keepRenewing(ctx, lost, renewal{timing: timing, what: "test", renew: func(ctx context.Context) (bool, error) {
		deadline, _ := ctx.Deadline()
		select {
		case allowed <- time.Until(deadline):
		default:
		}
		return true, nil
	}})
	defer stop()
	if got := <-allowed; got > timing.renewEvery/3 {
		t.Fatalf("a renewal may take %s of the %s between renewals", got, timing.renewEvery)
	}
}

// With a lease of 2 minutes renewed every 30 seconds and a renewal of at most 10, the holder stops
// once 80 seconds passed since its last renewal that went through began, and not a moment sooner.
func TestAHolderStopsExactlyWhenTheNextRenewalCouldEndPastTheLease(t *testing.T) {
	if taskLease.renewTimeout() != 10*time.Second {
		t.Fatalf("a renewal may take %s", taskLease.renewTimeout())
	}
	if !taskLease.tooLate(80 * time.Second) {
		t.Fatal("80 s after the last renewal the holder goes on, though the next could end as the lease lapses")
	}
	if taskLease.tooLate(80*time.Second - time.Millisecond) {
		t.Fatal("the holder stops before the next renewal could end past the lease")
	}
}

// A holder whose renewals fail stops its work before its lease can lapse, counting from when
// its last renewal that went through began: the database set the lease from that moment on, not
// from when the answer came back.
func TestAHolderStopsBeforeItsLeaseCanLapse(t *testing.T) {
	s := worker(nil)
	timing := leaseTiming{length: 4 * time.Second, renewEvery: time.Second}
	var began time.Time
	calls := 0
	ctx, lost := context.WithCancel(context.Background())
	defer lost()
	stop := s.keepRenewing(ctx, lost, renewal{timing: timing, what: "test", renew: func(ctx context.Context) (bool, error) {
		calls++
		if calls == 1 {
			// The one renewal that goes through, and whose answer is slow to come back.
			began = time.Now()
			time.Sleep(timing.renewEvery / 5)
			return true, nil
		}
		return false, errors.New("the database is gone")
	}})
	defer stop()
	select {
	case <-ctx.Done():
	case <-time.After(2 * timing.length):
		t.Fatal("the holder never stopped")
	}
	if lapses := began.Add(timing.length); time.Now().After(lapses.Add(-timing.renewEvery / 2)) {
		t.Fatalf("the holder stopped %s before its lease lapses; it must stop with room to spare", time.Until(lapses))
	}
}

// A claim that took so long that the first renewal, a full interval on, could come too late is
// renewed at once, and the holder stops when that renewal fails.
func TestAHolderWhoseClaimTookLongRenewsAtOnce(t *testing.T) {
	s := worker(nil)
	timing := leaseTiming{length: 40 * time.Second, renewEvery: 10 * time.Second}
	var calls atomic.Int32
	ctx, lost := context.WithCancel(context.Background())
	defer lost()
	stop := s.keepRenewing(ctx, lost, renewal{timing: timing, what: "test", since: time.Now().Add(-35 * time.Second),
		renew: func(context.Context) (bool, error) {
			calls.Add(1)
			return false, errors.New("the database is gone")
		}})
	defer stop()
	select {
	case <-ctx.Done():
	case <-time.After(timing.renewEvery / 2):
		t.Fatalf("the holder went on for half an interval after a claim that left too little of its lease (%d renewals)", calls.Load())
	}
	if calls.Load() != 1 {
		t.Fatalf("%d renewals before the holder stopped, want the one at once", calls.Load())
	}
}

// Renewals go over a pool of their own, so a task that holds every connection of the pool of
// work keeps its lease.
func TestALeaseIsRenewedWhileThePoolOfWorkIsFull(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	address, err := url.Parse(tdb.URL)
	if err != nil {
		t.Fatal(err)
	}
	query := address.Query()
	query.Set("pool_max_conns", "1")
	address.RawQuery = query.Encode()
	full, err := pgxpool.New(ctx, address.String())
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	holder := worker(full)
	holder.lease = roomyLeases
	holder.RenewOver(tdb.Pool)
	var runs atomic.Int32
	stoppedBy := make(chan error, 1)
	task := countingTask(&runs, func(ctx context.Context) {
		conn, err := full.Acquire(ctx)
		if err != nil {
			stoppedBy <- err
			return
		}
		defer conn.Release()
		select {
		case <-ctx.Done():
			stoppedBy <- ctx.Err()
		case <-time.After(roomyLeases.length * 3 / 2):
			stoppedBy <- nil
		}
	})
	holder.Tick(ctx, []Task{task})
	if err := <-stoppedBy; err != nil {
		t.Fatalf("the task stopped while its pool was full: %v", err)
	}
}

// A holder that ends after its lease was taken over leaves the lease of the new holder alone.
func TestALateHolderLeavesTheLeaseOfItsSuccessor(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	late, next := worker(tdb.Pool), worker(tdb.Pool)
	var runs atomic.Int32
	task := countingTask(&runs, noWork)
	held, ok, err := late.claim(ctx, task)
	if err != nil || !ok {
		t.Fatalf("the first claim: %v %v", ok, err)
	}
	if _, err := tdb.Pool.Exec(ctx, "UPDATE job_leases SET lease_until = now() - interval '1 second' WHERE name = $1", task.Name); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * task.Every) // the task is due again
	if _, ok, err := next.claim(ctx, task); err != nil || !ok {
		t.Fatalf("the take-over: %v %v", ok, err)
	}
	late.release(ctx, task.Name, held)
	var stillHeld bool
	if err := tdb.Pool.QueryRow(ctx, "SELECT lease_until > now() FROM job_leases WHERE name = $1", task.Name).Scan(&stillHeld); err != nil {
		t.Fatal(err)
	}
	if !stillHeld {
		t.Fatal("the late holder freed the lease of the worker after it")
	}
}
