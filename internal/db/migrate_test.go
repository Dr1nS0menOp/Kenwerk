// SPDX-License-Identifier: Apache-2.0

package db_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

func TestParseRules(t *testing.T) {
	cases := map[string]fstest.MapFS{
		"bad name":     {"m/1_init.sql": {Data: []byte("-- phase: expand\n")}},
		"no header":    {"m/0001_init.sql": {Data: []byte("CREATE TABLE x();")}},
		"gap":          {"m/0001_a.sql": {Data: []byte("-- phase: expand\n")}, "m/0003_b.sql": {Data: []byte("-- phase: expand\n")}},
		"wrong header": {"m/0001_a.sql": {Data: []byte("-- phase: shrink\n")}},
	}
	for name, fsys := range cases {
		if _, err := db.Parse(fsys, "m"); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	good := fstest.MapFS{
		"m/0002_b.sql": {Data: []byte("-- phase: contract\nDROP TABLE x;")},
		"m/0001_a.sql": {Data: []byte("-- phase: expand\nCREATE TABLE x();")},
	}
	migs, err := db.Parse(good, "m")
	if err != nil {
		t.Fatal(err)
	}
	if len(migs) != 2 || migs[0].Version != 1 || migs[1].Phase != db.PhaseContract {
		t.Fatalf("unexpected result %+v", migs)
	}
}

func TestEmbeddedMigrationsAreValid(t *testing.T) {
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(migs) == 0 || migs[0].Phase != db.PhaseExpand {
		t.Fatal("first migration must exist and be an expand migration")
	}
}

func TestMigrateIsIdempotentAndConcurrentSafe(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	migs, _ := db.Migrations()

	// Five nodes starting at the same moment must not trip over each other.
	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := db.Migrate(ctx, tdb.Pool, migs, db.Options{})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	rep, err := db.Migrate(ctx, tdb.Pool, migs, db.Options{})
	if err != nil || len(rep.Applied) != 0 {
		t.Fatalf("second run applied %d, err %v", len(rep.Applied), err)
	}
	n, err := db.PendingExpand(ctx, tdb.Pool, migs)
	if err != nil || n != 0 {
		t.Fatalf("pending = %d, err %v", n, err)
	}
}

// A run that may wait only so long for the migration lock gives up when another process holds it
// for longer, and says so; one with no limit waits its turn.
func TestARunWaitsForTheMigrationLockOnlyAsLongAsItMay(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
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
	_, err = db.Migrate(ctx, tdb.Pool, migs, db.Options{LockWait: 300 * time.Millisecond})
	if !errors.Is(err, db.ErrMigrationLockBusy) {
		t.Fatalf("a run that waited for a lock held by another: %v", err)
	}
	if took := time.Since(started); took < 300*time.Millisecond || took > 10*time.Second {
		t.Fatalf("the run gave up after %s, want about 300ms", took)
	}
	// The end of the caller's own context is not a busy lock.
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := db.Migrate(short, tdb.Pool, migs, db.Options{LockWait: time.Minute}); errors.Is(err, db.ErrMigrationLockBusy) || err == nil {
		t.Fatalf("a run whose context ended: %v", err)
	}
	letGo.Do(func() { close(release) })
	if err := <-holderDone; err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, tdb.Pool, migs, db.Options{LockWait: time.Second}); err != nil {
		t.Fatalf("a run after the lock was released: %v", err)
	}
}

// A session that does not hold the lock when the run lets go of it, which the run takes for a sign
// that something went wrong with the session, is closed and not returned to the pool, on a real
// connection too; the run itself ends well and the pool goes on working.
func TestASessionThatLostTheMigrationLockIsClosedAndNotKeptByThePool(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	_, err = db.Migrate(ctx, tdb.Pool, migs, db.Options{Check: func(ctx context.Context, conn db.Conn) error {
		if err := conn.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			return err
		}
		_, err := conn.Exec(ctx, "SELECT pg_advisory_unlock_all()")
		return err
	}})
	if err != nil {
		t.Fatalf("a run whose lock was gone at its end: %v", err)
	}
	// The server notices a closed connection a moment later.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var alive bool
		if err := tdb.Pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pid = $1)", pid).Scan(&alive); err != nil {
			t.Fatal(err)
		}
		if !alive {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the session that lost the lock is still open, in the pool")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := db.Migrate(ctx, tdb.Pool, migs, db.Options{LockWait: time.Second}); err != nil {
		t.Fatalf("a run after it: %v", err)
	}
}

// onlyConnection is a pool of the same database with one connection, which the test holds: a
// run that needs a connection has none to get.
func onlyConnection(t *testing.T, tdb testutil.TestDB) *pgxpool.Pool {
	t.Helper()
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
	return pool
}

// A run that may spend only so long on what comes before the lock, taking a connection and asking
// the server what it is, gives up when no connection comes: a pool whose connections all went
// silent would else hold the worker's rounds, and with them the backups, for good.
func TestARunThatCannotGetAConnectionGivesUpAfterItsSetupTime(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	pool := onlyConnection(t, tdb)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	started := time.Now()
	_, err = db.Migrate(ctx, pool, migs, db.Options{SetupAtMost: 300 * time.Millisecond})
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("a run without a connection: %v (the test's own limit passed: %v)", err, ctx.Err() != nil)
	}
	if took := time.Since(started); took < 300*time.Millisecond || took > 10*time.Second {
		t.Fatalf("the run gave up after %s, want about 300ms", took)
	}
}

func TestContractMigrationsWaitUntilAllowed(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	migs := []db.Migration{
		{Version: 1, Name: "add", Phase: db.PhaseExpand, SQL: "CREATE TABLE t (old text, new text)", Checksum: "a"},
		{Version: 2, Name: "drop_old", Phase: db.PhaseContract, SQL: "ALTER TABLE t DROP COLUMN old", Checksum: "b"},
	}
	rep, err := db.Migrate(ctx, tdb.Pool, migs, db.Options{})
	if err != nil || len(rep.Applied) != 1 || len(rep.PendingContract) != 1 {
		t.Fatalf("applied=%d pending=%d err=%v", len(rep.Applied), len(rep.PendingContract), err)
	}
	rep, err = db.Migrate(ctx, tdb.Pool, migs, db.Options{IncludeContract: true})
	if err != nil || len(rep.Applied) != 1 {
		t.Fatalf("contract run: applied=%d err=%v", len(rep.Applied), err)
	}
}

func TestOlderNodeAcceptsNewerDatabase(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	v1 := []db.Migration{{Version: 1, Name: "a", Phase: db.PhaseExpand, SQL: "CREATE TABLE a (id int)", Checksum: "a"}}
	v2 := append(v1, db.Migration{Version: 2, Name: "b", Phase: db.PhaseExpand, SQL: "CREATE TABLE b (id int)", Checksum: "b"})
	if _, err := db.Migrate(ctx, tdb.Pool, v2, db.Options{}); err != nil {
		t.Fatal(err)
	}
	// A node still running release N starts while N+1 already migrated: fine.
	rep, err := db.Migrate(ctx, tdb.Pool, v1, db.Options{})
	if err != nil || rep.NewerInDatabase != 1 {
		t.Fatalf("newer=%d err=%v", rep.NewerInDatabase, err)
	}
}

// Once a newer release ran a contract migration, what it removed may be what an older
// release still reads. That release must refuse to start, not fail on the first request.
func TestOlderNodeRefusesADatabaseAfterAContractMigration(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	v1 := []db.Migration{{Version: 1, Name: "add", Phase: db.PhaseExpand, SQL: "CREATE TABLE t (old text, new text)", Checksum: "a"}}
	v2 := append(v1, db.Migration{Version: 2, Name: "drop_old", Phase: db.PhaseContract, SQL: "ALTER TABLE t DROP COLUMN old", Checksum: "b"})
	if _, err := db.Migrate(ctx, tdb.Pool, v2, db.Options{IncludeContract: true}); err != nil {
		t.Fatal(err)
	}
	_, err := db.Migrate(ctx, tdb.Pool, v1, db.Options{})
	if !errors.Is(err, db.ErrNewerContract) || !strings.Contains(err.Error(), "0002_drop_old") {
		t.Fatalf("migrate: want ErrNewerContract naming 0002_drop_old, got %v", err)
	}
	if err := db.CheckCompatible(ctx, tdb.Pool, v1); !errors.Is(err, db.ErrNewerContract) {
		t.Fatalf("check: want ErrNewerContract, got %v", err)
	}
	if err := db.CheckCompatible(ctx, tdb.Pool, v2); err != nil {
		t.Fatalf("the release that ran it: %v", err)
	}
}

// A contract migration this release knows but has not run is no reason to refuse:
// it waits until every node knows it.
func TestPendingContractOfThisReleaseIsCompatible(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	migs := []db.Migration{
		{Version: 1, Name: "add", Phase: db.PhaseExpand, SQL: "CREATE TABLE t (old text)", Checksum: "a"},
		{Version: 2, Name: "drop_old", Phase: db.PhaseContract, SQL: "DROP TABLE t", Checksum: "b"},
		{Version: 3, Name: "more", Phase: db.PhaseExpand, SQL: "CREATE TABLE u (id int)", Checksum: "c"},
	}
	if err := db.CheckCompatible(ctx, tdb.Pool, migs); err != nil {
		t.Fatalf("before any migration: %v", err)
	}
	if _, err := db.Migrate(ctx, tdb.Pool, migs[:1], db.Options{}); err != nil {
		t.Fatal(err)
	}
	st, err := db.Status(ctx, tdb.Pool, migs)
	if err != nil || st.Newest != 1 || st.PendingExpand != 1 || st.PendingContract != 1 {
		t.Fatalf("status %+v, err %v", st, err)
	}
	if err := db.CheckCompatible(ctx, tdb.Pool, migs); err != nil {
		t.Fatal(err)
	}
}

func TestStatusOfAnEmptyDatabase(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	migs := []db.Migration{{Version: 1, Name: "a", Phase: db.PhaseExpand, SQL: "CREATE TABLE a (id int)", Checksum: "a"}}
	st, err := db.Status(context.Background(), tdb.Pool, migs)
	if err != nil || st.Newest != 0 || st.PendingExpand != 1 || st.PendingContract != 0 {
		t.Fatalf("status %+v, err %v", st, err)
	}
}

func TestEditedMigrationIsRefused(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	m := []db.Migration{{Version: 1, Name: "a", Phase: db.PhaseExpand, SQL: "CREATE TABLE a (id int)", Checksum: "original"}}
	if _, err := db.Migrate(ctx, tdb.Pool, m, db.Options{}); err != nil {
		t.Fatal(err)
	}
	m[0].Checksum = "edited"
	_, err := db.Migrate(ctx, tdb.Pool, m, db.Options{})
	if !errors.Is(err, db.ErrChecksumMismatch) {
		t.Fatalf("want ErrChecksumMismatch, got %v", err)
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	ctx := context.Background()
	m := []db.Migration{{Version: 1, Name: "bad", Phase: db.PhaseExpand,
		SQL: "CREATE TABLE ok_table (id int); SELECT * FROM does_not_exist;", Checksum: "x"}}
	_, err := db.Migrate(ctx, tdb.Pool, m, db.Options{})
	if err == nil || !strings.Contains(err.Error(), "0001_bad") {
		t.Fatalf("want failure naming the migration, got %v", err)
	}
	var exists bool
	_ = tdb.Pool.QueryRow(ctx, "SELECT to_regclass('ok_table') IS NOT NULL").Scan(&exists)
	if exists {
		t.Fatal("partial migration was not rolled back")
	}
}

// Nodes that start together all hand out the application role's rights. Found by
// running create-admin right after "docker compose up": without a lock PostgreSQL
// refuses with "tuple concurrently updated".
func TestGrantAppIsSafeFromManyNodes(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	role := "dfl_grant_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if _, err := tdb.Pool.Exec(ctx, "CREATE ROLE "+role); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = tdb.Pool.Exec(ctx, "DROP OWNED BY "+role)
		_, _ = tdb.Pool.Exec(ctx, "DROP ROLE "+role)
	})
	const nodes = 8
	errs := make(chan error, nodes)
	for range nodes {
		go func() { errs <- db.GrantApp(ctx, tdb.Pool, role) }()
	}
	for range nodes {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}
