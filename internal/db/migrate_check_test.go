// SPDX-License-Identifier: Apache-2.0

package db_test

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

func oneMigration(t *testing.T) []db.Migration {
	t.Helper()
	migs, err := db.Parse(fstest.MapFS{"m/0001_a.sql": {Data: []byte("-- phase: expand\nCREATE TABLE fx_check_a (id int);")}}, "m")
	if err != nil {
		t.Fatal(err)
	}
	return migs
}

// A check that refuses stops the run before anything is applied, and its error comes back as
// it is, so a caller can still tell a refusal from a failure (wave FX17).
func TestAMigrationRunStopsWhereItsCheckRefuses(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	refusal := errors.New("not yet")
	rep, err := db.Migrate(context.Background(), tdb.Pool, oneMigration(t), db.Options{
		Check: func(context.Context, db.Conn) error { return refusal }})
	if !errors.Is(err, refusal) || len(rep.Applied) != 0 {
		t.Fatalf("applied %d, error %v", len(rep.Applied), err)
	}
	var n int
	if err := tdb.Pool.QueryRow(context.Background(), "SELECT count(*) FROM schema_migrations").Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d migrations recorded, error %v", n, err)
	}
}

// The check runs while this run holds the migration lock, which another session sees as a
// lock it cannot take.
func TestAMigrationCheckRunsUnderTheMigrationLock(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	var heldByAnother bool
	_, err := db.Migrate(ctx, tdb.Pool, oneMigration(t), db.Options{Check: func(ctx context.Context, _ db.Conn) error {
		return tdb.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks
			WHERE locktype = 'advisory' AND granted AND pid <> pg_backend_pid())`).Scan(&heldByAnother)
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !heldByAnother {
		t.Fatal("the check ran without the migration lock")
	}
}
