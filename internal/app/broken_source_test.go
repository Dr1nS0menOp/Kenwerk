// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// cutBodies are the two ways a request says where its body ends, each with a body that stops before it.
var cutBodies = map[string]func(part string) string{
	"declared length": func(part string) string {
		return "Content-Length: " + strconv.Itoa(len(part)+100_000) + "\r\n\r\n" + part
	},
	"chunks": func(part string) string {
		return "Transfer-Encoding: chunked\r\n\r\n" + strconv.FormatInt(int64(len(part)), 16) + "\r\n" + part + "\r\n"
	},
}

// sendCut sends a request whose body stops before its end, and closes its side of the connection. body
// is the last header with the bytes that do arrive. It returns the status of the answer.
func (u *user) sendCut(method, path, body string) int {
	u.e.t.Helper()
	server, err := url.Parse(u.e.srv.URL)
	if err != nil {
		u.e.t.Fatal(err)
	}
	conn, err := net.Dial("tcp", server.Host)
	if err != nil {
		u.e.t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	cookies := []string{}
	for _, c := range u.c.Jar.Cookies(server) {
		cookies = append(cookies, c.Name+"="+c.Value)
	}
	head := method + " " + path + " HTTP/1.1\r\nHost: " + server.Host + "\r\nCookie: " + strings.Join(cookies, "; ") +
		"\r\nContent-Type: application/octet-stream\r\n"
	if _, err := io.WriteString(conn, head+body); err != nil {
		u.e.t.Fatal(err)
	}
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		u.e.t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		u.e.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// An upload whose sender stops before its end leaves no file, no import, no logo and
// no font, and nothing in the store. A file and an import answer as a request the browser gave up on,
// which is no fault of the server.
func TestAnUploadThatStopsEarlyKeepsNothing(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	space, _ := admin.space("CUT")
	page := admin.page(space, nil, "P", "x")
	before, err := e.app.StoreGuard().List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rest := strings.Repeat("x", 100_000)
	for name, send := range map[string]struct {
		method, path, part string
		want               int
	}{
		"file":   {"POST", "/api/v1/pages/" + page + "/attachments?filename=cut.txt", rest, 499},
		"import": {"POST", "/api/v1/spaces/" + space + "/imports?filename=cut.md", rest, 499},
		"logo":   {"PUT", "/api/v1/admin/appearance/logo", pngHeader + rest, 500},
		"font":   {"PUT", "/api/v1/admin/appearance/font?filename=cut.woff2", "wOF2" + rest, 500},
	} {
		for how, cut := range cutBodies {
			if status := admin.sendCut(send.method, send.path, cut(send.part)); status != send.want {
				t.Errorf("%s, %s: the part of an upload was answered with %d", name, how, status)
			}
		}
	}
	for table, query := range map[string]string{
		"files":   "SELECT count(*) FROM attachment_versions",
		"imports": "SELECT count(*) FROM import_runs",
	} {
		var n int
		if err := e.app.Pool().QueryRow(context.Background(), query).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d kept, %v", table, n, err)
		}
	}
	if after, err := e.app.StoreGuard().List(context.Background()); err != nil || len(after) != len(before) {
		t.Errorf("the store holds %d objects after, %d before: %v", len(after), len(before), err)
	}
}

// A PDF of which only a part arrived is not kept: the reader is told, and the next request makes it
// again.
func TestAPreviewThatStopsEarlyIsMadeAgain(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("PRT")
	const content = "word content"
	report := owner.file(owner.page(space, nil, "P", "x"), "report.docx", content)
	var calls atomic.Int32
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Length", "200000")
			_, _ = w.Write([]byte("%PDF-" + strings.Repeat("x", 100_000)))
			return
		}
		_, _ = w.Write([]byte("%PDF-made"))
	}))
	defer helper.Close()
	e.app.Exchange().SetOfficeHelper(helper.URL, "")
	defer e.app.Exchange().SetOfficeHelper("", "")

	status, body := viewer.do(http.MethodGet, "/api/v1/attachments/"+report+"/preview.pdf", nil)
	if status != http.StatusBadRequest || !strings.Contains(body, "Try again later") {
		t.Errorf("a part of a PDF: %d %.200q", status, body)
	}
	sum := sha256.Sum256([]byte(content))
	if _, err := e.app.StoreGuard().Open(context.Background(), "previews/"+hex.EncodeToString(sum[:])+"-pdf2"); err != storage.ErrNotFound {
		t.Errorf("a part of a PDF was kept: %v", err)
	}
	for range 2 {
		if status, body := viewer.do(http.MethodGet, "/api/v1/attachments/"+report+"/preview.pdf", nil); status != 200 || body != "%PDF-made" {
			t.Fatalf("the next request: %d %.200q", status, body)
		}
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("the helper was asked %d times, want 2", n)
	}
}

// A reader who leaves while the helper works, before its answer or in the middle of it, is not a failure
// of the helper.
func TestAReaderWhoLeavesDuringAConversionIsNoFailureOfTheHelper(t *testing.T) {
	e := newEnv(t)
	for _, answered := range []bool{false, true} {
		ctx, leave := context.WithCancel(context.Background())
		helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			if answered {
				_, _ = w.Write([]byte("%PDF-"))
				_ = http.NewResponseController(w).Flush()
			} else {
				leave()
			}
			<-r.Context().Done()
		}))
		e.app.Exchange().SetOfficeHelper(helper.URL, "")
		err := e.app.Exchange().OfficeToPDF(ctx, "a.docx", strings.NewReader("x"), func(pdf io.Reader) error {
			leave()
			_, err := io.Copy(io.Discard, pdf)
			return err
		})
		if err != context.Canceled {
			t.Errorf("answered %v: got %v, want the end of the reader's request", answered, err)
		}
		leave()
		helper.Close()
	}
	e.app.Exchange().SetOfficeHelper("", "")
}

// cutMember gives the zip again with the packed bytes of the member that holds these bytes cut in half,
// as a damaged archive has them; its directory still says how large the member was.
func cutMember(t *testing.T, archive []byte, holds string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	cut := 0
	for _, m := range zr.File {
		if string(allOf(t, m.Open)) != holds {
			if err := zw.Copy(m); err != nil {
				t.Fatal(err)
			}
			continue
		}
		cut++
		copyHalf(t, zw, m)
	}
	if err := zw.Close(); err != nil || cut != 1 {
		t.Fatalf("%d members cut, %v", cut, err)
	}
	return out.Bytes()
}

// allOf reads what open gives to its end.
func allOf[R io.Reader](t *testing.T, open func() (R, error)) []byte {
	t.Helper()
	r, err := open()
	if err != nil {
		t.Fatal(err)
	}
	all, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// copyHalf writes a member with the first half of its packed bytes.
func copyHalf(t *testing.T, zw *zip.Writer, m *zip.File) {
	t.Helper()
	packed := allOf(t, m.OpenRaw)
	half := packed[:len(packed)/2]
	head := m.FileHeader
	head.CompressedSize64 = uint64(len(half))
	w, err := zw.CreateRaw(&head)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(half); err != nil {
		t.Fatal(err)
	}
}

// A file of which an archive holds only a part does not come in as if it were whole: the import ends
// as failed, as with a file whose checksum is wrong, and no version of the file is made.
func TestAFileCutShortInsideAnArchiveIsNotImported(t *testing.T) {
	e, admin := confluenceSetup(t)
	s := newSyntheticSpace()
	var long strings.Builder
	for i := range 40_000 {
		long.WriteString(strconv.Itoa(i * 7919))
	}
	s.b.File(s.home, "long.txt", "key-1", []byte(long.String()))
	archive, err := s.b.Zip()
	if err != nil {
		t.Fatal(err)
	}
	status, got := admin.post(confluenceRoute, cutMember(t, archive, long.String()))
	if status != http.StatusAccepted {
		t.Fatalf("upload: %d %v", status, got)
	}
	e.runJobs()
	id := got["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "CUTSYN"})
	if done := admin.carryOut(id); done["state"] != "failed" {
		t.Errorf("the import ended %v: %v", done["state"], done["report"])
	}
	if n := e.count(`SELECT count(*) FROM attachments WHERE filename = 'long.txt'`); n != 0 {
		t.Errorf("%d files made of a part", n)
	}
}
