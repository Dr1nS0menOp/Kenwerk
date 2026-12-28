// SPDX-License-Identifier: Apache-2.0

package ziplist_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/ziplist"
)

// listing is a file that is only the list of a zip: entries that hold nothing, each with a name of
// nameBytes, and an end that claims a number of them.
func listing(entries, nameBytes int, claimed uint16) []byte {
	var out bytes.Buffer
	header := make([]byte, 46)
	copy(header, "PK\x01\x02")
	binary.LittleEndian.PutUint16(header[28:], uint16(nameBytes))
	for range entries {
		out.Write(header)
		out.WriteString(strings.Repeat("a", nameBytes))
	}
	end := make([]byte, 22)
	copy(end, "PK\x05\x06")
	binary.LittleEndian.PutUint16(end[8:], claimed)
	binary.LittleEndian.PutUint16(end[10:], claimed)
	binary.LittleEndian.PutUint32(end[12:], uint32(out.Len()))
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
	for _, entries := range []int{0, 1, 99, 100} {
		// The names put the start of an entry across two reads of the list sooner or later.
		file := listing(entries, 7, uint16(entries))
		archive, err := ziplist.NewReader(bytes.NewReader(file), int64(len(file)), 100)
		if err != nil || len(archive.File) != entries {
			t.Errorf("%d entries: %v", entries, err)
		}
	}
}

func TestAListPastTheLimitIsRefused(t *testing.T) {
	for _, entries := range []int{101, 1_000, 5_000} {
		file := listing(entries, 7, uint16(entries))
		if archive, err := ziplist.NewReader(bytes.NewReader(file), int64(len(file)), 100); !errors.Is(err, ziplist.ErrTooMany) || archive != nil {
			t.Errorf("%d entries: %v", entries, err)
		}
	}
}

// The number a file claims is of 16 bits, and archive/zip reads on until the entries end. So 65,537
// entries that claim to be one are read by it, and must be counted here.
func TestALongListIsNotReadToItsEndWhateverItClaims(t *testing.T) {
	const entries = 1<<16 + 1
	for _, claimed := range []uint16{1, 100} {
		file := &measured{ReaderAt: bytes.NewReader(listing(entries, 1, claimed))}
		size := int64(entries*47 + 22)
		if _, err := ziplist.NewReader(file, size, 100); !errors.Is(err, ziplist.ErrTooMany) {
			t.Fatalf("a list that claims %d entries: %v", claimed, err)
		}
		if file.read > 256<<10 {
			t.Errorf("%d of %d bytes were read of a list that claims %d entries", file.read, size, claimed)
		}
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
	root := filepath.Join("..", "..")
	seen := 0
	for _, folder := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, folder), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			seen++
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			own := filepath.Base(filepath.Dir(path)) == "ziplist"
			for _, opens := range []string{"zip.NewReader(", "zip.OpenReader("} {
				if !own && bytes.Contains(bytes.ReplaceAll(raw, []byte("gzip."), nil), []byte(opens)) {
					return fmt.Errorf("%s opens a zip itself; use ziplist.NewReader", path)
				}
			}
			return nil
		})
		if err != nil {
			t.Error(err)
		}
	}
	if seen < 100 {
		t.Fatalf("only %d files were looked at", seen)
	}
}
