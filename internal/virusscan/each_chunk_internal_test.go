// SPDX-License-Identifier: Apache-2.0

package virusscan

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/iotest"
)

// Only the end of the file ends a send without an error; what broke off any other way gives its error.
func TestAFileIsSentToItsEndOrGivesItsError(t *testing.T) {
	const size = 8
	for _, want := range []error{nil, io.ErrUnexpectedEOF, errors.New("the disk failed"), fmt.Errorf("the disk went away: %w", io.EOF)} {
		for _, n := range []int{0, 1, size - 1, size, size + 1, 3 * size} {
			file := bytes.Repeat([]byte{'x'}, n)
			var r io.Reader = bytes.NewReader(file)
			if want != nil {
				r = io.MultiReader(r, iotest.ErrReader(want))
			}
			var sent []byte
			err := eachChunk(r, size, func(chunk []byte) error {
				if len(chunk) == 0 || len(chunk) > size {
					t.Errorf("a chunk of %d bytes", len(chunk))
				}
				sent = append(sent, chunk...)
				return nil
			})
			if !errors.Is(err, want) || !bytes.Equal(sent, file) {
				t.Errorf("%d bytes, then %v: sent %d, got %v", n, want, len(sent), err)
			}
		}
	}
}
