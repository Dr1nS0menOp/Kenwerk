// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/worker"
)

// agedFile makes a file and gives it the time at.
func agedFile(t *testing.T, dir, name string, at time.Time) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	age(t, filepath.Join(dir, name), at)
}

// agedFolder makes a folder and gives it the time at.
func agedFolder(t *testing.T, dir, name string, at time.Time) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
		t.Fatal(err)
	}
	age(t, filepath.Join(dir, name), at)
}

func age(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// present lists which of names are still in dir.
func present(dir string, names []string) []string {
	var out []string
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			out = append(out, name)
		}
	}
	return out
}

// A file an import, export or bundle left behind when the worker stopped at the wrong moment
// goes once it is older than any job could be. Everything else in the folder stays, whatever
// its age: it is the data folder, with the master key in it (SEC-355).
func TestTheSweepRemovesOnlyOldFilesOfImportsAndExports(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-tempFileAge - time.Hour)
	gone := []string{"import-123.zip", "import-456", "export-789", "bundle-1", "bundle-in-2", "scan-3"}
	for _, name := range gone {
		agedFile(t, dir, name, old)
	}
	agedFile(t, dir, "import-fresh.zip", time.Now())
	for _, name := range []string{"master.key", "master.key.next", "importer-notes"} {
		agedFile(t, dir, name, old)
	}
	agedFolder(t, dir, "files", old)
	agedFolder(t, dir, "import-folder", old)
	kept := []string{"import-fresh.zip", "master.key", "master.key.next", "importer-notes", "files", "import-folder"}

	s := &Service{tempDir: dir}
	if err := s.SweepTempFiles(context.Background()); err != nil {
		t.Fatal(err)
	}
	if left := present(dir, gone); len(left) != 0 {
		t.Errorf("old temporary files stayed: %v", left)
	}
	if stayed := present(dir, kept); len(stayed) != len(kept) {
		t.Errorf("only %v of %v stayed", stayed, kept)
	}
}

// Without a folder there is nothing to sweep, and that is no failure.
func TestTheSweepOfAMissingFolderIsNoFailure(t *testing.T) {
	s := &Service{tempDir: filepath.Join(t.TempDir(), "never-made")}
	if err := s.SweepTempFiles(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// The backup leaves the temporary files of this package out of the data folder, so a file that
// comes and goes while it packs cannot fail it; it must know every name they are given.
func TestTheBackupKnowsTheNamesOfTheTemporaryFiles(t *testing.T) {
	for _, prefix := range tempPrefixes {
		if !slices.Contains(worker.RootTemporaryPrefixes(), prefix) {
			t.Errorf("the backup would pack the temporary files %s*", prefix)
		}
	}
}
