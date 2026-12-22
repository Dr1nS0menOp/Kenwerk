// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"sync"
	"time"
)

// The pace of the import (spec 125, D17): Kenwerk paces itself, so the vendor never sees a burst.
const (
	// DefaultCallsPerMinute is the pace an administrator may change within MinCallsPerMinute and
	// MaxCallsPerMinute.
	DefaultCallsPerMinute = 300
	MinCallsPerMinute     = 60
	MaxCallsPerMinute     = 1200
	// maxInFlight is the most calls that are on their way at once.
	maxInFlight = 2
)

// Clock is the time the pace is kept by. Tests give it their own, so no test waits.
type Clock struct {
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error
}

// realClock waits for real and ends the wait with the context.
func realClock() Clock {
	return Clock{Now: time.Now, Sleep: func(ctx context.Context, d time.Duration) error {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
}

// pacer lets calls start no faster than the pace, with at most maxInFlight on their way, and holds
// every call back when the site asked for a pause.
type pacer struct {
	clock    Clock
	interval time.Duration
	slots    chan struct{}

	mu   sync.Mutex
	next time.Time
	// slow is the moment until which the pace is halved: the site said it is near its limit.
	slow time.Time
}

func newPacer(perMinute, inFlight int, clock Clock) *pacer {
	if perMinute < MinCallsPerMinute || perMinute > MaxCallsPerMinute {
		perMinute = DefaultCallsPerMinute
	}
	if inFlight < 1 || inFlight > maxInFlight {
		inFlight = maxInFlight
	}
	return &pacer{clock: clock, interval: time.Minute / time.Duration(perMinute), slots: make(chan struct{}, inFlight)}
}

// acquire waits for a free place and for the turn of the call. A call that got a place releases it.
func (p *pacer) acquire(ctx context.Context) error {
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if wait := p.reserve(); wait > 0 {
		if err := p.clock.Sleep(ctx, wait); err != nil {
			p.release()
			return err
		}
	}
	return nil
}

func (p *pacer) release() { <-p.slots }

// reserve gives the call the next start time, and says how long it waits for it.
func (p *pacer) reserve() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock.Now()
	start := now
	if p.next.After(now) {
		start = p.next
	}
	gap := p.interval
	if now.Before(p.slow) {
		gap *= 2
	}
	p.next = start.Add(gap)
	return start.Sub(now)
}

// hold lets no call start before until.
func (p *pacer) hold(until time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if until.After(p.next) {
		p.next = until
	}
}

// slowUntil halves the pace until the moment the site named.
func (p *pacer) slowUntil(until time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if until.After(p.slow) {
		p.slow = until
	}
}
