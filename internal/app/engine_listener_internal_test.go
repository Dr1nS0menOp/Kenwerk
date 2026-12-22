// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func quickEngineListener(address string) *engineListener {
	l := newEngineListener(address, http.NotFoundHandler(), slog.New(slog.DiscardHandler))
	l.firstRetry, l.lastRetry = time.Millisecond, 4*time.Millisecond
	return l
}

func stopEngineListener(t *testing.T, l *engineListener) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := l.stop(ctx); err != nil || ctx.Err() != nil {
		t.Fatalf("the listener did not stop: %v", err)
	}
	if l.up.Load() {
		t.Error("a listener that stopped says it listens")
	}
}

func wantListener(t *testing.T, l *engineListener, up bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); l.up.Load() != up; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the listener is up: %v, want %v", l.up.Load(), up)
		}
	}
}

// A listener that cannot open is no reason to give the office add-on up until a restart: the port may
// come free, and the network of the engine may come up after Kenwerk.
func TestTheEngineListenerOpensOnceItsPortIsFree(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := quickEngineListener(taken.Addr().String())
	var tries atomic.Int32
	l.listen = func(address string) (net.Listener, error) { tries.Add(1); return listenOnOneAddress(address) }
	go l.run()
	for deadline := time.Now().Add(10 * time.Second); tries.Load() < 3; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d tries on a taken port", tries.Load())
		}
	}
	if l.up.Load() {
		t.Fatal("the listener says it is up while its port is taken")
	}
	_ = taken.Close()
	wantListener(t, l, true)
	stopEngineListener(t, l)
}

func TestTheEngineListenerOpensAgainAfterItBroke(t *testing.T) {
	l := quickEngineListener("127.0.0.1:0")
	opened := make(chan net.Listener, 10)
	l.listen = func(address string) (net.Listener, error) {
		ln, err := listenOnOneAddress(address)
		if err == nil {
			opened <- ln
		}
		return ln, err
	}
	go l.run()
	first := <-opened
	wantListener(t, l, true)
	_ = first.Close()
	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		t.Fatal("the listener that broke did not open again")
	}
	wantListener(t, l, true)
	stopEngineListener(t, l)
}

// The waits between the tries grow, so a port taken for good costs next to nothing, and end at the
// longest, so the add-on comes back soon after the port is free.
func TestTheTriesOfTheEngineListenerComeFurtherApartUpToALimit(t *testing.T) {
	l := quickEngineListener("127.0.0.1:0")
	l.firstRetry, l.lastRetry = 20*time.Millisecond, 80*time.Millisecond
	tries := make(chan time.Time, 100)
	l.listen = func(string) (net.Listener, error) { tries <- time.Now(); return nil, errors.New("taken") }
	go l.run()
	last := <-tries
	for i, wait := range []time.Duration{20, 40, 80, 80} {
		at := <-tries
		if gap := at.Sub(last); gap < wait*time.Millisecond {
			t.Errorf("try %d came after %v, want at least %v ms", i+2, gap, int64(wait))
		}
		last = at
	}
	if at := <-tries; at.Sub(last) > 10*time.Second {
		t.Error("the waits grow without a limit")
	}
	stopEngineListener(t, l)
}

// A host name can stand for every address, which the check of the setting cannot see.
func TestTheEngineListenerNeverOpensOnEveryAddress(t *testing.T) {
	for _, address := range []string{":0", "0.0.0.0:0", "[::]:0"} {
		if ln, err := listenOnOneAddress(address); !errors.Is(err, errEveryAddress) {
			t.Errorf("%s: %v", address, err)
			if err == nil {
				_ = ln.Close()
			}
		}
	}
	ln, err := listenOnOneAddress("localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
}

// The engine is the only caller, but anything on its network can hold a connection open.
func TestTheEngineListenerWaitsForNobodyWithoutEnd(t *testing.T) {
	s := newEngineListener("127.0.0.1:0", http.NotFoundHandler(), slog.New(slog.DiscardHandler)).server
	for name, limit := range map[string]struct{ got, most time.Duration }{
		"the headers of a call":       {s.ReadHeaderTimeout, 10 * time.Second},
		"a call":                      {s.ReadTimeout, time.Minute},
		"an answer":                   {s.WriteTimeout, 2 * time.Minute},
		"a connection that is unused": {s.IdleTimeout, 2 * time.Minute},
	} {
		if limit.got <= 0 || limit.got > limit.most {
			t.Errorf("%s may take %v, want at most %v", name, limit.got, limit.most)
		}
	}
	if s.MaxHeaderBytes <= 0 || s.MaxHeaderBytes > 64<<10 {
		t.Errorf("the headers may hold %d bytes", s.MaxHeaderBytes)
	}
}
