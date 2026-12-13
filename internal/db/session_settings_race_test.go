// SPDX-License-Identifier: Apache-2.0

package db_test

import (
	"context"
	"sync"
	"testing"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Every node applies the session settings after its migrations. Two nodes that do it at the
// same moment write the same catalogue row, and PostgreSQL fails the second with "tuple
// concurrently updated", so a node did not start (wave FX17). Taking turns, none fails.
func TestNodesApplyingTheSessionSettingsTogetherAllSucceed(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	const nodes, rounds = 8, 30
	var wg sync.WaitGroup
	errs := make(chan error, nodes*rounds)
	for range nodes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range rounds {
				errs <- db.ApplySessionSettings(ctx, tdb.Pool)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a node failed to apply the session settings: %v", err)
		}
	}
}
