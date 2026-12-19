// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/events"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

func scrape(t *testing.T, e *env) string {
	t.Helper()
	resp, body := e.do(e.client(), "GET", "/metrics", "", "Authorization", "Bearer "+metricsToken)
	if resp.StatusCode != 200 {
		t.Fatalf("/metrics: %d %s", resp.StatusCode, body)
	}
	return body
}

// Each pool shows how long its connections took to get and how many acquires waited or gave up, so
// stress test 4 can tell which pool was too small (spec 122, PF2a).
func TestMetricsShowTheWaitsOfEveryPool(t *testing.T) {
	e := newEnvWith(t, withMetrics)
	e.do(e.client(), "GET", "/livez", "")
	body := scrape(t, e)
	for _, class := range []string{"requests", "order", "events", "work"} {
		for _, want := range []string{
			`kenwerk_db_pool_waited_acquires_total{pool="` + class + `"}`,
			`kenwerk_db_pool_canceled_acquires_total{pool="` + class + `"}`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("missing %s", want)
			}
		}
	}
	if !strings.Contains(body, "# TYPE kenwerk_db_pool_waited_acquires_total counter") {
		t.Errorf("a total is not typed as a counter:\n%s", body)
	}
	if !strings.Contains(body, `kenwerk_db_acquire_seconds_count{pool="requests"}`) {
		t.Errorf("no wait of the pool of requests in:\n%s", body)
	}
}

// A pool that is full makes the next acquire wait, and the wait shows in that pool's own series.
func TestMetricsShowTheWaitForAFullPool(t *testing.T) {
	e := newEnvWith(t, withMetrics)
	release := holdBackgroundPools(t, e.app.Pools())
	ctx, stop := context.WithTimeout(db.WithClass(context.Background(), db.Work), 200*time.Millisecond)
	defer stop()
	_, _ = e.app.Pools().Exec(ctx, "SELECT 1")
	release()
	body := scrape(t, e)
	if !strings.Contains(body, `kenwerk_db_pool_canceled_acquires_total{pool="work"} 1`) {
		t.Errorf("the acquire that gave up was not counted:\n%s", body)
	}
}

// The time of the acquires that waited for a connection, apart from the time to make one or to
// ping it, is a counter of its own: the histogram of the acquire times includes both, and a pool
// that is too small must not be read off a number that a new connection makes large.
func TestMetricsShowHowLongAcquiresWaitedForAFullPool(t *testing.T) {
	e := newEnvWith(t, withMetrics)
	release := holdBackgroundPools(t, e.app.Pools())
	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(400 * time.Millisecond)
		release()
	}()
	ctx, stop := context.WithTimeout(db.WithClass(context.Background(), db.Work), 10*time.Second)
	defer stop()
	if _, err := e.app.Pools().Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	// The release ends before the test does, so the cleanup that releases again does not race it.
	<-released
	body := scrape(t, e)
	for _, line := range strings.Split(body, "\n") {
		rest, found := strings.CutPrefix(line, `kenwerk_db_pool_waited_seconds_total{pool="work"} `)
		if !found {
			continue
		}
		seconds, err := strconv.ParseFloat(rest, 64)
		if err != nil || seconds < 0.3 {
			t.Fatalf("the work pool waited %q seconds, want about 0.4 (err %v)", rest, err)
		}
		if !strings.Contains(body, "# TYPE kenwerk_db_pool_waited_seconds_total counter") {
			t.Errorf("the total of waits is not typed as a counter:\n%s", body)
		}
		return
	}
	t.Fatalf("no wait of the work pool in:\n%s", body)
}

// What the jobs and the consumers measure reaches /metrics.
func TestMetricsShowTheTimingOfJobsAndEvents(t *testing.T) {
	e := newEnvWith(t, withMetrics)
	ctx := context.Background()
	owner, _, space, page := ruleTeam(t, e)
	pool := e.app.Pool()
	if _, err := pool.Exec(ctx, "UPDATE event_transport SET transport = 'postgres'"); err != nil {
		t.Fatal(err)
	}
	runner := e.app.EventRunner()
	if err := runner.EnsureCursors(ctx); err != nil {
		t.Fatal(err)
	}
	export := map[string]any{"space_id": space, "root_id": page, "format": "text"}
	owner.ok("POST", "/api/v1/exports", export)
	if ran, err := e.app.Jobs().RunOnce(ctx); err != nil || !ran {
		t.Fatalf("ran %v, err %v", ran, err)
	}
	relay := &outbox.Relay{Pool: pool, Sequencer: events.Sequencer{}}
	for n := 1; n > 0; {
		var err error
		if n, err = relay.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runner.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	body := scrape(t, e)
	for _, want := range []string{
		`kenwerk_job_wait_seconds_count{kind="export"} 1`,
		`kenwerk_job_run_seconds_count{kind="export"} 1`,
		`kenwerk_event_handled_since_sequenced_seconds_count{consumer="notifications"}`,
		`kenwerk_event_handled_since_written_seconds_count{consumer="notifications"}`,
		`kenwerk_event_age_seconds{consumer="notifications"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s in:\n%s", want, body)
		}
	}
}
