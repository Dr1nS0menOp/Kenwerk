// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// A first migration run that fails partway leaves a database with a few tables and no data. The
// next start must still take it for a new installation: asking for a backup of nothing would
// refuse it, and the one upgrade that goes on without a backup (ADR-042) would be spent on it
// (wave FX17).
func TestTheNextStartAfterAFirstMigrationThatFailedPartwayIsNoUpgrade(t *testing.T) {
	migs := migrationsOfTheRelease(t)
	for name, version := range map[string]int{
		"before the audit log exists": migs[1].Version,
		"in the middle of the list":   halfwayMigration(t, migs),
	} {
		t.Run(name+", by the backup service", func(t *testing.T) {
			tdb := afterAFirstRunThatFailedAt(t, migs, version)
			_, err := app.TendSchema(context.Background(), tdb.Pool, migs, app.TendOptions{
				BackupMaxAge: 24 * time.Hour, Log: slog.New(slog.DiscardHandler)})
			expectNothingTakenForAnUpgrade(t, tdb, err)
		})
		t.Run(name+", by a node", func(t *testing.T) {
			tdb := afterAFirstRunThatFailedAt(t, migs, version)
			_, err := startNode(t, upgradeConfig(t, tdb.URL))
			expectNothingTakenForAnUpgrade(t, tdb, err)
		})
	}
}

// An installation that was made before the note of an unfinished install carries none, and an
// upgrade of it still needs its backup.
func TestAnInstallationWithoutTheNoteStillNeedsABackupToUpgrade(t *testing.T) {
	tdb, migs := previousRelease(t)
	earlierUpgradeWithoutBackup(t, tdb)
	_, err := app.TendSchema(context.Background(), tdb.Pool, migs, app.TendOptions{
		BackupMaxAge: 24 * time.Hour, Log: slog.New(slog.DiscardHandler)})
	var refusal *app.UpgradeRefused
	if !errors.As(err, &refusal) {
		t.Fatalf("an upgrade without a backup went on: %v", err)
	}
}

// The check before an upgrade works on the connection that holds the migration lock. On a
// migration pool of one connection, a check that asked the pool for another would wait for ever.
func TestTheCheckBeforeAnUpgradeNeedsNoSecondConnection(t *testing.T) {
	tdb, migs := previousRelease(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	owner, err := db.Open(ctx, withMaxConnections(t, tdb.URL, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()

	// The backup rule is off, so the check goes on to leave the marker of the upgrade.
	if _, err := app.TendSchema(ctx, owner, migs, app.TendOptions{Log: slog.New(slog.DiscardHandler)}); err != nil {
		t.Fatalf("a pool of one connection could not run the check: %v", err)
	}
	if n := auditCount(t, tdb, app.ActionUpgradeStarted); n != 1 {
		t.Fatalf("%d markers of the upgrade, want 1", n)
	}
}

func migrationsOfTheRelease(t *testing.T) []db.Migration {
	t.Helper()
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	return migs
}

// afterAFirstRunThatFailedAt is an empty database whose first migration run applied what comes
// before the migration at version and failed in it.
func afterAFirstRunThatFailedAt(t *testing.T, migs []db.Migration, version int) testutil.TestDB {
	t.Helper()
	tdb := testutil.EmptyDatabase(t)
	failing := slices.Clone(migs)
	for i := range failing {
		if failing[i].Version == version {
			failing[i].SQL += "\n;SELECT 1 / 0;"
		}
	}
	if _, err := db.Migrate(context.Background(), tdb.Pool, failing, db.Options{}); err == nil {
		t.Fatalf("the first run did not fail at migration %d", version)
	}
	return tdb
}

// expectNothingTakenForAnUpgrade checks that a start went through and left no sign of an upgrade.
func expectNothingTakenForAnUpgrade(t *testing.T, tdb testutil.TestDB, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("the start after the failed first run was refused: %v", err)
	}
	for _, action := range []string{app.ActionUpgradeStarted, app.ActionUpgradeWithoutBackup} {
		if n := auditCount(t, tdb, action); n != 0 {
			t.Errorf("the unfinished installation recorded %d events %s", n, action)
		}
	}
}

// withMaxConnections is the URL with the size of the pool a migration URL may set.
func withMaxConnections(t *testing.T, raw string, n int) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("pool_max_conns", strconv.Itoa(n))
	u.RawQuery = q.Encode()
	return u.String()
}
