// SPDX-License-Identifier: Apache-2.0

package worker

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// packOf packs a data folder that holds a.txt and b.txt, opening each file with open.
func packOf(t *testing.T, open func(string) (*os.File, error)) (string, *bytes.Buffer, error) {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var log bytes.Buffer
	p := packer{root: root, log: slog.New(slog.NewTextHandler(&log, nil)), open: open}
	return root, &log, p.pack(io.Discard)
}

// A file removed between the walk and its read was removed on a decision taken before the
// backup: it is left out, and the log says so.
func TestAFileRemovedWhileThePackReadsIsLeftOutAndNoted(t *testing.T) {
	_, log, err := packOf(t, func(name string) (*os.File, error) {
		if filepath.Base(name) == "a.txt" {
			if err := os.Remove(name); err != nil {
				return nil, err
			}
		}
		return os.Open(name) //nolint:gosec // G304: the test's own temporary folder
	})
	if err != nil {
		t.Fatalf("a removed file failed the pack: %v", err)
	}
	if !strings.Contains(log.String(), "path=a.txt") {
		t.Fatalf("the log does not name the removed file:\n%s", log)
	}
}

// vanishingPack packs a data folder that holds the stored file rel, which is removed as the pack
// opens it.
func vanishingPack(t *testing.T, rel string) error {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := packer{root: root, log: slog.New(slog.NewTextHandler(io.Discard, nil)), open: func(name string) (*os.File, error) {
		if err := os.Remove(name); err != nil {
			return nil, err
		}
		return os.Open(name) //nolint:gosec // G304: the test's own temporary folder
	}}
	return p.pack(io.Discard)
}

// A stored file that the database may point at, such as an attachment, stays on disk for hours
// after its removal, so one that vanishes while the pack reads it was removed some other way:
// the backup fails instead of leaving it out.
func TestAStoredFileThatVanishesUnexplainedFailsThePack(t *testing.T) {
	if err := vanishingPack(t, "objects/ab/cd/attachment"); err == nil || !strings.Contains(err.Error(), "objects/ab/cd/attachment") {
		t.Fatalf("a vanished attachment gave %v", err)
	}
}

// The stored files that are removed at once, as an export that expired, may vanish while the pack
// reads: they are left out and noted.
func TestAStoredFileRemovedAtOnceMayVanish(t *testing.T) {
	for _, rel := range []string{"objects/exports/x", "objects/imports/x", "objects/previews/x", "objects/appearance/font-1"} {
		if err := vanishingPack(t, rel); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}
}

// A data folder that is a link to the real folder, as an installation may set up, is packed as
// the folder it points at, not as a link.
func TestADataFolderThatIsALinkIsPackedWhole(t *testing.T) {
	real := t.TempDir()
	if err := os.WriteFile(filepath.Join(real, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	p := packer{root: link, log: slog.New(slog.NewTextHandler(io.Discard, nil)), open: os.Open}
	if err := p.pack(&packed); err != nil {
		t.Fatal(err)
	}
	if names := namesIn(t, &packed); !slices.Contains(names, "./a.txt") {
		t.Fatalf("the archive of a linked folder holds %v", names)
	}
}

// A data folder that is a file, not a folder, fails the pack instead of giving an archive
// without the stored files.
func TestADataFolderThatIsNoFolderFailsThePack(t *testing.T) {
	file := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := packer{root: file, log: slog.New(slog.NewTextHandler(io.Discard, nil)), open: os.Open}
	if err := p.pack(io.Discard); err == nil {
		t.Fatal("a file was packed as the data folder")
	}
}

// namesIn lists the names in a gzipped tar.
func namesIn(t *testing.T, archive io.Reader) []string {
	t.Helper()
	zr, err := gzip.NewReader(archive)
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

// A file that cannot be read for any other reason fails the pack, so a backup never lacks a
// stored file without failing.
func TestAFileThatCannotBeReadFailsThePack(t *testing.T) {
	_, _, err := packOf(t, func(name string) (*os.File, error) {
		if filepath.Base(name) == "b.txt" {
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
		}
		return os.Open(name) //nolint:gosec // G304: the test's own temporary folder
	})
	if err == nil || !strings.Contains(err.Error(), "b.txt") {
		t.Fatalf("an unreadable file gave %v", err)
	}
}
