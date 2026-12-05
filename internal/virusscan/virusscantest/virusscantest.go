// SPDX-License-Identifier: Apache-2.0

// Package virusscantest gives tests a stand-in for clamd that speaks its INSTREAM protocol,
// and the EICAR test file, built at run time so no file in the repository holds it (a virus
// scanner on a developer's machine would take such a file away).
package virusscantest

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
)

// EICAR is the standard test file that every virus scanner reports, and that harms nothing.
func EICAR() []byte {
	parts := []string{`X5O!P%@AP[4\PZX54(P^)7CC)7}$`, "EICAR-STANDARD-", "ANTIVIRUS-TEST-FILE!$H+H*"}
	return []byte(strings.Join(parts, ""))
}

// EICARFinding is what the stand-in, like ClamAV, calls EICAR.
const EICARFinding = "Eicar-Test-Signature"

// Clamd is a stand-in for clamd. It reports EICAR as found and every other file as clean,
// unless Answer is set.
type Clamd struct {
	// Address is clamd://host:port, for the configuration.
	Address string
	mu      sync.Mutex
	scanned [][]byte
	answer  func(file []byte) string
}

// NewClamd starts a stand-in that runs until the test ends.
func NewClamd(t testing.TB) *Clamd {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &Clamd{Address: "clamd://" + listener.Addr().String()}
	t.Cleanup(func() { _ = listener.Close() })
	go c.serve(listener)
	return c
}

// Answer makes the stand-in give answer(file) as its whole reply, such as "stream: OK" or
// "INSTREAM size limit exceeded. ERROR".
func (c *Clamd) Answer(answer func(file []byte) string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answer = answer
}

// Scanned is every file the stand-in was given, in order.
func (c *Clamd) Scanned() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][]byte{}, c.scanned...)
}

func (c *Clamd) serve(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go c.handle(conn)
	}
}

func (c *Clamd) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	command, err := r.ReadString(0)
	if err != nil {
		return
	}
	switch command {
	case "zPING\x00":
		_, _ = io.WriteString(conn, "PONG\x00")
	case "zINSTREAM\x00":
		file, ok := readStream(r)
		if !ok {
			return
		}
		_, _ = io.WriteString(conn, c.verdict(file)+"\x00")
	default:
		_, _ = io.WriteString(conn, "UNKNOWN COMMAND\x00")
	}
}

func (c *Clamd) verdict(file []byte) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scanned = append(c.scanned, file)
	if c.answer != nil {
		return c.answer(file)
	}
	if bytes.Contains(file, EICAR()) {
		return "stream: " + EICARFinding + " FOUND"
	}
	return "stream: OK"
}

// readStream reads the chunks of INSTREAM up to the chunk of length zero.
func readStream(r io.Reader) ([]byte, bool) {
	var file bytes.Buffer
	for {
		var size [4]byte
		if _, err := io.ReadFull(r, size[:]); err != nil {
			return nil, false
		}
		n := binary.BigEndian.Uint32(size[:])
		if n == 0 {
			return file.Bytes(), true
		}
		if _, err := io.CopyN(&file, r, int64(n)); err != nil {
			return nil, false
		}
	}
}

// Down is the address of a clamd that does not answer: nothing listens there.
func Down(t testing.TB) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return "clamd://" + address
}
