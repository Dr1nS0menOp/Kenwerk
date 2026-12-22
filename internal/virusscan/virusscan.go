// SPDX-License-Identifier: Apache-2.0

// Package virusscan asks a virus scanner that runs as a separate program whether a file is
// clean (spec 111, FIL-021, SEC-333). It speaks two standard protocols itself: the INSTREAM
// command of clamd, the daemon of ClamAV, and ICAP (RFC 3507), which most commercial
// scanners offer. Both are small, and no widely used Go client of either is maintained
// (spec 111, D2), so the standard library carries them.
//
// A scanner is hostile ground like any helper (ARC-078): an answer that is not exactly one
// this package knows is never read as clean.
package virusscan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// The protocols a Client speaks.
const (
	ProtocolClamd = "clamd"
	ProtocolICAP  = "icap"
)

// defaultICAPPort is the port RFC 3507 gives ICAP.
const defaultICAPPort = "1344"

// maxFindingRunes bounds the name of a finding that is kept and shown to administrators.
const maxFindingRunes = 200

// ErrUnclear means the scanner answered in a way this package does not know. The file is
// then not clean: it waits and is tried again (spec 111, D7).
var ErrUnclear = errors.New("virusscan: the scanner gave an answer that is not understood")

// Verdict is what a scanner said about one file. A file is clean only when Clean is true;
// otherwise Finding names what the scanner found, in the scanner's words.
type Verdict struct {
	Clean   bool
	Finding string
}

// Client reaches one scanner. Its zero value is not usable: make one with Parse.
type Client struct {
	protocol string
	// network and address are what net.Dial takes: "tcp" and a host with a port, or "unix"
	// and the path of a socket (clamd only).
	network, address string
	// service is the ICAP service URI, such as icap://scanner:1344/avscan.
	service string
}

// Parse reads the address of a scanner: clamd://host:3310, clamd:///path/of/clamd.sock or
// icap://host[:1344]/service. Nothing is contacted.
func Parse(raw string) (*Client, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("virusscan: the address is not a URL: %w", err)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("virusscan: the address may hold no user, query or fragment")
	}
	switch u.Scheme {
	case ProtocolClamd:
		return parseClamd(u)
	case ProtocolICAP:
		return parseICAP(u)
	}
	return nil, errors.New("virusscan: the address must start with clamd:// or icap://")
}

func parseClamd(u *url.URL) (*Client, error) {
	if u.Host == "" {
		if u.Path == "" || u.Path == "/" {
			return nil, errors.New("virusscan: clamd needs a host and port, or the path of its socket")
		}
		return &Client{protocol: ProtocolClamd, network: "unix", address: u.Path}, nil
	}
	if u.Port() == "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("virusscan: clamd over TCP needs a port and no path, such as clamd://clamav:3310")
	}
	return &Client{protocol: ProtocolClamd, network: "tcp", address: u.Host}, nil
}

func parseICAP(u *url.URL) (*Client, error) {
	if u.Hostname() == "" || strings.Trim(u.Path, "/") == "" {
		return nil, errors.New("virusscan: ICAP needs a host and a service, such as icap://scanner:1344/avscan")
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), defaultICAPPort)
	}
	service := (&url.URL{Scheme: ProtocolICAP, Host: host, Path: u.Path}).String()
	return &Client{protocol: ProtocolICAP, network: "tcp", address: host, service: service}, nil
}

// Protocol names the protocol of the client, for the administration: clamd or icap. It never
// says where the scanner runs (ARC-071).
func (c *Client) Protocol() string { return c.protocol }

// Scan sends a file to the scanner and reads its verdict. ctx bounds the whole exchange.
// An error means the scanner gave no verdict: the scanner was down, slow, refused the file or
// answered something unclear.
func (c *Client) Scan(ctx context.Context, file io.Reader) (Verdict, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return Verdict{}, err
	}
	defer func() { _ = conn.Close() }()
	if c.protocol == ProtocolICAP {
		return c.scanICAP(conn, file)
	}
	return scanClamd(conn, file)
}

// Ping asks the scanner whether it answers, for the check of helpers (ARC-072).
func (c *Client) Ping(ctx context.Context) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if c.protocol == ProtocolICAP {
		return c.pingICAP(conn)
	}
	return pingClamd(conn)
}

// dial connects, and makes every read and write of the connection end at ctx's deadline.
func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, c.network, c.address)
	if err != nil {
		return nil, fmt.Errorf("virusscan: connect: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("virusscan: deadline: %w", err)
		}
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	return &stoppedConn{Conn: conn, stop: stop}, nil
}

// stoppedConn ends the watch on the context when the connection closes.
type stoppedConn struct {
	net.Conn
	stop func() bool
}

func (s *stoppedConn) Close() error {
	s.stop()
	return s.Conn.Close()
}

// cleanFinding keeps the name of a finding to printable text of a bounded length, because it
// comes from another program and is shown in the administration.
func cleanFinding(name string) string {
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if runes := []rune(name); len(runes) > maxFindingRunes {
		name = string(runes[:maxFindingRunes])
	}
	return name
}

// eachChunk reads file in pieces of at most size bytes and hands each to send, until the end of
// the file or the first error. Only io.EOF itself is the end: a file that breaks off any other way was
// not read whole, so no verdict may rest on what was sent.
func eachChunk(file io.Reader, size int, send func(chunk []byte) error) error {
	buf := make([]byte, size)
	for {
		n, readErr := file.Read(buf)
		if n > 0 {
			if err := send(buf[:n]); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("virusscan: read the file: %w", readErr)
		}
	}
}
