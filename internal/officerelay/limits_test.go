// SPDX-License-Identifier: Apache-2.0

package officerelay

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The limits of an exchange, over real connections: a recorder has none that can be cut.

// patience is how long a test waits for what a limit should have ended long before.
const patience = 10 * time.Second

// inFront starts a server before the relay with a limit of its own for reading and writing.
func (w *world) inFront(limit time.Duration) *httptest.Server {
	w.t.Helper()
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { w.relay.Serve(rw, r, editorOrigin) }))
	front.Config.ReadTimeout, front.Config.WriteTimeout = limit, limit
	front.Start()
	w.t.Cleanup(front.Close)
	// Runs before that: a relay without an end would else keep the server from closing.
	w.t.Cleanup(w.engine.CloseClientConnections)
	return front
}

// fetchFile asks for a file of the editor, and gives its status and what arrived.
func (w *world) fetchFile(front *httptest.Server) (int, string, error) {
	w.t.Helper()
	client := &http.Client{Timeout: patience}
	resp, err := client.Get(front.URL + staticPath)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), err
}

const staticPath = engineRoot + "/browser/0123abcd/bundle.js"

func flush(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	if err := http.NewResponseController(w).Flush(); err != nil {
		t.Error(err)
	}
}

func TestAnEngineThatNeverAnswersEndsTheRequest(t *testing.T) {
	w := newWorld(t)
	w.relay.limits.headers = 100 * time.Millisecond
	w.answer = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	if status, _, err := w.fetchFile(w.inFront(time.Minute)); status != http.StatusBadGateway || err != nil {
		t.Fatalf("%d, %v", status, err)
	}
}

func TestAnAnswerThatStopsHalfwayNeverLooksWhole(t *testing.T) {
	half := strings.Repeat("x", 64<<10) // more than the buffers on the way hold
	for name, length := range map[string]string{"with its length": strconv.Itoa(2 * len(half)), "without a length": ""} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.relay.limits.exchange = 300 * time.Millisecond
			w.answer = func(rw http.ResponseWriter, r *http.Request) {
				if length != "" {
					rw.Header().Set("Content-Length", length)
				}
				_, _ = io.WriteString(rw, half)
				flush(t, rw)
				<-r.Context().Done()
			}
			_, body, err := w.fetchFile(w.inFront(time.Minute))
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("the browser took %d bytes for a whole answer: %v", len(body), err)
			}
		})
	}
}

// The server's own limits are for reading a request and for answers of Kenwerk itself.
func TestAnAnswerMayTakeLongerThanTheServersOwnLimits(t *testing.T) {
	w := newWorld(t)
	w.answer = func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(rw, "first ")
		flush(t, rw)
		time.Sleep(600 * time.Millisecond)
		_, _ = io.WriteString(rw, "last")
	}
	if _, body, err := w.fetchFile(w.inFront(200 * time.Millisecond)); body != "first last" || err != nil {
		t.Fatalf("%q, %v", body, err)
	}
}

// After a byte that belongs to no request the server no longer notices that a browser left, so only
// the limit of the exchange ends it.
func TestAByteTooManyDoesNotKeepAnExchangeOpen(t *testing.T) {
	w := newWorld(t)
	w.relay.limits.exchange = 300 * time.Millisecond
	w.answer = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	front := w.inFront(time.Minute)
	conn, err := net.Dial("tcp", front.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(patience)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET "+staticPath+" HTTP/1.1\r\nHost: office.example.com\r\n\r\nx"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("the exchange did not end: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("%d", resp.StatusCode)
	}
}
