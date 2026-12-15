// SPDX-License-Identifier: Apache-2.0

package publishing

import "time"

// Limits are the bounds of runs (chapter 12 of the study). They are a value of the service,
// so a test can lower them to reach a batch or a limit with a few pages.
type Limits struct {
	// OneTransaction is the largest run applied in one transaction: readers see the published
	// space as it was or as it will be, never half (PUB-450, PUB-1411).
	OneTransaction int
	// BatchSize is the number of pages of each batch of a larger run (PUB-451).
	BatchSize int
	// MaxPages is the largest run; a larger draft space is released by branches (PUB-1055).
	MaxPages int
	// PerPage and BytesPerSecond estimate how long a start takes. A run takes RunPerPage for a
	// page written with a set and PerPage for one that goes alone, and BytesPerSecond for its
	// files. A run estimated past TransactionBudget goes in batches even when it is small enough
	// for one transaction, and its batches hold fewer pages when their files would take longer,
	// so no transaction holds its locks and old rows for long (PUB-1106, spec 122 M5).
	PerPage           time.Duration
	RunPerPage        time.Duration
	BytesPerSecond    int64
	TransactionBudget time.Duration
	// RunsPerNode bounds the runs one worker carries out at once, so runs take at most two
	// connections of the pool (PUB-1105).
	RunsPerNode int
	// StaleAfter is how long a running run may go without a sign of life before it shows as
	// stopped, after its node died, so it can be resumed (PUB-1061, PUB-1032).
	StaleAfter time.Duration
	// Pause is how long a run waits before it asks again whether another run of its pair has
	// finished (PUB-452).
	Pause time.Duration
	// HandOverAfter is how long one job carries out a run before it hands the rest to a fresh
	// job, between two batches, so the largest run finishes within the time a job may take
	// (spec 122, M5).
	HandOverAfter time.Duration
	// HandOverLife is how long a handed-over run counts as going while its fresh job waits in
	// the queue or for a slot of its node, so no other release of the pair comes and goes
	// meanwhile (decision D19 of spec 122). A fresh job that begins later finds out whether one
	// did, and stops.
	HandOverLife time.Duration
	// PageByPage writes every page of a run alone, as runs did before spec 122. The set-based
	// form is held equal to it by the tests; a release of one page and the rare actions always
	// take this form.
	PageByPage bool
}

// DefaultLimits are those of the study: one transaction up to 1,000 pages and, since spec 122,
// 5 seconds, batches of 250, at most 50,000 pages and two runs at once per node.
func DefaultLimits() Limits {
	// PerPage is what a page of a start took on the development machine of wave PB2, under
	// load. RunPerPage is above what a page of a run of 1,000 in one transaction took there in
	// wave PF2g, 1.9 to 2.8 ms, so such a run stays one transaction (decision D15 of spec 122).
	return Limits{OneTransaction: 1000, BatchSize: 250, MaxPages: 50000, PerPage: 30 * time.Millisecond,
		RunPerPage: 4 * time.Millisecond, BytesPerSecond: 25 << 20, TransactionBudget: 5 * time.Second, RunsPerNode: 2,
		StaleAfter: 2 * time.Minute, Pause: time.Second, HandOverAfter: 40 * time.Minute, HandOverLife: time.Hour}
}

// estimate is how long a start of pages and bytes is expected to take.
func (l Limits) estimate(pages int, bytes int64) time.Duration {
	return time.Duration(pages)*l.PerPage + l.copyTime(bytes)
}

// runWork is what a run writes, as its preview counts it: the pages, those of them that go
// alone, and the bytes of the files it copies.
type runWork struct {
	pages, alone int
	bytes        int64
}

// runEstimate is how long a run is expected to take: a page that goes alone as long as a page of
// a start, the others as long as a page of a set (spec 122, M5).
func (l Limits) runEstimate(w runWork) time.Duration {
	together := max(w.pages-w.alone, 0)
	return time.Duration(together)*l.RunPerPage + time.Duration(w.alone)*l.PerPage + l.copyTime(w.bytes)
}

// copyTime is how long copying bytes of files is expected to take.
func (l Limits) copyTime(bytes int64) time.Duration {
	if l.BytesPerSecond <= 0 {
		return 0
	}
	return time.Duration(bytes * int64(time.Second) / l.BytesPerSecond)
}

// batchPages is the number of pages of each batch of a run in batches: BatchSize, or as many as
// fit in TransactionBudget at the run's time per page with its files, and at least one. A page
// whose own files take longer cannot be split (PUB-451, spec 122 M5).
func (l Limits) batchPages(w runWork) int {
	if w.pages <= 0 {
		return l.BatchSize
	}
	perPage := l.runEstimate(w) / time.Duration(w.pages)
	if perPage <= 0 {
		return l.BatchSize
	}
	return max(1, min(l.BatchSize, int(l.TransactionBudget/perPage)))
}

// batchesFor is the number of batches of a run, or 0 for one transaction (PUB-451, PUB-1106).
func (l Limits) batchesFor(w runWork) int {
	if w.pages <= l.OneTransaction && l.runEstimate(w) <= l.TransactionBudget {
		return 0
	}
	n := l.batchPages(w)
	return (w.pages + n - 1) / n
}
