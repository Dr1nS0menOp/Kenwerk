// SPDX-License-Identifier: Apache-2.0

package virusscan_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"testing/iotest"
	"time"

	"github.com/kenwerk/kenwerk/internal/virusscan"
	"github.com/kenwerk/kenwerk/internal/virusscan/virusscantest"
)

// A verdict counts only for a whole file: when reading it breaks off, whatever the error and
// wherever it stops, the scan gives no verdict, on both protocols.
func TestAFileThatBreaksOffWhileItIsSentGetsNoVerdict(t *testing.T) {
	icap := newICAPServer(t, func(string, []byte) string { return "ICAP/1.0 204 No Content\r\n\r\n" })
	for protocol, address := range map[string]string{
		"clamd": virusscantest.NewClamd(t).Address,
		"icap":  "icap://" + icap.address + "/avscan",
	} {
		c, err := virusscan.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		for _, broken := range []error{io.ErrUnexpectedEOF, errors.New("the disk failed")} {
			for _, n := range []int{0, 1, 64 << 10, 100_000} {
				ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
				file := io.MultiReader(bytes.NewReader(make([]byte, n)), iotest.ErrReader(broken))
				v, err := c.Scan(ctx, file)
				cancel()
				if err == nil || v.Clean {
					t.Errorf("%s, %d bytes, then %v: %+v, %v", protocol, n, broken, v, err)
				}
			}
		}
	}
}
