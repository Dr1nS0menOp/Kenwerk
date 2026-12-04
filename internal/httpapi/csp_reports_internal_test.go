// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// cspServer is a server with only what the report route needs, and the log it writes.
func cspServer(perAddress, perInstance int) (*Server, *bytes.Buffer) {
	var log bytes.Buffer
	return &Server{
		deps:                Deps{Log: slog.New(slog.NewJSONHandler(&log, nil))},
		cspReportsByAddress: newLimiter(perAddress, cspReportWindow),
		cspReportsAll:       newLimiter(perInstance, cspReportWindow),
	}, &log
}

func sendCSPReport(s *Server, body string) int {
	rec := httptest.NewRecorder()
	s.handleCSPReport(rec, httptest.NewRequest(http.MethodPost, CSPReportPath, strings.NewReader(body)))
	return rec.Code
}

// A report of either form lands in the log with its directive and where the blocked thing came
// from, but no path or query that could hold a token (SEC-255).
func TestAReportOfThePolicyIsLoggedWithoutPathOrQuery(t *testing.T) {
	s, log := cspServer(10, 10)
	legacy := `{"csp-report":{"document-uri":"https://wiki.example.org/pages/1?token=page-secret",
		"violated-directive":"script-src-elem","effective-directive":"script-src-elem",
		"blocked-uri":"https://evil.example.com/steal.js?key=blocked-secret"}}`
	modern := `[{"type":"csp-violation","body":{"documentURL":"https://wiki.example.org/spaces/A#x",
		"effectiveDirective":"img-src","blockedURL":"inline"}},{"type":"deprecation","body":{}}]`
	for _, body := range []string{legacy, modern} {
		if got := sendCSPReport(s, body); got != http.StatusNoContent {
			t.Fatalf("a report was refused: %d", got)
		}
	}
	text := log.String()
	for _, want := range []string{"script-src-elem", "https://evil.example.com", "/pages/1", "img-src", "/spaces/A"} {
		if !strings.Contains(text, want) {
			t.Errorf("the log lacks %q: %s", want, text)
		}
	}
	for _, never := range []string{"page-secret", "blocked-secret", "steal.js"} {
		if strings.Contains(text, never) {
			t.Errorf("the log holds %q: %s", never, text)
		}
	}
	if strings.Count(text, "content security policy violation") != 2 {
		t.Fatalf("a report of another type was logged: %s", text)
	}
}

// The route is open to anyone, so what it takes is bounded: a body that is no report, a body
// that is too large, and a flood are refused (SEC-255).
func TestTheReportRouteRefusesWhatIsNoReportAndAFlood(t *testing.T) {
	s, log := cspServer(2, 10)
	if got := sendCSPReport(s, "not json"); got != http.StatusBadRequest {
		t.Fatalf("a body that is no report: %d", got)
	}
	big := `{"csp-report":{"document-uri":"https://wiki.example.org/` + strings.Repeat("a", maxCSPReportBytes) + `"}}`
	if got := sendCSPReport(s, big); got != http.StatusRequestEntityTooLarge {
		t.Fatalf("a report that is too large: %d", got)
	}
	if got := sendCSPReport(s, `[]`); got != http.StatusTooManyRequests {
		t.Fatalf("a third report of one address within the window: %d", got)
	}
	if log.Len() != 0 {
		t.Fatalf("a refused report was logged: %s", log.String())
	}
	s, _ = cspServer(10, 1)
	sendCSPReport(s, `[]`)
	if got := sendCSPReport(s, `[]`); got != http.StatusTooManyRequests {
		t.Fatalf("the instance took more than its limit: %d", got)
	}
}
