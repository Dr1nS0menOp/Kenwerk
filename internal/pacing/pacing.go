// SPDX-License-Identifier: Apache-2.0

// Package pacing lets background work give way while people wait for the database, so an
// import slows down when people are busy instead of slowing them (spec 122, M6).
package pacing

import (
	"context"
	"sync/atomic"
	"time"
)

// The bounds of a yield. A step is short, so the work goes on soon after people stop waiting;
// a yield is bounded, so work under people who are busy all day still ends: two imports that
// yield their most before every page still write about fourteen pages a second together,
// above the mark of ten (spec 122, M6).
const (
	step = 10 * time.Millisecond
	// MostPerYield is the longest one yield waits.
	MostPerYield = 100 * time.Millisecond
)

// Pacer tells background work when people wait. A nil Pacer never yields, as on a worker
// without the API, which has no people's gates to look at.
type Pacer struct {
	peopleWait func() bool
	yielded    atomic.Int64
}

// New returns a pacer that yields while peopleWait says people wait for the database. It is
// called often, so it must only read numbers in memory.
func New(peopleWait func() bool) *Pacer { return &Pacer{peopleWait: peopleWait} }

// Yield waits while people wait, at most MostPerYield. Work calls it before each unit, such as
// a page, and while it holds no connection. It returns the error of ctx when ctx ends first.
func (p *Pacer) Yield(ctx context.Context) error {
	if p == nil {
		return nil
	}
	if !p.peopleWait() {
		return nil
	}
	started := time.Now()
	defer func() { p.yielded.Add(int64(time.Since(started))) }()
	for time.Since(started) < MostPerYield {
		wait := min(step, MostPerYield-time.Since(started))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		if !p.peopleWait() {
			return nil
		}
	}
	return nil
}

// Yielded is how long the work paced by p has yielded in all.
func (p *Pacer) Yielded() time.Duration {
	if p == nil {
		return 0
	}
	return time.Duration(p.yielded.Load())
}
