// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// heldKind is a kind of job whose jobs work until the test lets them go, and that counts how
// many run at once.
type heldKind struct {
	running atomic.Int32
	most    atomic.Int32
	started chan struct{}
	release chan struct{}
}

// holdKind registers kind on s through register, with jobs that hold their slot until release.
func holdKind(register func(string, Handler), kind string) *heldKind {
	k := &heldKind{started: make(chan struct{}, 100), release: make(chan struct{})}
	register(kind, func(ctx context.Context, _ Job) (any, error) {
		now := k.running.Add(1)
		defer k.running.Add(-1)
		for {
			most := k.most.Load()
			if now <= most || k.most.CompareAndSwap(most, now) {
				break
			}
		}
		k.started <- struct{}{}
		select {
		case <-k.release:
		case <-ctx.Done():
		}
		return nil, nil
	})
	return k
}

// waitStarts waits until n jobs of the kind started, and fails the test after a few seconds.
func (k *heldKind) waitStarts(t *testing.T, n int) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for range n {
		select {
		case <-k.started:
		case <-deadline:
			t.Fatalf("only some of %d jobs started", n)
		}
	}
}

// noMoreStarts fails the test when another job of the kind starts within a while.
func (k *heldKind) noMoreStarts(t *testing.T, why string) {
	t.Helper()
	select {
	case <-k.started:
		t.Errorf("a job started that should wait: %s", why)
	case <-time.After(2500 * time.Millisecond):
	}
}

// runLanes runs the lanes of s until the test ends.
func runLanes(t *testing.T, s *Service, kinds ...*heldKind) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	var done sync.WaitGroup
	done.Go(func() { s.Run(ctx) })
	t.Cleanup(func() {
		stop()
		for _, k := range kinds {
			close(k.release)
		}
		done.Wait()
	})
}

func enqueueN(t *testing.T, s *Service, kind string, n int) {
	t.Helper()
	for range n {
		enqueue(t, s, kind)
	}
}

func TestARuleRunNeverWaitsForALongOrAShortJob(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	long := holdKind(s.RegisterLong, "long")
	short := holdKind(s.Register, "short")
	rules := holdKind(s.RegisterRule, "rule")
	// More long and short jobs than their lanes have slots, so both lanes are full and more wait.
	enqueueN(t, s, "long", laneSlots[LaneLong]+3)
	enqueueN(t, s, "short", laneSlots[LaneShort]+3)
	runLanes(t, s, long, short, rules)
	long.waitStarts(t, laneSlots[LaneLong])
	short.waitStarts(t, laneSlots[LaneShort])

	enqueueN(t, s, "rule", laneSlots[LaneRules])
	rules.waitStarts(t, laneSlots[LaneRules])
	if got := int(rules.most.Load()); got != laneSlots[LaneRules] {
		t.Errorf("%d rule runs ran at once, want %d", got, laneSlots[LaneRules])
	}
}

func TestEachLaneRunsAtMostItsSlotsAndNoOtherKind(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	long := holdKind(s.RegisterLong, "long")
	short := holdKind(s.Register, "short")
	rules := holdKind(s.RegisterRule, "rule")
	// No rule runs wait, so a lane that took other kinds would start more long or short jobs.
	enqueueN(t, s, "long", laneSlots[LaneLong]+2)
	enqueueN(t, s, "short", laneSlots[LaneShort]+2)
	enqueueN(t, s, "rule", laneSlots[LaneRules]+2)
	runLanes(t, s, long, short, rules)
	long.waitStarts(t, laneSlots[LaneLong])
	short.waitStarts(t, laneSlots[LaneShort])
	rules.waitStarts(t, laneSlots[LaneRules])
	long.noMoreStarts(t, "the long lane is full")
	short.noMoreStarts(t, "the short lane is full")
	rules.noMoreStarts(t, "the rules lane is full")
	for name, k := range map[string]*heldKind{"long": long, "short": short, "rule": rules} {
		if want := laneSlots[laneOfName(name)]; int(k.most.Load()) != want {
			t.Errorf("%s: %d ran at once, want %d", name, k.most.Load(), want)
		}
	}
}

func laneOfName(name string) Lane {
	switch name {
	case "long":
		return LaneLong
	case "rule":
		return LaneRules
	}
	return LaneShort
}

func TestTheLanesOfANodeHoldSevenSlots(t *testing.T) {
	if laneSlots[LaneRules] != 4 || laneSlots[LaneShort] != 1 || laneSlots[LaneLong] != 2 {
		t.Fatalf("lanes %v, want rules 4, short 1 and long 2 (spec 122, D3)", laneSlots)
	}
}

func TestRunOnceStillTakesAJobOfAnyLane(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	var ran []string
	for kind, register := range map[string]func(string, Handler){"long": s.RegisterLong, "short": s.Register, "rule": s.RegisterRule} {
		register(kind, func(context.Context, Job) (any, error) { ran = append(ran, kind); return nil, nil })
		enqueue(t, s, kind)
	}
	for range 3 {
		if found, err := s.RunOnce(context.Background()); err != nil || !found {
			t.Fatalf("found %v, %v", found, err)
		}
	}
	if len(ran) != 3 {
		t.Errorf("ran %v, want a job of every lane", ran)
	}
}
