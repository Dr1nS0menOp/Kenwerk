// SPDX-License-Identifier: Apache-2.0

package pacing

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestBackgroundWorkGoesOnAtOnceWhileNobodyWaits(t *testing.T) {
	p := New(func() bool { return false })
	started := time.Now()
	if err := p.Yield(context.Background()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 5*time.Millisecond {
		t.Errorf("yielded %s while nobody waited", took)
	}
	if p.Yielded() != 0 {
		t.Errorf("counted %s yielded while nobody waited", p.Yielded())
	}
}

func TestBackgroundWorkWaitsWhilePeopleWaitAndGoesOnWhenTheyStop(t *testing.T) {
	var waiting atomic.Bool
	waiting.Store(true)
	p := New(waiting.Load)
	go func() {
		time.Sleep(40 * time.Millisecond)
		waiting.Store(false)
	}()
	started := time.Now()
	if err := p.Yield(context.Background()); err != nil {
		t.Fatal(err)
	}
	took := time.Since(started)
	if took < 30*time.Millisecond || took >= MostPerYield {
		t.Errorf("yielded %s, want until the people stopped waiting, about 40ms", took)
	}
	if p.Yielded() < 30*time.Millisecond {
		t.Errorf("counted %s yielded, want about 40ms", p.Yielded())
	}
}

// Work that yielded for ever would never end while people are busy all day.
func TestBackgroundWorkYieldsAtMostItsBoundEachTime(t *testing.T) {
	p := New(func() bool { return true })
	started := time.Now()
	if err := p.Yield(context.Background()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took < MostPerYield || took > MostPerYield+50*time.Millisecond {
		t.Errorf("yielded %s while people kept waiting, want %s", took, MostPerYield)
	}
}

func TestAYieldEndsWithItsContext(t *testing.T) {
	p := New(func() bool { return true })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := p.Yield(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want the end of the context", err)
	}
}

// A worker without the API has no people's gates to look at, so it never yields.
func TestAPacerOfNobodyNeverYields(t *testing.T) {
	var p *Pacer
	if err := p.Yield(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.Yielded() != 0 {
		t.Error("a pacer of nobody counts a yield")
	}
}
