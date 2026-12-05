// SPDX-License-Identifier: Apache-2.0

package virusscan

import (
	"bufio"
	"fmt"
	"io"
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

// scanICAP sends file in a RESPMOD request with "Allow: 204": a server that leaves the file
// as it is answers 204 No Content, and any 200 means the server changed it, which a file that
// passed is never (spec 111, D4).
func (c *Client) scanICAP(conn io.ReadWriter, file io.Reader) (Verdict, error) {
	out := bufio.NewWriterSize(conn, icapChunk+16)
	head := fmt.Sprintf("RESPMOD %s ICAP/1.0\r\nHost: %s\r\nAllow: 204\r\nEncapsulated: req-hdr=0, res-hdr=%d, res-body=%d\r\n\r\n",
		c.service, c.address, len(icapRequestHead), len(icapRequestHead)+len(icapResponseHead))
	sendErr := sendICAP(out, head+icapRequestHead+icapResponseHead, file)
	code, header, err := readICAPAnswer(conn)
	if err != nil {
		if sendErr != nil {
			return Verdict{}, sendErr
		}
		return Verdict{}, err
	}
	switch code {
	case 204:
		if sendErr != nil {
			// The server answered before it had the whole file: it cannot have passed it.
			return Verdict{}, sendErr
		}
		return Verdict{Clean: true}, nil
	case 200:
		return Verdict{Finding: icapFinding(header)}, nil
	}
	return Verdict{}, fmt.Errorf("virusscan: the ICAP server answered %d", code)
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

// readICAPAnswer reads the status line and the ICAP headers. The body, if any, is left
// unread: a changed file is never kept.
func readICAPAnswer(r io.Reader) (int, textproto.MIMEHeader, error) {
	reader := textproto.NewReader(bufio.NewReader(r))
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

// icapFinding names what a server found, from the first header that names it.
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
	return unnamedFinding
}

// pingICAP asks for the options of the service, which every ICAP server answers.
func (c *Client) pingICAP(conn io.ReadWriter) error {
	if _, err := fmt.Fprintf(conn, "OPTIONS %s ICAP/1.0\r\nHost: %s\r\nEncapsulated: null-body=0\r\n\r\n", c.service, c.address); err != nil {
		return icapSendError(err)
	}
	code, _, err := readICAPAnswer(conn)
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("virusscan: the ICAP server answered %d to OPTIONS", code)
	}
	return nil
}
