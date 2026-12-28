// SPDX-License-Identifier: Apache-2.0

package virusscan_test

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
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/virusscan"
)

// small are limits that tests can reach with files of a few kilobytes.
var small = virusscan.Limits{MaxFile: 8 << 10, MaxScan: 32 << 10}

// inspect runs the check of small on data and reads back what it would send to the scanner.
func inspect(t *testing.T, limits virusscan.Limits, data []byte) ([]byte, error) {
	t.Helper()
	dir := t.TempDir()
	checked, err := limits.Inspect(context.Background(), bytes.NewReader(data), dir)
	if err != nil {
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("the check left %d files behind", len(left))
		}
		return nil, err
	}
	sent, err := io.ReadAll(checked.Reader())
	if err != nil {
		t.Fatal(err)
	}
	if err := checked.Close(); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("the check left %d files behind", len(left))
	}
	return sent, nil
}

// member is one file of an archive a test builds.
type member struct {
	name string
	data []byte
}

func zipOf(t *testing.T, members ...member) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, m := range members {
		w, err := z.Create(m.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(m.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gzipOf(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	g := gzip.NewWriter(&buf)
	if _, err := g.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func tarOf(t *testing.T, members ...member) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range members {
		if err := tw.WriteHeader(&tar.Header{Name: m.name, Mode: 0o600, Size: int64(len(m.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(m.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// past is a run of zeros one byte past MaxFile of small: it packs into a few bytes.
var past = make([]byte, small.MaxFile+1)

func TestAFileWithinTheLimitsGoesToTheScannerAsItIs(t *testing.T) {
	office := zipOf(t, member{"word/document.xml", []byte("<w:document/>")}, member{"[Content_Types].xml", []byte("<Types/>")})
	for name, data := range map[string][]byte{
		"text":            []byte("Minutes of the meeting."),
		"empty":           nil,
		"an office file":  office,
		"a tar.gz":        gzipOf(t, tarOf(t, member{"a.txt", []byte("a")}, member{"b.txt", make([]byte, 1000)})),
		"a zip in a zip":  zipOf(t, member{"inner.zip", office}),
		"exactly the max": bytes.Repeat([]byte("k"), int(small.MaxFile)),
	} {
		sent, err := inspect(t, small, data)
		if err != nil || !bytes.Equal(sent, data) {
			t.Errorf("%s: %v, %d bytes sent of %d", name, err, len(sent), len(data))
		}
	}
}

func TestAFileOrAFileInsideItPastTheLimitIsTooLargeToScan(t *testing.T) {
	inner := zipOf(t, member{"a.bin", past})
	// A small zip at the end makes a file a zip as well as what it starts as; the scanner may
	// read it as either, so the walk must read both.
	tail := zipOf(t, member{"a.txt", []byte("a")})
	for name, data := range map[string][]byte{
		"the file itself":              bytes.Repeat([]byte("k"), int(small.MaxFile)+1),
		"a member of a zip":            inner,
		"a zip in a zip":               zipOf(t, member{"inner.zip", inner}),
		"a zip in a tar.gz":            gzipOf(t, tarOf(t, member{"inner.zip", inner})),
		"a zip in a gzip":              gzipOf(t, inner),
		"a member of a tar":            tarOf(t, member{"a.bin", past}),
		"a gzip in a tar":              tarOf(t, member{"a.bin.gz", gzipOf(t, past)}),
		"a zip behind other bytes":     append([]byte("MZ an executable that carries a zip at its end "), inner...),
		"a gzip with a zip at its end": append(gzipOf(t, bytes.Repeat(past, 2)), tail...),
		"a tar with a zip at its end":  append(tarOf(t, member{"a.bin.gz", gzipOf(t, past)}), tail...),
	} {
		if _, err := inspect(t, small, data); !errors.Is(err, virusscan.ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestMembersPastTheScanLimitTogetherAreTooLargeToScan(t *testing.T) {
	var members []member
	for i := range 5 {
		members = append(members, member{fmt.Sprintf("m%d.bin", i), make([]byte, small.MaxFile)})
	}
	if _, err := inspect(t, small, zipOf(t, members...)); !errors.Is(err, virusscan.ErrTooLarge) {
		t.Fatalf("five members of the most each: %v", err)
	}
}

func TestArchivesNestedPastTheDepthAreTooLargeToScan(t *testing.T) {
	roomy := virusscan.Limits{MaxFile: 1 << 20, MaxScan: 64 << 20}
	nested := zipOf(t, member{"a.txt", []byte("a")})
	for range 15 {
		nested = zipOf(t, member{"inner.zip", nested})
	}
	if _, err := inspect(t, roomy, nested); err != nil {
		t.Fatalf("16 levels: %v", err)
	}
	if _, err := inspect(t, roomy, zipOf(t, member{"inner.zip", nested})); !errors.Is(err, virusscan.ErrTooLarge) {
		t.Fatalf("17 levels: %v", err)
	}
}

func TestAnArchiveOfTooManyMembersIsTooLargeToScan(t *testing.T) {
	// Roomy enough that only the count of members can stop the zip of empty files.
	roomy := virusscan.Limits{MaxFile: 8 << 20, MaxScan: 64 << 20}
	if _, err := inspect(t, roomy, emptyMembers(t, 10000)); err != nil {
		t.Fatalf("10,000 members: %v", err)
	}
	if _, err := inspect(t, roomy, emptyMembers(t, 10001)); !errors.Is(err, virusscan.ErrTooLarge) {
		t.Fatalf("10,001 members: %v", err)
	}
}

// Folders are no members, but the list of a zip names them too, and it is bounded before it is read.
func TestAnArchiveThatListsTooManyFoldersIsTooLargeToScan(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for i := range 45000 {
		if _, err := z.Create(fmt.Sprintf("%d/", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	roomy := virusscan.Limits{MaxFile: 32 << 20, MaxScan: 64 << 20}
	if _, err := inspect(t, roomy, buf.Bytes()); !errors.Is(err, virusscan.ErrTooLarge) {
		t.Fatalf("45,000 folders: %v", err)
	}
}

// emptyMembers is a zip of count empty files.
func emptyMembers(t *testing.T, count int) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for i := range count {
		if _, err := z.Create(fmt.Sprintf("%d.txt", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// rawZip writes one member as it is, with the method and flags given.
func rawZip(t *testing.T, name string, method uint16, flags uint16, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.CreateRaw(&zip.FileHeader{Name: name, Method: method, Flags: flags,
		CompressedSize64: uint64(len(data)), UncompressedSize64: uint64(len(data))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAnArchiveThatCannotBeReadThroughIsNeverPassedOn(t *testing.T) {
	good := zipOf(t, member{"a.txt", []byte("words")})
	broken := good[:len(good)-10] // without the end of its directory
	for name, data := range map[string][]byte{
		"an encrypted member":            rawZip(t, "a.bin", zip.Store, 0x1, []byte("secret bytes")),
		"a method that cannot be read":   rawZip(t, "a.bin", 99, 0, []byte("bytes")),
		"a folder that holds bytes":      folderWithBytes(t),
		"a member that lies on its size": lyingZip(t),
		"a zip that is broken":           append([]byte("PK\x03\x04"), bytes.Repeat([]byte{0xff}, 64)...),
		"a gzip that is broken":          append([]byte{0x1f, 0x8b, 8, 0}, bytes.Repeat([]byte{0xff}, 64)...),
		"a zip in a zip, broken":         zipOf(t, member{"inner.zip", broken}),
	} {
		if _, err := inspect(t, small, data); !errors.Is(err, virusscan.ErrCannotInspect) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// folderWithBytes is a zip whose one member is named as a folder but holds bytes. The writer
// refuses to make one, so the name is changed after.
func folderWithBytes(t *testing.T) []byte {
	t.Helper()
	return bytes.ReplaceAll(rawZip(t, "folder_", zip.Store, 0, []byte("bytes")), []byte("folder_"), []byte("folder/"))
}

// lyingZip holds a member whose header says it is shorter than what it unpacks to.
func lyingZip(t *testing.T) []byte {
	t.Helper()
	var packed bytes.Buffer
	z := zip.NewWriter(&packed)
	w, err := z.Create("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(strings.Repeat("abc", 100))); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(packed.Bytes()), int64(packed.Len()))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := r.File[0].OpenRaw()
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(raw)
	if err != nil {
		t.Fatal(err)
	}
	header := r.File[0].FileHeader
	header.UncompressedSize64 = 10
	var out bytes.Buffer
	lying := zip.NewWriter(&out)
	rw, err := lying.CreateRaw(&header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := lying.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestTheCheckStopsWhenItsTimeIsUp(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := small.Inspect(ctx, bytes.NewReader(zipOf(t, member{"a.txt", []byte("a")})), t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled before: %v", err)
	}
	stream, stop := context.WithCancel(context.Background())
	_, err = small.Inspect(stream, &cancelsOnRead{cancel: stop}, t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled while the file streams in: %v", err)
	}
}

// cancelsOnRead is an endless file, given in small reads, that ends the time of the check as it
// is read.
type cancelsOnRead struct{ cancel context.CancelFunc }

func (c *cancelsOnRead) Read(p []byte) (int, error) {
	c.cancel()
	return min(len(p), 100), nil
}
