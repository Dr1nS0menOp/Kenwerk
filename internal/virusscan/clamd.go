// SPDX-License-Identifier: Apache-2.0

package virusscan

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

// clamd's commands with the z prefix end in a NUL byte, and so does every answer.
const (
	clamdInstream = "zINSTREAM\x00"
	clamdPing     = "zPING\x00"
	clamdPong     = "PONG"
)

// clamdChunk is how much of a file goes in one chunk of INSTREAM. clamd takes chunks of any
// size up to StreamMaxLength; a small one keeps memory flat.
const clamdChunk = 64 << 10

// maxClamdAnswer bounds an answer: a verdict is one short line.
const maxClamdAnswer = 4 << 10

// The exact answers to INSTREAM: "stream: OK" or "stream: <name> FOUND". Anything else,
// such as "INSTREAM size limit exceeded. ERROR", is no verdict.
const (
	clamdStream = "stream: "
	clamdOK     = "stream: OK"
	clamdFound  = " FOUND"
)

// scanClamd sends file with INSTREAM: the command, then chunks that each start with their
// length in four bytes, big-endian, then a chunk of length zero.
func scanClamd(conn io.ReadWriter, file io.Reader) (Verdict, error) {
	if err := sendClamdStream(conn, file); err != nil {
		// clamd closes the connection when a file passes StreamMaxLength, and says why
		// first; that reason is the better error.
		if answer, readErr := readClamdAnswer(conn); readErr == nil && answer != "" {
			return Verdict{}, fmt.Errorf("virusscan: clamd stopped the file: %w", clamdError(answer))
		}
		return Verdict{}, err
	}
	answer, err := readClamdAnswer(conn)
	if err != nil {
		return Verdict{}, err
	}
	return clamdVerdict(answer)
}

// sendClamdStream writes the command, the chunks and the end. A bufio.Writer keeps its first
// error and returns it from every later call, so checking the last write of each chunk, and
// Flush, sees any error of the writes before.
func sendClamdStream(w io.Writer, file io.Reader) error {
	out := bufio.NewWriterSize(w, clamdChunk+4)
	_, _ = out.WriteString(clamdInstream) // its error returns from the next write (see above)
	var size [4]byte
	err := eachChunk(file, clamdChunk, func(chunk []byte) error {
		binary.BigEndian.PutUint32(size[:], uint32(len(chunk))) //nolint:gosec // G115: a chunk is at most clamdChunk
		_, _ = out.Write(size[:])                               // its error returns from the next write
		_, err := out.Write(chunk)
		return clamdSendError(err)
	})
	if err != nil {
		return err
	}
	_, _ = out.Write([]byte{0, 0, 0, 0}) // its error returns from Flush
	return clamdSendError(out.Flush())
}

// clamdSendError gives an error of sending context, and keeps nil as nil.
func clamdSendError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("virusscan: send to clamd: %w", err)
}

// readClamdAnswer reads one answer up to its NUL byte, or to the end of the connection.
func readClamdAnswer(r io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxClamdAnswer+1))
	if len(raw) > maxClamdAnswer {
		return "", fmt.Errorf("virusscan: clamd answered at length: %w", ErrUnclear)
	}
	if end := bytes.IndexByte(raw, 0); end >= 0 {
		return strings.TrimSpace(string(raw[:end])), nil
	}
	if err != nil {
		return "", fmt.Errorf("virusscan: read from clamd: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}

// clamdVerdict reads an answer to INSTREAM.
func clamdVerdict(answer string) (Verdict, error) {
	if answer == clamdOK {
		return Verdict{Clean: true}, nil
	}
	if name, found := strings.CutSuffix(answer, clamdFound); found && strings.HasPrefix(name, clamdStream) {
		finding := cleanFinding(strings.TrimPrefix(name, clamdStream))
		if finding == "" {
			return Verdict{}, fmt.Errorf("virusscan: clamd found something without a name: %w", ErrUnclear)
		}
		if strings.HasPrefix(finding, clamdLimitsFinding) {
			// clamd left part of the file unread: that is no finding, and no pass either.
			return Verdict{}, fmt.Errorf("virusscan: clamd reached a limit (%s): %w", finding, ErrTooLarge)
		}
		return Verdict{Finding: finding}, nil
	}
	return Verdict{}, clamdError(answer)
}

// clamd's answers when a file is past its limits: AlertExceedsMax names the limit in a finding
// of its own, and StreamMaxLength ends the stream with an error.
const (
	clamdLimitsFinding = "Heuristics.Limits.Exceeded"
	clamdStreamTooLong = "INSTREAM size limit exceeded"
)

// clamdError turns an answer that is no verdict into an error. clamd's own words stay out of
// it beyond a short, printable prefix: they reach the log, never a person.
func clamdError(answer string) error {
	if strings.HasPrefix(answer, clamdStreamTooLong) {
		return fmt.Errorf("virusscan: clamd stopped the stream at its limit: %w", ErrTooLarge)
	}
	if strings.HasSuffix(answer, " ERROR") {
		return fmt.Errorf("virusscan: clamd gave no verdict (%s)", cleanFinding(answer))
	}
	return fmt.Errorf("virusscan: clamd answered %q: %w", cleanFinding(answer), ErrUnclear)
}

func pingClamd(conn io.ReadWriter) error {
	if _, err := io.WriteString(conn, clamdPing); err != nil {
		return clamdSendError(err)
	}
	answer, err := readClamdAnswer(conn)
	if err != nil {
		return err
	}
	if answer != clamdPong {
		return fmt.Errorf("virusscan: clamd answered %q to PING: %w", cleanFinding(answer), ErrUnclear)
	}
	return nil
}
