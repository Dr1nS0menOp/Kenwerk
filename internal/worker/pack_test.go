// SPDX-License-Identifier: Apache-2.0

package worker_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// longKey is a stored file whose name is longer than the 100 bytes of a plain tar header.
var longKey = "objects/ab/" + strings.Repeat("c", 120)

// fillData writes a data folder as a running installation has it: stored files, the queue,
// the keys, and temporary files of the store, the probe of readiness and the exchange.
func fillData(t *testing.T, data string) {
	t.Helper()
	for _, dir := range []string{"objects/ab", "objects/empty", "nats/jetstream"} {
		if err := os.MkdirAll(filepath.Join(data, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"objects/ab/stored": "a stored file", longKey: "a stored file with a long name",
		"objects/ab/scan-not-temporary": "a stored file named like a temporary one, below the root",
		"objects/ab/.upload-123":        "half an upload", "objects/.health-9": "", "nats/jetstream/stream": "queue",
		"scan-1": "a copy for the scanner", "import-2": "an upload", "export-3": "an export", "bundle-4": "a bundle",
		"other": "a file nobody knows of",
	} {
		if err := os.WriteFile(filepath.Join(data, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// The packed files hold every stored file and folder, also one of a long name and an empty
// folder, and leave out the keys, the queue and temporary files, so a file that comes and goes
// while the backup reads cannot fail it.
func TestThePackedFilesHoldTheStoredFilesWithoutKeysQueueOrTemporaries(t *testing.T) {
	s := newBackup(t)
	fillData(t, s.f.Data)
	if _, err := s.b.Attempt(context.Background(), "request", 42, true); err != nil {
		t.Fatal(err)
	}
	got := archiveNames(t, s.runner.packed)
	want := []string{"./", "./objects/", "./objects/ab/", "./" + longKey, "./objects/ab/scan-not-temporary", "./objects/ab/stored",
		"./objects/empty/", "./other"}
	if !slices.Equal(got, want) {
		t.Fatalf("the archive holds\n%v\nwant\n%v", got, want)
	}
}

// A master key of another name inside a data folder that is a link stays out of the files, also
// when the key is named by the folder the link points at.
func TestAMasterKeyInALinkedDataFolderStaysOutOfTheFiles(t *testing.T) {
	s := newBackup(t)
	real := filepath.Join(t.TempDir(), "real")
	if err := os.MkdirAll(filepath.Join(real, "keys"), 0o700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(real, "keys", "install.key")
	for path, body := range map[string]string{key: "installation key", filepath.Join(real, "stored"): "a stored file"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	s.f.Data, s.f.MasterKey = link, key
	s.b.Folders = s.f
	if _, err := s.b.Attempt(context.Background(), "request", 42, true); err != nil {
		t.Fatal(err)
	}
	got := archiveNames(t, s.runner.packed)
	if slices.Contains(got, "./keys/install.key") || !slices.Contains(got, "./stored") {
		t.Fatalf("the archive holds %v", got)
	}
}

// The archive unpacks with the tar of the restore, which runs `tar -xzf` (spec 059).
func TestThePackedFilesUnpackWithTar(t *testing.T) {
	tool, err := osexec.LookPath("tar")
	if err != nil {
		t.Skip("no tar on this machine")
	}
	s := newBackup(t)
	fillData(t, s.f.Data)
	if _, err := s.b.Attempt(context.Background(), "request", 42, true); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "files.tar.gz")
	if err := os.WriteFile(archive, s.runner.packed, 0o600); err != nil {
		t.Fatal(err)
	}
	into := t.TempDir()
	if out, err := osexec.Command(tool, "--no-same-owner", "-C", into, "-xzf", archive).CombinedOutput(); err != nil { //nolint:gosec // G204: the test's own files
		t.Fatalf("tar: %v: %s", err, out)
	}
	for _, name := range []string{"objects/ab/stored", longKey} {
		want, _ := os.ReadFile(filepath.Join(s.f.Data, name))                                          //nolint:gosec // G304: the test's own temporary folder
		if got, err := os.ReadFile(filepath.Join(into, name)); err != nil || !bytes.Equal(got, want) { //nolint:gosec // G304: as above
			t.Fatalf("%s unpacked as %q, %v", name, got, err)
		}
	}
	if info, err := os.Stat(filepath.Join(into, "objects/empty")); err != nil || !info.IsDir() {
		t.Fatalf("the empty folder: %v", err)
	}
}

// archiveNames lists the names in a gzipped tar, in order.
func archiveNames(t *testing.T, packed []byte) []string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	var names []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
}
