// SPDX-License-Identifier: Apache-2.0

package db_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/metrics"
)

// acquireText is what /metrics shows of the waits for a connection.
func acquireText(t *testing.T, pools *db.Pools) string {
	t.Helper()
	var b strings.Builder
	if err := metrics.NewRequests().Write(&b, nil, pools.AcquireWaits()); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// seriesValue is the number after a series name in the text of /metrics.
func seriesValue(t *testing.T, text, series string) float64 {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if rest, found := strings.CutPrefix(line, series+" "); found {
			n, err := strconv.ParseFloat(rest, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatalf("no series %s in:\n%s", series, text)
	return 0
}

func wantLines(t *testing.T, got string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(got, line) {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
}

// The time to take a connection from each pool is what tells which pool is too small (spec 122,
// M7), so every pool must show its own.
func TestEveryPoolTimesItsAcquires(t *testing.T) {
	pools := openPools(t, someSizes)
	for _, class := range []db.Class{db.Requests, db.Order, db.Events, db.Work} {
		if _, err := pools.Exec(db.WithClass(context.Background(), class), "SELECT 1"); err != nil {
			t.Fatal(err)
		}
	}
	got := acquireText(t, pools)
	wantLines(t, got, `# TYPE kenwerk_db_acquire_seconds histogram`)
	for _, class := range []string{"requests", "order", "events", "work"} {
		if !strings.Contains(got, `kenwerk_db_acquire_seconds_count{pool="`+class+`"}`) {
			t.Errorf("no series for the %s pool in:\n%s", class, got)
		}
	}
}

// The time of a full pool must show in that pool and in no other: a request that finds its pool
// free waits for nothing, however full the pool of work is. The bounds are far from the times of a
// connection that is made or pinged, so a slow machine does not move an acquire across them.
func TestAWaitForAFullPoolShowsInThatPoolOnly(t *testing.T) {
	pools := openPools(t, db.PoolSizes{Order: 1, Events: 1, Work: 1})
	workCtx := db.WithClass(context.Background(), db.Work)
	held, err := pools.Acquire(workCtx)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(700 * time.Millisecond)
		held.Release()
		close(released)
	}()
	if _, err := pools.Exec(workCtx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	<-released
	if _, err := pools.Exec(context.Background(), "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	got := acquireText(t, pools)
	// Of the two acquires of work, the first was at once and the second waited 700 ms.
	wantLines(t, got,
		`kenwerk_db_acquire_seconds_bucket{pool="work",le="0.5"} 1`,
		`kenwerk_db_acquire_seconds_bucket{pool="work",le="2.5"} 2`,
		`kenwerk_db_acquire_seconds_count{pool="work"} 2`)
	fast := seriesValue(t, got, `kenwerk_db_acquire_seconds_bucket{pool="requests",le="0.5"}`)
	all := seriesValue(t, got, `kenwerk_db_acquire_seconds_count{pool="requests"}`)
	if fast != all {
		t.Errorf("a request waited for a connection while its pool was free:\n%s", got)
	}
}

// An acquire that ran out is the longest of all, so leaving it out would make the p95 of a full
// pool look better the worse the pool is.
func TestAnAcquireThatGivesUpIsTimedToo(t *testing.T) {
	pools := openPools(t, db.PoolSizes{Order: 1, Events: 1, Work: 1})
	workCtx := db.WithClass(context.Background(), db.Work)
	held, err := pools.Acquire(workCtx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	waitCtx, stop := context.WithTimeout(workCtx, 700*time.Millisecond)
	defer stop()
	if _, err := pools.Exec(waitCtx, "SELECT 1"); err == nil {
		t.Fatal("work found a connection in a pool of work that is full")
	}
	got := acquireText(t, pools)
	wantLines(t, got,
		`kenwerk_db_acquire_seconds_bucket{pool="work",le="0.5"} 1`,
		`kenwerk_db_acquire_seconds_bucket{pool="work",le="2.5"} 2`,
		`kenwerk_db_acquire_seconds_count{pool="work"} 2`)
}

// A request's limit on waiting must still apply with the timing in place.
func TestTimingAcquiresKeepsTheLimitOnWaiting(t *testing.T) {
	pools := openPools(t, db.PoolSizes{Order: 1, Events: 1, Work: 1})
	requests := pools.Of(db.Requests)
	var held []interface{ Release() }
	for range requests.Config().MaxConns {
		c, err := pools.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	defer func() {
		for _, c := range held {
			c.Release()
		}
	}()
	ctx := db.WithAcquireLimit(context.Background(), 100*time.Millisecond)
	if _, err := pools.Exec(ctx, "SELECT 1"); err == nil {
		t.Fatal("a request got a connection from a full pool")
	}
	if !db.AcquireRanOut(ctx) {
		t.Error("the wait of the request was not marked as run out")
	}
}
