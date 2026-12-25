// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Two lists saved at the same moment do not become one: the second waits for the first and replaces it.
func TestAListOfHostsSavedDuringAnotherSaveReplacesIt(t *testing.T) {
	ctx := context.Background()
	pool := testutil.Database(t).Pool
	s := NewService(pool, Options{})
	first, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Rollback(ctx) }() // after the commit there is nothing left to undo
	if _, err := first.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", hostsLockName); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Exec(ctx, "INSERT INTO outgoing_hosts (host, added_by) VALUES ('first.example.com', $1)", ids.New()); err != nil {
		t.Fatal(err)
	}
	saved := make(chan error, 1)
	go func() {
		saved <- s.SetHosts(ctx, identity.Caller{UserID: ids.New()}, []string{"second.example.com"})
	}()
	untilOneWaitsForALock(t, pool)
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
	if got, err := s.Hosts(ctx); err != nil || !slices.Equal(got, []string{"second.example.com"}) {
		t.Errorf("the list is %v (%v), want the one saved last", got, err)
	}
}

func untilOneWaitsForALock(t *testing.T, pool db.Pool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		var waiting bool
		if err := pool.QueryRow(context.Background(), `SELECT EXISTS (SELECT FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database()))`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
	}
	t.Error("nothing waited for the lock")
}
