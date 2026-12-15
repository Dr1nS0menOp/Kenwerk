// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/backups"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/testutil"
	"github.com/kenwerk/kenwerk/internal/worker"
)

// upgradeBackupMaxAge is how old the newest backup may be in these tests. Short, so a backup of
// "too long ago" takes a moment to make; the worker's backup and the migration after it are
// well inside it.
const upgradeBackupMaxAge = 3 * time.Second

// writingRunner writes what gpg would write, counts the commands and can be told to fail.
type writingRunner struct {
	calls int
	fail  bool
}

func (r *writingRunner) Pipe(_ context.Context, _ *worker.Command, to worker.Command) error {
	r.calls++
	if r.fail {
		return errors.New("the tool failed")
	}
	out := to.Args[slices.Index(to.Args, "--output")+1]
	return os.WriteFile(out, []byte("encrypted"), 0o600)
}

// Feed packs what it is given, as the stored files are packed, and writes as Pipe does.
func (r *writingRunner) Feed(ctx context.Context, write func(io.Writer) error, to worker.Command) error {
	if err := write(io.Discard); err != nil {
		return err
	}
	return r.Pipe(ctx, nil, to)
}

// behindWorker is a worker on an installation of the release before this one, whose newest
// backup is older than the check before an upgrade allows, and whose console says "wait": its
// last run is a minute old and it backs up every four hours.
type behindWorker struct {
	tdb    testutil.TestDB
	d      *workerDuties
	runner *writingRunner
	loop   *worker.Loop
	logs   *bytes.Buffer
	target string
}

func newBehindWorker(t *testing.T) *behindWorker {
	t.Helper()
	ctx := context.Background()
	tdb := testutil.EmptyDatabase(t)
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, tdb.Pool, migs[:len(migs)-1], db.Options{}); err != nil {
		t.Fatal(err)
	}
	// An upgrade without a backup went before, so the next one meets the rule in full (ADR-042).
	if err := audit.RecordSealed(ctx, tdb.Pool, audit.Event{ActorType: audit.ActorSystem, ActorID: "node",
		Action: app.ActionUpgradeWithoutBackup, ObjectType: "backup", Result: audit.ResultSuccess}); err != nil {
		t.Fatal(err)
	}
	if err := app.NoteBackup(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	time.Sleep(upgradeBackupMaxAge + 200*time.Millisecond)

	root := t.TempDir()
	f := worker.Folders{Target: filepath.Join(root, "backups"), Key: filepath.Join(root, "key", "backup.key"),
		Data: filepath.Join(root, "data"), Secrets: filepath.Join(root, "secrets"), GnuPG: filepath.Join(root, "gnupg"),
		Held: filepath.Join(root, "backups", heldFileName)}
	f.MasterKey = filepath.Join(f.Data, "master.key")
	for _, dir := range []string{f.Target, filepath.Dir(f.Key), f.Data, f.Secrets} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{f.Key: "a backup key of more than thirty-two characters\n", f.MasterKey: "installation key"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	logs := &bytes.Buffer{}
	level := new(slog.LevelVar)
	cfg := config.Config{DataDir: f.Data, UpgradeBackupMaxAge: upgradeBackupMaxAge, ContractGrace: 24 * time.Hour}
	d := &workerDuties{cfg: cfg, setup: workerSetup{interval: 4 * time.Hour, keep: 42, folders: f, platform: worker.PlatformCompose}, id: uuid.New(), migs: migs,
		app: tdb.Pool, owner: tdb.Pool, ownerURL: tdb.URL, level: level, configured: slog.LevelInfo,
		log: slog.New(slog.NewTextHandler(logs, nil)), witness: slog.New(slog.DiscardHandler),
		backups: backups.NewService(tdb.Pool, settings.NewService(tdb.Pool, nil), nil, "")}
	d.backuper = d.newBackuper()
	runner := &writingRunner{}
	d.backuper.Runner = runner
	// The console's schedule: a run a minute ago, and four hours between runs.
	err = d.backups.ReportRun(ctx, backups.Report{Name: "kenwerk-20261214T080000Z", Reason: backups.ReasonSchedule,
		StartedAt: time.Now().Add(-time.Minute), OK: true, SizeBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	l := &worker.Loop{Duties: d, Log: d.log, Say: func(string) {}, Interval: 4 * time.Hour, Keep: 42, Now: time.Now}
	return &behindWorker{tdb: tdb, d: d, runner: runner, loop: l, logs: logs, target: f.Target}
}

func (w *behindWorker) pendingMigrations(t *testing.T) int {
	t.Helper()
	st, err := db.Status(context.Background(), w.tdb.Pool, w.d.migs)
	if err != nil {
		t.Fatal(err)
	}
	return st.PendingExpand
}

func (w *behindWorker) count(t *testing.T, action string) int {
	t.Helper()
	var n int
	if err := w.tdb.Pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE action = $1", action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// When the backup before an upgrade fails, nothing is migrated and nothing is waived, and the
// worker does not dump the database again every round.
func TestAFailedBackupBeforeAnUpgradeLeavesTheDatabaseAndIsNotRepeatedEveryRound(t *testing.T) {
	w := newBehindWorker(t)
	w.runner.fail = true
	w.loop.Round(context.Background())
	w.loop.Round(context.Background())
	if w.pendingMigrations(t) != 1 {
		t.Fatal("the upgrade went on without a backup")
	}
	if got := w.count(t, app.ActionUpgradeWithoutBackup); got != 1 {
		t.Fatalf("a waiver was written: %d", got)
	}
	if got := w.count(t, app.ActionUpgradeStarted); got != 0 {
		t.Fatalf("a marker was written for an upgrade that did not start: %d", got)
	}
	// The backup has more than one tool to run; what counts is that the second round ran none.
	callsAfterTwoRounds := w.runner.calls
	w.loop.Round(context.Background())
	if w.runner.calls != callsAfterTwoRounds {
		t.Fatalf("the failed backup was tried again within the interval: %d calls became %d", callsAfterTwoRounds, w.runner.calls)
	}
	if !strings.Contains(w.logs.String(), "the backup before the upgrade failed") {
		t.Fatalf("the log does not say why the upgrade waits: %s", w.logs.String())
	}
}

// An installation whose newest backup is too old, on the schema of the release before, and a
// console that says "wait": the worker backs up first, then migrates, in one round. Before, the
// migration waited for a backup, and the backup for the console, until an operator ran
// `docker compose run --rm backup once`.
func TestTheWorkerBacksUpBeforeAnUpgradeThatWaitsForABackup(t *testing.T) {
	w := newBehindWorker(t)
	if got := w.d.Migrate(context.Background()); !errors.Is(got, worker.ErrBackupBeforeUpgrade) {
		t.Fatalf("the refusal for an old backup is not marked for the loop: %v", got)
	}
	w.loop.Round(context.Background())
	if got := w.pendingMigrations(t); got != 0 {
		t.Fatalf("%d migrations are still pending after the round: %s", got, w.logs.String())
	}
	if got := w.count(t, app.ActionBackupNoted); got != 2 {
		t.Fatalf("the backup was not noted: %d notes", got)
	}
	if got := w.count(t, app.ActionUpgradeWithoutBackup); got != 1 {
		t.Fatalf("the upgrade was waived instead of backed up: %d waivers", got)
	}
	var payload string
	err := w.tdb.Pool.QueryRow(context.Background(), "SELECT payload FROM audit_events WHERE action = $1", app.ActionUpgradeStarted).Scan(&payload)
	if err != nil || !strings.Contains(payload, `"backup_noted_at":"`) {
		t.Fatalf("the marker does not name the backup: %q %v", payload, err)
	}
	made, err := worker.Backups(w.target)
	if err != nil || len(made) != 1 {
		t.Fatalf("backups in the folder: %v %v", made, err)
	}
}

// A refusal with another problem beside the backup, and any other error, is left to the loop as
// it is: a full disk is no reason to dump the database.
func TestOnlyARefusalForABackupAloneIsMarkedForABackup(t *testing.T) {
	only := &app.UpgradeRefused{Problems: []app.UpgradeProblem{{Kind: app.ProblemBackup, Text: "old"}}}
	both := &app.UpgradeRefused{Problems: []app.UpgradeProblem{{Kind: app.ProblemBackup, Text: "old"}, {Kind: app.ProblemDisk, Text: "full"}}}
	if !errors.Is(waitingForABackup(only), worker.ErrBackupBeforeUpgrade) {
		t.Error("a refusal for the backup alone is not marked")
	}
	if !errors.As(waitingForABackup(only), new(*app.UpgradeRefused)) {
		t.Error("the refusal is lost when marked")
	}
	for name, err := range map[string]error{"a refusal with the disk": both, "another error": errors.New("db: migration failed")} {
		if errors.Is(waitingForABackup(err), worker.ErrBackupBeforeUpgrade) {
			t.Errorf("%s is marked for a backup", name)
		}
	}
}

// `backup once` is the way to unblock an upgrade by hand: a backup that was made and noted but could
// not be reported to the console is a backup, so it ends well; one that failed still ends badly.
func TestBackupOnceEndsWellWhenTheBackupWasMadeButNotReported(t *testing.T) {
	w := newBehindWorker(t)
	w.d.backuper.Report = func(context.Context, worker.Result) error { return errors.New("the console could not be told") }
	if err := w.d.backupOnce(context.Background()); err != nil {
		t.Fatalf("a backup that was made but not reported ends badly: %v", err)
	}
	if w.runner.calls == 0 {
		t.Fatal("no backup was made")
	}
	w.runner.fail = true
	if err := w.d.backupOnce(context.Background()); err == nil {
		t.Fatal("a backup that failed ends well")
	}
}

// The steps of a round before the migration lock, taking a connection and reading the state of the
// database, last no longer than a quick duty may: a pool whose connections went silent would else
// hold every round after it, and with the rounds the backups.
func TestARoundDoesNotWaitForEverForAConnectionToTheDatabase(t *testing.T) {
	w := newBehindWorker(t)
	if w.d.setupAtMost() != worker.DutyAtMost {
		t.Fatalf("the steps before the lock may take %s, want %s", w.d.setupAtMost(), worker.DutyAtMost)
	}
	w.d.setupLimit = 300 * time.Millisecond
	cfg := w.tdb.Pool.Config().Copy()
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
	w.d.owner = pool

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	started := time.Now()
	err = w.d.Migrate(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("a round without a connection: %v (the test's own limit passed: %v)", err, ctx.Err() != nil)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("the round gave up after %s, want about 300ms", took)
	}
}

// A round that finds the migration lock held by another process gives up after its lockWait
// instead of waiting for ever, so the backups of the round still come, and says why.
func TestARoundDoesNotWaitForEverForTheMigrationLock(t *testing.T) {
	w := newBehindWorker(t)
	w.d.lockWait = 300 * time.Millisecond
	holding, release := make(chan struct{}), make(chan struct{})
	// A failed check ends the test before the holder is let go; the holder would then keep the
	// lock and its connection, and the database of the test could not be dropped.
	var letGo sync.Once
	t.Cleanup(func() { letGo.Do(func() { close(release) }) })
	holderDone := make(chan error, 1)
	go func() {
		_, err := db.Migrate(context.Background(), w.tdb.Pool, w.d.migs, db.Options{Check: func(context.Context, db.Conn) error {
			close(holding)
			<-release
			return nil
		}})
		holderDone <- err
	}()
	<-holding
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := w.d.Migrate(ctx)
	if !errors.Is(err, db.ErrMigrationLockBusy) {
		t.Fatalf("a round that waited for a lock held by another process: %v", err)
	}
	if errors.Is(err, worker.ErrBackupBeforeUpgrade) {
		t.Fatal("a busy lock is marked as waiting for a backup")
	}
	letGo.Do(func() { close(release) })
	if err := <-holderDone; err != nil {
		t.Fatal(err)
	}
}
