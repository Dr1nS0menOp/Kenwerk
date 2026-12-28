// SPDX-License-Identifier: Apache-2.0

package ziplist_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/ziplist"
)

// listing is a file that is only the list of a zip: entries that hold nothing, each with a name of
// nameBytes, and an end that claims a number of them.
func listing(entries uint32, nameBytes, claimed uint16) []byte {
	var out bytes.Buffer
	header := make([]byte, 46)
	copy(header, "PK\x01\x02")
	binary.LittleEndian.PutUint16(header[28:], nameBytes)
	for range entries {
		out.Write(header)
		out.WriteString(strings.Repeat("a", int(nameBytes)))
	}
	end := make([]byte, 22)
	copy(end, "PK\x05\x06")
	binary.LittleEndian.PutUint16(end[8:], claimed)
	binary.LittleEndian.PutUint16(end[10:], claimed)
	binary.LittleEndian.PutUint32(end[12:], entries*(46+uint32(nameBytes)))
	return append(out.Bytes(), end...)
}

// measured counts the bytes read from a file.
type measured struct {
	io.ReaderAt
	read int64
}

func (m *measured) ReadAt(p []byte, offset int64) (int, error) {
	n, err := m.ReaderAt.ReadAt(p, offset)
	m.read += int64(n)
	return n, err
}

func TestAListWithinTheLimitIsRead(t *testing.T) {
	for _, entries := range []uint16{0, 1, 99, 100} {
		// The names put the start of an entry across two reads of the list sooner or later.
		file := listing(uint32(entries), 7, entries)
		archive, err := ziplist.NewReader(bytes.NewReader(file), int64(len(file)), 100)
		if err != nil || len(archive.File) != int(entries) {
			t.Errorf("%d entries: %v", entries, err)
		}
	}
}

func TestAListPastTheLimitIsRefused(t *testing.T) {
	for _, entries := range []uint16{101, 1_000, 5_000} {
		file := listing(uint32(entries), 7, entries)
		if archive, err := ziplist.NewReader(bytes.NewReader(file), int64(len(file)), 100); !errors.Is(err, ziplist.ErrTooMany) || archive != nil {
			t.Errorf("%d entries: %v", entries, err)
		}
	}
}

// The number a file claims is of 16 bits, and archive/zip reads on until the entries end. So 65,537
// entries that claim to be one are read by it, and must be counted here.
func TestALongListIsNotReadToItsEndWhateverItClaims(t *testing.T) {
	const entries = 1<<16 + 1
	for _, tc := range []struct {
		claimed  uint16
		most     int
		mostRead int64
	}{
		{claimed: 1, most: 100, mostRead: 256 << 10},
		{claimed: 100, most: 100, mostRead: 256 << 10},
		// The whole list fits in the bytes that 10,000 entries may take, so only their number ends it.
		{claimed: 1, most: 10_000, mostRead: 1 << 20},
	} {
		file := &measured{ReaderAt: bytes.NewReader(listing(entries, 1, tc.claimed))}
		size := int64(entries*47 + 22)
		if _, err := ziplist.NewReader(file, size, tc.most); !errors.Is(err, ziplist.ErrTooMany) {
			t.Fatalf("a list that claims %d entries, at most %d: %v", tc.claimed, tc.most, err)
		}
		if file.read > tc.mostRead {
			t.Errorf("%d of %d bytes were read of a list that claims %d entries, at most %d", file.read, size, tc.claimed, tc.most)
		}
	}
}

// archive/zip reads a list 4,096 bytes at a time. Here every eighth entry begins across two of those
// reads, so a count that missed them would read an eighth more before it stops.
func TestAnEntryThatBeginsAcrossTwoReadsIsCounted(t *testing.T) {
	const firstBytes, entryBytes, entries, endBytes = 4_094, 512, 5_000, 22
	raw := slices.Concat(listing(1, firstBytes-46, 1)[:firstBytes], listing(entries, entryBytes-46, 1))
	binary.LittleEndian.PutUint32(raw[len(raw)-endBytes+12:], firstBytes+entries*entryBytes)
	file := &measured{ReaderAt: bytes.NewReader(raw)}
	if _, err := ziplist.NewReader(file, int64(len(raw)), 2_000); !errors.Is(err, ziplist.ErrTooMany) {
		t.Fatalf("got %v", err)
	}
	if file.read > 1_900_000 {
		t.Errorf("%d of %d bytes were read", file.read, len(raw))
	}
}

// Few entries can still hold a lot, in names that no file has.
func TestAListOfFewEntriesAndHugeNamesIsRefused(t *testing.T) {
	file := listing(50, 60_000, 50)
	if _, err := ziplist.NewReader(bytes.NewReader(file), int64(len(file)), 100); !errors.Is(err, ziplist.ErrTooMany) {
		t.Fatalf("got %v", err)
	}
}

// The limit is on the list alone: an entry of any size is read, also one that is a zip itself.
func TestTheContentOfAnEntryIsNotCounted(t *testing.T) {
	inside := listing(4_000, 1, 4_000)
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	f, err := w.CreateHeader(&zip.FileHeader{Name: "inside.zip", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(inside); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// The end of the file holds a part of what is inside, which counts, so the limit leaves room.
	archive, err := ziplist.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()), 1)
	if err != nil {
		t.Fatal(err)
	}
	r, err := archive.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, inside) {
		t.Fatalf("read %d of %d bytes: %v", len(got), len(inside), err)
	}
}

func TestWhatIsNoZipIsRefusedAsBefore(t *testing.T) {
	for _, content := range []string{"", "words", strings.Repeat("words", 40_000)} {
		_, want := zip.NewReader(strings.NewReader(content), int64(len(content)))
		if _, err := ziplist.NewReader(strings.NewReader(content), int64(len(content)), 1); !errors.Is(err, want) {
			t.Errorf("%d bytes: %v, want %v", len(content), err, want)
		}
	}
}

// Every zip that comes from outside goes through this package, so no other code opens one itself.
func TestNoOtherCodeOpensAZip(t *testing.T) {
	repository := os.DirFS(filepath.Join("..", ".."))
	seen := 0
	for _, folder := range []string{"internal", "cmd"} {
		for _, name := range sourcesIn(t, repository, folder) {
			seen++
			raw, err := fs.ReadFile(repository, name)
			if err != nil {
				t.Fatal(err)
			}
			if opensZip(raw) && path.Dir(name) != "internal/ziplist" {
				t.Errorf("%s opens a zip itself; use ziplist.NewReader", name)
			}
		}
	}
	if seen < 100 {
		t.Fatalf("only %d files were looked at", seen)
	}
}

// sourcesIn lists the Go files of a folder that are not tests.
func sourcesIn(t *testing.T, repository fs.FS, folder string) []string {
	t.Helper()
	var sources []string
	err := fs.WalkDir(repository, folder, func(name string, _ fs.DirEntry, err error) error {
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			sources = append(sources, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return sources
}

func opensZip(source []byte) bool {
	source = bytes.ReplaceAll(source, []byte("gzip."), nil)
	return bytes.Contains(source, []byte("zip.NewReader(")) || bytes.Contains(source, []byte("zip.OpenReader("))
}
