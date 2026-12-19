// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"fmt"
	"io"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Histogram counts durations into buckets, one series for each value of one label, such as the
// wait for a connection of each pool (spec 122, PF2a). The label values come from the code,
// never from a request, so the series cannot grow without bound. A nil *Histogram is a
// measurement that is switched off: Observe on it does nothing.
type Histogram struct {
	name, help, labelName string
	// bounds are the upper bounds of the buckets, in seconds, in rising order.
	bounds []float64

	mu     sync.RWMutex
	series map[string]*histogramSeries
}

// histogramSeries holds the counts of one label value. The counts are atomic, so observing
// takes only the read lock of the map.
type histogramSeries struct {
	// perBucket[i] counts the observations that fell in bucket i alone; the last holds those
	// past every bound. The cumulative form is made when writing.
	perBucket []atomic.Uint64
	// sumBits are the bits of the float64 sum of the observations, in seconds. A count of
	// nanoseconds would end at 292 years, which the lag of a long backlog can pass.
	sumBits atomic.Uint64
}

// addSeconds adds to the sum without a lock, by trying again when another observation got in
// between the read and the write.
func (s *histogramSeries) addSeconds(seconds float64) {
	for {
		old := s.sumBits.Load()
		if s.sumBits.CompareAndSwap(old, math.Float64bits(math.Float64frombits(old)+seconds)) {
			return
		}
	}
}

// NewHistogram returns an empty histogram. bounds are in seconds and rise.
func NewHistogram(name, help, labelName string, bounds []float64) *Histogram {
	return &Histogram{name: name, help: help, labelName: labelName, bounds: slices.Clone(bounds), series: map[string]*histogramSeries{}}
}

// Observe records one duration for the series of labelValue. A negative duration counts as
// zero, so two clocks that disagree cannot put an observation in no bucket.
func (h *Histogram) Observe(labelValue string, took time.Duration) {
	if h == nil {
		return
	}
	took = max(took, 0)
	s := h.seriesOf(labelValue)
	seconds := took.Seconds()
	bucket, _ := slices.BinarySearch(h.bounds, seconds)
	s.perBucket[bucket].Add(1)
	s.addSeconds(seconds)
}

// seriesOf returns the series of a label value, made at its first use.
func (h *Histogram) seriesOf(labelValue string) *histogramSeries {
	h.mu.RLock()
	s, ok := h.series[labelValue]
	h.mu.RUnlock()
	if ok {
		return s
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok = h.series[labelValue]; ok {
		return s
	}
	s = &histogramSeries{perBucket: make([]atomic.Uint64, len(h.bounds)+1)}
	h.series[labelValue] = s
	return s
}

// write writes the histogram in the text format; a histogram without observations writes
// nothing, since a series that was never seen is not a series of zeros.
func (h *Histogram) write(w io.Writer) error {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	values := make([]string, 0, len(h.series))
	for v := range h.series {
		values = append(values, v)
	}
	h.mu.RUnlock()
	if len(values) == 0 {
		return nil
	}
	slices.Sort(values)
	if _, err := fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s histogram\n", h.name, h.help, h.name); err != nil {
		return err
	}
	for _, v := range values {
		if err := h.writeSeries(w, v); err != nil {
			return err
		}
	}
	return nil
}

func (h *Histogram) writeSeries(w io.Writer, labelValue string) error {
	h.mu.RLock()
	s := h.series[labelValue]
	h.mu.RUnlock()
	var cumulative uint64
	for i, bound := range h.bounds {
		cumulative += s.perBucket[i].Load()
		if _, err := fmt.Fprintf(w, "%s_bucket{%s=%q,le=%q} %d\n", h.name, h.labelName, labelValue, number(bound), cumulative); err != nil {
			return err
		}
	}
	cumulative += s.perBucket[len(h.bounds)].Load()
	_, err := fmt.Fprintf(w, "%s_bucket{%s=%q,le=\"+Inf\"} %d\n%s_sum{%s=%q} %s\n%s_count{%s=%q} %d\n",
		h.name, h.labelName, labelValue, cumulative,
		h.name, h.labelName, labelValue, number(math.Float64frombits(s.sumBits.Load())),
		h.name, h.labelName, labelValue, cumulative)
	return err
}
