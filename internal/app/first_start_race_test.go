// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// slowMigrationHold is the advisory lock that the migration below waits on, so a test decides
// when the first node of a fresh installation finishes.
const slowMigrationHold = 7_100_017

// undefinedTable is the PostgreSQL error code for a table that does not exist yet.
const undefinedTable = "42P01"

// Two nodes that start at the same moment on an empty database must both come up, and the
// second must not take the first's half-made schema for an installation that needs a backup
// before it may be upgraded (wave FX17). The first node here stops inside a migration halfway,
// with the earlier ones committed; the second starts then.
func TestANodeStartingWhileAnotherMigratesAFreshDatabaseNeedsNoBackup(t *testing.T) {
	startsWhileAnotherMigrates(t, func(tdb testutil.TestDB, _ []db.Migration) error {
		_, err := startNode(t, upgradeConfig(t, tdb.URL))
		return err
	})
}

// The backup service migrates in Compose and on Kubernetes, so it must wait for the lock before
// it asks for a backup too.
func TestTheWorkerTendingAFreshDatabaseWhileAnotherMigratesItNeedsNoBackup(t *testing.T) {
	startsWhileAnotherMigrates(t, func(tdb testutil.TestDB, migs []db.Migration) error {
		_, err := app.TendSchema(context.Background(), tdb.Pool, migs, app.TendOptions{
			BackupMaxAge: 24 * time.Hour, Log: slog.New(slog.DiscardHandler)})
		return err
	})
}

// startsWhileAnotherMigrates runs a first migration of a fresh database that stops halfway, starts
// second while it waits, lets the first go on, and checks that both finish and that nothing
// was taken for an upgrade.
func startsWhileAnotherMigrates(t *testing.T, second func(tdb testutil.TestDB, migs []db.Migration) error) {
	t.Helper()
	tdb := testutil.EmptyDatabase(t)
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	halfway := halfwayMigration(t, migs)
	release := holdTheSlowMigration(t, tdb)

	firstDone := make(chan error, 1)
	go func() {
		_, err := db.Migrate(context.Background(), tdb.Pool, stalled(migs, halfway), db.Options{})
		firstDone <- err
	}()
	waitForMigrationsApplied(t, tdb, expandBefore(migs, halfway))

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
	for _, action := range []string{app.ActionUpgradeStarted, app.ActionUpgradeWithoutBackup} {
		if n := auditCount(t, tdb, action); n != 0 {
			t.Errorf("a fresh installation recorded %d events %s", n, action)
		}
	}
}

// holdTheSlowMigration takes the lock that the stalled migration waits on and gives back the
// function that lets it go. It is a lock of the session, not of a transaction: an open
// transaction would make the migrations that build an index concurrently wait for it.
func holdTheSlowMigration(t *testing.T, tdb testutil.TestDB) (release func()) {
	t.Helper()
	ctx := context.Background()
	hold, err := tdb.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hold.Release)
	if _, err := hold.Exec(ctx, "SELECT pg_advisory_lock($1)", slowMigrationHold); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := hold.Exec(ctx, "SELECT pg_advisory_unlock($1)", slowMigrationHold); err != nil {
			t.Fatal(err)
		}
	}
}

// expandBefore counts the expand migrations that a run commits before the one at version.
func expandBefore(migs []db.Migration, version int) int {
	n := 0
	for _, m := range migs {
		if m.Version < version && m.Phase == db.PhaseExpand {
			n++
		}
	}
	return n
}

// halfwayMigration is the version of an expand migration in the middle of the list that runs in
// a transaction, which a test can hold up before it commits.
func halfwayMigration(t *testing.T, migs []db.Migration) int {
	t.Helper()
	for _, m := range migs[len(migs)/2:] {
		if m.Phase == db.PhaseExpand && !m.NoTransaction {
			return m.Version
		}
	}
	t.Fatal("no migration to hold up halfway")
	return 0
}

// stalled is migs with one migration that, after its own statements, waits for the lock that
// a test holds. Its recorded checksum stays the real one, so another node accepts it.
func stalled(migs []db.Migration, version int) []db.Migration {
	out := slices.Clone(migs)
	for i := range out {
		if out[i].Version == version {
			out[i].SQL += fmt.Sprintf("\n;SELECT pg_advisory_xact_lock(%d);", slowMigrationHold)
		}
	}
	return out
}

// waitForMigrationsApplied returns once count migrations are recorded.
func waitForMigrationsApplied(t *testing.T, tdb testutil.TestDB, count int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	var n int
	for time.Now().Before(deadline) {
		err := tdb.Pool.QueryRow(context.Background(), "SELECT count(*) FROM schema_migrations").Scan(&n)
		var pgErr *pgconn.PgError
		if err != nil && !(errors.As(err, &pgErr) && pgErr.Code == undefinedTable) {
			t.Fatal(err)
		}
		if err == nil && n >= count {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the first node applied %d migrations, want %d", n, count)
}

// waitForAnotherNodeToAskForTheMigrationLock returns once a session other than the first
// node's has asked for the migration lock, so whatever a node does before asking is done.
func waitForAnotherNodeToAskForTheMigrationLock(t *testing.T, tdb testutil.TestDB) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var asked bool
		err := tdb.Pool.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid() AND query LIKE '%pg_try_advisory_lock%')`).Scan(&asked)
		if err != nil {
			t.Fatal(err)
		}
		if asked {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the second node never asked for the migration lock")
}
