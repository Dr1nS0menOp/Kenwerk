// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// keptPreview is an office file on a page, with a helper that counts its conversions, and the
// address of its PDF.
type keptPreview struct {
	e        *env
	viewer   *user
	outsider *user
	address  string
	calls    *atomic.Int32
}

const keptPreviewContent = "word content for the tag"

func newKeptPreview(t *testing.T) keptPreview {
	t.Helper()
	return newKeptPreviewWith(t, func(*config.Config) {})
}

func newKeptPreviewWith(t *testing.T, configure func(*config.Config)) keptPreview {
	t.Helper()
	e := newEnvWith(t, configure)
	owner, _, viewer, space := e.team("PVW")
	page := owner.page(space, nil, "P", "x")
	report := owner.file(page, "report.docx", keptPreviewContent)
	calls := &atomic.Int32{}
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte("%PDF-made"))
	}))
	t.Cleanup(helper.Close)
	e.app.Exchange().SetOfficeHelper(helper.URL, "")
	t.Cleanup(func() { e.app.Exchange().SetOfficeHelper("", "") })
	return keptPreview{
		e: e, viewer: viewer, outsider: e.user("outsider-preview@example.com"),
		address: "/api/v1/attachments/" + report + "/preview.pdf", calls: calls,
	}
}

// get asks for the PDF as the viewer and fails the test unless it answers with the status and body.
func (p keptPreview) get(t *testing.T, status int, body string, headers ...string) *http.Response {
	t.Helper()
	resp, got := p.e.do(p.viewer.c, http.MethodGet, p.address, "", headers...)
	if resp.StatusCode != status || got != body {
		t.Fatalf("preview with %v: %d %q, want %d %q", headers, resp.StatusCode, got, status, body)
	}
	return resp
}

// The PDF of a file is fixed by the file's hash, so the browser may keep it and ask again with the
// tag (spec 124, BW1): a match answers 304 and converts nothing.
func TestAnOfficePreviewIsKeptByTheBrowserAndAMatchOfItsTagAnswers304(t *testing.T) {
	p := newKeptPreview(t)
	tag := p.get(t, 200, "%PDF-made").Header.Get("ETag")
	if tag == "" {
		t.Fatal("the PDF carries no tag")
	}
	const rule = "private, no-cache"
	for _, resp := range []*http.Response{p.get(t, 200, "%PDF-made"), p.get(t, http.StatusNotModified, "", "If-None-Match", tag)} {
		if resp.Header.Get("ETag") != tag || resp.Header.Get("Cache-Control") != rule {
			t.Fatalf("the browser keeps it but asks each time: %v", resp.Header)
		}
	}
	p.get(t, 200, "%PDF-made", "If-None-Match", `"another"`)
	if n := p.calls.Load(); n != 1 {
		t.Fatalf("the PDF is made once: %d", n)
	}
}

// The check of who may read the file runs before the tag is compared, so a 304 is never an answer
// to someone who may not see the file, whatever they send.
func TestAMatchingTagNeverGetsAPreviewToSomeoneWhoMayNotReadTheFile(t *testing.T) {
	p := newKeptPreview(t)
	resp, _ := p.e.do(p.viewer.c, http.MethodGet, p.address, "")
	tag := resp.Header.Get("ETag")
	if tag == "" {
		t.Fatal("the reader got no tag, so the refusals below would prove nothing")
	}
	refused := 0
	for _, headers := range [][]string{nil, {"If-None-Match", tag}, {"If-None-Match", `"another"`}, {"If-None-Match", "*"}} {
		resp, _ = p.e.do(p.outsider.c, http.MethodGet, p.address, "", headers...)
		if resp.StatusCode == 200 || resp.StatusCode == http.StatusNotModified {
			t.Fatalf("someone with no access got %d with %v", resp.StatusCode, headers)
		}
		// The tag must not change the answer: one that differed would tell the outsider whether the
		// tag they hold belongs to a file they cannot see.
		if refused == 0 {
			refused = resp.StatusCode
		} else if resp.StatusCode != refused {
			t.Fatalf("with %v the outsider got %d, with no header %d", headers, resp.StatusCode, refused)
		}
	}
}

func TestAnOfficePreviewIsMadeOncePerVersionAndDroppedWhenUnused(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, _, viewer, space := e.team("ENG")
	page := owner.page(space, nil, "P", "x")
	report := owner.file(page, "report.docx", "word content")
	copyOf := owner.file(page, "copy.docx", "word content")
	var calls atomic.Int32
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte("%PDF-made"))
	}))
	defer helper.Close()
	e.app.Exchange().SetOfficeHelper(helper.URL, "")
	defer e.app.Exchange().SetOfficeHelper("", "")
	get := func(id string) {
		t.Helper()
		resp, body := e.do(viewer.c, http.MethodGet, "/api/v1/attachments/"+id+"/preview.pdf", "")
		if resp.StatusCode != 200 || body != "%PDF-made" {
			t.Fatalf("preview: %d %q", resp.StatusCode, body)
		}
	}

	get(report)
	get(report)
	get(copyOf)
	if n := calls.Load(); n != 1 {
		t.Fatalf("the same content must be converted once, the helper was asked %d times", n)
	}

	// A PDF whose source no file has any more goes on the next purge, and one in use stays.
	gone := sha256.Sum256([]byte("a file that was removed"))
	write := func(pdf io.Reader) error { _, err := io.Copy(io.Discard, pdf); return err }
	if err := e.app.Exchange().OfficePreview(ctx, hex.EncodeToString(gone[:]), "old.docx", strings.NewReader("x"), write); err != nil {
		t.Fatal(err)
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("a new source is converted: %d", n)
	}
	if err := e.app.Exchange().PurgePreviews(ctx); err != nil {
		t.Fatal(err)
	}
	get(report)
	if n := calls.Load(); n != 2 {
		t.Fatalf("a PDF in use must stay after a purge: %d", n)
	}
	if err := e.app.Exchange().OfficePreview(ctx, hex.EncodeToString(gone[:]), "old.docx", strings.NewReader("x"), write); err != nil {
		t.Fatal(err)
	}
	if n := calls.Load(); n != 3 {
		t.Fatalf("a PDF nothing used must be gone after a purge: %d", n)
	}
}

// earlierPreview is an office file with the helper of newKeptPreview, and the keys of its PDF in the form
// of the previous release and in this one.
type earlierPreview struct {
	keptPreview
	dataDir, hash, earlier, current string
}

func newEarlierPreview(t *testing.T) earlierPreview {
	t.Helper()
	var dataDir string
	p := newKeptPreviewWith(t, func(c *config.Config) { dataDir = c.DataDir })
	sum := sha256.Sum256([]byte(keptPreviewContent))
	hash := hex.EncodeToString(sum[:])
	return earlierPreview{keptPreview: p, dataDir: dataDir, hash: hash,
		earlier: "previews/" + hash + "-pdf", current: "previews/" + hash + "-pdf2"}
}

// putEarlier keeps a PDF as a node of the previous release does.
func (p earlierPreview) putEarlier(t *testing.T) {
	t.Helper()
	if _, err := p.e.app.StoreGuard().Put(context.Background(), p.earlier, strings.NewReader("%PDF-old"), 100); err != nil {
		t.Fatal(err)
	}
}

// cleanUp runs the daily job two days on, and fails the test unless the earlier PDF is gone.
func (p earlierPreview) cleanUp(t *testing.T) {
	t.Helper()
	ageStoredFiles(t, p.dataDir)
	if err := p.e.app.Exchange().PurgePreviews(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.e.app.StoreGuard().Open(context.Background(), p.earlier); err != storage.ErrNotFound {
		t.Errorf("the PDF of the earlier form after the clean-up: %v", err)
	}
}

// A PDF of the earlier form is not shown any more, from the store or from a browser: opening the file
// makes it again, once.
func TestAPreviewOfTheEarlierFormIsMadeAgainWhenTheFileIsOpened(t *testing.T) {
	p := newEarlierPreview(t)
	p.putEarlier(t)
	p.get(t, 200, "%PDF-made", "If-None-Match", `W/"`+p.hash+`-pdf"`)
	p.get(t, 200, "%PDF-made")
	if n := p.calls.Load(); n != 1 {
		t.Errorf("the helper was asked %d times, want 1", n)
	}
}

// The clean-up converts nothing, takes the PDFs of the earlier form, also one that a node of the previous
// release writes after a first run, and leaves the file and its new PDF.
func TestTheCleanUpTakesEarlierPreviewsAndLeavesTheFileAndItsNewOne(t *testing.T) {
	p := newEarlierPreview(t)
	p.putEarlier(t)
	p.cleanUp(t)
	if n := p.calls.Load(); n != 0 {
		t.Fatalf("the clean-up had %d files converted", n)
	}
	p.get(t, 200, "%PDF-made")
	p.putEarlier(t)
	p.cleanUp(t)
	kept, err := p.e.app.StoreGuard().Open(context.Background(), p.current)
	if err != nil {
		t.Fatalf("the new PDF after the clean-up: %v", err)
	}
	_ = kept.Close()
	content := strings.TrimSuffix(p.address, "preview.pdf") + "content"
	if resp, body := p.e.do(p.viewer.c, http.MethodGet, content, ""); resp.StatusCode != 200 || body != keptPreviewContent {
		t.Errorf("the file itself after the clean-up: %d %q", resp.StatusCode, body)
	}
}
