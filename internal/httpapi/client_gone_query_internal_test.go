// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// A module keeps an error of the database to itself: it wraps it with %v, so the cancel is not in
// its chain. The request still ends as one the browser gave up on.

// answerAfter runs query as a request that the browser breaks off, wraps what it returns as a
// module does, and gives the status of the answer.
func answerAfter(t *testing.T, query func(ctx context.Context, giveUp context.CancelFunc) error) int {
	t.Helper()
	var out bytes.Buffer
	s := &Server{deps: Deps{Log: slog.New(slog.NewJSONHandler(&out, nil))}}
	ctx, giveUp := context.WithCancel(context.Background())
	defer giveUp()
	rec := httptest.NewRecorder()
	withRequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := query(r.Context(), giveUp)
		if err == nil {
			t.Error("the query did not fail")
		}
		giveUp()
		s.internalError(w, r, fmt.Errorf("pages: read author names: %v", err))
	})).ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/pages", nil))
	return rec.Code
}

func TestAQueryThatTheBrowserBrokeOffAnswersA4xxThoughItsErrorIsKeptInside(t *testing.T) {
	pool := testutil.EmptyDatabase(t).Pool
	var n int
	for name, query := range map[string]func(context.Context, context.CancelFunc) error{
		"before the query": func(ctx context.Context, giveUp context.CancelFunc) error {
			giveUp()
			return pool.QueryRow(ctx, "SELECT 1").Scan(&n)
		},
		"while the query runs": func(ctx context.Context, giveUp context.CancelFunc) error {
			time.AfterFunc(200*time.Millisecond, giveUp)
			_, err := pool.Exec(ctx, "SELECT pg_sleep(10)")
			return err
		},
		"inside a transaction": func(ctx context.Context, giveUp context.CancelFunc) error {
			tx, err := pool.Begin(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }() // nothing was written
			giveUp()
			return tx.QueryRow(ctx, "SELECT 1").Scan(&n)
		},
	} {
		if got := answerAfter(t, query); got != statusClientClosedRequest {
			t.Errorf("%s: status %d, want %d", name, got, statusClientClosedRequest)
		}
	}
}

func TestAFailedQueryOfARequestTheBrowserBrokeOffLaterIsStillA500(t *testing.T) {
	pool := testutil.EmptyDatabase(t).Pool
	got := answerAfter(t, func(ctx context.Context, _ context.CancelFunc) error {
		_, err := pool.Exec(ctx, "SELECT * FROM no_such_table")
		return err
	})
	if got != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", got)
	}
}
