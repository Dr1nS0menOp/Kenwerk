// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/worker"
)

func lookupOf(env map[string]string) config.LookupFunc {
	return func(key string) (string, bool) { v, ok := env[key]; return v, ok }
}

func noPath(string) bool { return false }

// A wrong interval, keep or platform stops the start with words that name the setting.
func TestAWrongWorkerSettingRefusesTheStart(t *testing.T) {
	cfg := config.Config{DataDir: "/data"}
	for env, want := range map[[2]string]string{
		{"KENWERK_BACKUP_INTERVAL", "0"}:   "KENWERK_BACKUP_INTERVAL",
		{"KENWERK_BACKUP_INTERVAL", "4x"}:  "KENWERK_BACKUP_INTERVAL",
		{"KENWERK_BACKUP_INTERVAL", "-1h"}: "KENWERK_BACKUP_INTERVAL",
		{"KENWERK_BACKUP_INTERVAL", "+4h"}: "KENWERK_BACKUP_INTERVAL",
		{"KENWERK_BACKUP_INTERVAL", "h"}:   "KENWERK_BACKUP_INTERVAL",
		{"KENWERK_BACKUP_KEEP", "0"}:       "KENWERK_BACKUP_KEEP",
		{"KENWERK_BACKUP_KEEP", "many"}:    "KENWERK_BACKUP_KEEP",
		{"KENWERK_WORKER_PLATFORM", "vm"}:  "KENWERK_WORKER_PLATFORM",
	} {
		_, err := readWorkerSetup(cfg, nil, lookupOf(map[string]string{env[0]: env[1]}), noPath)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s=%s: %v", env[0], env[1], err)
		}
	}
}

// The safety backup of a restore that exists but could not be reported does not stop the restore:
// it was good before the report was added to the way back, and stopping now would leave every
// node waiting for a restore that began. Any other failure of it stops the restore.
func TestARestoreGoesOnWithASafetyBackupThatWasNotReported(t *testing.T) {
	if err := failedSafetyBackup(fmt.Errorf("%w: down", worker.ErrNotReported)); err != nil {
		t.Fatalf("a safety backup that was only not reported stops the restore: %v", err)
	}
	broken := &worker.StepError{Step: "dumping the database", Err: errors.New("no space")}
	if err := failedSafetyBackup(broken); !errors.Is(err, broken) {
		t.Fatalf("a safety backup that failed does not stop the restore: %v", err)
	}
	if err := failedSafetyBackup(nil); err != nil {
		t.Fatalf("no error became %v", err)
	}
}

// The worker's own settings have the paths of compose.yaml as defaults, and each says where its
// value came from, beside the settings of every process (spec 118, D9 and D13).
func TestTheWorkerSettingsSayWhereTheyCameFrom(t *testing.T) {
	cfg := config.Config{DataDir: "/data"}
	general := []config.Setting{{Name: "LOG_LEVEL", Value: "info", Source: "default"}}
	s, err := readWorkerSetup(cfg, general, lookupOf(map[string]string{"KENWERK_BACKUP_INTERVAL": "90",
		"KENWERK_BACKUP_DIR": "/srv/backups", "KENWERK_WORKER_PLATFORM": "systemd"}), noPath)
	if err != nil {
		t.Fatal(err)
	}
	if s.interval != 90*time.Second || s.keep != 42 || s.platform != worker.PlatformSystemd {
		t.Fatalf("the setup: %+v", s)
	}
	f := s.folders
	if f.Target != "/srv/backups" || f.Key != "/key/backup.key" || f.Secrets != "/secrets" || f.Data != "/data" ||
		f.MasterKey != "/data/master.key" || f.Held != "/srv/backups/.kenwerk-held.json" {
		t.Fatalf("the folders: %+v", f)
	}
	sources := map[string]string{}
	for _, st := range s.settings {
		sources[st.Name] = st.Source
	}
	for name, want := range map[string]string{"LOG_LEVEL": "default", "BACKUP_INTERVAL": "environment",
		"BACKUP_KEEP": "default", "BACKUP_DIR": "environment", "WORKER_PLATFORM": "environment"} {
		if sources[name] != want {
			t.Errorf("%s comes from %q, want %q", name, sources[name], want)
		}
	}
	if s, _ := readWorkerSetup(cfg, nil, lookupOf(map[string]string{"KENWERK_BACKUP_INTERVAL": "1d"}), noPath); s.interval != 24*time.Hour {
		t.Fatalf("a day: %v", s.interval)
	}
}

// The code that confirms a restore is written at every level, in the words the restore drill
// and operators read (spec 118, D10).
func TestTheCodeLineIsWrittenAtEveryLevel(t *testing.T) {
	order := nextAnswer{what: "code", backup: "kenwerk-20261206T100000Z", code: "123-456-7890"}.order()
	want := "To restore kenwerk-20261206T100000Z, enter this confirmation code in the console: 123-456-7890 (valid 30 minutes)"
	if order.Kind != worker.OrderSay || order.Line != want {
		t.Fatalf("the order: %+v", order)
	}
	var logs, witness bytes.Buffer
	level := new(slog.LevelVar)
	level.Set(slog.LevelError)
	d := &workerDuties{level: level, log: slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: level})),
		witness: slog.New(slog.NewJSONHandler(&witness, nil))}
	loop := &worker.Loop{Log: d.log, Say: func(line string) { d.witness.Info(line) }}
	loop.Say(order.Line)
	d.log.Info("an ordinary line")
	if !strings.Contains(witness.String(), want) || logs.Len() != 0 {
		t.Fatalf("at level error, the witness wrote %q and the log %q", witness.String(), logs.String())
	}
	if got := (nextAnswer{what: "now", reason: "schedule", keep: 7}).order(); got.Kind != worker.OrderBackup || got.Keep != 7 {
		t.Fatalf("a backup now: %+v", got)
	}
	if got := (nextAnswer{what: "wait", wait: time.Minute, keep: 3}).line(); got != "wait 60 3" {
		t.Fatalf("backup next prints %q", got)
	}
}

// The worker backs up only once the server wrote master.key: the server writes it, and the
// folders of its files, only once the worker has migrated, and a backup made before that lacks
// them. Until then neither the console's order nor the worker's own interval starts a backup,
// and nothing is recorded as failed (spec 120, D8).
func TestTheFirstBackupWaitsForTheServersMasterKey(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	var logs bytes.Buffer
	d := &workerDuties{cfg: config.Config{DataDir: data}, log: slog.New(slog.NewTextHandler(&logs, nil)),
		setup: workerSetup{interval: time.Hour, folders: worker.Folders{Target: t.TempDir()}}}
	if order, err := d.Next(ctx); err != nil || order.Kind != worker.OrderWait || order.Wait != worker.RoundAtMost {
		t.Fatalf("the console was asked without master.key: %+v %v", order, err)
	}
	if !strings.Contains(logs.String(), "master.key") {
		t.Fatalf("the wait for master.key is not said in the log: %q", logs.String())
	}
	if due, err := d.DueIn(ctx); err != nil || due != worker.RoundAtMost {
		t.Fatalf("a backup on the own interval is due without master.key: %v %v", due, err)
	}
	if err := os.WriteFile(filepath.Join(data, "master.key"), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if due, err := d.DueIn(ctx); err != nil || due != 0 {
		t.Fatalf("the first backup is not due once master.key is there: %v %v", due, err)
	}
}

// The worker follows a log level for a while as a node does: for every process, or for this
// worker by its id, until its time is over (spec 118, D11).
func TestTheWorkerFollowsTheLogLevelForAWhile(t *testing.T) {
	url := commandEnv(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var witness bytes.Buffer
	level := new(slog.LevelVar)
	d := &workerDuties{app: pool, id: uuid.New(), level: level, configured: slog.LevelInfo,
		witness: slog.New(slog.NewJSONHandler(&witness, nil))}
	svc := settings.NewService(pool, nil)
	set := func(node string) {
		t.Helper()
		if _, err := svc.SetLogOverride(ctx, identity.SystemCaller("test"), settings.LogRequest{Level: "debug", Hours: 1, Node: node},
			slog.LevelInfo); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	set(uuid.NewString())
	if err := d.followLogLevel(ctx, now); err != nil || level.Level() != slog.LevelInfo {
		t.Fatalf("a level for another process: %v %v", level.Level(), err)
	}
	set(d.id.String())
	if err := d.followLogLevel(ctx, now); err != nil || level.Level() != slog.LevelDebug {
		t.Fatalf("a level for this worker: %v %v", level.Level(), err)
	}
	if !strings.Contains(witness.String(), `"log_level":"debug"`) {
		t.Fatalf("the change is not said at every level: %s", witness.String())
	}
	if err := d.followLogLevel(ctx, now.Add(2*time.Hour)); err != nil || level.Level() != slog.LevelInfo {
		t.Fatalf("after its time: %v %v", level.Level(), err)
	}
	set("")
	if err := d.followLogLevel(ctx, now); err != nil || level.Level() != slog.LevelDebug {
		t.Fatalf("a level for every process: %v %v", level.Level(), err)
	}
}
