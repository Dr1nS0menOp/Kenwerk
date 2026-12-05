// SPDX-License-Identifier: Apache-2.0

package virusscan_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/virusscan"
	"github.com/kenwerk/kenwerk/internal/virusscan/virusscantest"
)

func scan(t *testing.T, address string, file []byte) (virusscan.Verdict, error) {
	t.Helper()
	c, err := virusscan.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Scan(ctx, bytes.NewReader(file))
}

func TestAnAddressThatIsNoScannerIsRefused(t *testing.T) {
	for _, address := range []string{"", "http://scanner:3310", "clamd://scanner", "clamd://scanner:3310/path",
		"clamd://", "clamd://user:secret@scanner:3310", "icap://scanner:1344", "icap://scanner:1344/", "icap://:1344/avscan",
		"icap://scanner/avscan?x=1", "clamd://scanner:3310#x", "%zz"} {
		if _, err := virusscan.Parse(address); err == nil {
			t.Errorf("%q was taken", address)
		}
	}
}

func TestAnAddressNamesItsProtocol(t *testing.T) {
	for address, protocol := range map[string]string{
		"clamd://clamav:3310":                 virusscan.ProtocolClamd,
		"clamd:///run/clamav/clamd.sock":      virusscan.ProtocolClamd,
		"icap://scanner/avscan":               virusscan.ProtocolICAP,
		"icap://scanner:11344/squidclamav/av": virusscan.ProtocolICAP,
	} {
		c, err := virusscan.Parse(address)
		if err != nil {
			t.Fatalf("%q: %v", address, err)
		}
		if c.Protocol() != protocol {
			t.Errorf("%q: %q", address, c.Protocol())
		}
	}
}

func TestClamdFindsEICAR(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	v, err := scan(t, clamd.Address, virusscantest.EICAR())
	if err != nil || v.Clean || v.Finding != virusscantest.EICARFinding {
		t.Fatalf("EICAR: %+v, %v", v, err)
	}
}

func TestClamdPassesAnotherFileWholeAndInOrder(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	// A file larger than a chunk arrives whole, in order.
	large := bytes.Repeat([]byte("kenwerk "), 40000)
	v, err := scan(t, clamd.Address, large)
	if err != nil || !v.Clean || v.Finding != "" {
		t.Fatalf("clean file: %+v, %v", v, err)
	}
	if got := clamd.Scanned(); len(got) != 1 || !bytes.Equal(got[0], large) {
		t.Fatalf("clamd got another file")
	}
	// An empty file is a file too.
	if v, err := scan(t, clamd.Address, nil); err != nil || !v.Clean {
		t.Fatalf("empty file: %+v, %v", v, err)
	}
}
func TestAClamdAnswerThatIsNoVerdictIsNeverClean(t *testing.T) {
	for _, answer := range []string{"INSTREAM size limit exceeded. ERROR", "stream: OK but", "OK", "stream:  FOUND",
		"stream: FOUND", "", "stream: ok", "Eicar FOUND", "COMMAND READ TIMED OUT"} {
		clamd := virusscantest.NewClamd(t)
		clamd.Answer(func([]byte) string { return answer })
		v, err := scan(t, clamd.Address, []byte("a file"))
		if err == nil || v.Clean {
			t.Errorf("%q: %+v, %v", answer, v, err)
		}
	}
}

func TestAFindingIsKeptPrintableAndShort(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	clamd.Answer(func([]byte) string { return "stream: Bad\x1b[31m" + strings.Repeat("x", 400) + " FOUND" })
	v, err := scan(t, clamd.Address, []byte("a file"))
	if err != nil || v.Clean {
		t.Fatalf("%+v, %v", v, err)
	}
	if strings.ContainsRune(v.Finding, '\x1b') || len([]rune(v.Finding)) != 200 {
		t.Fatalf("finding %q", v.Finding)
	}
}

func TestAScannerThatIsDownOrSilentGivesNoVerdict(t *testing.T) {
	if v, err := scan(t, virusscantest.Down(t), []byte("a file")); err == nil || v.Clean {
		t.Fatalf("down: %+v, %v", v, err)
	}
	// A scanner that takes the file and never answers is stopped by the deadline.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.Copy(io.Discard, conn)
	}()
	c, err := virusscan.Parse("clamd://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	started := time.Now()
	if v, err := c.Scan(ctx, strings.NewReader("a file")); err == nil || v.Clean {
		t.Fatalf("silent: %+v, %v", v, err)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatal("the deadline did not stop the scan")
	}
}

func TestClamdAnswersAPing(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	c, err := virusscan.Parse(clamd.Address)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	down, err := virusscan.Parse(virusscantest.Down(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := down.Ping(context.Background()); err == nil {
		t.Fatal("a scanner that is down answered")
	}
}

// icapServer is a stand-in ICAP server: it checks the request as RFC 3507 asks, reads the
// file from the chunked body, and answers with what answer gives.
type icapServer struct {
	address string
	files   chan []byte
}

func newICAPServer(t *testing.T, answer func(method string, file []byte) string) *icapServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	s := &icapServer{address: listener.Addr().String(), files: make(chan []byte, 10)}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go s.handle(t, conn, answer)
		}
	}()
	return s
}

func (s *icapServer) handle(t *testing.T, conn net.Conn, answer func(string, []byte) string) {
	defer func() { _ = conn.Close() }()
	r := textproto.NewReader(bufio.NewReader(conn))
	line, err := r.ReadLine()
	if err != nil {
		return
	}
	header, err := r.ReadMIMEHeader()
	if err != nil {
		return
	}
	method, rest, _ := strings.Cut(line, " ")
	want := "icap://" + s.address + "/avscan ICAP/1.0"
	if rest != want || header.Get("Host") != s.address {
		t.Errorf("request line %q, host %q", line, header.Get("Host"))
	}
	var file []byte
	if method == "RESPMOD" {
		file = s.readRespmod(t, r, header)
		s.files <- file
	}
	_, _ = io.WriteString(conn, answer(method, file))
}

func (s *icapServer) readRespmod(t *testing.T, r *textproto.Reader, header textproto.MIMEHeader) []byte {
	if header.Get("Allow") != "204" {
		t.Errorf("Allow: %q", header.Get("Allow"))
	}
	var reqEnd, resEnd int
	if _, err := fmt.Sscanf(header.Get("Encapsulated"), "req-hdr=0, res-hdr=%d, res-body=%d", &reqEnd, &resEnd); err != nil {
		t.Errorf("Encapsulated: %q", header.Get("Encapsulated"))
		return nil
	}
	heads := make([]byte, resEnd)
	if _, err := io.ReadFull(r.R, heads); err != nil {
		t.Error(err)
		return nil
	}
	if !strings.HasPrefix(string(heads[:reqEnd]), "GET ") || !strings.HasPrefix(string(heads[reqEnd:]), "HTTP/1.1 200") {
		t.Errorf("heads %q", heads)
	}
	file, err := io.ReadAll(httpChunked(r.R))
	if err != nil {
		t.Error(err)
	}
	return file
}

// httpChunked reads a chunked body to its last chunk.
func httpChunked(r *bufio.Reader) io.Reader {
	var out bytes.Buffer
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return &out
		}
		var n int
		if _, err := fmt.Sscanf(strings.TrimSpace(line), "%x", &n); err != nil || n == 0 {
			_, _ = r.ReadString('\n')
			return &out
		}
		if _, err := io.CopyN(&out, r, int64(n)); err != nil {
			return &out
		}
		_, _ = r.ReadString('\n')
	}
}

const icapNoContent = "ICAP/1.0 204 No Content\r\nISTag: \"1\"\r\n\r\n"

func TestICAPPassesAFileTheServerLeavesAsItIs(t *testing.T) {
	server := newICAPServer(t, func(string, []byte) string { return icapNoContent })
	file := bytes.Repeat([]byte("kenwerk "), 20000)
	v, err := scan(t, "icap://"+server.address+"/avscan", file)
	if err != nil || !v.Clean {
		t.Fatalf("%+v, %v", v, err)
	}
	if got := <-server.files; !bytes.Equal(got, file) {
		t.Fatalf("the server got %d bytes, not the file", len(got))
	}
}

func TestICAPRejectsAFileTheServerChanged(t *testing.T) {
	cases := map[string]string{
		"X-Infection-Found: Type=0; Resolution=2; Threat=Eicar-Test-Signature;\r\n": "Eicar-Test-Signature",
		"X-Virus-ID: Win.Test.EICAR_HDB-1\r\n":                                      "Win.Test.EICAR_HDB-1",
		"":                                                                          "The scanner changed the file without naming a finding.",
	}
	for extra, finding := range cases {
		server := newICAPServer(t, func(string, []byte) string {
			return "ICAP/1.0 200 OK\r\nISTag: \"1\"\r\n" + extra + "Encapsulated: res-hdr=0, null-body=19\r\n\r\nHTTP/1.1 403 No\r\n\r\n"
		})
		v, err := scan(t, "icap://"+server.address+"/avscan", virusscantest.EICAR())
		if err != nil || v.Clean || v.Finding != finding {
			t.Errorf("%q: %+v, %v", extra, v, err)
		}
	}
}

// echoingICAPServer answers every RESPMOD with 200 and sends the file back while it still reads
// it, as servers do that never answer 204. head is the ICAP headers and the HTTP head it sends
// back; change may alter each chunk on its way back, and is called with nil after the last.
func newEchoingICAPServer(t *testing.T, extra, httpHead string, change func(chunk []byte) []byte) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go echoRespmod(conn, extra, httpHead, change)
		}
	}()
	return "icap://" + listener.Addr().String() + "/avscan"
}

func echoRespmod(conn net.Conn, extra, httpHead string, change func([]byte) []byte) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	if !skipRespmodHead(r) {
		return
	}
	out := bufio.NewWriter(conn)
	_, _ = fmt.Fprintf(out, "ICAP/1.0 200 OK\r\nISTag: \"1\"\r\n%sEncapsulated: res-hdr=0, res-body=%d\r\n\r\n%s", extra, len(httpHead), httpHead)
	for {
		chunk, ok := readChunk(r)
		if !ok {
			return
		}
		if chunk == nil {
			break
		}
		if back := change(chunk); len(back) > 0 {
			_, _ = fmt.Fprintf(out, "%x;ieof-not\r\n%s\r\n", len(back), back)
		}
		if out.Flush() != nil {
			return
		}
	}
	if last := change(nil); len(last) > 0 {
		_, _ = fmt.Fprintf(out, "%x\r\n%s\r\n", len(last), last)
	}
	_, _ = out.WriteString("0\r\n\r\n")
	_ = out.Flush()
}

// skipRespmodHead reads the ICAP head of a RESPMOD and the encapsulated heads, up to the body.
func skipRespmodHead(r *bufio.Reader) bool {
	tp := textproto.NewReader(r)
	if _, err := tp.ReadLine(); err != nil {
		return false
	}
	header, err := tp.ReadMIMEHeader()
	if err != nil {
		return false
	}
	var reqEnd, resEnd int
	if _, err := fmt.Sscanf(header.Get("Encapsulated"), "req-hdr=0, res-hdr=%d, res-body=%d", &reqEnd, &resEnd); err != nil {
		return false
	}
	_, err = io.CopyN(io.Discard, r, int64(resEnd))
	return err == nil
}

// readChunk reads one chunk of a chunked body: its bytes, nil after the last, or false when the
// body is broken.
func readChunk(r *bufio.Reader) ([]byte, bool) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, false
	}
	var n int
	if _, err := fmt.Sscanf(strings.TrimSpace(line), "%x", &n); err != nil {
		return nil, false
	}
	if n == 0 {
		return nil, true
	}
	chunk := make([]byte, n)
	if _, err := io.ReadFull(r, chunk); err != nil {
		return nil, false
	}
	_, _ = r.ReadString('\n')
	return chunk, true
}
func unchanged(chunk []byte) []byte { return chunk }

// several is a file of several MiB, more than the buffers of a connection hold.
var several = bytes.Repeat([]byte("kenwerk scans "), 600000)

func TestICAPPassesAFileTheServerSendsBackUnchanged(t *testing.T) {
	address := newEchoingICAPServer(t, "", "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n", unchanged)
	for _, file := range [][]byte{several, []byte("a small file"), nil} {
		if v, err := scan(t, address, file); err != nil || !v.Clean {
			t.Errorf("%d bytes: %+v, %v", len(file), v, err)
		}
	}
}

func TestICAPRejectsAFileTheServerSendsBackChanged(t *testing.T) {
	okHead := "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n"
	first := true
	cases := map[string]struct {
		extra, head string
		change      func([]byte) []byte
		finding     string
	}{
		"one byte changed": {"", okHead, func(c []byte) []byte {
			if c == nil || !first {
				return c
			}
			first = false
			changed := bytes.Clone(c)
			changed[0] ^= 1
			return changed
		}, "The scanner changed the file without naming a finding."},
		"a byte added":      {"", okHead, func(c []byte) []byte { return append(c, '!') }, "The scanner changed the file without naming a finding."},
		"the end cut off":   {"", okHead, func(c []byte) []byte { return c[:len(c)/2] }, "The scanner changed the file without naming a finding."},
		"another status":    {"", "HTTP/1.1 403 Forbidden\r\nTransfer-Encoding: chunked\r\n\r\n", unchanged, "The scanner changed the file without naming a finding."},
		"a finding, as was": {"X-Infection-Found: Type=0; Resolution=0; Threat=Eicar-Test-Signature;\r\n", okHead, unchanged, "Eicar-Test-Signature"},
		"a violation":       {"X-Violations-Found: 1\r\n", okHead, unchanged, "1"},
	}
	for name, c := range cases {
		first = true
		v, err := scan(t, newEchoingICAPServer(t, c.extra, c.head, c.change), several)
		if err != nil || v.Clean || v.Finding != c.finding {
			t.Errorf("%s: %+v, %v", name, v, err)
		}
	}
}

// A server that says 204 before it read the whole file cannot have passed it.
func TestAnICAPPassBeforeTheWholeFileIsNoVerdict(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		_, _ = bufio.NewReader(conn).ReadString('\n')
		_, _ = io.WriteString(conn, icapNoContent)
		_ = conn.Close()
	}()
	if v, err := scan(t, "icap://"+listener.Addr().String()+"/avscan", several); err == nil || v.Clean {
		t.Fatalf("%+v, %v", v, err)
	}
}

func TestAnICAPFindingCountsWhateverTheStatus(t *testing.T) {
	server := newICAPServer(t, func(string, []byte) string {
		return "ICAP/1.0 204 No Content\r\nISTag: \"1\"\r\nX-Virus-ID: Win.Test.EICAR_HDB-1\r\n\r\n"
	})
	v, err := scan(t, "icap://"+server.address+"/avscan", virusscantest.EICAR())
	if err != nil || v.Clean || v.Finding != "Win.Test.EICAR_HDB-1" {
		t.Fatalf("%+v, %v", v, err)
	}
}

func TestClamdsOwnLimitsMeanTooLargeToScan(t *testing.T) {
	for _, answer := range []string{"INSTREAM size limit exceeded. ERROR", "stream: Heuristics.Limits.Exceeded.MaxFileSize FOUND",
		"stream: Heuristics.Limits.Exceeded.MaxScanSize FOUND"} {
		clamd := virusscantest.NewClamd(t)
		clamd.Answer(func([]byte) string { return answer })
		v, err := scan(t, clamd.Address, []byte("a file"))
		if !errors.Is(err, virusscan.ErrTooLarge) || v.Clean {
			t.Errorf("%q: %+v, %v", answer, v, err)
		}
	}
}

func TestAnICAPAnswerThatIsNoVerdictIsNeverClean(t *testing.T) {
	for _, answer := range []string{"ICAP/1.0 500 Server Error\r\n\r\n", "ICAP/1.0 404 Service Not Found\r\n\r\n",
		"HTTP/1.1 204 No Content\r\n\r\n", "ICAP/1.0 2O4 No\r\n\r\n", "", "ICAP/1.0 100 Continue\r\n\r\n",
		"ICAP/1.0 200 OK\r\nEncapsulated: res-hdr=0, res-body=x\r\n\r\n", "ICAP/1.0 200 OK\r\n\r\n",
		"ICAP/1.0 200 OK\r\nEncapsulated: res-hdr=0, res-body=5\r\n\r\nHTTP/"} {
		server := newICAPServer(t, func(string, []byte) string { return answer })
		v, err := scan(t, "icap://"+server.address+"/avscan", []byte("a file"))
		if err == nil || v.Clean {
			t.Errorf("%q: %+v, %v", answer, v, err)
		}
	}
}

func TestICAPAnswersAPingWithItsOptions(t *testing.T) {
	server := newICAPServer(t, func(method string, _ []byte) string {
		if method != "OPTIONS" {
			return "ICAP/1.0 400 Bad Request\r\n\r\n"
		}
		return "ICAP/1.0 200 OK\r\nMethods: RESPMOD\r\nISTag: \"1\"\r\nEncapsulated: null-body=0\r\n\r\n"
	})
	c, err := virusscan.Parse("icap://" + server.address + "/avscan")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	refusing := newICAPServer(t, func(string, []byte) string { return "ICAP/1.0 404 Service Not Found\r\n\r\n" })
	c, err = virusscan.Parse("icap://" + refusing.address + "/avscan")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Ping(context.Background()); err == nil {
		t.Fatal("a service that is not found answered")
	}
}

func TestAnUnclearAnswerIsMarkedAsSuch(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	clamd.Answer(func([]byte) string { return "something else" })
	_, err := scan(t, clamd.Address, []byte("a file"))
	if !errors.Is(err, virusscan.ErrUnclear) {
		t.Fatalf("%v", err)
	}
}
