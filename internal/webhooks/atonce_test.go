// SPDX-License-Identifier: Apache-2.0

package webhooks

import (
	"context"
	"testing"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Deliveries run on the pool of work, so how many run at once follows that pool as well as the
// size of the node: half the pool of work at most, and a quarter of the pool of requests at most
// (spec 122, D34). The pool of requests of a test holds 20 connections.
func TestDeliveriesAtOnceFollowThePoolOfWork(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	for work, want := range map[int]int{1: 1, 2: 1, 6: 3, 40: 5} {
		pools, err := db.OpenPools(context.Background(), tdb.URL, db.PoolSizes{Order: 1, Events: 1, Work: work})
		if err != nil {
			t.Fatal(err)
		}
		got := (&Service{pool: pools}).atOnce()
		pools.Close()
		if got != want {
			t.Errorf("with a pool of work of %d, %d deliveries at once, want %d", work, got, want)
		}
	}
}
