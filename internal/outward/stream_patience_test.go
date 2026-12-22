// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/tlsnote"
)

// The patience of a call must hold in the way the installation builds its fetcher, with the notes of
// TLS that wrap the transport: a call to a host that says nothing ends, and does not hold a worker.
const testPatience = 300 * time.Millisecond

// patientFetcher builds the fetcher as the installation does, with notes of TLS, and with the
// loopback allowed because the servers of the tests live on it.
func patientFetcher() *fetcher {
	notes := tlsnote.NewBook(slog.New(slog.DiscardHandler))
	return newFetcherWithPatience(Options{AllowPrivate: true, TLSNotes: notes}, testPatience)
}

func endsWithin(t *testing.T, limit time.Duration, call func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- call() }()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("the call was still waiting after %s", limit)
		return nil
	}
}

func TestACallToAHostThatNeverSendsHeadersEnds(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(func() { close(release); srv.Close() })
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = endsWithin(t, 5*time.Second, func() error {
		stream, err := patientFetcher().get(context.Background(), checkedAddress{u}, GetRequest{MaxBytes: 1 << 10})
		if err == nil {
			_ = stream.Body.Close()
		}
		return err
	})
	if err == nil {
		t.Fatal("a host that sends no headers gave an answer")
	}
}

func TestACallToAHostThatStallsTheHandshakeEnds(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	held := make(chan net.Conn, 8)
	var accepting sync.WaitGroup
	accepting.Add(1)
	t.Cleanup(func() {
		_ = ln.Close()
		accepting.Wait()
		close(held)
		for conn := range held {
			_ = conn.Close()
		}
	})
	go func() {
		defer accepting.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			// Held open and never answered, so that only a timeout of the handshake ends the call.
			held <- conn
		}
	}()
	u := &url.URL{Scheme: "https", Host: ln.Addr().String(), Path: "/"}
	err = endsWithin(t, 5*time.Second, func() error {
		stream, err := patientFetcher().get(context.Background(), checkedAddress{u}, GetRequest{MaxBytes: 1 << 10})
		if err == nil {
			_ = stream.Body.Close()
		}
		return err
	})
	if err == nil {
		t.Fatal("a host that stalls the handshake gave an answer")
	}
}
