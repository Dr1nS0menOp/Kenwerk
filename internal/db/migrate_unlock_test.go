// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// lockSessionFake is a session that holds the migration lock, answering the unlock as the test
// tells it.
type lockSessionFake struct {
	unlock   func(ctx context.Context) (bool, error)
	hijacked bool
}

func (s *lockSessionFake) QueryRow(ctx context.Context, _ string, _ ...any) pgx.Row {
	return unlockRow{ctx: ctx, unlock: s.unlock}
}

// Hijack answers no connection: the test only needs to know that the session left the pool.
func (s *lockSessionFake) Hijack() *pgx.Conn {
	s.hijacked = true
	return nil
}

type unlockRow struct {
	ctx    context.Context
	unlock func(ctx context.Context) (bool, error)
}

func (r unlockRow) Scan(dest ...any) error {
	released, err := r.unlock(r.ctx)
	if err != nil {
		return err
	}
	*(dest[0].(*bool)) = released
	return nil
}

// A session that let go of the lock goes back to the pool, and one that could not say it did does
// not: a pooled session that still holds the lock would keep every other node from migrating for as
// long as the pool keeps it.
func TestASessionThatMayStillHoldTheMigrationLockLeavesThePool(t *testing.T) {
	cases := map[string]struct {
		unlock       func(ctx context.Context) (bool, error)
		wantHijacked bool
	}{
		"the lock was released": {func(context.Context) (bool, error) { return true, nil }, false},
		"the unlock failed":     {func(context.Context) (bool, error) { return false, errors.New("connection reset") }, true},
		"the lock was not held": {func(context.Context) (bool, error) { return false, nil }, true},
		// The fake gives up after two seconds so that a release without a limit fails this test
		// instead of hanging it.
		"the unlock hangs": {func(ctx context.Context) (bool, error) {
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(2 * time.Second):
				return false, errors.New("still hanging")
			}
		}, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := &lockSessionFake{unlock: c.unlock}
			started := time.Now()
			releaseMigrationLock(context.Background(), s, 50*time.Millisecond)
			if s.hijacked != c.wantHijacked {
				t.Fatalf("session taken out of the pool: %v, want %v", s.hijacked, c.wantHijacked)
			}
			if took := time.Since(started); took > time.Second {
				t.Fatalf("the release took %s, want at most its limit of 50ms", took)
			}
		})
	}
}

// The lock is let go also when the run's own context ended, which is why a run that was asked to
// stop does not leave the lock to the pool.
func TestTheMigrationLockIsLetGoAlsoAfterTheRunWasCancelled(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	s := &lockSessionFake{unlock: func(ctx context.Context) (bool, error) { return true, ctx.Err() }}
	releaseMigrationLock(ended, s, time.Second)
	if s.hijacked {
		t.Fatal("the unlock was cut short by the context of the run")
	}
}
