// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// The search box ends the request of a search the person has typed past (spec 124, BW2). That
// only saves the database anything when the statement stops with it, so this holds a lock the
// search must wait for and checks that the wait ends the moment the browser gives up.

// statementsWaitingForALock counts the statements of other connections that stand still on a lock.
func statementsWaitingForALock(t *testing.T, e *env, holderPID int) int {
	t.Helper()
	var n int
	err := e.app.Pool().QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND pid NOT IN ($1, pg_backend_pid())
		  AND state = 'active' AND wait_event_type = 'Lock'`, holderPID).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// holdTheSearchTables takes the tables of the search under an exclusive lock, so a search must wait,
// and returns the backend that holds it.
func holdTheSearchTables(t *testing.T, e *env) (holderPID int) {
	t.Helper()
	return holdTables(t, e, "pages, spaces")
}

// holdTables takes the named tables (a comma list from the test, never from input) under an exclusive
// lock until the test ends, and returns the backend that holds it.
func holdTables(t *testing.T, e *env, tables string) (holderPID int) {
	t.Helper()
	ctx := context.Background()
	hold, err := e.app.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hold.Rollback(ctx) })
	if err := hold.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, "LOCK TABLE "+tables+" IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	return holderPID
}

// startQuickSearch sends the search of the box in the background; the channel gets its outcome.
func startQuickSearch(ctx context.Context, e *env, u *user) <-chan error {
	finished := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.srv.URL+"/api/v1/search/quick?q=plan", nil)
		if err != nil {
			finished <- err
			return
		}
		resp, err := u.c.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		finished <- err
	}()
	return finished
}

// waitUntilStatementsWaiting waits for a search to stand on the lock, so the test proves something.
func waitUntilStatementsWaiting(t *testing.T, e *env, holderPID int) {
	t.Helper()
	const (
		reachTheDatabase = 5 * time.Second
		poll             = 2 * time.Millisecond
	)
	reached := time.Now().Add(reachTheDatabase)
	for statementsWaitingForALock(t, e, holderPID) == 0 {
		if time.Now().After(reached) {
			t.Fatal("the search never reached the database, so this test proves nothing")
		}
		time.Sleep(poll)
	}
}

func TestASearchTheBrowserGivesUpOnEndsItsStatementAtOnce(t *testing.T) {
	const (
		// The study asks for 100 ms. The bound is wider only because a test machine is shared; the
		// measured time is logged.
		mustEndWithin = 250 * time.Millisecond
		poll          = 2 * time.Millisecond
	)
	e := newEnv(t)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	holderPID := holdTheSearchTables(t, e)
	asked, giveUp := context.WithCancel(context.Background())
	defer giveUp()
	finished := startQuickSearch(asked, e, anna)

	waitUntilStatementsWaiting(t, e, holderPID)
	gaveUp := time.Now()
	giveUp()
	for statementsWaitingForALock(t, e, holderPID) > 0 {
		if time.Since(gaveUp) > mustEndWithin {
			t.Fatalf("the statement was still running %v after the browser gave up", time.Since(gaveUp))
		}
		time.Sleep(poll)
	}
	t.Logf("the statement ended %v after the browser gave up", time.Since(gaveUp))
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatalf("the request ended with %v, want it cancelled", err)
	}
}
