// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// The backup service reads the state of the database before it migrates, and a pool whose
// connections all went silent would hold that read, and with it the rounds and the backups, for
// good. With a SetupAtMost the round gives up, says why, and the next round tries again.
func TestTheBackupServiceGivesUpReadingTheStateOfTheDatabaseAfterItsSetupTime(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	migs := migrationsOfTheRelease(t)
	cfg := tdb.Pool.Config().Copy()
	cfg.MaxConns, cfg.MinConns = 1, 0
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	held, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(held.Release)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	started := time.Now()
	_, err = app.TendSchema(ctx, pool, migs, app.TendOptions{SetupAtMost: 300 * time.Millisecond, Log: slog.New(slog.DiscardHandler)})
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("a round without a connection: %v (the test's own limit passed: %v)", err, ctx.Err() != nil)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("the round gave up after %s, want about 300ms", took)
	}
}
