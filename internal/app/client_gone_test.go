// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// A request the browser gave up on is not a fault of the server (spec 124, BW2, D27). The search box
// ends the request of every word it has typed past, so these are many exactly when search is slow;
// logged as errors and counted as 5xx they would fire the burn-rate alerts then.

const quickSearchPath = "/api/v1/search/quick"

// logRecord is the part of a JSON log line these tests read.
type logRecord struct {
	Level  string  `json:"level"`
	Msg    string  `json:"msg"`
	Path   string  `json:"path"`
	Status float64 `json:"status"`
}

func logRecordsOf(t *testing.T, logs *lockedBuffer) []logRecord {
	t.Helper()
	var records []logRecord
	lines := bufio.NewScanner(strings.NewReader(logs.String()))
	lines.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for lines.Scan() {
		var rec logRecord
		if err := json.Unmarshal(lines.Bytes(), &rec); err != nil {
			t.Fatalf("a log line is not JSON: %v: %s", err, lines.Text())
		}
		records = append(records, rec)
	}
	return records
}

// waitForTheRequestToBeLogged waits until the server has logged the end of the search, and returns
// that record: the server writes it after the handler has given up, long after the browser went.
func waitForTheRequestToBeLogged(t *testing.T, logs *lockedBuffer) logRecord {
	t.Helper()
	const (
		toFinish = 5 * time.Second
		poll     = 5 * time.Millisecond
	)
	deadline := time.Now().Add(toFinish)
	for time.Now().Before(deadline) {
		for _, rec := range logRecordsOf(t, logs) {
			if rec.Msg == "http request" && rec.Path == quickSearchPath {
				return rec
			}
		}
		time.Sleep(poll)
	}
	t.Fatalf("the server never logged the end of the search:\n%s", logs.String())
	return logRecord{}
}

func TestARequestTheBrowserGaveUpOnIsNeitherAnErrorNorAServerFailure(t *testing.T) {
	cases := []struct {
		name string
		// held is what the request waits on when the browser goes: a statement of the search, or
		// the lookup of the session before it.
		held string
	}{
		{"while a statement of the search runs", "pages, spaces"},
		{"while the session is looked up", "sessions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := &lockedBuffer{}
			e := newEnvLogging(t, withMetrics, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			anna := e.user("anna@example.com", identity.PermUseProduct)
			holderPID := holdTables(t, e, tc.held)
			asked, giveUp := context.WithCancel(context.Background())
			defer giveUp()
			finished := startQuickSearch(asked, e, anna)
			waitUntilStatementsWaiting(t, e, holderPID)

			giveUp()
			<-finished
			ended := waitForTheRequestToBeLogged(t, logs)

			for _, rec := range logRecordsOf(t, logs) {
				if rec.Level == slog.LevelError.String() {
					t.Errorf("a request the browser gave up on was logged as an error: %q", rec.Msg)
				}
			}
			if ended.Status < 400 || ended.Status >= 500 {
				t.Errorf("the request was logged with status %v, want a 4xx that no alert counts", ended.Status)
			}
			if body := scrape(t, e); strings.Contains(body, `status="5xx"`) {
				t.Errorf("a request the browser gave up on was counted as a 5xx:\n%s", body)
			}
		})
	}
}

// The other side of the same rule: a failure with the browser still there is an error and a 5xx.
func TestARequestThatFailsWhileTheBrowserWaitsIsStillAnErrorAndAServerFailure(t *testing.T) {
	logs := &lockedBuffer{}
	e := newEnvLogging(t, withMetrics, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	anna := e.user("anna@example.com", identity.PermUseProduct)
	// A search over a table that is gone fails for a reason of the server, not of the browser.
	if _, err := e.app.Pool().Exec(context.Background(), "ALTER TABLE pages RENAME TO pages_gone"); err != nil {
		t.Fatal(err)
	}

	if status, _ := anna.do("GET", quickSearchPath+"?q=plan", nil); status != 500 {
		t.Fatalf("the search answered %d, want 500", status)
	}
	var errorLines int
	for _, rec := range logRecordsOf(t, logs) {
		if rec.Level == slog.LevelError.String() {
			errorLines++
		}
	}
	if errorLines == 0 {
		t.Error("a failure of the server was not logged as an error")
	}
	if body := scrape(t, e); !strings.Contains(body, `status="5xx"`) {
		t.Errorf("a failure of the server was not counted as a 5xx:\n%s", body)
	}
}
