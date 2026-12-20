// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A request ends as "the browser gave up" only when the error says cancelled and the request itself
// was cancelled (spec 124, BW2, D27). The test over the whole server is in internal/app.

func failedRequest(ctx context.Context, t *testing.T, err error) (status int, log string) {
	t.Helper()
	var out bytes.Buffer
	s := &Server{deps: Deps{Log: slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}}
	rec := httptest.NewRecorder()
	s.internalError(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/search/quick", nil), err)
	return rec.Code, out.String()
}

func TestACancelledErrorOfARequestTheBrowserGaveUpOnIsLoggedAtDebugAndAnswersA4xx(t *testing.T) {
	gone, giveUp := context.WithCancel(context.Background())
	giveUp()
	// A driver wraps what it got, so the test does too.
	status, log := failedRequest(gone, t, errors.Join(errors.New("query"), context.Canceled))
	if status != statusClientClosedRequest {
		t.Errorf("status %d, want %d", status, statusClientClosedRequest)
	}
	if strings.Contains(log, `"level":"ERROR"`) || !strings.Contains(log, `"level":"DEBUG"`) {
		t.Errorf("a request the browser gave up on was not logged at debug level only: %s", log)
	}
}

func TestACancelledErrorWhileTheBrowserIsStillThereIsAnErrorAndA500(t *testing.T) {
	status, log := failedRequest(context.Background(), t, context.Canceled)
	if status != http.StatusInternalServerError || !strings.Contains(log, `"level":"ERROR"`) {
		t.Errorf("status %d, log %s: want a 500 and an error", status, log)
	}
}

func TestAnotherErrorOfARequestTheBrowserGaveUpOnIsStillAnErrorAndA500(t *testing.T) {
	gone, giveUp := context.WithCancel(context.Background())
	giveUp()
	status, log := failedRequest(gone, t, errors.New("the table is gone"))
	if status != http.StatusInternalServerError || !strings.Contains(log, `"level":"ERROR"`) {
		t.Errorf("status %d, log %s: want a 500 and an error", status, log)
	}
}

// A request that ran out of its own time is the server's to answer, not a browser that left, whatever
// the error of the statement says.
func TestARequestThatRanOutOfTimeIsStillAnErrorAndA500(t *testing.T) {
	late, stop := context.WithTimeout(context.Background(), time.Nanosecond)
	defer stop()
	<-late.Done()
	status, log := failedRequest(late, t, context.Canceled)
	if status != http.StatusInternalServerError || !strings.Contains(log, `"level":"ERROR"`) {
		t.Errorf("status %d, log %s: want a 500 and an error", status, log)
	}
}
