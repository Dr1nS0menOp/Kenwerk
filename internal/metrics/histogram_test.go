// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func histogramText(t *testing.T, hs ...*Histogram) string {
	t.Helper()
	var b strings.Builder
	if err := NewRequests().Write(&b, nil, hs...); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// A nil histogram is a measurement that is switched off, so the caller need not check.
func TestObservingOnANilHistogramDoesNothing(t *testing.T) {
	var h *Histogram
	h.Observe("work", time.Second)
	if got := histogramText(t, h); strings.Contains(got, "kenwerk_wait") {
		t.Fatal(got)
	}
}

// A clock that steps back, or two clocks that disagree, must not make a negative wait that
// lands in no bucket or breaks the sum.
func TestANegativeDurationCountsAsZero(t *testing.T) {
	h := NewHistogram("kenwerk_wait_seconds", "A wait.", "pool", []float64{0.001, 1})
	h.Observe("work", -5*time.Second)
	got := histogramText(t, h)
	for _, line := range []string{`kenwerk_wait_seconds_bucket{pool="work",le="0.001"} 1`, `kenwerk_wait_seconds_sum{pool="work"} 0`, `kenwerk_wait_seconds_count{pool="work"} 1`} {
		if !strings.Contains(got, line) {
			t.Errorf("missing %s in:\n%s", line, got)
		}
	}
}

func TestAnObservationPastTheLastBoundCountsOnlyInInf(t *testing.T) {
	h := NewHistogram("kenwerk_wait_seconds", "A wait.", "pool", []float64{0.001, 1})
	h.Observe("work", time.Minute)
	got := histogramText(t, h)
	for _, line := range []string{`le="0.001"} 0`, `le="1"} 0`, `le="+Inf"} 1`, `_sum{pool="work"} 60`, `_count{pool="work"} 1`} {
		if !strings.Contains(got, line) {
			t.Errorf("missing %s in:\n%s", line, got)
		}
	}
}

// The mark of the pools is "at most 2 ms", so a wait of exactly the bound is inside it.
func TestAnObservationOnABoundCountsInThatBucket(t *testing.T) {
	h := NewHistogram("kenwerk_wait_seconds", "A wait.", "pool", []float64{0.002, 0.005})
	h.Observe("requests", 2*time.Millisecond)
	if got := histogramText(t, h); !strings.Contains(got, `le="0.002"} 1`) {
		t.Fatal(got)
	}
}

// Buckets are cumulative: each counts every observation at or under its bound.
func TestHistogramBucketsAreCumulative(t *testing.T) {
	h := NewHistogram("kenwerk_wait_seconds", "A wait.", "pool", []float64{0.001, 0.01, 1})
	h.Observe("requests", 500*time.Microsecond)
	h.Observe("requests", 5*time.Millisecond)
	h.Observe("requests", 500*time.Millisecond)
	h.Observe("requests", 2*time.Second)
	got := histogramText(t, h)
	for _, line := range []string{`le="0.001"} 1`, `le="0.01"} 2`, `le="1"} 3`, `le="+Inf"} 4`, `_count{pool="requests"} 4`} {
		if !strings.Contains(got, line) {
			t.Errorf("missing %s in:\n%s", line, got)
		}
	}
}

// The text format names a metric once and keeps its series together; the series are in the
// order of their label values, so a scrape reads the same twice.
func TestHistogramSeriesShareOneHelpAndAreSortedByLabel(t *testing.T) {
	h := NewHistogram("kenwerk_wait_seconds", "A wait.", "pool", []float64{1})
	h.Observe("work", time.Millisecond)
	h.Observe("events", time.Millisecond)
	got := histogramText(t, h)
	if strings.Count(got, "# HELP kenwerk_wait_seconds") != 1 || strings.Count(got, "# TYPE kenwerk_wait_seconds histogram") != 1 {
		t.Fatal(got)
	}
	if strings.Index(got, `pool="events"`) > strings.Index(got, `pool="work"`) {
		t.Fatal(got)
	}
}

func TestAHistogramWithoutObservationsWritesNoSeries(t *testing.T) {
	h := NewHistogram("kenwerk_wait_seconds", "A wait.", "pool", []float64{1})
	if got := histogramText(t, h); strings.Contains(got, "kenwerk_wait_seconds") {
		t.Fatal(got)
	}
}

// The sum of a lag during a backlog can pass what a count of nanoseconds in an int64 holds (292
// years); a float of seconds has no such end.
func TestTheSumOfALongBacklogDoesNotOverflow(t *testing.T) {
	h := NewHistogram("kenwerk_wait_seconds", "A wait.", "consumer", []float64{1})
	longest := time.Duration(math.MaxInt64)
	h.Observe("notifications", longest)
	h.Observe("notifications", longest)
	want := 2 * longest.Seconds()
	got := histogramText(t, h)
	line := ""
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, `kenwerk_wait_seconds_sum{consumer="notifications"} `) {
			line = l
		}
	}
	sum, err := strconv.ParseFloat(strings.TrimPrefix(line, `kenwerk_wait_seconds_sum{consumer="notifications"} `), 64)
	if err != nil || math.Abs(sum-want) > want*1e-9 {
		t.Fatalf("sum %q (%v), want about %g in:\n%s", line, err, want, got)
	}
}

func TestHistogramsAreSafeForConcurrentUse(t *testing.T) {
	h := NewHistogram("kenwerk_wait_seconds", "A wait.", "pool", []float64{0.001, 1})
	var wg sync.WaitGroup
	// The scrapes run in goroutines of their own, where a test must not stop itself; it reads the
	// errors after they are done.
	scrapeErrors := make(chan error, 50)
	for i := range 8 {
		wg.Go(func() {
			label := []string{"requests", "work"}[i%2]
			for range 1000 {
				h.Observe(label, time.Millisecond)
			}
		})
	}
	wg.Go(func() {
		for range 50 {
			var b strings.Builder
			scrapeErrors <- NewRequests().Write(&b, nil, h)
		}
	})
	wg.Wait()
	close(scrapeErrors)
	for err := range scrapeErrors {
		if err != nil {
			t.Error(err)
		}
	}
	got := histogramText(t, h)
	for _, line := range []string{`_count{pool="requests"} 4000`, `_count{pool="work"} 4000`} {
		if !strings.Contains(got, line) {
			t.Errorf("missing %s in:\n%s", line, got)
		}
	}
}
