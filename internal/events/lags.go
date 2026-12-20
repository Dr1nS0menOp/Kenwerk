// SPDX-License-Identifier: Apache-2.0

package events

import (
	"time"

	"github.com/kenwerk/kenwerk/internal/metrics"
)

// lagBounds are the buckets of the lag of a handled event, in seconds. 1 is the mark of the
// consumers (spec 068, D9), so it is measured exactly.
var lagBounds = []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60, 120, 300, 600}

// Lags is how long events waited before each consumer handled them, from two moments (spec 122,
// D8): the sequencing, which is what the consumer is held to, and the writing, which adds the
// time of the transaction that wrote the event. The first is the lag of the consumer, the second
// of the whole path; their difference is the writer's. A nil *Lags measures nothing.
type Lags struct {
	sinceSequenced, sinceWritten *metrics.Histogram
}

// NewLags returns lags with no observation.
func NewLags() *Lags {
	return &Lags{
		sinceSequenced: metrics.NewHistogram("kenwerk_event_handled_since_sequenced_seconds",
			"How long after the sequencer gave an event its position a consumer handled it.", "consumer", lagBounds),
		sinceWritten: metrics.NewHistogram("kenwerk_event_handled_since_written_seconds",
			"How long after the transaction that wrote an event began a consumer handled it.", "consumer", lagBounds),
	}
}

// Histograms are the two lags, for /metrics.
func (l *Lags) Histograms() []*metrics.Histogram {
	if l == nil {
		return nil
	}
	return []*metrics.Histogram{l.sinceSequenced, l.sinceWritten}
}

// handled records that consumer has passed e now: its batch is committed, or its retry succeeded.
// The ages of e were taken by the database's clock when the event was read, and the time since
// then by this process's clock, so two machines whose clocks differ do not skew the lag, and the
// handlers before e in its batch count.
func (l *Lags) handled(consumer string, e event) {
	if l == nil {
		return
	}
	sinceRead := time.Since(e.readAt)
	l.sinceSequenced.Observe(consumer, e.sequencedAge+sinceRead)
	l.sinceWritten.Observe(consumer, e.writtenAge+sinceRead)
}
