// SPDX-License-Identifier: Apache-2.0

package worker

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The stored files are packed here, not by tar: GNU tar fails a backup when a folder changes
// while it reads it, and the folders of a running installation always do, by uploads and by the
// probe of readiness. The archive is a gzipped tar with the names that `tar -C data -czf - .`
// gives, so scripts/restore.sh and the restore of spec 059 unpack it unchanged.

// rootTemporaryPrefixes are the names of the temporary files of imports, exports, bundles and
// the virus scanner in the data folder (internal/exchange, tempPrefixes): a worker sweeps what
// is left of them, so they are never part of a backup.
var rootTemporaryPrefixes = []string{"import-", "export-", "bundle-", "scan-"}

// storeTemporaryPrefixes are the names the file store gives a file before it is whole, and its
// probe of readiness (internal/storage). A stored file never has a name that starts with a dot.
var storeTemporaryPrefixes = []string{".upload-", ".health-"}

// RootTemporaryPrefixes lists the temporary names the backup leaves out of the data folder, for
// the test that keeps them in step with the names their makers give.
func RootTemporaryPrefixes() []string { return slices.Clone(rootTemporaryPrefixes) }

// packer writes the data folder as a gzipped tar.
type packer struct {
	root string
	// excluded are the paths below root, with slashes, that stay out with all they hold.
	excluded []string
	log      *slog.Logger
	// open opens a file to pack; a test makes a file vanish there.
	open func(name string) (*os.File, error)
}

// removedAtOnce are the folders of the file store, below the data folder, whose files are removed
// at once, not after the grace of removed files: expired exports, imports that ended, previews
// no longer used and fonts that were replaced. No row the dump holds needs them, so one may
// vanish while the pack reads.
var removedAtOnce = []string{"objects/exports/", "objects/imports/", "objects/previews/", "objects/appearance/"}

// storedFiles is the folder of the file store below the data folder.
const storedFiles = "objects/"

// pack writes the archive to w. A file that is gone when it is read was removed after the walk
// listed it. A stored file stays on disk for hours after its removal (deletionGrace in
// internal/attachments), so a stored file that vanishes was removed some other way and fails
// the backup, unless it is one removedAtOnce names; any other file that vanishes is noted and
// left out. Any other failure to read fails the backup, so a backup never lacks a file without
// saying so. A data folder that is a link is packed as the folder it points at.
func (p packer) pack(w io.Writer) error {
	root, err := filepath.EvalSymlinks(p.root)
	if err != nil {
		return fmt.Errorf("the data folder: %w", err)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return errors.Join(errors.New("the data folder is not a folder"), err)
	}
	p.root = root
	zw, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(zw)
	walkErr := filepath.WalkDir(p.root, func(path string, d fs.DirEntry, err error) error {
		return p.add(tw, path, d, err)
	})
	return errors.Join(walkErr, tw.Close(), zw.Close())
}

// add packs one entry of the walk.
func (p packer) add(tw *tar.Writer, path string, d fs.DirEntry, walkErr error) error {
	rel, err := filepath.Rel(p.root, path)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	if walkErr != nil {
		return p.unless(rel, walkErr)
	}
	if p.skipped(rel, d.Name()) {
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	}
	info, err := d.Info()
	if err != nil {
		return p.unless(rel, err)
	}
	switch {
	case info.IsDir():
		return writeHeader(tw, info, "", rel)
	case info.Mode()&fs.ModeSymlink != 0:
		link, err := os.Readlink(path)
		if err != nil {
			return p.unless(rel, err)
		}
		return writeHeader(tw, info, link, rel)
	case info.Mode().IsRegular():
		return p.addFile(tw, path, rel)
	default:
		// A socket or a device is no stored file; tar leaves sockets out too.
		p.log.Warn("the backup leaves out what is not a file or folder", "path", rel, "mode", info.Mode().String())
		return nil
	}
}

// addFile packs a regular file as it is when it is opened. Stored files are written whole under
// another name and then renamed, so a file never changes while it is read; one that does fails
// the backup.
func (p packer) addFile(tw *tar.Writer, path, rel string) error {
	f, err := p.open(path)
	if err != nil {
		return p.unless(rel, err)
	}
	defer func() { _ = f.Close() }() // a file only read; closing it cannot lose data
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err := writeHeader(tw, info, "", rel); err != nil {
		return err
	}
	n, err := io.CopyN(tw, f, info.Size())
	if err != nil {
		return fmt.Errorf("%s changed while it was packed: %d of %d bytes read: %w", rel, n, info.Size(), err)
	}
	return nil
}

// unless returns err, except for a file that is gone and may vanish, which it notes.
func (p packer) unless(rel string, err error) error {
	if !errors.Is(err, fs.ErrNotExist) || rel == "." {
		return fmt.Errorf("%s: %w", rel, err)
	}
	if strings.HasPrefix(rel, storedFiles) && !startsWithAny(rel, removedAtOnce) {
		return fmt.Errorf("%s: a stored file vanished while the backup read it, though a removed stored file stays for hours: %w", rel, err)
	}
	p.log.Warn("a file was removed while the backup read the files, and is left out", "path", rel)
	return nil
}

// skipped says whether an entry stays out of the archive: a key or the queue's folder, which
// go apart or not at all, or a temporary file.
func (p packer) skipped(rel, name string) bool {
	if slices.Contains(p.excluded, rel) {
		return true
	}
	if startsWithAny(name, storeTemporaryPrefixes) {
		return true
	}
	return !strings.Contains(rel, "/") && startsWithAny(name, rootTemporaryPrefixes)
}

func startsWithAny(name string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
}

// writeHeader writes the header of an entry with the name tar gives it below "-C root .": the
// folder itself is "./", the rest starts with "./", and folders end in "/". Owner, mode and
// time come from the file, so a restore as root gives them back.
func writeHeader(tw *tar.Writer, info fs.FileInfo, link, rel string) error {
	h, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return err
	}
	switch {
	case rel == ".":
		h.Name = "./"
	case info.IsDir():
		h.Name = "./" + rel + "/"
	default:
		h.Name = "./" + rel
	}
	return tw.WriteHeader(h)
}
