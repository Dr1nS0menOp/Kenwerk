// SPDX-License-Identifier: Apache-2.0

package virusscan

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http/httputil"
	"net/textproto"
	"strconv"
	"strings"
)

// The file travels as the body of an HTTP response that the scanner may change (RESPMOD,
// RFC 3507 section 4.9), because a scanner of downloads is what most ICAP servers are.
// The request and response heads around it are fixed and say nothing about the file.
const (
	icapRequestHead  = "GET /file HTTP/1.1\r\nHost: kenwerk\r\n\r\n"
	icapResponseHead = "HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\nTransfer-Encoding: chunked\r\n\r\n"
)

// icapChunk is how much of a file goes in one chunk of the body.
const icapChunk = 64 << 10

// The headers in which ICAP servers name a finding. None is a standard; these three are the
// ones in common use (draft-stecher-icap-subid-00 and the servers that follow it).
var icapFindingHeaders = []string{"X-Infection-Found", "X-Virus-Id", "X-Violations-Found"}

// unnamedFinding is the finding of a server that changed the file without saying why.
const unnamedFinding = "The scanner changed the file without naming a finding."

// scanICAP sends file in a RESPMOD request with "Allow: 204", and reads the answer while it
// still sends, because a server may send the file back as it reads it (RFC 3507 section 4.9).
// The rule (spec 111, D19):
//   - a header that names a finding rejects the file, whatever the status;
//   - 204 No Content passes it, once the server took all of it;
//   - 200 passes it only when it carries back status 200 and exactly the bytes that were sent,
//     as many servers do with a clean file; any other 200 means the server changed or blocked
//     the file, which rejects it;
//   - every other answer is no verdict.
func (c *Client) scanICAP(conn net.Conn, file io.Reader) (Verdict, error) {
	head := fmt.Sprintf("RESPMOD %s ICAP/1.0\r\nHost: %s\r\nAllow: 204\r\nEncapsulated: req-hdr=0, res-hdr=%d, res-body=%d\r\n\r\n",
		c.service, c.address, len(icapRequestHead), len(icapRequestHead)+len(icapResponseHead))
	sent := newDigest()
	send := startSend(func() error {
		return sendICAP(bufio.NewWriterSize(conn, icapChunk+16), head+icapRequestHead+icapResponseHead, io.TeeReader(file, sent))
	})
	// Closing the connection ends a send the server stopped reading, so none outlives the scan.
	defer send.stop(conn)
	answer := bufio.NewReader(conn)
	code, header, err := readICAPAnswer(answer)
	if err != nil {
		return Verdict{}, err
	}
	if finding := icapFinding(header); finding != "" {
		return Verdict{Finding: finding}, nil
	}
	switch code {
	case 204:
		// The server may answer before it had the whole file: then it cannot have passed it.
		if err := send.wait(); err != nil {
			return Verdict{}, err
		}
		return Verdict{Clean: true}, nil
	case 200:
		return compareEcho(answer, header, send, sent)
	}
	return Verdict{}, fmt.Errorf("virusscan: the ICAP server answered %d", code)
}

// compareEcho reads what a 200 carries back and passes the file only when that is the file.
func compareEcho(answer *bufio.Reader, header textproto.MIMEHeader, send *pendingSend, sent *digest) (Verdict, error) {
	back, err := readEcho(answer, header)
	if err != nil {
		return Verdict{}, err
	}
	if !back.statusOK {
		return Verdict{Finding: unnamedFinding}, nil
	}
	// What was sent is known only once the send is over.
	if err := send.wait(); err != nil {
		return Verdict{}, err
	}
	if !back.body.same(sent) {
		return Verdict{Finding: unnamedFinding}, nil
	}
	return Verdict{Clean: true}, nil
}

// pendingSend is a send that runs beside the reading of the answer.
type pendingSend struct {
	done chan struct{}
	err  error
}

func startSend(send func() error) *pendingSend {
	p := &pendingSend{done: make(chan struct{})}
	go func() {
		defer close(p.done)
		p.err = send()
	}()
	return p
}

// wait is the result of the send, once it is over.
func (p *pendingSend) wait() error {
	<-p.done
	return p.err
}

func (p *pendingSend) stop(conn net.Conn) {
	_ = conn.Close() // the connection is done with; Scan closes it again
	<-p.done
}

// digest counts and hashes the bytes written to it.
type digest struct {
	hash hash.Hash
	size int64
}

func newDigest() *digest { return &digest{hash: sha256.New()} }

func (d *digest) Write(p []byte) (int, error) {
	d.size += int64(len(p))
	return d.hash.Write(p)
}

func (d *digest) same(other *digest) bool {
	return d.size == other.size && bytes.Equal(d.hash.Sum(nil), other.hash.Sum(nil))
}

// echo is what a 200 answer to RESPMOD carries back: whether its HTTP status is 200, and the
// length and hash of its body.
type echo struct {
	statusOK bool
	body     *digest
}

// maxICAPHeads bounds the encapsulated heads of an answer.
const maxICAPHeads = 64 << 10

// readEcho reads the encapsulated parts of a 200 answer (RFC 3507 section 4.4.1). Without a
// response head and body, the server sent no file back, which is a change.
func readEcho(r *bufio.Reader, header textproto.MIMEHeader) (echo, error) {
	parts, err := encapsulated(header.Get("Encapsulated"))
	if err != nil {
		return echo{}, err
	}
	last := parts[len(parts)-1]
	if last.offset > maxICAPHeads {
		return echo{}, fmt.Errorf("virusscan: the ICAP heads are too long: %w", ErrUnclear)
	}
	heads := make([]byte, last.offset)
	if _, err := io.ReadFull(r, heads); err != nil {
		return echo{}, fmt.Errorf("virusscan: read the ICAP heads: %w", err)
	}
	status, found, err := responseStatus(parts, heads)
	if err != nil || !found || last.name != "res-body" || status != 200 {
		return echo{}, err
	}
	body := newDigest()
	if _, err := io.Copy(body, httputil.NewChunkedReader(r)); err != nil {
		return echo{}, fmt.Errorf("virusscan: read the body the ICAP server sent back: %v: %w", err, ErrUnclear)
	}
	return echo{statusOK: true, body: body}, nil
}

// encapsulatedPart is one entry of the Encapsulated header: a name and where it starts.
type encapsulatedPart struct {
	name   string
	offset int
}

// encapsulated reads the Encapsulated header: entries such as res-hdr=0, res-body=58, in
// rising order, the last one a body or null-body.
func encapsulated(value string) ([]encapsulatedPart, error) {
	var parts []encapsulatedPart
	for _, entry := range strings.Split(value, ",") {
		name, offsetText, ok := strings.Cut(strings.TrimSpace(entry), "=")
		offset, err := strconv.Atoi(offsetText)
		if !ok || err != nil || offset < 0 || (len(parts) > 0 && offset < parts[len(parts)-1].offset) {
			return nil, fmt.Errorf("virusscan: the ICAP server sent Encapsulated %q: %w", cleanFinding(value), ErrUnclear)
		}
		parts = append(parts, encapsulatedPart{name: name, offset: offset})
	}
	if last := parts[len(parts)-1].name; last != "res-body" && last != "null-body" && last != "req-body" {
		return nil, fmt.Errorf("virusscan: the ICAP server sent Encapsulated %q: %w", cleanFinding(value), ErrUnclear)
	}
	return parts, nil
}

// responseStatus is the status of the HTTP response head among the encapsulated heads, and
// whether there is one.
func responseStatus(parts []encapsulatedPart, heads []byte) (int, bool, error) {
	for i, part := range parts[:len(parts)-1] {
		if part.name != "res-hdr" {
			continue
		}
		line, _, _ := strings.Cut(string(heads[part.offset:parts[i+1].offset]), "\r\n")
		version, rest, _ := strings.Cut(line, " ")
		codeText, _, _ := strings.Cut(rest, " ")
		code, err := strconv.Atoi(codeText)
		if !strings.HasPrefix(version, "HTTP/1.") || err != nil || code < 100 || code > 599 {
			return 0, false, fmt.Errorf("virusscan: the ICAP server sent back the status %q: %w", cleanFinding(line), ErrUnclear)
		}
		return code, true, nil
	}
	return 0, false, nil
}

// sendICAP writes the head, then the file as chunks, then the last chunk. out keeps its first
// error and returns it from every later call, so the last write of each chunk, and Flush, see
// any error of the writes before.
func sendICAP(out *bufio.Writer, head string, file io.Reader) error {
	_, _ = out.WriteString(head) // its error returns from the next write (see above)
	err := eachChunk(file, icapChunk, func(chunk []byte) error {
		_, _ = fmt.Fprintf(out, "%x\r\n", len(chunk)) // its error returns from the next write
		_, _ = out.Write(chunk)                       // and so does this one's
		_, err := out.WriteString("\r\n")
		return icapSendError(err)
	})
	if err != nil {
		return err
	}
	_, _ = out.WriteString("0\r\n\r\n") // its error returns from Flush
	return icapSendError(out.Flush())
}

// icapSendError gives an error of sending context, and keeps nil as nil.
func icapSendError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("virusscan: send to the ICAP server: %w", err)
}

// readICAPAnswer reads the status line and the ICAP headers, and leaves what follows in r.
func readICAPAnswer(r *bufio.Reader) (int, textproto.MIMEHeader, error) {
	reader := textproto.NewReader(r)
	line, err := reader.ReadLine()
	if err != nil {
		return 0, nil, fmt.Errorf("virusscan: read from the ICAP server: %w", err)
	}
	version, rest, _ := strings.Cut(line, " ")
	codeText, _, _ := strings.Cut(rest, " ")
	code, err := strconv.Atoi(codeText)
	if version != "ICAP/1.0" || err != nil || code < 100 || code > 599 {
		return 0, nil, fmt.Errorf("virusscan: the ICAP server answered %q: %w", cleanFinding(line), ErrUnclear)
	}
	header, err := reader.ReadMIMEHeader()
	if err != nil {
		return 0, nil, fmt.Errorf("virusscan: read from the ICAP server: %w", err)
	}
	return code, header, nil
}

// icapFinding names what a server found, from the first header that names it, or is empty.
func icapFinding(header textproto.MIMEHeader) string {
	for _, name := range icapFindingHeaders {
		value := header.Get(name)
		if value == "" {
			continue
		}
		// X-Infection-Found: Type=0; Resolution=2; Threat=<name>;
		for _, part := range strings.Split(value, ";") {
			if threat, ok := strings.CutPrefix(strings.TrimSpace(part), "Threat="); ok && strings.TrimSpace(threat) != "" {
				return cleanFinding(threat)
			}
		}
		if finding := cleanFinding(value); finding != "" {
			return finding
		}
	}
	return ""
}

// pingICAP asks for the options of the service, which every ICAP server answers.
func (c *Client) pingICAP(conn io.ReadWriter) error {
	if _, err := fmt.Fprintf(conn, "OPTIONS %s ICAP/1.0\r\nHost: %s\r\nEncapsulated: null-body=0\r\n\r\n", c.service, c.address); err != nil {
		return icapSendError(err)
	}
	code, _, err := readICAPAnswer(bufio.NewReader(conn))
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("virusscan: the ICAP server answered %d to OPTIONS", code)
	}
	return nil
}
