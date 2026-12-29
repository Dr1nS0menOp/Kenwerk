// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

func enqueueIn(t *testing.T, s *Service, kind string, rest time.Duration) {
	t.Helper()
	ctx := context.Background()
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := s.EnqueueIn(ctx, tx, kind, map[string]any{}, identity.Caller{UserID: ids.New()}, rest)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// A job queued for later waits in the queue until its time, and the jobs behind it pass it.
func TestAJobQueuedForLaterIsNotTakenBeforeItsTime(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	ran := 0
	s.Register("later", func(context.Context, Job) (any, error) { ran++; return nil, nil })
	enqueueIn(t, s, "later", time.Hour)
	var waits bool
	if err := tdb.Pool.QueryRow(context.Background(), `SELECT started_at > now() + interval '30 minutes' FROM jobs WHERE kind = 'later'`).Scan(&waits); err != nil || !waits {
		t.Fatalf("a job queued for an hour does not wait that long: %v %v", waits, err)
	}
	if did, err := s.RunOnce(context.Background()); err != nil || did {
		t.Fatalf("a job that waits an hour was taken at once: %v %v", did, err)
	}
	if _, err := tdb.Pool.Exec(context.Background(), `UPDATE jobs SET started_at = now() - interval '5 seconds' WHERE kind = 'later'`); err != nil {
		t.Fatal(err)
	}
	if did, err := s.RunOnce(context.Background()); err != nil || !did || ran != 1 {
		t.Fatalf("the job was not taken when its time came: %v %v %d", did, err, ran)
	}
}

func TestAJobQueuedWithoutARestIsTakenAtOnce(t *testing.T) {
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	s.Register("now", func(context.Context, Job) (any, error) { return nil, nil })
	enqueueIn(t, s, "now", 0)
	if did, err := s.RunOnce(context.Background()); err != nil || !did {
		t.Fatalf("a job without a rest was not taken: %v %v", did, err)
	}
}
