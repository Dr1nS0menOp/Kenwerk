// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// fakeClock is a clock whose sleeps move it, so the pace can be read off without waiting.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

func (c *fakeClock) clock() Clock { return Clock{Now: c.Now, Sleep: c.Sleep} }

func newTestPacer(c *fakeClock, perMinute, inFlight int) *pacer {
	return newPacer(perMinute, inFlight, c.clock())
}

func TestCallsAreSpacedSoThePaceNeverPassesTheSetting(t *testing.T) {
	c := newFakeClock()
	p := newTestPacer(c, 60, 2)
	start := c.Now()
	for range 5 {
		if err := p.acquire(context.Background()); err != nil {
			t.Fatal(err)
		}
		p.release()
	}
	// Five calls at 60 a minute: the first at once, the others a second apart.
	if got := c.Now().Sub(start); got != 4*time.Second {
		t.Fatalf("five calls took %v, want 4s", got)
	}
}

func TestAHoldDelaysEveryCallAfterIt(t *testing.T) {
	c := newFakeClock()
	p := newTestPacer(c, 600, 2)
	p.hold(c.Now().Add(30 * time.Second))
	start := c.Now()
	if err := p.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.release()
	if got := c.Now().Sub(start); got != 30*time.Second {
		t.Fatalf("the call waited %v, want the hold of 30s", got)
	}
}

func TestNearTheLimitHalvesThePaceUntilTheReset(t *testing.T) {
	c := newFakeClock()
	p := newTestPacer(c, 60, 2)
	p.slowUntil(c.Now().Add(10 * time.Second))
	start := c.Now()
	for range 3 {
		_ = p.acquire(context.Background())
		p.release()
	}
	// At half the pace the gap is 2s: the third call starts 4s after the first.
	if got := c.Now().Sub(start); got != 4*time.Second {
		t.Fatalf("three calls took %v at half pace, want 4s", got)
	}
	c.now = c.now.Add(time.Minute)
	p.next = time.Time{}
	before := c.Now()
	for range 2 {
		_ = p.acquire(context.Background())
		p.release()
	}
	if got := c.Now().Sub(before); got != time.Second {
		t.Fatalf("after the reset two calls took %v, want 1s", got)
	}
}

func TestACancelledWaitReturnsAtOnce(t *testing.T) {
	c := newFakeClock()
	p := newTestPacer(c, 60, 2)
	ctx, cancel := context.WithCancel(context.Background())
	_ = p.acquire(ctx)
	p.release()
	cancel()
	if err := p.acquire(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want the cancellation", err)
	}
}

func TestNoMoreCallsAreInFlightThanTheLimit(t *testing.T) {
	c := newFakeClock()
	p := newTestPacer(c, 6000, 2)
	ctx := context.Background()
	_ = p.acquire(ctx)
	_ = p.acquire(ctx)
	third, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := p.acquire(third); err == nil {
		t.Fatal("a third call went out while two were in flight")
	}
	p.release()
	if err := p.acquire(ctx); err != nil {
		t.Fatalf("a call waited after one was released: %v", err)
	}
}
