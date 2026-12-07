// SPDX-License-Identifier: Apache-2.0

//go:build linux

package worker

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// owners reads the user and group of path.
func owners(t *testing.T, path string) (int, int) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("no owner")
	}
	return int(st.Uid), int(st.Gid)
}

// newHandOver makes a backup folder that belongs to another user than root, with one backup in
// it that root wrote. Only root can do that, so the tests that need it skip elsewhere.
func newHandOver(t *testing.T) (backup, target string) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("giving a folder to another user needs root")
	}
	target = t.TempDir()
	backup = filepath.Join(target, ".partial-kenwerk-20261206T100000Z")
	if err := os.Mkdir(backup, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, "SHA256SUMS"), []byte("sums\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(target, 4242, 4243); err != nil {
		t.Fatal(err)
	}
	return backup, target
}

// A worker that is not root cannot give files away, so it keeps its backups as its own instead
// of failing every backup at the hand-over: on Kubernetes the backup volume belongs to root and
// the worker runs as the pod's user (spec 120, D13).
func TestAWorkerThatIsNotRootKeepsItsBackup(t *testing.T) {
	backup, target := newHandOver(t)
	if err := handOverAs(backup, target, 65532); err != nil {
		t.Fatalf("a worker that is not root failed the hand-over: %v", err)
	}
	if uid, _ := owners(t, filepath.Join(backup, "SHA256SUMS")); uid != 0 {
		t.Fatalf("the backup was given to %d", uid)
	}
}

// The same, as the tests run when they are not root: the backup folder belongs to root, as the
// volume of a pod does, and the backup stays the worker's own without an error.
func TestAWorkerThatIsNotRootLeavesABackupInRootsFolderAlone(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("runs as a user that is not root; TestAWorkerThatIsNotRootKeepsItsBackup covers root")
	}
	backup := t.TempDir()
	if err := os.WriteFile(filepath.Join(backup, "SHA256SUMS"), []byte("sums\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if uid, _ := owners(t, "/"); uid != 0 {
		t.Skip("the root folder does not belong to root here")
	}
	if err := handOver(backup, "/"); err != nil {
		t.Fatalf("a worker that is not root failed the hand-over: %v", err)
	}
	if uid, _ := owners(t, filepath.Join(backup, "SHA256SUMS")); uid != os.Geteuid() {
		t.Fatalf("the backup was given to %d", uid)
	}
}

// Root gives each backup to the owner of the backup folder, so that user restores it with
// scripts/restore.sh, as Compose's worker always did.
func TestRootGivesTheBackupToTheOwnerOfTheFolder(t *testing.T) {
	backup, target := newHandOver(t)
	if err := handOverAs(backup, target, 0); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{backup, filepath.Join(backup, "SHA256SUMS")} {
		if uid, gid := owners(t, path); uid != 4242 || gid != 4243 {
			t.Fatalf("%s belongs to %d:%d", filepath.Base(path), uid, gid)
		}
	}
}
