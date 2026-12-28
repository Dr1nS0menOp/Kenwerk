// SPDX-License-Identifier: Apache-2.0

// Package ziplist opens a zip that nobody has checked yet. A zip carries a list of its entries, and
// archive/zip reads that whole list into memory before anyone can count it, at several times its size
// in the file. This package stops while the list is being read, so a file cannot make the server hold
// more entries than its caller takes. What stays is the slice of pointers that archive/zip reserves from
// the number a file claims, before it reads the list: at most 8 bytes for every 30 bytes of the file.
package ziplist

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"slices"
)

// ErrTooMany means a zip lists more entries than its caller takes, or a list that is far larger than so
// many entries need.
var ErrTooMany = errors.New("ziplist: the archive lists too many entries")

const (
	// endBytes is how much of the end of a file archive/zip reads to find where the list is: up to
	// 1 KiB and then 65 KiB, and some small records beside them.
	endBytes = 68 << 10
	// entryBytes is the room for one entry of the list on average: 46 bytes, its name and its extra
	// fields. Names of files are shorter, but one entry may take 196 KiB.
	entryBytes = 1 << 10
	// leastEntryBytes is the size of an entry without a name.
	leastEntryBytes = 46
	// seenTwice is how many entries the end of the file can hold. They are counted there and again
	// when the list is read.
	seenTwice = endBytes / leastEntryBytes
)

// entryStart opens every entry of the list (APPNOTE 4.3.12).
var entryStart = []byte("PK\x01\x02")

// NewReader is zip.NewReader for a file that lists at most so many entries, folders included. It gives
// ErrTooMany for one that lists more, whatever number the file itself claims.
func NewReader(file io.ReaderAt, size int64, most int) (*zip.Reader, error) {
	list := &listReader{file: file, entriesLeft: most + seenTwice, bytesLeft: int64(most)*entryBytes + endBytes}
	archive, err := zip.NewReader(list, size)
	if list.isOver {
		return nil, ErrTooMany
	}
	// The list is read. What is read from now on is the content of the entries.
	list.isListed = true
	if archive != nil && len(archive.File) > most {
		return nil, ErrTooMany
	}
	return archive, err
}

// listReader counts what archive/zip reads of a file until it has the list. An entry of the list has
// to begin with entryStart, so there are never more entries than times that was read.
type listReader struct {
	file        io.ReaderAt
	entriesLeft int
	bytesLeft   int64
	isOver      bool
	isListed    bool
	// tail is the end of the read before, which stopped at tailEnd: an entry can begin across two reads.
	tail    []byte
	tailEnd int64
}

func (l *listReader) ReadAt(p []byte, offset int64) (int, error) {
	if l.isListed {
		return l.file.ReadAt(p, offset)
	}
	if l.isOver {
		return 0, ErrTooMany
	}
	n, err := l.file.ReadAt(p, offset)
	l.count(p[:n], offset)
	if l.isOver {
		return 0, ErrTooMany
	}
	return n, err
}

func (l *listReader) count(read []byte, offset int64) {
	if offset != l.tailEnd {
		l.tail = nil
	}
	seen := slices.Concat(l.tail, read)
	l.entriesLeft -= bytes.Count(seen, entryStart)
	l.bytesLeft -= int64(len(read))
	l.isOver = l.entriesLeft < 0 || l.bytesLeft < 0
	l.tail = bytes.Clone(seen[max(0, len(seen)-len(entryStart)+1):])
	l.tailEnd = offset + int64(len(read))
}
