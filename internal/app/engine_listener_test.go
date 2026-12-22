// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/officedocs"
)

// serveUntil runs e with every loop and listener, and returns the address people use and how to stop it.
func serveUntil(t *testing.T, e *env) (address string, stop func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.app.Serve(ctx, ln) }()
	stop = func() {
		cancel()
		<-done
	}
	return ln.Addr().String(), stop
}

// reaches says whether something accepts a connection at address.
func reaches(address string) bool {
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// freePort is a port nothing on 127.0.0.2 uses.
func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	return port
}

func TestTheEngineListenerIsReachedOnlyAtItsOwnAddress(t *testing.T) {
	port := freePort(t)
	e := newEnvWith(t, func(c *config.Config) { c.WOPIAddr = "127.0.0.2:" + port })
	_, stop := serveUntil(t, e)
	deadline := time.Now().Add(10 * time.Second)
	for !reaches("127.0.0.2:"+port) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	resp, err := http.Get("http://127.0.0.2:" + port + "/wopi/files/x")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("without an engine the listener answers %d", resp.StatusCode)
	}
	if reaches("127.0.0.1:" + port) {
		t.Error("the listener answers on another address of the machine")
	}
	stop()
	if reaches("127.0.0.2:" + port) {
		t.Error("the listener outlives the server")
	}
}

// Both listeners end within one limit of time, so a slow request of a person must not use up the time
// a save of the engine has.
func TestTheEngineListenerStopsBesideTheListenerForPeople(t *testing.T) {
	engine := "127.0.0.2:" + freePort(t)
	e := newEnvWith(t, func(c *config.Config) { c.WOPIAddr = engine })
	address, stop := serveUntil(t, e)
	waitFor(t, "the listener of the engine", func() bool { return reaches(engine) })
	slow, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	// The server waits at least five seconds for a request whose head is on its way.
	if _, err := slow.Write([]byte("GET /livez HTTP/1.1\r\nHost:")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // until the connection is taken
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	deadline := time.Now().Add(3 * time.Second)
	for reaches(engine) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if reaches(engine) {
		t.Error("the listener of the engine waits for the requests of people")
	}
	select {
	case <-stopped:
		t.Error("the slow request did not hold the other listener, so this proves nothing")
	default:
	}
	_ = slow.Close()
	<-stopped
}

func TestATakenPortForTheEngineIsLoggedAndPeopleWorkOn(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	logs := &lockedBuffer{}
	e := newEnvLogging(t, func(c *config.Config) { c.WOPIAddr = taken.Addr().String() }, slog.New(slog.NewJSONHandler(logs, nil)))
	address, stop := serveUntil(t, e)
	defer stop()
	waitFor(t, "the listener to say that it is down", func() bool {
		return strings.Contains(logs.String(), "the listener for the office engine is down")
	})
	resp, err := http.Get("http://" + address + "/livez")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Kenwerk answers %d", resp.StatusCode)
	}
}

// System health tells whether the engine can reach a node, and a probe is told only where an engine is
// in force: most installations never use the add-on.
func TestAnAdministratorSeesThatTheEngineCannotReachTheNode(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	e := newEnvWith(t, func(c *config.Config) { c.WOPIAddr = taken.Addr().String() })
	root := admin(e)
	state := func() any { return root.ok("GET", "/api/v1/admin/system", nil)["office_listener"] }
	if got := state(); got != "off" {
		t.Fatalf("before the listener starts it is %v", got)
	}
	_, stop := serveUntil(t, e)
	waitFor(t, "the listener to try", func() bool { return state() == "down" })
	if notes := e.app.ReadyNotes(context.Background()); len(notes) != 0 {
		t.Fatalf("without an engine a probe is told %v", notes)
	}
	e.app.Office().UseEngine(officedocs.NewWOPI(&url.URL{Scheme: "http", Host: "engine"}, &url.URL{Scheme: "http", Host: "kenwerk"}))
	if notes := e.app.ReadyNotes(context.Background()); len(notes) != 1 || notes[0] != "office_listener_down" {
		t.Fatalf("with an engine a probe is told %v", notes)
	}
	_ = taken.Close()
	waitFor(t, "the listener to open", func() bool { return state() == "listening" })
	if notes := e.app.ReadyNotes(context.Background()); len(notes) != 0 {
		t.Fatalf("with the listener open a probe is told %v", notes)
	}
	stop()
}
