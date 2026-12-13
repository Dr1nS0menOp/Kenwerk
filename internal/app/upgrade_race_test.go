// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Two nodes that upgrade an installation at the same moment leave one marker of the upgrade: the
// second finds nothing left to migrate once it has the lock. A check that ran before the lock
// would see the first node's migration still pending, and mark the upgrade a second time (wave FX17).
func TestANodeStartingWhileAnotherUpgradesLeavesOneMarkerOfTheUpgrade(t *testing.T) {
	startsWhileAnotherUpgrades(t, func(tdb testutil.TestDB, _ []db.Migration) error {
		_, err := startNode(t, upgradeConfig(t, tdb.URL))
		return err
	})
}

func TestTheBackupServiceWhileAnotherUpgradesLeavesOneMarkerOfTheUpgrade(t *testing.T) {
	startsWhileAnotherUpgrades(t, func(tdb testutil.TestDB, migs []db.Migration) error {
		_, err := app.TendSchema(context.Background(), tdb.Pool, migs, app.TendOptions{
			BackupMaxAge: 24 * time.Hour, Log: slog.New(slog.DiscardHandler)})
		return err
	})
}

// startsWhileAnotherUpgrades upgrades an installation whose last migration the first run holds up,
// starts second while it waits, lets the first go on, and checks that the upgrade was marked once.
func startsWhileAnotherUpgrades(t *testing.T, second func(tdb testutil.TestDB, migs []db.Migration) error) {
	t.Helper()
	ctx := context.Background()
	tdb := testutil.EmptyDatabase(t)
	migs := migrationsOfTheRelease(t)
	held := lastTransactionalExpand(t, migs)
	if _, err := db.Migrate(ctx, tdb.Pool, migs[:held-1], db.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := app.NoteBackup(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	release := holdTheSlowMigration(t, tdb)

	firstDone := make(chan error, 1)
	go func() {
		check := func(ctx context.Context, conn db.Conn) error {
			return app.CheckBackupBeforeMigrating(ctx, conn, migs, 24*time.Hour, app.BackupRequired, slog.New(slog.DiscardHandler))
		}
		_, err := db.Migrate(ctx, tdb.Pool, stalled(migs, held), db.Options{Check: check})
		firstDone <- err
	}()
	waitForAMigrationToWait(t, tdb)

	secondDone := make(chan error, 1)
	go func() { secondDone <- second(tdb, migs) }()
	waitForAnotherNodeToAskForTheMigrationLock(t, tdb)
	release()
	if err := <-firstDone; err != nil {
		t.Fatalf("the first node: %v", err)
	}
	if err := <-secondDone; err != nil {
		t.Fatalf("the second node did not finish: %v", err)
	}
	if n := auditCount(t, tdb, app.ActionUpgradeStarted); n != 1 {
		t.Errorf("the upgrade was marked %d times, want once", n)
	}
}

// lastTransactionalExpand is the version of the last migration that a test can hold up before it
// commits: an expand migration that runs in a transaction. The migrations before it are the
// installation that is upgraded.
func lastTransactionalExpand(t *testing.T, migs []db.Migration) int {
	t.Helper()
	for i := len(migs) - 1; i >= 0; i-- {
		if migs[i].Phase == db.PhaseExpand && !migs[i].NoTransaction {
			return migs[i].Version
		}
	}
	t.Fatal("no migration to hold up")
	return 0
}

// waitForAMigrationToWait returns once a session waits on an advisory lock, which is the migration
// that a test holds up, after the check and the earlier statements of that run.
func waitForAMigrationToWait(t *testing.T, tdb testutil.TestDB) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var waiting bool
		err := tdb.Pool.QueryRow(context.Background(),
			"SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND NOT granted)").Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the first run never reached the migration that is held up")
}
