// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/officedocs"
	"github.com/kenwerk/kenwerk/internal/restore"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// putRestore writes a restore in a state, as the console and the worker would.
func putRestore(t *testing.T, tdb testutil.TestDB, state string, changed bool, step string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := tdb.Pool.Exec(context.Background(), `INSERT INTO ops.restores (id, backup_name, requested_by_name, state, changed, step)
		VALUES ($1, 'kenwerk-20261111T071618Z', 'test', $2, $3, $4)`, id, state, changed, step); err != nil {
		t.Fatal(err)
	}
	return id
}

// The waiting page of a restore names the step, never the backup or the person, and lets
// the node go once the restore is done.
func TestANodeWaitsOnThePageWhileARestoreRunsAndGoesOnAfter(t *testing.T) {
	tdb := testutil.Database(t)
	id := putRestore(t, tdb, restore.StateRestoring, true, "restoring the database")
	r, err := restore.MustWait(context.Background(), tdb.Pool)
	if err != nil || r == nil {
		t.Fatalf("a restore that changes the installation keeps the nodes waiting: %+v %v", r, err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := "http://" + ln.Addr().String()
	node := uuid.New()
	done := make(chan error, 1)
	go func() {
		done <- waitForRestore(context.Background(), tdb.Pool, ln, r, node, 50*time.Millisecond, slog.New(slog.DiscardHandler))
	}()
	resp, err := http.Get(addr + "/somewhere")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body), "restoring the database") ||
		strings.Contains(string(body), "kenwerk-2026") || strings.Contains(string(body), "test") {
		t.Fatalf("the page: %d %s", resp.StatusCode, body)
	}
	resp, err = http.Get(addr + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	var ready map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&ready)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || ready["status"] != "restoring" {
		t.Fatalf("/readyz while restoring: %d %v", resp.StatusCode, ready)
	}
	// The page says when it failed, with the way back.
	if err := restore.Fail(context.Background(), tdb.Pool, id, "failed while restoring the stored files and keys"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(addr + "/")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if strings.Contains(string(body), "way-back") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the page never showed the way back: %s", body)
		}
		time.Sleep(50 * time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatalf("the node stopped waiting while the restore had failed: %v", err)
	default:
	}
	var mode string
	if err := tdb.Pool.QueryRow(context.Background(), "SELECT mode FROM ops.nodes WHERE node_id = $1", node).Scan(&mode); err != nil || mode != restore.ModeWaiting {
		t.Fatalf("the node does not say it waits: %q %v", mode, err)
	}
	if err := restore.Finish(context.Background(), tdb.Pool, id); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the wait ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the node kept waiting after the restore was done")
	}
}

// A restore that is asked for or being checked leaves the nodes serving; from the moment the
// worker stops them, they wait.
func TestTheNodesWaitOnlyOnceTheWorkerStopsThem(t *testing.T) {
	ctx := context.Background()
	for state, wait := range map[string]bool{
		restore.StateRequested: false, restore.StatePreparing: false, restore.StateStopping: true,
		restore.StateBackingUp: true, restore.StateRestoring: true, restore.StateChecking: true,
	} {
		tdb := testutil.Database(t)
		putRestore(t, tdb, state, false, "")
		r, err := restore.MustWait(ctx, tdb.Pool)
		if err != nil {
			t.Fatal(err)
		}
		if (r != nil) != wait {
			t.Fatalf("in state %s the nodes wait: %v, want %v", state, r != nil, wait)
		}
	}
}

// bareApp is an App with only its pools, the pool of renewals, a logger and the office module without
// an engine, which the heartbeat asks, on the database of tdb.
func bareApp(t *testing.T, tdb testutil.TestDB) *App {
	t.Helper()
	pools, err := db.OpenPools(context.Background(), tdb.URL, db.PoolSizes{Order: 1, Events: 1, Work: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pools.Close)
	renewals, err := db.OpenSide(context.Background(), tdb.URL, db.RenewalPool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renewals.Close)
	return &App{pool: pools.Of(db.Requests), pools: pools, renewals: renewals, log: slog.New(slog.DiscardHandler),
		office: officedocs.NewService(officedocs.Deps{})}
}

// The calls that say a node lives share the pool of renewals with the heartbeats of jobs, so each
// has a time limit: while a lock holds both of them, a heartbeat of a job, which waits at most
// a third of its 30 s for a connection, still gets one (spec 122, D39).
func TestStuckCallsOfLivenessLeaveTheHeartbeatsOfJobsAConnection(t *testing.T) {
	tdb := testutil.Database(t)
	a := bareApp(t, tdb)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	holder, err := a.pools.Of(db.Requests).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()
	if _, err := holder.Exec(ctx, "LOCK TABLE nodes, ops.nodes, ops.restores IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	// Serve gives the node its id before either loop starts.
	a.nodeID = uuid.New()
	var loops sync.WaitGroup
	defer loops.Wait()
	defer cancel()
	loops.Go(func() { a.heartbeat(ctx) })
	loops.Go(func() { a.watchRestore(ctx, make(chan struct{})) })
	deadline := time.Now().Add(5 * time.Second)
	for a.renewals.Stat().AcquiredConns() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("the calls of liveness hold %d connections, want both", a.renewals.Stat().AcquiredConns())
		}
		time.Sleep(10 * time.Millisecond)
	}
	beat, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if _, err := a.renewals.Exec(beat, "SELECT 1"); err != nil {
		t.Fatalf("a heartbeat of a job found no connection beside the stuck calls: %v", err)
	}
}

// A restore is seen while background work holds every connection of the pool of work: the look
// goes through the pool of renewals (spec 122, D39).
func TestTheLookForARestoreGetsThroughAFullPoolOfWork(t *testing.T) {
	tdb := testutil.Database(t)
	a := bareApp(t, tdb)
	work := a.pools.Of(db.Work)
	for range work.Config().MaxConns {
		held, err := work.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
	}
	putRestore(t, tdb, restore.StateStopping, false, "stopping every node")
	r, err := a.lookForRestore(db.WithClass(context.Background(), db.Work))
	if err != nil || r == nil {
		t.Fatalf("with the pool of work full, the look for a restore found %v, %v", r, err)
	}
}

// Each call of liveness gives up within its limit while a lock holds it, and so gives its
// connection back.
func TestEachCallOfLivenessEndsWithinItsLimit(t *testing.T) {
	tdb := testutil.Database(t)
	a := bareApp(t, tdb)
	ctx := context.Background()
	holder, err := a.pools.Of(db.Requests).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()
	if _, err := holder.Exec(ctx, "LOCK TABLE nodes, ops.nodes, ops.restores IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	calls := map[string]func(context.Context) error{
		"the heartbeat":        a.RegisterNode,
		"the note of serving":  a.sayServing,
		"the look for restore": func(ctx context.Context) error { _, err := a.lookForRestore(ctx); return err },
	}
	for name, call := range calls {
		outer, cancel := context.WithTimeout(ctx, 3*livenessTimeout)
		started := time.Now()
		err := call(outer)
		cancel()
		if took := time.Since(started); err == nil || took > livenessTimeout+time.Second {
			t.Errorf("%s under a lock ended after %s with %v, want an error within %s", name, took, err, livenessTimeout)
		}
	}
}

// A node that starts while a restore runs never serves, and a serving node stops once one
// begins.
func TestAServingNodeStopsWhenARestoreBegins(t *testing.T) {
	tdb := testutil.Database(t)
	a := bareApp(t, tdb)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	go a.watchRestore(ctx, started)
	select {
	case <-started:
		t.Fatal("the node stopped without a restore")
	case <-time.After(100 * time.Millisecond):
	}
	putRestore(t, tdb, restore.StateStopping, false, "stopping every node")
	select {
	case <-started:
	case <-time.After(3 * restoreWatchEvery):
		t.Fatal("the node kept serving after the restore began")
	}
	if !a.restoreBegan(ctx) {
		t.Fatal("a node that starts now would serve")
	}
}

// whole is a complete App on the database of tdb, as the process starts it, for a test of Serve: a
// Serve that goes on past its first check starts every loop of the node, and each needs its module.
func whole(t *testing.T, tdb testutil.TestDB) *App {
	t.Helper()
	publicURL, err := url.Parse("http://localhost")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(context.Background(), config.Config{
		Role: config.RoleAll, HTTPAddr: "127.0.0.1:0", PublicURL: publicURL, InstanceName: "Test",
		DatabaseURL: tdb.URL, DataDir: t.TempDir(), MigrateOnStart: true,
		SessionIdleTimeout: time.Hour, SessionMaxAge: 24 * time.Hour,
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a
}

// ErrRestoring is what Serve gives back, so the start loop waits instead of exiting. The node that is
// refused never began to serve: it did not say so to the other nodes, which Serve's own watch of a
// restore would do before it found the restore and stopped.
func TestServeRefusesToServeDuringARestore(t *testing.T) {
	tdb := testutil.Database(t)
	putRestore(t, tdb, restore.StateRestoring, true, "")
	a := whole(t, tdb)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := a.Serve(ctx, ln); !errors.Is(err, ErrRestoring) {
		t.Fatalf("Serve during a restore: %v", err)
	}
	var nodes int
	if err := tdb.Pool.QueryRow(context.Background(), "SELECT count(*) FROM ops.nodes WHERE mode = $1", restore.ModeServing).Scan(&nodes); err != nil {
		t.Fatal(err)
	}
	if nodes != 0 {
		t.Fatalf("a node that was refused said it serves (%d rows)", nodes)
	}
}
