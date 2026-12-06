// SPDX-License-Identifier: Apache-2.0

package virusscan_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/virusscan"
	"github.com/kenwerk/kenwerk/internal/virusscan/virusscantest"
)

// zeros reads as many zero bytes as asked, without holding them.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// realClamd is the clamd that KENWERK_TEST_CLAMD_URL points to, such as the clamd service of
// compose.yaml, or a skip when it is not set.
func realClamd(t *testing.T) (*virusscan.Client, context.Context) {
	t.Helper()
	address := os.Getenv("KENWERK_TEST_CLAMD_URL")
	if address == "" {
		t.Skip("KENWERK_TEST_CLAMD_URL is not set: no real clamd to try")
	}
	c, err := virusscan.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	return c, ctx
}

// streamLimit is clamd's StreamMaxLength: KENWERK_TEST_CLAMD_STREAM_MAX in bytes, else the
// 100 MiB of compose.yaml.
func streamLimit(t *testing.T) int64 {
	t.Helper()
	raw := os.Getenv("KENWERK_TEST_CLAMD_STREAM_MAX")
	if raw == "" {
		return 100 << 20
	}
	limit, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return limit
}

// The real clamd, not a stand-in: it answers a ping, finds EICAR and passes a clean file.
func TestTheRealClamdFindsEICARAndPassesACleanFile(t *testing.T) {
	c, ctx := realClamd(t)
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	found, err := c.Scan(ctx, bytes.NewReader(virusscantest.EICAR()))
	if err != nil || found.Clean || !strings.Contains(found.Finding, "Eicar") {
		t.Fatalf("EICAR: %+v %v", found, err)
	}
	clean, err := c.Scan(ctx, strings.NewReader("Minutes of the meeting, nothing more."))
	if err != nil || !clean.Clean {
		t.Fatalf("a clean file: %+v %v", clean, err)
	}
}

// zipOfZeros is a zip of one member of size zero bytes, which packs into little.
func zipOfZeros(t *testing.T, size int64) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.Create("zeros.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(w, io.LimitReader(zeros{}, size)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// tarGzOf is a tar.gz of one file.
func tarGzOf(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The check of the limits and the real clamd together never pass an archive whose files unpack
// past clamd's limits, whichever of the two stops it (spec 111, D18).
func TestTheRealClamdWithTheLimitsNeverPassesAnArchivePastThem(t *testing.T) {
	c, ctx := realClamd(t)
	limit := streamLimit(t)
	limits := virusscan.Limits{MaxFile: limit, MaxScan: 4 * limit}
	pastFile := zipOfZeros(t, limit+1)
	for name, data := range map[string][]byte{
		"one member a byte past the limit": pastFile,
		"one member of 600 MB":             zipOfZeros(t, 600_000_000),
		"that zip inside a tar.gz":         tarGzOf(t, "inner.zip", pastFile),
	} {
		if passes(ctx, t, c, limits, data) {
			t.Errorf("%s passed", name)
		}
	}
	if !passes(ctx, t, c, limits, zipOfZeros(t, 1<<20)) {
		t.Error("a zip within the limits did not pass")
	}
}

// passes is whether data passes the check of limits and then the scan of c.
func passes(ctx context.Context, t *testing.T, c *virusscan.Client, limits virusscan.Limits, data []byte) bool {
	t.Helper()
	checked, err := limits.Inspect(ctx, bytes.NewReader(data), t.TempDir())
	if err != nil {
		if !errors.Is(err, virusscan.ErrTooLarge) {
			t.Errorf("the check: %v", err)
		}
		return false
	}
	defer func() {
		if err := checked.Close(); err != nil {
			t.Error(err)
		}
	}()
	v, err := c.Scan(ctx, checked.Reader())
	return err == nil && v.Clean
}

// A file past clamd's stream limit, sent without the check, is too large to scan: no verdict.
func TestTheRealClamdCallsAFilePastItsStreamLimitTooLarge(t *testing.T) {
	c, ctx := realClamd(t)
	past, err := c.Scan(ctx, io.LimitReader(zeros{}, streamLimit(t)+1))
	if !errors.Is(err, virusscan.ErrTooLarge) || past.Clean {
		t.Fatalf("a file past the stream limit: %+v, %v", past, err)
	}
}
