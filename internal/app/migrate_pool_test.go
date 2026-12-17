// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// A worker that runs the contract migrations itself, without an owner of the tables, takes the
// connection from the pool of its work: while people hold every connection of the pool of
// requests, the migrations still run (spec 122, M7).
func TestContractMigrationsOfAWorkerTakeThePoolOfWork(t *testing.T) {
	tdb := testutil.Database(t)
	a := bareApp(t, tdb)
	requests := a.pools.Of(db.Requests)
	var held []*pgxpool.Conn
	for range requests.Config().MaxConns {
		c, err := requests.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	t.Cleanup(func() {
		for _, c := range held {
			c.Release()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.migrate(db.WithClass(ctx, db.Work), db.Options{IncludeContract: true}); err != nil {
		t.Fatalf("with the pool of requests full: %v", err)
	}
}
