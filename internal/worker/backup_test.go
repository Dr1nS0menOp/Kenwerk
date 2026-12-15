// SPDX-License-Identifier: Apache-2.0

package worker_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/worker"
)

// fakeRunner writes what gpg would write, and records every command.
type fakeRunner struct {
	calls []string
	envs  [][]string
	fail  string
	// packed is what the last Feed was given, unencrypted.
	packed []byte
}

func (r *fakeRunner) Pipe(_ context.Context, from *worker.Command, to worker.Command) error {
	line := ""
	if from != nil {
		line = from.Name + " " + strings.Join(from.Args, " ") + " | "
		r.envs = append(r.envs, from.Env)
	}
	line += to.Name + " " + strings.Join(to.Args, " ")
	if to.Stdin != "" {
		line += " < " + filepath.Base(to.Stdin)
	}
	r.calls = append(r.calls, line)
	if r.fail != "" && strings.Contains(line, r.fail) {
		return errors.New("the tool failed")
	}
	out := to.Args[slices.Index(to.Args, "--output")+1]
	return os.WriteFile(out, []byte("encrypted "+line), 0o600)
}

func (r *fakeRunner) Feed(_ context.Context, write func(io.Writer) error, to worker.Command) error {
	line := "pack | " + to.Name + " " + strings.Join(to.Args, " ")
	r.calls = append(r.calls, line)
	if r.fail != "" && strings.Contains(line, r.fail) {
		return errors.New("the tool failed")
	}
	var packed bytes.Buffer
	if err := write(&packed); err != nil {
		return err
	}
	r.packed = packed.Bytes()
	out := to.Args[slices.Index(to.Args, "--output")+1]
	return os.WriteFile(out, []byte("encrypted "+line), 0o600)
}

type backupSetup struct {
	b       *worker.Backuper
	runner  *fakeRunner
	f       worker.Folders
	reports []worker.Result
	noted   int
	log     *bytes.Buffer
	floor   int
	floorOK bool
}

func newBackup(t *testing.T) *backupSetup {
	t.Helper()
	root := t.TempDir()
	f := worker.Folders{Target: filepath.Join(root, "backups"), Key: filepath.Join(root, "key", "backup.key"),
		Data: filepath.Join(root, "data"), Secrets: filepath.Join(root, "secrets"), GnuPG: filepath.Join(root, "gnupg")}
	f.MasterKey = filepath.Join(f.Data, "master.key")
	for _, dir := range []string{f.Target, filepath.Dir(f.Key), f.Data, f.Secrets} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{f.Key: "a backup key of more than thirty-two characters\n",
		f.MasterKey: "installation key", f.MasterKey + ".next": "the next key"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &backupSetup{runner: &fakeRunner{}, f: f, log: &bytes.Buffer{}, floorOK: true}
	clock := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	s.b = &worker.Backuper{Folders: f, Runner: s.runner, OwnerURL: ownerWithPassword,
		SplitPassword: func(raw string) (string, string) { return "postgres://owner@db/kenwerk", "s3cret" },
		Now:           func() time.Time { clock = clock.Add(time.Hour); return clock },
		Note:          func(context.Context) error { s.noted++; return nil },
		Report:        func(_ context.Context, r worker.Result) error { s.reports = append(s.reports, r); return nil },
		HeldFloor: func() (int, error) {
			if !s.floorOK {
				return 0, errors.New("unreadable")
			}
			return s.floor, nil
		},
		Log: slog.New(slog.NewTextHandler(s.log, nil))}
	return s
}

// expectRefused attempts a backup that must be refused before anything runs, and checks that
// the console was told the reason.
func expectRefused(t *testing.T, s *backupSetup, reason string) {
	t.Helper()
	if _, err := s.b.Attempt(context.Background(), "schedule", 42, true); err == nil {
		t.Fatal("a backup was made that should have been refused")
	}
	if len(s.reports) != 1 || s.reports[0].OK || !strings.Contains(s.reports[0].Step, reason) {
		t.Fatalf("the console was not told %q: %+v", reason, s.reports)
	}
	if len(s.runner.calls) != 0 || s.noted != 0 {
		t.Fatalf("a refused backup ran %v and noted %d", s.runner.calls, s.noted)
	}
}

// ownerWithPassword is the owner's address the tests back up from; its password must never
// reach a command line.
const ownerWithPassword = "postgres://owner:s3cret@db/kenwerk" //nolint:gosec // G101: a made-up password the tests look for

// A backup is refused without a key, and with the key in the backup folder it would open; the
// console is told why, in words that say what to do, and nothing is written.
func TestABackupRefusesWithoutAKeyOrWithTheKeyBesideIt(t *testing.T) {
	t.Run("without a key", func(t *testing.T) {
		s := newBackup(t)
		if err := os.Remove(s.f.Key); err != nil {
			t.Fatal(err)
		}
		expectRefused(t, s, "no backup key")
	})
	t.Run("with the key beside the backups", func(t *testing.T) {
		s := newBackup(t)
		s.f.Key = filepath.Join(s.f.Target, "backup.key")
		if err := os.WriteFile(s.f.Key, []byte("a backup key of more than thirty-two characters"), 0o600); err != nil {
			t.Fatal(err)
		}
		s.b.Folders = s.f
		expectRefused(t, s, "the key folder is the backup folder")
	})
}

// A backup that fails halfway leaves no folder a restore could pick, names its step, and is
// not noted; one left by a worker that died is cleared by the next.
func TestAFailedBackupLeavesNoFolder(t *testing.T) {
	s := newBackup(t)
	ctx := context.Background()
	if err := os.Mkdir(filepath.Join(s.f.Target, ".partial-kenwerk-20200101T000000Z"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.runner.fail = "files.tar.gz.gpg"
	_, err := s.b.Attempt(ctx, "schedule", 42, true)
	var stepErr *worker.StepError
	if !errors.As(err, &stepErr) || stepErr.Step != "packing the stored files" {
		t.Fatalf("the failure: %v", err)
	}
	entries, _ := os.ReadDir(s.f.Target)
	if len(entries) != 0 {
		t.Fatalf("a failed backup left %v", entries)
	}
	if s.noted != 0 || len(s.reports) != 1 || s.reports[0].OK || s.reports[0].Step != "packing the stored files" {
		t.Fatalf("noted %d, reported %+v", s.noted, s.reports)
	}
	if !strings.HasPrefix(s.reports[0].Name, "kenwerk-") {
		t.Fatalf("a failed backup is reported under %q", s.reports[0].Name)
	}
}

// A backup that is made but cannot be reported comes back with its name and ErrNotReported, not as
// a success and not as a failure: it is good, and the caller must not make another at once.
func TestABackupThatCannotBeReportedSaysSo(t *testing.T) {
	s := newBackup(t)
	s.b.Report = func(context.Context, worker.Result) error { return errors.New("column last_step does not exist") }
	name, err := s.b.Attempt(context.Background(), "schedule", 42, true)
	if !errors.Is(err, worker.ErrNotReported) {
		t.Fatalf("a backup that was not reported: %v", err)
	}
	if name == "" || fileNames(t, filepath.Join(s.f.Target, name)) == "" {
		t.Fatalf("the backup %q is not on disk", name)
	}
	if s.noted != 1 {
		t.Fatalf("the backup was noted %d times", s.noted)
	}
}

// The backup writes the files of the shell, keeps ops without rows, leaves the key files out of
// the packed data, and keeps the owner's password off every command line (spec 118, D8).
func TestTheBackupWritesTheFilesOfTheShell(t *testing.T) {
	s := newBackup(t)
	name, err := s.b.Attempt(context.Background(), "request", 42, true)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.f.Target, name)
	want := "SHA256SUMS database.dump.gpg files.tar.gz.gpg master.key.gpg master.key.next.gpg secrets.tar.gpg"
	if got := fileNames(t, dir); got != want {
		t.Fatalf("the backup holds %s, want %s", got, want)
	}
	checkCommands(t, s)
	checkSums(t, dir)
	if s.noted != 1 || len(s.reports) != 1 || !s.reports[0].OK || s.reports[0].SizeBytes == 0 || s.reports[0].Name != name {
		t.Fatalf("noted %d, reported %+v", s.noted, s.reports)
	}
	if got := worker.KeyFingerprint(s.f.Key); len(got) != 16 || worker.KeyFingerprint(filepath.Join(s.f.Target, "none")) != "" {
		t.Fatalf("the key's fingerprint: %q", got)
	}
}

// fileNames lists the names in dir, joined by spaces.
func fileNames(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

// checkCommands checks the commands of a backup against those of the shell, and that the
// owner's password reached pg_dump through its environment only.
func checkCommands(t *testing.T, s *backupSetup) {
	t.Helper()
	all := strings.Join(s.runner.calls, "\n")
	for _, must := range []string{"pg_dump -Fc --exclude-table-data=ops.* --dbname=postgres://owner@db/kenwerk | gpg",
		"pack | gpg", "--cipher-algo AES256", "< master.key", "< master.key.next"} {
		if !strings.Contains(all, must) {
			t.Errorf("no %q in:\n%s", must, all)
		}
	}
	if strings.Contains(all, "s3cret") {
		t.Fatal("the owner's password is on a command line")
	}
	if !slices.ContainsFunc(s.runner.envs, func(env []string) bool { return slices.Contains(env, "PGPASSWORD=s3cret") }) {
		t.Fatal("pg_dump does not get the password through PGPASSWORD")
	}
}

// checkSums checks that SHA256SUMS in dir is written as sha256sum writes it.
func checkSums(t *testing.T, dir string) {
	t.Helper()
	sums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS")) //nolint:gosec // G304: the test's own temporary folder
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(sums), "\n"); lines != 5 || !strings.Contains(string(sums), "  database.dump.gpg\n") {
		t.Fatalf("SHA256SUMS is not as sha256sum writes it:\n%s", sums)
	}
}

// A backup that is whole but could not be noted stays, and the console hears that it failed.
func TestABackupThatCouldNotBeNotedStays(t *testing.T) {
	s := newBackup(t)
	s.b.Note = func(context.Context) error { return errors.New("database down") }
	_, err := s.b.Attempt(context.Background(), "schedule", 42, true)
	var stepErr *worker.StepError
	if !errors.As(err, &stepErr) || !strings.Contains(stepErr.Step, "noting") {
		t.Fatalf("the failure: %v", err)
	}
	if list, _ := worker.Backups(s.f.Target); len(list) != 1 {
		t.Fatalf("the whole backup was removed: %v", list)
	}
}

// The prune keeps the newest, never fewer than the held floor, and nothing while the floor
// cannot be read or a restore runs (spec 076).
func TestThePruneKeepsTheHeldFloor(t *testing.T) {
	s := newBackup(t)
	for i := 1; i <= 5; i++ {
		if err := os.Mkdir(filepath.Join(s.f.Target, fmt.Sprintf("kenwerk-2026120%dT000000Z", i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int { list, _ := worker.Backups(s.f.Target); return len(list) }
	s.floorOK = false
	s.b.Prune(1)
	if count() != 5 {
		t.Fatal("a prune without the floor removed backups")
	}
	s.floorOK, s.floor = true, 4
	s.b.Prune(2)
	if count() != 4 {
		t.Fatalf("the floor of 4 kept %d", count())
	}
	// A restore's safety backup keeps every backup.
	if _, err := s.b.Attempt(context.Background(), "request", 1, false); err != nil {
		t.Fatal(err)
	}
	if count() != 5 {
		t.Fatalf("a backup without prune removed some: %d", count())
	}
	s.floor = 0
	s.b.Prune(2)
	list, _ := worker.Backups(s.f.Target)
	if len(list) != 2 || list[0] != "kenwerk-20261205T000000Z" {
		t.Fatalf("the prune kept %v, not the newest two", list)
	}
}

// The worker's own interval runs from the newest backup in its folder.
func TestTheOwnIntervalRunsFromTheNewestBackup(t *testing.T) {
	s := newBackup(t)
	now := time.Now()
	if due, err := worker.DueIn(s.f.Target, 4*time.Hour, now); err != nil || due != 0 {
		t.Fatalf("without a backup: %s %v", due, err)
	}
	dir := filepath.Join(s.f.Target, "kenwerk-20261206T000000Z")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dir, now.Add(-time.Hour), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if due, _ := worker.DueIn(s.f.Target, 4*time.Hour, now); due < 2*time.Hour+59*time.Minute || due > 3*time.Hour {
		t.Fatalf("due in %s, want 3h", due)
	}
	if _, err := worker.DueIn(filepath.Join(s.f.Target, "missing"), time.Hour, now); err == nil {
		t.Fatal("a missing folder was read")
	}
}
