// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// officeHelperPassword is what the stand-in of the office helper asks for.
const officeHelperPassword = "a-Password-only-the-office-helper-knows"

// recordingHelper answers every request with a PDF and counts what reached it.
func recordingHelper(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte("%PDF-fake"))
	}))
	t.Cleanup(helper.Close)
	return helper, &calls
}

// SEC-513, spec 115, D4: the PDF helper makes PDFs of exports, and never sees an office file,
// so a file that takes over LibreOffice never sees an export.
func TestAnOfficeFileNeverGoesToThePDFHelper(t *testing.T) {
	e := newEnv(t)
	owner, _, _, space := e.team("ENG")
	page := owner.page(space, nil, "P", "x")
	report := owner.file(page, "report.docx", "word content")
	pdf, calls := recordingHelper(t)
	e.app.Exchange().SetPDFHelper(pdf.URL)
	defer e.app.Exchange().SetPDFHelper("")

	resp, body := e.do(owner.c, http.MethodGet, "/api/v1/attachments/"+report+"/preview.pdf", "")
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "no_preview") {
		t.Fatalf("an office file without an office service: %d %s", resp.StatusCode, body)
	}
	if calls.Load() != 0 {
		t.Fatalf("the PDF helper got %d office files", calls.Load())
	}
	if got := owner.ok("GET", "/api/v1/system/capabilities", nil); got["pdf_export"] != true || got["office_preview"] != false {
		t.Fatalf("with only the PDF helper: %v", got)
	}
}

// The office helper gets the file with its own password, and the PDF helper still nothing.
func TestAnOfficeFileGoesToTheOfficeHelperWithItsPassword(t *testing.T) {
	e := newEnv(t)
	owner, _, _, space := e.team("ENG")
	page := owner.page(space, nil, "P", "x")
	report := owner.file(page, "report.docx", "word content")
	pdf, pdfCalls := recordingHelper(t)
	e.app.Exchange().SetPDFHelper(pdf.URL)
	defer e.app.Exchange().SetPDFHelper("")
	var path, user, password, form string
	office := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		user, password, _ = r.BasicAuth()
		b, _ := io.ReadAll(r.Body)
		form = string(b)
		_, _ = w.Write([]byte("%PDF-office"))
	}))
	defer office.Close()
	e.app.Exchange().SetOfficeHelper(office.URL, officeHelperPassword)
	defer e.app.Exchange().SetOfficeHelper("", "")

	resp, body := e.do(owner.c, http.MethodGet, "/api/v1/attachments/"+report+"/preview.pdf", "")
	if resp.StatusCode != http.StatusOK || body != "%PDF-office" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if path != "/forms/libreoffice/convert" || user != "kenwerk" || password != officeHelperPassword || !strings.Contains(form, "word content") {
		t.Fatalf("what the office helper got: %s %s:%s %q", path, user, password, form)
	}
	if pdfCalls.Load() != 0 {
		t.Fatalf("the PDF helper got %d office files", pdfCalls.Load())
	}
	if got := owner.ok("GET", "/api/v1/system/capabilities", nil); got["office_preview"] != true {
		t.Fatalf("with the office helper: %v", got)
	}
}

// The worker checks the office helper by its own address and password, never by the state of
// the PDF helper: one may answer while the other does not.
func TestTheOfficeHelperIsCheckedByItsOwnAddress(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	var officeUp atomic.Bool
	pdf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer pdf.Close()
	office := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, password, _ := r.BasicAuth()
		if r.URL.Path == "/health" && password == officeHelperPassword && officeUp.Load() {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer office.Close()
	e.app.Exchange().SetPDFHelper(pdf.URL)
	defer e.app.Exchange().SetPDFHelper("")
	e.app.Exchange().SetOfficeHelper(office.URL, officeHelperPassword)
	defer e.app.Exchange().SetOfficeHelper("", "")

	e.runTask("check-helpers")
	if got := root.ok("GET", "/api/v1/system/capabilities", nil); got["pdf_export"] != true || got["office_preview"] != false {
		t.Fatalf("the office helper is down, the PDF helper up: %v", got)
	}
	officeUp.Store(true)
	e.runTask("check-helpers")
	if got := root.ok("GET", "/api/v1/system/capabilities", nil); got["office_preview"] != true {
		t.Fatalf("the office helper answers again: %v", got)
	}
}
