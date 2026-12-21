// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"
)

// The text of an error can hold what a person typed, such as the name of a kind of task in a request.
// A log line must not end where that text holds a line break, or the rest of the text is a line the
// server never wrote. The JSON of the app's own log escapes it; these tests use a handler that does not,
// so that the safety does not rest on the handler of the day (CodeQL go/log-injection, wave FX24).

// plainLineHandler writes one line per record, "message key=value ...", with no escaping at all, as a
// handler written for a terminal might.
type plainLineHandler struct{ out *bytes.Buffer }

func (h plainLineHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h plainLineHandler) Handle(_ context.Context, r slog.Record) error {
	line := r.Message
	r.Attrs(func(a slog.Attr) bool {
		line += fmt.Sprintf(" %s=%s", a.Key, a.Value)
		return true
	})
	h.out.WriteString(line + "\n")
	return nil
}

func (h plainLineHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h plainLineHandler) WithGroup(string) slog.Handler      { return h }

// loggedLinesOf fails a request with err and returns the lines that a handler without escaping wrote.
func loggedLinesOf(t *testing.T, err error) []string {
	t.Helper()
	var out bytes.Buffer
	s := &Server{deps: Deps{Log: slog.New(plainLineHandler{&out})}}
	rec := httptest.NewRecorder()
	s.internalError(rec, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/admin/worker/tasks", nil), err)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	return strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
}

func TestALineBreakInTheTextOfAnErrorCannotStartAForgedLogLine(t *testing.T) {
	forged := "request failed error=nothing to see request_id=forged"
	cases := map[string]string{
		"a line feed":                 "no such kind\n" + forged,
		"a carriage return":           "no such kind\r" + forged,
		"both":                        "no such kind\r\n" + forged,
		"the next line, U+0085":       "no such kind\u0085" + forged,
		"the line separator, U+2028":  "no such kind" + string(rune(0x2028)) + forged,
		"an escape of a terminal":     "no such kind\x1b[2K" + forged,
		"a null byte":                 "no such kind\x00" + forged,
		"a line break among the text": "judged\nthe kind\nabove",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			lines := loggedLinesOf(t, errors.New(text))
			if len(lines) != 1 {
				t.Fatalf("the error wrote %d log lines, want 1:\n%q", len(lines), lines)
			}
			for _, r := range lines[0] {
				if unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp) {
					t.Errorf("the log line holds the control character %U: %q", r, lines[0])
				}
			}
			if !strings.Contains(lines[0], "no such kind") && !strings.Contains(lines[0], "judged") {
				t.Errorf("the log line lost the text of the error: %q", lines[0])
			}
		})
	}
}

func TestTheTextOfAnErrorWithoutControlCharactersIsLoggedAsItIs(t *testing.T) {
	const text = `pq: duplicate key value violates unique constraint "users_email_key" (café, 名前)`
	lines := loggedLinesOf(t, fmt.Errorf("store: %w", errors.New(text)))
	if want := "store: " + text; !strings.Contains(lines[0], want) {
		t.Errorf("the log line %q does not hold %q unchanged", lines[0], want)
	}
}
