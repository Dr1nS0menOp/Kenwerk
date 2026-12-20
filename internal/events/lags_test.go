// SPDX-License-Identifier: Apache-2.0

package events

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/metrics"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

func lagText(t *testing.T, lags *Lags) string {
	t.Helper()
	var b strings.Builder
	if err := metrics.NewRequests().Write(&b, nil, lags.Histograms()...); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func wantLagLines(t *testing.T, got string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(got, line) {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
}

// One event, written 30 s before the sequencer gave it a position, then handled at once: the lag
// the consumer is held to (D8 of spec 122) is the time from the sequencing, and the time from the
// writing is the same plus the writer's own transaction.
func TestAHandledEventIsTimedFromItsSequencingAndFromItsWriting(t *testing.T) {
	tdb := testutil.Database(t)
	usePostgres(t, tdb.Pool)
	rec := newRecorder()
	r := newRunner(tdb.Pool, rec.consumer("notifications"))
	r.Lags = NewLags()
	start(t, r)
	enqueue(t, tdb.Pool, map[string]any{"n": 1})
	// A writer's transaction that ran 30 s before it committed.
	exec(t, tdb.Pool, "UPDATE outbox_events SET created_at = now() - interval '30 seconds'")
	sequenceAll(t, tdb.Pool)
	if _, err := r.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := lagText(t, r.Lags)
	wantLagLines(t, got,
		`kenwerk_event_handled_since_sequenced_seconds_bucket{consumer="notifications",le="5"} 1`,
		`kenwerk_event_handled_since_sequenced_seconds_count{consumer="notifications"} 1`,
		`kenwerk_event_handled_since_written_seconds_bucket{consumer="notifications",le="10"} 0`,
		`kenwerk_event_handled_since_written_seconds_bucket{consumer="notifications",le="60"} 1`)
}

// The lag runs to the end of the handler, and an event that waits in a batch behind a slow one is
// handled late: the time of the handlers before it counts, not only the time before the batch was
// read.
func TestTheLagOfAnEventIncludesTheHandlersBeforeItInTheBatch(t *testing.T) {
	tdb := testutil.Database(t)
	usePostgres(t, tdb.Pool)
	rec := newRecorder()
	slow := rec.consumer("notifications")
	handle := slow.Handle
	slept := false
	slow.Handle = func(ctx context.Context, data []byte) error {
		err := handle(ctx, data)
		if !slept {
			slept = true
			time.Sleep(300 * time.Millisecond)
		}
		return err
	}
	r := newRunner(tdb.Pool, slow)
	r.Lags = NewLags()
	start(t, r)
	// Events of one page share a lane, so the second waits for the first.
	first := enqueue(t, tdb.Pool, map[string]any{"page_id": "same"})
	enqueue(t, tdb.Pool, map[string]any{"page_id": "same"})
	sequenceAll(t, tdb.Pool)
	if _, err := r.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rec.of("notifications")) != 2 || rec.of("notifications")[0] != first {
		t.Fatalf("the consumer saw %v", rec.of("notifications"))
	}
	got := lagText(t, r.Lags)
	// The first handler took 300 ms and the second event was handled after it, so neither was
	// handled within the 0.25 bound, though the second handler took no time.
	wantLagLines(t, got,
		`kenwerk_event_handled_since_sequenced_seconds_bucket{consumer="notifications",le="0.25"} 0`,
		`kenwerk_event_handled_since_sequenced_seconds_count{consumer="notifications"} 2`)
}

// An event the consumer failed is not handled yet: it goes to the retries, and counting it
// would show a lag that no consumer reached.
func TestAFailedEventIsNotTimed(t *testing.T) {
	tdb := testutil.Database(t)
	usePostgres(t, tdb.Pool)
	rec := newRecorder()
	rec.fails = func(string, uuid.UUID) error { return errors.New("down") }
	r := newRunner(tdb.Pool, rec.consumer("notifications"))
	r.Lags = NewLags()
	start(t, r)
	enqueue(t, tdb.Pool, map[string]any{"n": 1})
	sequenceAll(t, tdb.Pool)
	if _, err := r.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := lagText(t, r.Lags); strings.Contains(got, "kenwerk_event_handled") {
		t.Fatalf("a failed event was timed:\n%s", got)
	}
}

// An event that failed and then succeeded on a retry was handled in the end, and leaving it out
// would make the lag look best during an outage, when the retries are all there is.
func TestAnEventThatSucceedsOnRetryIsTimedFromItsSequencing(t *testing.T) {
	tdb := testutil.Database(t)
	usePostgres(t, tdb.Pool)
	rec := newRecorder()
	calls := 0
	rec.fails = func(string, uuid.UUID) error {
		calls++
		if calls == 1 {
			return errors.New("down")
		}
		return nil
	}
	consumer := rec.consumer("notifications")
	r := newRunner(tdb.Pool, consumer)
	r.Lags = NewLags()
	lanes := start(t, r)
	enqueue(t, tdb.Pool, map[string]any{"n": 1})
	sequenceAll(t, tdb.Pool)
	drain(t, r, lanes)
	if got := lagText(t, r.Lags); strings.Contains(got, "kenwerk_event_handled") {
		t.Fatalf("the failed first try was timed:\n%s", got)
	}
	// The event waited 30 s for its retry, as it does in an outage.
	exec(t, tdb.Pool, "UPDATE event_log SET sequenced_at = now() - interval '30 seconds'")
	makeRetriesDue(t, tdb.Pool)
	if n, err := r.retryStep(context.Background(), consumer); err != nil || n != 1 {
		t.Fatalf("ran %d retries, err %v", n, err)
	}
	wantLagLines(t, lagText(t, r.Lags),
		`kenwerk_event_handled_since_sequenced_seconds_bucket{consumer="notifications",le="10"} 0`,
		`kenwerk_event_handled_since_sequenced_seconds_bucket{consumer="notifications",le="60"} 1`,
		`kenwerk_event_handled_since_written_seconds_count{consumer="notifications"} 1`)
}

// An event that is handled but whose batch cannot be committed is run again by the next holder
// of the lane, so timing it before the commit would count it twice.
func TestAnEventOfABatchThatDoesNotCommitIsNotTimedYet(t *testing.T) {
	pool := testutil.Database(t).Pool
	ctx := context.Background()
	usePostgres(t, pool)
	recA, recB := newRecorder(), newRecorder()
	a := newRunner(pool, recA.consumer("collab"))
	b := newRunner(pool, recB.consumer("collab"))
	a.Lags = NewLags()
	lanesA := start(t, a)
	start(t, b)
	id := enqueue(t, pool, map[string]any{"page_id": "p"})
	sequenceAll(t, pool)
	lane := laneOf(t, pool, id, lanesA)
	recA.fails = func(string, uuid.UUID) error {
		// b takes the lane while a's handler runs, as after a stall of over a minute.
		_, err := pool.Exec(ctx, "UPDATE event_cursors SET lease_owner = $1, lease_until = now() + interval '1 minute' WHERE consumer = 'collab' AND lane = $2",
			b.Node, lane.number)
		return err
	}
	if _, err := a.step(ctx, lane); !errors.Is(err, errLeaseLost) {
		t.Fatalf("a's commit went through without its lease: %v", err)
	}
	if got := lagText(t, a.Lags); strings.Contains(got, "kenwerk_event_handled") {
		t.Fatalf("an event of a batch that did not commit was timed:\n%s", got)
	}
}

// The gauge of the oldest event a consumer has not passed has two clocks as well: since the
// sequencing, and since the writing.
func TestTheAgeOfTheOldestEventPastACursorRunsFromItsWriting(t *testing.T) {
	pool := logOf(t, 4)
	ctx := context.Background()
	exec(t, pool, `UPDATE event_log SET lane = 0, sequenced_at = now() - make_interval(mins => 10 - pos::int),
		created_at = now() - make_interval(mins => 20 - pos::int)`)
	exec(t, pool, "UPDATE event_cursors SET pos = CASE WHEN lane = 0 THEN 2 ELSE 4 END")
	states, err := ReadConsumers(ctx, pool)
	if err != nil || len(states) != 1 {
		t.Fatalf("%+v %v", states, err)
	}
	if age := states[0].Age; age < 17*time.Minute-time.Second || age > 17*time.Minute+5*time.Second {
		t.Fatalf("age %v, want the age of the writing of position 3, 17 minutes", age)
	}
	if lag := states[0].Lag; lag < 7*time.Minute-time.Second || lag > 7*time.Minute+5*time.Second {
		t.Fatalf("lag %v, want 7 minutes", lag)
	}
	exec(t, pool, "UPDATE event_cursors SET pos = 4")
	if states, err = ReadConsumers(ctx, pool); err != nil || states[0].Age != 0 {
		t.Fatalf("a consumer at the head is %v old, err %v", states[0].Age, err)
	}
}
