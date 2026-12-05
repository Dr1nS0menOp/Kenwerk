// SPDX-License-Identifier: Apache-2.0

package virusscan_test

import (
	"bytes"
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

// A file past clamd's stream limit gets no verdict, so it waits instead of passing.
func TestTheRealClamdGivesNoVerdictPastItsStreamLimit(t *testing.T) {
	c, ctx := realClamd(t)
	past, err := c.Scan(ctx, io.LimitReader(zeros{}, streamLimit(t)+1))
	if err == nil {
		t.Fatalf("a file past the stream limit got a verdict: %+v", past)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("clamd did not stop the file: %v", err)
	}
	t.Logf("past the limit: %v", err)
}
