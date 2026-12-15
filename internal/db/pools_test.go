// SPDX-License-Identifier: Apache-2.0

package db_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// someSizes are sizes of the background pools that leave room for every test here.
var someSizes = db.PoolSizes{Order: 2, Events: 6, Work: 10}

// openPools opens the pools of every class on a fresh database.
func openPools(t *testing.T, sizes db.PoolSizes) *db.Pools {
	t.Helper()
	tdb := testutil.Database(t)
	pools, err := db.OpenPools(context.Background(), tdb.URL, sizes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pools.Close)
	return pools
}

// sessionName is the application_name of the session a query under ctx ran on, which names
// the pool the connection came from.
func sessionName(t *testing.T, ctx context.Context, q db.Querier) string {
	t.Helper()
	var name string
	if err := q.QueryRow(ctx, "SELECT current_setting('application_name')").Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestEachClassOfWorkTakesItsConnectionsFromAPoolOfItsOwn(t *testing.T) {
	pools := openPools(t, someSizes)
	for class, want := range map[db.Class]string{
		db.Requests: "kenwerk", db.Order: "kenwerk-order", db.Events: "kenwerk-events", db.Work: "kenwerk-work",
	} {
		ctx := db.WithClass(context.Background(), class)
		if got := sessionName(t, ctx, pools); got != want {
			t.Errorf("%s: a query ran on %q, want %q", class, got, want)
		}
		err := pgx.BeginFunc(ctx, pools, func(tx pgx.Tx) error {
			if got := sessionName(t, ctx, tx); got != want {
				t.Errorf("%s: a transaction ran on %q, want %q", class, got, want)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := pools.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := sessionName(t, ctx, conn); got != want {
			t.Errorf("%s: an acquired connection is of %q, want %q", class, got, want)
		}
		conn.Release()
	}
}

func TestWorkWithoutAClassIsARequest(t *testing.T) {
	pools := openPools(t, someSizes)
	if got := sessionName(t, context.Background(), pools); got != "kenwerk" {
		t.Errorf("a query without a class ran on %q, want the requests pool", got)
	}
	if db.ClassOf(context.Background()) != db.Requests {
		t.Error("a context without a class does not count as a request")
	}
}

func TestTheBackgroundPoolsHaveTheirSizesAndConnectOnlyWhenUsed(t *testing.T) {
	pools := openPools(t, db.PoolSizes{Order: 1, Events: 3, Work: 4})
	for class, want := range map[db.Class]int32{db.Requests: 20, db.Order: 1, db.Events: 3, db.Work: 4} {
		pool := pools.Of(class)
		if got := pool.Config().MaxConns; got != want {
			t.Errorf("%s holds at most %d connections, want %d", class, got, want)
		}
		if class != db.Requests && pool.Stat().TotalConns() != 0 {
			t.Errorf("%s connected before its first use", class)
		}
	}
}

func TestAFullBackgroundPoolLeavesTheRequestsPoolFree(t *testing.T) {
	pools := openPools(t, db.PoolSizes{Order: 1, Events: 1, Work: 1})
	for _, class := range []db.Class{db.Order, db.Events, db.Work} {
		held, err := pools.Acquire(db.WithClass(context.Background(), class))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(held.Release)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if got := sessionName(t, ctx, pools); got != "kenwerk" {
		t.Errorf("a request ran on %q", got)
	}
	// The other side: a full pool of work makes work wait, and only work.
	waitCtx, stop := context.WithTimeout(db.WithClass(context.Background(), db.Work), 200*time.Millisecond)
	defer stop()
	if _, err := pools.Exec(waitCtx, "SELECT 1"); err == nil {
		t.Error("work found a connection in a pool of work that is full")
	}
}

func TestTheSizeOfAPoolIsThatOfTheClassOfTheWork(t *testing.T) {
	pools := openPools(t, db.PoolSizes{Order: 1, Events: 3, Work: 4})
	for class, want := range map[db.Class]int{db.Requests: 20, db.Order: 1, db.Events: 3, db.Work: 4} {
		if got := db.MaxConns(db.WithClass(context.Background(), class), pools); got != want {
			t.Errorf("%s: %d connections, want %d", class, got, want)
		}
	}
	if got := db.MaxConns(context.Background(), pools.Of(db.Work)); got != 4 {
		t.Errorf("one pool: %d connections, want 4", got)
	}
}

func TestAPoolSizeBelowOneIsRefused(t *testing.T) {
	tdb := testutil.Database(t)
	for _, sizes := range []db.PoolSizes{{Order: 0, Events: 1, Work: 1}, {Order: 1, Events: -1, Work: 1}, {Order: 1, Events: 1, Work: 0}} {
		// The refusal names the pool, so the operator knows which setting to fix.
		pools, err := db.OpenPools(context.Background(), tdb.URL, sizes)
		if err == nil {
			pools.Close()
			t.Errorf("sizes %+v were accepted", sizes)
		} else if !strings.Contains(err.Error(), "pool needs at least one connection") {
			t.Errorf("sizes %+v were refused for another reason: %v", sizes, err)
		}
	}
}

func TestQueriesAreCountedOverEveryPool(t *testing.T) {
	pools := openPools(t, someSizes)
	before := pools.Queries()
	for _, class := range []db.Class{db.Requests, db.Order, db.Events, db.Work} {
		if _, err := pools.Exec(db.WithClass(context.Background(), class), "SELECT 1"); err != nil {
			t.Fatal(err)
		}
	}
	if got := pools.Queries() - before; got != 4 {
		t.Errorf("counted %d queries over the pools, want 4", got)
	}
}
