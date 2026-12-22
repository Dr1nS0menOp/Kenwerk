// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// How long the listener of the office engine waits before it tries again: first a second, then twice
// as long each time, up to a minute.
const (
	engineRetryFirst = time.Second
	engineRetryMost  = time.Minute
)

// The states of the listener of the office engine on a node, as system health shows them.
const (
	engineListenerOff  = "off"
	engineListenerUp   = "listening"
	engineListenerDown = "down"
)

// errEveryAddress means the address of the listener is every address of the machine, which the check
// of the setting cannot see in a host name.
var errEveryAddress = errors.New("the address of the office engine's listener is every address of the machine")

// engineListener keeps the listener the office engine calls open (spec 126). It runs whether an engine
// is in force or not, so putting one in force needs no restart. An address that is taken, on a machine
// that may never use the add-on, does not stop Kenwerk: the listener tries again until it is stopped.
type engineListener struct {
	address string
	server  *http.Server
	log     *slog.Logger
	listen  func(address string) (net.Listener, error)
	// firstRetry and lastRetry are the shortest and the longest wait between two tries.
	firstRetry, lastRetry time.Duration

	up      atomic.Bool
	quit    chan struct{}
	stopped chan struct{}
}

func newEngineListener(address string, handler http.Handler, log *slog.Logger) *engineListener {
	return &engineListener{address: address, log: log, listen: listenOnOneAddress,
		firstRetry: engineRetryFirst, lastRetry: engineRetryMost,
		quit: make(chan struct{}), stopped: make(chan struct{}),
		server: &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       60 * time.Second,
			WriteTimeout:      120 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    64 << 10,
			ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		}}
}

func listenOnOneAddress(address string) (net.Listener, error) {
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	if at, ok := ln.Addr().(*net.TCPAddr); !ok || at.IP.IsUnspecified() {
		_ = ln.Close()
		return nil, errEveryAddress
	}
	return ln, nil
}

// run serves until stop, and opens the listener again whenever it did not open or broke.
func (l *engineListener) run() {
	defer close(l.stopped)
	wait, lastSaid := l.firstRetry, ""
	for {
		began := time.Now()
		err := l.serve()
		if errors.Is(err, http.ErrServerClosed) {
			return
		}
		if time.Since(began) > l.lastRetry {
			wait, lastSaid = l.firstRetry, ""
		}
		// The same trouble is said once, or a port taken for good would fill the log.
		if err.Error() != lastSaid {
			l.log.Error("the listener for the office engine is down; the office add-on cannot work on this node until it opens", "error", err)
			lastSaid = err.Error()
		}
		select {
		case <-l.quit:
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, l.lastRetry)
	}
}

// serve opens the listener and answers on it until it breaks or the server is shut down.
func (l *engineListener) serve() error {
	ln, err := l.listen(l.address)
	if err != nil {
		return err
	}
	l.up.Store(true)
	defer l.up.Store(false)
	l.log.Info("the listener for the office engine started", "addr", ln.Addr().String())
	return l.server.Serve(ln)
}

// stop ends the listener after the calls under way, and waits for run to end.
func (l *engineListener) stop(ctx context.Context) error {
	close(l.quit)
	err := l.server.Shutdown(ctx)
	select {
	case <-l.stopped:
	case <-ctx.Done():
	}
	return err
}

// serveEngine starts the listener of the office engine and returns how to stop it.
func (a *App) serveEngine() func(context.Context) error {
	handler := a.EngineHandler()
	if handler == nil || a.cfg.WOPIAddr == "" {
		return func(context.Context) error { return nil }
	}
	l := newEngineListener(a.cfg.WOPIAddr, handler, a.log)
	a.engineListener.Store(l)
	go l.run()
	return l.stop
}

// EngineListenerState says whether the office engine can reach this node: listening, down, or off on a
// node that serves no people.
func (a *App) EngineListenerState() string {
	switch l := a.engineListener.Load(); {
	case l == nil:
		return engineListenerOff
	case l.up.Load():
		return engineListenerUp
	}
	return engineListenerDown
}
