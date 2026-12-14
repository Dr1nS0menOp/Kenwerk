// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// The backup service migrates every round, and a round that waits for ever for a lock another
// process holds also stops its backups (wave FX18). With a LockWait it gives up, says why, and
// the next round tries again.
func TestTheBackupServiceGivesUpWaitingForTheMigrationLockAfterItsLockWait(t *testing.T) {
	ctx := context.Background()
	tdb := testutil.EmptyDatabase(t)
	migs := migrationsOfTheRelease(t)
	holding, release := make(chan struct{}), make(chan struct{})
	// A failed check ends the test before the holder is let go; the holder would then keep the
	// lock and its connection, and the database of the test could not be dropped.
	var letGo sync.Once
	t.Cleanup(func() { letGo.Do(func() { close(release) }) })
	holderDone := make(chan error, 1)
	go func() {
		_, err := db.Migrate(ctx, tdb.Pool, migs, db.Options{Check: func(context.Context, db.Conn) error {
			close(holding)
			<-release
			return nil
		}})
		holderDone <- err
	}()
	<-holding

	started := time.Now()
	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, err := app.TendSchema(bounded, tdb.Pool, migs, app.TendOptions{LockWait: 300 * time.Millisecond, Log: slog.New(slog.DiscardHandler)})
	if !errors.Is(err, db.ErrMigrationLockBusy) {
		t.Fatalf("a round that waited for a lock held by another process: %v", err)
	}
	if took := time.Since(started); took > 20*time.Second {
		t.Fatalf("the round gave up after %s, want about 300ms", took)
	}
	letGo.Do(func() { close(release) })
	if err := <-holderDone; err != nil {
		t.Fatal(err)
	}
}
