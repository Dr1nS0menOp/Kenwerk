// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// endsIn is a time on the clock of the database.
func endsIn(t *testing.T, tx pgx.Tx, d time.Duration) time.Time {
	t.Helper()
	var ends time.Time
	if err := tx.QueryRow(t.Context(), "SELECT clock_timestamp() + make_interval(secs => $1)", d.Seconds()).Scan(&ends); err != nil {
		t.Fatal(err)
	}
	return ends
}

// The end of a decision counts for the whole of its transaction, whose own now() stands still.
func TestNothingIsKeptAfterADecisionEnded(t *testing.T) {
	const life = 300 * time.Millisecond
	tdb := testutil.Database(t)
	waits := func(d time.Duration) func(context.Context, pgx.Tx) error {
		return func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "SELECT pg_sleep($1)", d.Seconds())
			return err
		}
	}
	for name, tc := range map[string]struct {
		life time.Duration
		keep func(context.Context, pgx.Tx) error
		late bool
	}{
		"kept in time":              {10 * time.Second, waits(0), false},
		"over before it began":      {-time.Second, waits(0), true},
		"waiting when it ended":     {life, waits(10 * time.Second), true},
		"ready just after it ended": {life, func(_ context.Context, tx pgx.Tx) error { return waits(2*life)(t.Context(), tx) }, true},
	} {
		t.Run(name, func(t *testing.T) {
			started := time.Now()
			err := pgx.BeginFunc(t.Context(), tdb.Pool, func(tx pgx.Tx) error {
				return withinTime(t.Context(), tx, endsIn(t, tx, tc.life), func(ctx context.Context) error { return tc.keep(ctx, tx) })
			})
			e, refused := apperr.As(err)
			if tc.late != (refused && e.Code == "decision_too_late") || (!tc.late && err != nil) {
				t.Fatalf("got %v", err)
			}
			if took := time.Since(started); took > 5*time.Second {
				t.Fatalf("it went on for %s", took)
			}
		})
	}
}
