// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// A worker that froze for longer than the heartbeat, whose job was failed as left behind, retried
// by an administrator and claimed by another worker, wakes up holding a claim that is no longer the
// job's. Whatever it writes to the job is matched on its own claim, so it neither renews the
// heartbeat of the new holder nor overwrites how that holder ends the job.

// reclaimedJob is a job that one claim took, that was then failed, retried and claimed again: the
// frozen holder's view of it and the new holder's.
func reclaimedJob(t *testing.T, pool *pgxpool.Pool, s *Service) (frozen, holder Job) {
	t.Helper()
	ctx := context.Background()
	s.Register("fenced", func(context.Context, Job) (any, error) { return nil, nil })
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := s.Enqueue(ctx, tx, "fenced", map[string]any{}, ids.New())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	frozen, found, err := s.claimNext(ctx, []string{"fenced"})
	if err != nil || !found {
		t.Fatalf("first claim: %v %v", found, err)
	}
	// Failed as left behind and retried, as FailStale and Retry write it. A retried job is taken a
	// second after its last start, so the start is moved back by two seconds, for the frozen holder
	// too: the claims then differ only by the second claim.
	if _, err := pool.Exec(ctx, `UPDATE jobs SET status = 'queued', result = '{}', finished_at = NULL,
		started_at = started_at - interval '2 seconds' WHERE id = $1`, frozen.ID); err != nil {
		t.Fatal(err)
	}
	frozen.claimedAt = frozen.claimedAt.Add(-2 * time.Second)
	holder, found, err = s.claimNext(ctx, []string{"fenced"})
	if err != nil || !found || holder.ID != frozen.ID {
		t.Fatalf("second claim: %v %v", found, err)
	}
	return frozen, holder
}

// resultOf reads the status and the result of a job.
func resultOf(t *testing.T, pool *pgxpool.Pool, j Job) (status, result string) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), "SELECT status, result::text FROM jobs WHERE id = $1", j.ID).Scan(&status, &result); err != nil {
		t.Fatal(err)
	}
	return status, result
}

func TestAFrozenHolderCannotRenewTheHeartbeatOfAJobClaimedAgain(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	s := worker(tdb.Pool)
	frozen, holder := reclaimedJob(t, tdb.Pool, s)
	if alive, err := s.showAlive(ctx, frozen); err != nil || alive {
		t.Fatalf("the frozen holder renewed the heartbeat of a job another worker holds: %v %v", alive, err)
	}
	if alive, err := s.showAlive(ctx, holder); err != nil || !alive {
		t.Fatalf("the holder could not renew its own heartbeat: %v %v", alive, err)
	}
}

// holderEnds are the ways the holder of a job writes how it ended.
func holderEnds() map[string]func(s *Service, j Job) error {
	return map[string]func(s *Service, j Job) error{
		"its end": func(s *Service, j Job) error {
			return s.storeEnd(context.Background(), j, StatusDone, []byte(`"late"`))
		},
		"its failure": func(s *Service, j Job) error {
			return s.storeEnd(context.Background(), j, StatusFailed, []byte(`"late"`))
		},
		"a stop from outside": func(s *Service, j Job) error {
			return s.settleCutShort(context.Background(), context.Background(), j, errCutShort)
		},
		"its turn later": func(s *Service, j Job) error {
			return s.requeue(context.Background(), j, ErrNotYet)
		},
	}
}

func TestAFrozenHolderCannotEndAJobClaimedAgain(t *testing.T) {
	for name, end := range holderEnds() {
		t.Run(name, func(t *testing.T) {
			tdb := testutil.Database(t)
			s := worker(tdb.Pool)
			var settled int
			s.OnInterrupted("fenced", func(context.Context, pgx.Tx, Job) error {
				settled++
				return nil
			})
			frozen, holder := reclaimedJob(t, tdb.Pool, s)
			if err := end(s, frozen); err != nil {
				t.Fatal(err)
			}
			if status, result := resultOf(t, tdb.Pool, holder); status != StatusRunning || result != "{}" {
				t.Fatalf("the frozen holder wrote %s over the job another worker holds: %s %s", name, status, result)
			}
			if settled != 0 {
				t.Fatalf("the frozen holder had the kind settle a job another worker holds, %d times", settled)
			}
			if err := s.storeEnd(context.Background(), holder, StatusDone, []byte(`"ok"`)); err != nil {
				t.Fatal(err)
			}
			if status, result := resultOf(t, tdb.Pool, holder); status != StatusDone || result != `"ok"` {
				t.Fatalf("the holder could not end its job: %s %s", status, result)
			}
		})
	}
}

// A module that writes for a job checks, in its own transaction, that the job still holds its claim.
func TestOnlyTheCurrentClaimHoldsAJob(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	s := worker(tdb.Pool)
	frozen, holder := reclaimedJob(t, tdb.Pool, s)
	holds := func(j Job) bool {
		var held bool
		if err := pgx.BeginFunc(ctx, tdb.Pool, func(tx pgx.Tx) (err error) {
			held, err = s.Holds(ctx, tx, j)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return held
	}
	if holds(frozen) {
		t.Fatal("a claim that was taken over still holds the job")
	}
	if !holds(holder) {
		t.Fatal("the current claim does not hold the job")
	}
	if _, err := tdb.Pool.Exec(ctx, "UPDATE jobs SET status = 'failed' WHERE id = $1", holder.ID); err != nil {
		t.Fatal(err)
	}
	if holds(holder) {
		t.Fatal("a job that was failed is still held")
	}
	if holds(Job{ID: holder.ID}) {
		t.Fatal("a job that was never claimed is held")
	}
}

func TestOnlyTheCurrentClaimIsClaimed(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	s := worker(tdb.Pool)
	frozen, holder := reclaimedJob(t, tdb.Pool, s)
	claimed := func(j Job) bool {
		ok, err := s.Claimed(ctx, tdb.Pool, j)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if claimed(frozen) {
		t.Fatal("a claim that was taken over is still claimed")
	}
	if !claimed(holder) {
		t.Fatal("the current claim is not claimed")
	}
	if _, err := tdb.Pool.Exec(ctx, "UPDATE jobs SET status = 'failed' WHERE id = $1", holder.ID); err != nil {
		t.Fatal(err)
	}
	if claimed(holder) {
		t.Fatal("a job that was failed is still claimed")
	}
}
