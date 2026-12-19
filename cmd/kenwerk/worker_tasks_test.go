// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/restore"
	"github.com/kenwerk/kenwerk/internal/testutil"
	"github.com/kenwerk/kenwerk/internal/worker"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// taskKinds are two kinds for the tests: one that needs no code and one that needs it.
func taskKinds(t *testing.T) worktask.Kinds {
	t.Helper()
	words := func(worktask.Params) string { return "do the thing" }
	kinds, err := worktask.NewKinds(
		worktask.Kind{Name: "probe", Highest: worktask.TierSession, Limit: time.Hour, Words: words,
			Judge: func(worktask.Params) (worktask.Tier, error) { return worktask.TierSession, nil },
			Run:   func(ctx context.Context, r *worktask.Running) error { return r.Step(ctx, "counting") }},
		worktask.Kind{Name: "retire", Highest: worktask.TierCode, Limit: time.Hour, Words: words,
			Judge: func(worktask.Params) (worktask.Tier, error) { return worktask.TierCode, nil },
			Run:   func(context.Context, *worktask.Running) error { return nil }},
	)
	if err != nil {
		t.Fatal(err)
	}
	return kinds
}

func taskDuties(t *testing.T, tdb testutil.TestDB, keyFile string) *workerDuties {
	t.Helper()
	var logs bytes.Buffer
	return &workerDuties{owner: tdb.Pool, app: tdb.Pool, id: uuid.New(), taskKinds: taskKinds(t),
		log: slog.New(slog.NewTextHandler(&logs, nil)), witness: slog.New(slog.NewTextHandler(&logs, nil)),
		setup: workerSetup{folders: worker.Folders{Key: keyFile}}}
}

// A worker offers the kinds of task it can do as capabilities, and one that needs a code only when
// the worker holds the backup key, also when the key appears after the start.
func TestTheWorkerOffersTheKindsItCanRun(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	keyFile := filepath.Join(t.TempDir(), "backup.key")
	d := taskDuties(t, tdb, keyFile)
	holds := worker.Holdings{Owner: true}
	if got := d.capabilities(holds); !slices.Contains(got, "task:probe") || slices.Contains(got, "task:retire") {
		t.Fatalf("without a key: %v", got)
	}
	if err := os.WriteFile(keyFile, []byte(strings.Repeat("k", 40)), 0o600); err != nil {
		t.Fatal(err)
	}
	holds.Key = true
	if got := d.capabilities(holds); !slices.Contains(got, "task:retire") {
		t.Fatalf("with a key: %v", got)
	}
	d.owner = nil
	if got := d.capabilities(holds); slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "task:") }) {
		t.Fatalf("a worker without the owner offers tasks: %v", got)
	}
}

// The worker does the task the console holds, as the owner, and with none open it does nothing; one
// without the owner leaves them to a worker that has it.
func TestTheWorkerDoesTheOpenTaskAndNothingWithoutOne(t *testing.T) {
	ctx := context.Background()
	tdb := testutil.InstalledDatabase(t)
	d := taskDuties(t, tdb, filepath.Join(t.TempDir(), "backup.key"))
	if did, err := d.Tasks(ctx); err != nil || did {
		t.Fatalf("with no task: %v %v", did, err)
	}
	id := uuid.New()
	if _, err := tdb.Pool.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state) VALUES ($1, 'probe', 1, 'requested')`, id); err != nil {
		t.Fatal(err)
	}
	ownerless := taskDuties(t, tdb, "")
	ownerless.owner = nil
	if did, err := ownerless.Tasks(ctx); err != nil || did {
		t.Fatalf("a worker without the owner did a task: %v %v", did, err)
	}
	if did, err := d.Tasks(ctx); err != nil || !did {
		t.Fatalf("the task was not done: %v %v", did, err)
	}
	var state string
	if err := tdb.Pool.QueryRow(ctx, `SELECT state FROM ops.tasks WHERE id = $1`, id).Scan(&state); err != nil || state != "done" {
		t.Fatalf("the task is %q: %v", state, err)
	}
}

// The command line names the kinds of the release when it gets none, says in words why a request is
// refused, and records the task it asked for.
func TestTheTaskCommandAsksForAKindAndSaysWhyItRefuses(t *testing.T) {
	ctx := context.Background()
	tdb := testutil.InstalledDatabase(t)
	var out bytes.Buffer
	err := askForTask(ctx, tdb.Pool, worktask.ReleaseKinds(), restore.Gate{}, nil, &out)
	if err == nil || !strings.Contains(err.Error(), "none in this release") {
		t.Fatalf("with no kind: %v", err)
	}
	err = askForTask(ctx, tdb.Pool, taskKinds(t), restore.Gate{}, []string{"nothing"}, &out)
	if err == nil || !strings.Contains(err.Error(), "does not know that kind") {
		t.Fatalf("an unknown kind: %v", err)
	}
	if err := askForTask(ctx, tdb.Pool, taskKinds(t), restore.Gate{}, []string{"probe"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "asked for") {
		t.Fatalf("the command says %q", out.String())
	}
	var open int
	if err := tdb.Pool.QueryRow(ctx, `SELECT count(*) FROM ops.tasks WHERE kind = 'probe' AND state = 'requested'`).Scan(&open); err != nil || open != 1 {
		t.Fatalf("%d tasks of the kind wait: %v", open, err)
	}
}

// The cleaner removes what ended long ago and leaves what is open.
func TestTheWorkerRemovesTheTasksThatEndedLongAgo(t *testing.T) {
	ctx := context.Background()
	tdb := testutil.InstalledDatabase(t)
	d := taskDuties(t, tdb, "")
	if _, err := tdb.Pool.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state, requested_at, finished_at)
		VALUES (gen_random_uuid(), 'probe', 1, 'done', now() - interval '500 days', now() - interval '450 days')`); err != nil {
		t.Fatal(err)
	}
	if _, err := tdb.Pool.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state, requested_at)
		VALUES (gen_random_uuid(), 'retire', 3, 'requested', now() - interval '500 days')`); err != nil {
		t.Fatal(err)
	}
	if err := d.CleanTasks(ctx); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := tdb.Pool.QueryRow(ctx, `SELECT count(*) FROM ops.tasks`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("%d tasks are left: %v", left, err)
	}
}
