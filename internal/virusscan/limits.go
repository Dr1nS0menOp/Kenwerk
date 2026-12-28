// SPDX-License-Identifier: Apache-2.0

package virusscan

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/kenwerk/kenwerk/internal/ziplist"
)

// ErrTooLarge means the file, or a file inside it, is past what the scanner scans. Such a file
// is not clean: the scanner never read all of it (spec 111, D18).
var ErrTooLarge = errors.New("virusscan: the file is past the limits of the scanner")

// ErrCannotInspect means an archive in the file cannot be read through: it is encrypted, packed
// in a way the standard library does not read, or broken. Such a file is not clean either.
var ErrCannotInspect = errors.New("virusscan: an archive in the file cannot be read through")

// The bounds of the walk through archives, at ClamAV's own defaults (MaxRecursion 17 counts
// the file itself; MaxFiles 10000), so the walk refuses what clamd would not read through.
const (
	maxDepth   = 16
	maxMembers = 10000
	// maxListed bounds the list of a zip before it is in memory. The list names folders as well, which
	// are no members, so it may be longer.
	maxListed = 4 * maxMembers
)

// TempPrefix starts the name of every temporary file of a check, for the sweep of the folder.
const TempPrefix = "scan-"

// inMemory is how much of a file inside an archive is held in memory before it goes to a
// temporary file: most members of office files are far smaller.
const inMemory = 1 << 20

// zipEncrypted is the flag of an encrypted member in a zip (APPNOTE 4.4.4, bit 0).
const zipEncrypted = 0x1

// Limits are what the scanner scans of one file; they must not be above the scanner's own
// (for clamd StreamMaxLength and MaxFileSize, and MaxScanSize). A file past them is not sent.
type Limits struct {
	// MaxFile bounds the file, and each file inside it once unpacked.
	MaxFile int64
	// MaxScan bounds all files inside it together, once unpacked.
	MaxScan int64
}

// Inspected is a file that is within the limits, kept in a temporary file to send to the
// scanner. Close removes it.
type Inspected struct {
	f *os.File
}

// Inspect copies file into a temporary file in dir and reads it through, with every zip, gzip
// and tar inside it, counting what each unpacks to (spec 111, D18). clamd does not report every
// file it leaves unscanned for its limits, so these limits are checked here, on the bytes as
// they unpack and not as headers claim. A file past them gives ErrTooLarge, one that cannot be
// read through ErrCannotInspect; neither may be called clean. Other containers are left to the
// scanner.
func (l Limits) Inspect(ctx context.Context, file io.Reader, dir string) (*Inspected, error) {
	f, err := os.CreateTemp(dir, TempPrefix+"*")
	if err != nil {
		return nil, fmt.Errorf("virusscan: a temporary file: %w", err)
	}
	kept := &Inspected{f: f}
	if err := l.inspectInto(ctx, f, file, dir); err != nil {
		return nil, errors.Join(err, kept.Close())
	}
	return kept, nil
}

func (l Limits) inspectInto(ctx context.Context, f *os.File, file io.Reader, dir string) error {
	size, err := io.Copy(f, io.LimitReader(contextReader{ctx, file}, l.MaxFile+1))
	if err != nil {
		return fmt.Errorf("virusscan: copy the file: %w", err)
	}
	if size > l.MaxFile {
		return fmt.Errorf("virusscan: the file is over %d bytes: %w", l.MaxFile, ErrTooLarge)
	}
	w := &walk{ctx: ctx, limits: l, dir: dir}
	if err := w.content(f, size, 0); err != nil {
		return err
	}
	_, err = f.Seek(0, io.SeekStart)
	return err
}

// Reader reads the file from its start.
func (i *Inspected) Reader() io.Reader { return i.f }

// Close removes the temporary file.
func (i *Inspected) Close() error {
	closeErr := i.f.Close()
	return errors.Join(closeErr, os.Remove(i.f.Name()))
}

// walk reads one file through, keeping count across every level.
type walk struct {
	ctx      context.Context
	limits   Limits
	dir      string
	unpacked int64
	members  int
}

// content reads one file as the archive it is, if it is one this walk opens. depth is how
// deep inside the file it is: 0 for the file itself.
func (w *walk) content(r io.ReaderAt, size int64, depth int) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	head := make([]byte, 512)
	n, err := r.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("virusscan: read the file: %w", err)
	}
	head = head[:n]
	// A file can be a zip and a gzip or a tar at once, and the scanner may read it as either:
	// every form it has is read through.
	if err := w.asZip(r, size, head, depth); err != nil {
		return err
	}
	if bytes.HasPrefix(head, []byte{0x1f, 0x8b}) {
		if err := w.gzip(io.NewSectionReader(r, 0, size), depth); err != nil {
			return err
		}
	}
	if len(head) >= 262 && bytes.Equal(head[257:262], []byte("ustar")) {
		return w.tar(tar.NewReader(io.NewSectionReader(r, 0, size)), depth)
	}
	return nil
}

// asZip reads the file through as a zip if it is one. A zip is found by its directory at the
// end, so a zip behind other bytes, as in a self-extracting program, is found too.
func (w *walk) asZip(r io.ReaderAt, size int64, head []byte, depth int) error {
	zr, zipErr := ziplist.NewReader(r, size, maxListed)
	if errors.Is(zipErr, ziplist.ErrTooMany) {
		return fmt.Errorf("virusscan: a zip that lists more than %d entries: %w", maxListed, ErrTooLarge)
	}
	if zipErr == nil || errors.Is(zipErr, zip.ErrInsecurePath) {
		return w.zip(zr, depth)
	}
	if bytes.HasPrefix(head, []byte("PK\x03\x04")) {
		return fmt.Errorf("virusscan: a zip that cannot be read: %v: %w", zipErr, ErrCannotInspect)
	}
	return nil
}

func (w *walk) zip(zr *zip.Reader, depth int) error {
	for _, m := range zr.File {
		if m.Flags&zipEncrypted != 0 {
			return fmt.Errorf("virusscan: an encrypted member: %w", ErrCannotInspect)
		}
		// A folder holds nothing; one that claims bytes fails to open below.
		if m.FileInfo().IsDir() && m.CompressedSize64 == 0 {
			continue
		}
		rc, err := m.Open()
		if err != nil {
			return fmt.Errorf("virusscan: open a member: %v: %w", err, ErrCannotInspect)
		}
		err = w.member(rc, depth+1)
		_ = rc.Close() // a reader of a member holds no resource; its errors came from Read
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *walk) gzip(r io.Reader, depth int) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("virusscan: a gzip that cannot be read: %v: %w", err, ErrCannotInspect)
	}
	return w.member(gz, depth+1)
}

func (w *walk) tar(tr *tar.Reader, depth int) error {
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("virusscan: a tar that cannot be read: %v: %w", err, ErrCannotInspect)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if err := w.member(tr, depth+1); err != nil {
			return err
		}
	}
}

// member unpacks one file inside an archive, counts it against the limits, and reads it
// through in turn.
func (w *walk) member(r io.Reader, depth int) error {
	w.members++
	if w.members > maxMembers {
		return fmt.Errorf("virusscan: more than %d files inside: %w", maxMembers, ErrTooLarge)
	}
	if depth > maxDepth {
		return fmt.Errorf("virusscan: archives nested more than %d deep: %w", maxDepth, ErrTooLarge)
	}
	held, err := w.hold(r)
	if err != nil {
		return err
	}
	defer held.drop()
	w.unpacked += held.size
	if w.unpacked > w.limits.MaxScan {
		return fmt.Errorf("virusscan: the files inside unpack to over %d bytes: %w", w.limits.MaxScan, ErrTooLarge)
	}
	return w.content(held.at, held.size, depth)
}

// heldFile is an unpacked file inside an archive: in memory, or past inMemory in a temporary
// file.
type heldFile struct {
	at   io.ReaderAt
	size int64
	file *os.File
}

func (h heldFile) drop() {
	if h.file != nil {
		_ = h.file.Close()           // only read from; nothing is lost
		_ = os.Remove(h.file.Name()) // the sweep of the folder takes what this misses
	}
}

// hold unpacks r up to one byte past MaxFile. An error while unpacking, such as a checksum or
// a size that does not match the header, means the archive cannot be read through.
func (w *walk) hold(r io.Reader) (heldFile, error) {
	limited := io.LimitReader(contextReader{w.ctx, r}, w.limits.MaxFile+1)
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(limited, inMemory+1))
	if err != nil {
		return heldFile{}, w.unpackError(err)
	}
	held := heldFile{at: bytes.NewReader(buf.Bytes()), size: n}
	if n > inMemory {
		if held, err = w.spill(&buf, limited); err != nil {
			return heldFile{}, err
		}
	}
	if held.size > w.limits.MaxFile {
		held.drop()
		return heldFile{}, fmt.Errorf("virusscan: a file inside is over %d bytes: %w", w.limits.MaxFile, ErrTooLarge)
	}
	return held, nil
}

// spill moves an unpacked file that outgrew memory to a temporary file, with the rest of it.
func (w *walk) spill(start *bytes.Buffer, rest io.Reader) (heldFile, error) {
	f, err := os.CreateTemp(w.dir, TempPrefix+"*")
	if err != nil {
		return heldFile{}, fmt.Errorf("virusscan: a temporary file: %w", err)
	}
	held := heldFile{at: f, file: f}
	if held.size, err = io.Copy(f, io.MultiReader(start, rest)); err != nil {
		held.drop()
		return heldFile{}, w.unpackError(err)
	}
	return held, nil
}

func (w *walk) unpackError(err error) error {
	if ctxErr := w.ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return fmt.Errorf("virusscan: unpack a file inside: %v: %w", err, ErrCannotInspect)
}

// contextReader stops reading once ctx is done, so a large archive cannot outlast the scan.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
