// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// The bounds of a stream of an AI, whatever it sends (spec 127, D90).
const (
	maxLineBytes   = 256 << 10
	maxStreamBytes = 8 << 20
)

// errStreamEnds is what a handler of events returns to end the reading: the answer is whole.
var errStreamEnds = errors.New("ai: the answer is whole")

// readEvents reads a stream of server-sent events, the form every family of AI answers in, and
// gives handle the data of each. An event that the end of the stream cuts off is dropped, as the
// standard says. It returns FailTooLong past the bounds, and otherwise the error of handle or of
// the reading, or nil at the end of the stream. Lines end in LF or CRLF; the bare CR that the
// standard also allows is not used by any AI.
func readEvents(r io.Reader, handle func(data []byte) error) error {
	limited := &io.LimitedReader{R: r, N: maxStreamBytes}
	lines := bufio.NewScanner(limited)
	lines.Buffer(make([]byte, 0, 4096), maxLineBytes)
	var data []byte
	for lines.Scan() {
		line := lines.Bytes()
		if len(line) == 0 {
			if len(data) == 0 {
				continue
			}
			if err := handle(data); err != nil {
				return err
			}
			data = nil
			continue
		}
		value, isData := bytes.CutPrefix(line, []byte("data:"))
		if !isData {
			continue // a comment, or a field no AI gives a meaning
		}
		if len(data)+len(value) > maxLineBytes {
			return FailTooLong
		}
		if data != nil {
			data = append(data, '\n')
		}
		data = append(data, bytes.TrimPrefix(value, []byte(" "))...)
	}
	if limited.N <= 0 || errors.Is(lines.Err(), bufio.ErrTooLong) {
		return FailTooLong
	}
	return lines.Err()
}
