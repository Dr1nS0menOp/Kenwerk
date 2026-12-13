// SPDX-License-Identifier: Apache-2.0

package db_test

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

func twoMigrations(t *testing.T, second string) []db.Migration {
	t.Helper()
	migs, err := db.Parse(fstest.MapFS{
		"m/0001_a.sql": {Data: []byte("-- phase: expand\nCREATE TABLE fx_note_a (id int);")},
		"m/0002_b.sql": {Data: []byte("-- phase: expand\n" + second)},
	}, "m")
	if err != nil {
		t.Fatal(err)
	}
	return migs
}

// A first run that stops partway is told apart from an installation to upgrade, until a run
// finishes the job (wave FX17).
func TestAFirstRunThatFailsPartwayLeavesTheInstallUnfinishedUntilARunFinishes(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx, tdb.Pool, twoMigrations(t, "SELECT 1 / 0;"), db.Options{}); err == nil {
		t.Fatal("the failing migration did not fail")
	}
	whole := twoMigrations(t, "CREATE TABLE fx_note_b (id int);")
	st, err := db.Status(ctx, tdb.Pool, whole)
	if err != nil {
		t.Fatal(err)
	}
	if st.Newest != 1 || !st.InstallUnfinished || !st.FreshInstall() {
		t.Fatalf("after the failed first run: %+v", st)
	}

	if _, err := db.Migrate(ctx, tdb.Pool, whole, db.Options{}); err != nil {
		t.Fatal(err)
	}
	if st, err = db.Status(ctx, tdb.Pool, whole); err != nil || st.InstallUnfinished || st.FreshInstall() {
		t.Fatalf("after the run that finished it: %+v, %v", st, err)
	}
}

// An installation that is migrated whole, and meets a migration again later, is an upgrade and
// never an unfinished install.
func TestALaterRunNeverMakesTheInstallUnfinished(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	whole := twoMigrations(t, "CREATE TABLE fx_note_b (id int);")
	if _, err := db.Migrate(ctx, tdb.Pool, whole[:1], db.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, tdb.Pool, whole, db.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := tdb.Pool.Exec(ctx, "DELETE FROM schema_migrations WHERE version = 2"); err != nil {
		t.Fatal(err)
	}
	if _, err := tdb.Pool.Exec(ctx, "DROP TABLE fx_note_b"); err != nil {
		t.Fatal(err)
	}
	st, err := db.Status(ctx, tdb.Pool, whole)
	if err != nil || st.InstallUnfinished || st.FreshInstall() {
		t.Fatalf("an installation to upgrade: %+v, %v", st, err)
	}
}
