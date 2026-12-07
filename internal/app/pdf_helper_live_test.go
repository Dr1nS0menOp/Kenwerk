// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

// pdfMagic is how every PDF file starts.
const pdfMagic = "%PDF-"

// assertRefused fails unless a route of a real helper, asked with its password, does not exist.
func assertRefused(t *testing.T, address, password, what string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, address, strings.NewReader("")) //nolint:gosec // G704: the helper the test run names
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("kenwerk", password)
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // G704: the helper the test run names
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("%s: %d", what, resp.StatusCode)
	}
}

// The real helper image, not a stand-in, in its two halves (spec 115, D4): the export half makes
// an export a PDF, the office half opens a Word, an OpenDocument and an RTF file as one, and
// neither does the other's work. It runs only where KENWERK_TEST_PDF_URL and
// KENWERK_TEST_OFFICE_URL point to the image of deploy/pdf, started as CI's container job starts
// both halves; KENWERK_TEST_PDF_PASSWORD and KENWERK_TEST_OFFICE_PASSWORD are their passwords.
func TestTheRealPDFHelperMakesAnExportAndOpensOfficeFiles(t *testing.T) {
	address, officeAddress := os.Getenv("KENWERK_TEST_PDF_URL"), os.Getenv("KENWERK_TEST_OFFICE_URL")
	if address == "" || officeAddress == "" {
		t.Skip("KENWERK_TEST_PDF_URL or KENWERK_TEST_OFFICE_URL is not set: no real helpers to try")
	}
	password, officePassword := os.Getenv("KENWERK_TEST_PDF_PASSWORD"), os.Getenv("KENWERK_TEST_OFFICE_PASSWORD")
	assertRefused(t, address+"/forms/libreoffice/convert", password, "the export half takes office files")
	assertRefused(t, officeAddress+"/forms/chromium/convert/html", officePassword, "the office half takes HTML")
	e, owner, space, parent, _ := exportSetup(t)
	e.app.Exchange().SetPDFHelper(address)
	defer e.app.Exchange().SetPDFHelper("")
	e.app.Exchange().SetPDFPassword(password)
	defer e.app.Exchange().SetPDFPassword("")
	e.app.Exchange().SetOfficeHelper(officeAddress, officePassword)
	defer e.app.Exchange().SetOfficeHelper("", "")

	assertExportsArePDF(t, owner, space, parent)
	assertOfficeFilesOpenAsPDF(t, e, owner, space, parent)
}

// assertExportsArePDF makes PDF exports with every field Kenwerk sends: contents, paper in
// inches, orientation, header and footer.
func assertExportsArePDF(t *testing.T, owner *user, space, parent string) {
	t.Helper()
	owner.want(http.StatusNoContent, "PUT", "/api/v1/spaces/"+space+"/pdf-design", map[string]any{
		"cover_title": "Cover", "header": "{title}", "footer": "Page {page} of {pages}"})
	for _, paper := range []string{"A4", "Letter"} {
		run := owner.export(map[string]any{"space_id": space, "format": "pdf", "root_id": parent,
			"options": map[string]any{"contents": true, "paper": paper, "orientation": "landscape"}})
		if run["state"] != "done" {
			t.Fatalf("PDF on %s: %+v", paper, run)
		}
		if got := owner.exportFile(run["id"].(string)); !strings.HasPrefix(string(got), pdfMagic) {
			t.Fatalf("PDF on %s is not a PDF: %q", paper, got[:min(len(got), 40)])
		}
	}
}

// assertOfficeFilesOpenAsPDF opens Kenwerk's own Word and OpenDocument exports of the page
// parent in space, which are real office files, and an RTF file written by hand, as a PDF through the
// office service in force.
func assertOfficeFilesOpenAsPDF(t *testing.T, e *env, owner *user, space, parent string) {
	t.Helper()
	files := map[string]string{"notes.rtf": `{\rtf1\ansi Notes in rich text\par}`}
	for _, format := range []string{"docx", "odt"} {
		run := owner.export(map[string]any{"space_id": space, "format": format, "root_id": parent})
		if run["state"] != "done" {
			t.Fatalf("%s export: %+v", format, run)
		}
		files["report."+format] = string(owner.exportFile(run["id"].(string)))
	}
	for name, content := range files {
		file := owner.file(parent, name, content)
		resp, body := e.do(owner.c, http.MethodGet, "/api/v1/attachments/"+file+"/preview.pdf", "")
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, pdfMagic) {
			t.Fatalf("%s preview: %d %q", name, resp.StatusCode, body[:min(len(body), 200)])
		}
	}
}
