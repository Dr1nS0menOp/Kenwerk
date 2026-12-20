// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"strings"
	"testing"
	"time"
)

func text(t *testing.T, r *Requests, gauges ...Gauge) string {
	t.Helper()
	var b strings.Builder
	if err := r.Write(&b, gauges); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestBucketsAreCumulativeAndEndInInf(t *testing.T) {
	r := NewRequests()
	r.Observe("GET", 200, 3*time.Millisecond)
	r.Observe("GET", 200, 300*time.Millisecond)
	r.Observe("GET", 200, time.Minute)
	got := text(t, r)
	for _, line := range []string{
		`_bucket{le="0.005"} 1`, `_bucket{le="0.5"} 2`, `_bucket{le="10"} 2`, `_bucket{le="+Inf"} 3`,
		`kenwerk_http_request_duration_seconds_count 3`,
	} {
		if !strings.Contains(got, line) {
			t.Errorf("missing %s in:\n%s", line, got)
		}
	}
}

func TestAMethodNobodyKnowsCannotGrowTheLabels(t *testing.T) {
	r := NewRequests()
	r.Observe("BREW", 405, time.Millisecond)
	r.Observe("KICK", 405, time.Millisecond)
	got := text(t, r)
	if !strings.Contains(got, `{method="OTHER",status="4xx"} 2`) || strings.Contains(got, "BREW") {
		t.Fatal(got)
	}
}

func TestAStatusOutsideTheRangeIsOther(t *testing.T) {
	r := NewRequests()
	r.Observe("GET", 0, time.Millisecond)
	if got := text(t, r); !strings.Contains(got, `status="other"`) {
		t.Fatal(got)
	}
}

func TestGaugesAreWrittenWithTheirType(t *testing.T) {
	got := text(t, NewRequests(), Gauge{Name: "kenwerk_x", Help: "An x.", Value: 2.5})
	if !strings.Contains(got, "# TYPE kenwerk_x gauge\nkenwerk_x 2.5\n") {
		t.Fatal(got)
	}
}

// A number that only rises, such as a total, is a counter to the scraper, which then reads a
// restart as a reset and not as a fall.
func TestACounterIsWrittenWithTheTypeCounter(t *testing.T) {
	got := text(t, NewRequests(), Gauge{Name: "kenwerk_x_total", Help: "Xs.", Value: 7, Counter: true})
	if !strings.Contains(got, "# TYPE kenwerk_x_total counter\nkenwerk_x_total 7\n") {
		t.Fatal(got)
	}
}

// Series of one name share one HELP and TYPE, as the text format requires.
func TestGaugesOfOneNameAreWrittenAsOneMetric(t *testing.T) {
	got := text(t, NewRequests(),
		Gauge{Name: "kenwerk_lag", Help: "A lag.", Value: 1, Label: Label{"consumer", "webhooks"}},
		Gauge{Name: "kenwerk_lag", Help: "A lag.", Value: 0, Label: Label{"consumer", "collab"}},
		Gauge{Name: "kenwerk_y", Help: "A y.", Value: 3})
	want := "# HELP kenwerk_lag A lag.\n# TYPE kenwerk_lag gauge\n" +
		"kenwerk_lag{consumer=\"webhooks\"} 1\nkenwerk_lag{consumer=\"collab\"} 0\n" +
		"# HELP kenwerk_y A y.\n# TYPE kenwerk_y gauge\nkenwerk_y 3\n"
	if !strings.HasSuffix(got, want) {
		t.Fatal(got)
	}
}
