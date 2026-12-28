// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/officedocs"
	"github.com/kenwerk/kenwerk/internal/virusscan/virusscantest"
)

// Office documents as an item kind (spec 126, wave OF2).

// docxOf is the smallest Word file that holds a word.
func docxOf(t *testing.T, word string) string {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	f, err := w.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(`<w:p><w:r><w:t>` + word + `</w:t></w:r></w:p>`)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// turnOfficeOn turns the part on in the database, because no administrator can before the screens
// exist (D58).
func (e *env) turnOfficeOn() {
	e.t.Helper()
	e.sql(`UPDATE settings SET value = jsonb_set(value, '{on}', (value->'on') || '["office_documents"]') WHERE key = 'experimental'`)
}

func (e *env) turnOfficeOff() {
	e.t.Helper()
	e.sql(`UPDATE settings SET value = jsonb_set(value, '{on}', (value->'on') - 'office_documents') WHERE key = 'experimental'`)
}

// storedOfficeItem turns the part on and writes an item into the database, for a world without an
// office engine, where no route makes one (D49).
func (u *user) storedOfficeItem(space string) string {
	u.e.t.Helper()
	u.e.turnOfficeOn()
	id := u.page(space, nil, "Deck", "x")
	_, out := u.upload(id, "Deck.docx", "x")
	u.e.sql("INSERT INTO office_items (page_id, format, attachment_id) VALUES ($1, 'text', $2)", id, uploadedID(u.e.t, out))
	u.e.sql("UPDATE pages SET kind = 'office' WHERE id = $1", id)
	return id
}

// sendFile sends a body as it is, as an upload does.
func (u *user) sendFile(method, path, content string) (int, string) {
	u.e.t.Helper()
	req, err := http.NewRequest(method, u.e.srv.URL+path, strings.NewReader(content))
	if err != nil {
		u.e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := u.c.Do(req)
	if err != nil {
		u.e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		u.e.t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func (u *user) wantFile(status int, method, path, content string) string {
	u.e.t.Helper()
	got, out := u.sendFile(method, path, content)
	if got != status {
		u.e.t.Fatalf("%s %s as %s: got %d, want %d: %s", method, path, u.email, got, status, out)
	}
	return out
}

// officeItemsPath is where an item is made; the pairs are its query.
func officeItemsPath(space string, pairs ...string) string {
	q := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		q.Set(pairs[i], pairs[i+1])
	}
	return "/api/v1/spaces/" + space + "/office-items?" + q.Encode()
}

func officeItemPath(id string) string { return "/api/v1/office/items/" + id }

// officeItemWorld is an installation with an office document that holds the word zebrafish. The page
// and the file of the world are those of the item.
type officeItemWorld struct {
	*officeWorld
	item string
}

func newOfficeItemWorld(t *testing.T) *officeItemWorld {
	t.Helper()
	w := &officeItemWorld{officeWorld: newOfficeWorld(t)}
	w.turnOfficeOn()
	w.page = w.newItem(w.owner, w.space, "Quarterly plan", "zebrafish")
	w.item, w.file = officeItemPath(w.page), w.fileOf(w.page)
	return w
}

func (w *officeItemWorld) newItem(u *user, space, title, word string) string {
	w.t.Helper()
	out := u.wantFile(http.StatusCreated, "POST", officeItemsPath(space, "title", title, "filename", "upload.docx"), docxOf(w.t, word))
	return uploadedID(w.t, out)
}

func (w *officeItemWorld) fileOf(item string) string {
	w.t.Helper()
	return w.scalar("SELECT attachment_id::text FROM office_items WHERE page_id = $1", item)
}

// quarantine puts a version of the file in quarantine.
func (w *officeItemWorld) quarantine(number int, state string) {
	w.t.Helper()
	w.sql(`INSERT INTO file_quarantine (id, object_key, attachment_id, state)
		SELECT $2, object_key, attachment_id, $4 FROM attachment_versions WHERE attachment_id = $1 AND number = $3`, w.file, uuid.New(), number, state)
}

func TestWhileOfficeDocumentsAreOffNothingOfThemExists(t *testing.T) {
	w := newOfficeItemWorld(t)
	w.turnOfficeOff()
	w.owner.wantFile(http.StatusNotFound, "POST", officeItemsPath(w.space, "title", "New", "format", "text"), "")
	// A wrong request and a person without the right would be told something else if the part were on.
	w.owner.wantFile(http.StatusNotFound, "POST", officeItemsPath(w.space, "title", "New", "format", "drawing"), "")
	w.viewer.wantFile(http.StatusNotFound, "POST", officeItemsPath(w.space, "title", "New", "format", "text"), "")
	for _, call := range [][2]string{{"GET", ""}, {"GET", "/file"}, {"PUT", "/file?filename=a.docx"}, {"GET", "/text"}, {"GET", "/versions"},
		{"POST", "/versions/1/restore"}, {"POST", "/session"}, {"DELETE", "/session"}} {
		w.owner.want(http.StatusNotFound, call[0], w.item+call[1], map[string]any{})
	}
	w.owner.want(http.StatusNotFound, "POST", "/api/v1/pages/"+w.page+"/copy", map[string]any{})
	root := admin(w.env)
	if out := root.want(http.StatusOK, "GET", "/api/v1/admin/experimental", nil); strings.Contains(out, "office_documents") {
		t.Errorf("the administration names the part: %s", out)
	}
	root.want(http.StatusBadRequest, "PUT", "/api/v1/admin/experimental", map[string]any{"on": []string{"office_documents"}})
}

func TestEachFormatStartsAsABlankDocumentAndIsPublishedAtOnce(t *testing.T) {
	w := newOfficeItemWorld(t)
	for format, extension := range map[string]string{"presentation": "pptx", "text": "docx", "spreadsheet": "xlsx"} {
		made := w.editor.ok("POST", officeItemsPath(w.space, "title", "A/B: "+format, "format", format, "parent_id", w.page), nil)
		if made["format"] != format || made["filename"] != "A_B_ "+format+"."+extension || made["version"] != float64(1) || made["state"] != "ready" ||
			made["parent_id"] != w.page {
			t.Errorf("%s: %v", format, made)
		}
		page := w.viewer.ok("GET", "/api/v1/pages/"+made["id"].(string), nil)
		if page["kind"] != "office" || page["status"] != "published" {
			t.Errorf("%s: the page is %v, %v", format, page["kind"], page["status"])
		}
	}
	w.editor.want(http.StatusBadRequest, "POST", officeItemsPath(w.space, "title", "X", "format", "drawing"), nil)
	w.editor.want(http.StatusBadRequest, "POST", officeItemsPath(w.space, "title", " ", "format", "text"), nil)
}

func TestAnOfficeDocumentTakesOnlyAFileThatIsWhatItsNameSays(t *testing.T) {
	w := newOfficeItemWorld(t)
	removals, items := w.queuedRemovals(), w.count("SELECT count(*) FROM office_items")
	for name, content := range map[string]string{"a.exe": docxOf(t, "x"), "a.docm": docxOf(t, "x"), "a.docx": "not a file", "a.pptx": docxOf(t, "x")} {
		w.editor.wantFile(http.StatusBadRequest, "POST", officeItemsPath(w.space, "title", "Bad", "filename", name), content)
	}
	// Two of them were stored before their content could be read, and none may stay.
	if got := w.queuedRemovals() - removals; got != 2 {
		t.Errorf("%d refused files are queued for removal, want 2", got)
	}
	if got := w.count("SELECT count(*) FROM office_items"); got != items {
		t.Errorf("%d items were made of refused files", got-items)
	}
	w.editor.wantFile(http.StatusBadRequest, "PUT", w.item+"/file?filename=plan.docx", "not a file")
	w.editor.wantFile(http.StatusBadRequest, "PUT", w.item+"/file?filename=plan.odt", docxOf(t, "x"))
	if w.versions() != 1 {
		t.Errorf("%d versions after refused uploads", w.versions())
	}
}

func TestMakingAnOfficeDocumentTakesTheRightAFreeSpaceAndAnEditor(t *testing.T) {
	w := newOfficeItemWorld(t)
	outsider := w.user("outsider@example.com", "use_product")
	path := officeItemsPath(w.space, "title", "New", "format", "text")
	w.viewer.want(http.StatusForbidden, "POST", path, nil)
	outsider.want(http.StatusNotFound, "POST", path, nil)
	w.owner.want(http.StatusNotFound, "POST", officeItemsPath(uuid.NewString(), "title", "New", "format", "text"), nil)

	hidden := w.owner.page(w.space, nil, "Hidden parent", "x")
	w.owner.restrict(hidden, "view", w.owner.id)
	if status, out := w.editor.do("POST", officeItemsPath(w.space, "title", "New", "format", "text", "parent_id", hidden), nil); status < 400 {
		t.Errorf("an item was made below a page its maker may not see: %s", out)
	}

	controlled, _ := w.owner.space("CTL")
	controlSpace(w.owner, controlled)
	if out := w.owner.want(http.StatusConflict, "POST", officeItemsPath(controlled, "title", "New", "format", "text"), nil); errorCode(t, out) != "controlled_space" {
		t.Errorf("the refusal does not say why: %s", out)
	}

	w.app.Office().UseEngine(nil)
	if out := w.editor.want(http.StatusConflict, "POST", path, nil); errorCode(t, out) != "no_office_editor" {
		t.Errorf("the refusal does not say why: %s", out)
	}
	// A person without the right is not told about the editor.
	w.viewer.want(http.StatusForbidden, "POST", path, nil)
	// What exists stays in reach (OTH-049).
	w.viewer.ok("GET", w.item, nil)
	w.viewer.ok("GET", w.item+"/versions", nil)
	w.editor.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=plan.docx", docxOf(t, "second"))
	wantServed(w.env, w.viewer, w.item+"/file", docxOf(t, "second"))
	w.editor.want(http.StatusNotFound, "POST", w.item+"/session", map[string]any{})
}

// listsWithPages are the reading routes that name pages. Each is asked by someone who may see the
// item and by someone who may not.
func listsWithPages(w *officeItemWorld) []string {
	space := "/api/v1/spaces/" + w.space
	return []string{
		space + "/tree", space + "/tree/branches", space + "/tree/find?q=Quarterly", space + "/overview", space + "/popular", space + "/files",
		space + "/content", space + "/insights/content", space + "/archive", space + "/labels", space + "/posts", space + "/placeholders",
		"/api/v1/search?q=zebrafish", "/api/v1/search?q=Quarterly", "/api/v1/search/quick?q=Quarterly", "/api/v1/feed", "/api/v1/me/recent",
		"/api/v1/labels/finance/pages", "/api/v1/labels", "/api/v1/people/" + w.owner.id + "/pages", "/api/v1/same-title?title=Quarterly+plan&space_id=" + w.space,
		"/api/v1/me/watches", "/api/v1/me/favourites", "/api/v1/me/notifications",
	}
}

// tells says whether an answer says anything of the item.
func (w *officeItemWorld) tells(body string) bool {
	return strings.Contains(body, w.page) || strings.Contains(body, w.file) || strings.Contains(body, "Quarterly") || strings.Contains(body, "zebrafish") ||
		strings.Contains(body, "finance")
}

func TestWhoMayNotSeeAnOfficeDocumentFindsItNowhere(t *testing.T) {
	w := newOfficeItemWorld(t)
	w.runTask("read-office-words")
	w.owner.ok("POST", "/api/v1/pages/"+w.page+"/labels", map[string]any{"label": "finance"})
	w.viewer.ok("PUT", "/api/v1/pages/"+w.page+"/watch", nil)
	w.viewer.ok("PUT", "/api/v1/pages/"+w.page+"/favourite", nil)
	w.viewer.ok("GET", "/api/v1/pages/"+w.page, nil)

	var shown []string
	for _, path := range listsWithPages(w) {
		if status, body := w.viewer.do("GET", path, nil); status == http.StatusOK && w.tells(body) {
			shown = append(shown, path)
		}
	}
	// Without these the rest of the test would prove nothing.
	for _, must := range []string{"/tree", "/tree/find?q=Quarterly", "/api/v1/search?q=zebrafish", "/api/v1/search?q=Quarterly", "/api/v1/search/quick?q=Quarterly",
		"/api/v1/labels/finance/pages", "/api/v1/me/watches", "/api/v1/me/favourites"} {
		if !slices.ContainsFunc(shown, func(path string) bool { return strings.HasSuffix(path, must) }) {
			t.Errorf("%s does not name the item to someone who may see it", must)
		}
	}

	w.owner.restrict(w.page, "view", w.owner.id)
	for _, path := range listsWithPages(w) {
		if _, body := w.viewer.do("GET", path, nil); w.tells(body) {
			t.Errorf("%s names a hidden item: %s", path, body)
		}
	}
	w.wantNoOwnRoute(w.viewer)
	outsider := w.user("outsider@example.com", "use_product")
	w.wantNoOwnRoute(outsider)
}

// wantNoOwnRoute fails unless every route of the item, its page and its file is not found for u, in
// the words of an id nobody has.
func (w *officeItemWorld) wantNoOwnRoute(u *user) {
	w.t.Helper()
	nobody := uuid.NewString()
	for _, call := range [][2]string{
		{"GET", officeItemPath("*")}, {"GET", officeItemPath("*") + "/file"}, {"GET", officeItemPath("*") + "/file?version=1"},
		{"GET", officeItemPath("*") + "/text"}, {"GET", officeItemPath("*") + "/versions"}, {"PUT", officeItemPath("*") + "/file?filename=a.docx"},
		{"POST", officeItemPath("*") + "/versions/1/restore"}, {"POST", officeItemPath("*") + "/session"}, {"DELETE", officeItemPath("*") + "/session"},
		{"GET", "/api/v1/pages/*"}, {"GET", "/api/v1/pages/*/attachments"}, {"GET", "/api/v1/pages/*/export.zip"}, {"GET", "/api/v1/pages/*/versions"},
	} {
		hidden := u.want(http.StatusNotFound, call[0], strings.Replace(call[1], "*", w.page, 1), map[string]any{})
		unknown := u.want(http.StatusNotFound, call[0], strings.Replace(call[1], "*", nobody, 1), map[string]any{})
		if hidden != unknown {
			w.t.Errorf("%s %s tells a hidden item from none: %s and %s", call[0], call[1], hidden, unknown)
		}
	}
	u.want(http.StatusNotFound, "GET", contentOf(w.file), nil)
}

func TestARouteOfOfficeDocumentsKnowsNoPageOfAnotherKind(t *testing.T) {
	w := newOfficeItemWorld(t)
	page := officeItemPath(w.owner.page(w.space, nil, "Words", "text"))
	for _, path := range []string{page, page + "/file", page + "/text", page + "/versions"} {
		w.owner.want(http.StatusNotFound, "GET", path, nil)
	}
	w.owner.wantFile(http.StatusNotFound, "PUT", page+"/file?filename=a.docx", docxOf(t, "x"))
	w.owner.want(http.StatusNotFound, "POST", page+"/session", map[string]any{})
}

func TestAnExportHoldsTheOfficeDocumentsItsMakerMaySee(t *testing.T) {
	w := newOfficeItemWorld(t)
	exported := func(u *user) string {
		run := u.export(map[string]any{"space_id": w.space, "format": "html"})
		var all strings.Builder
		for name, content := range zipNames(t, u.exportFile(run["id"].(string))) {
			all.WriteString(name + "\n" + content + "\n")
		}
		return all.String()
	}
	if got := exported(w.owner); !strings.Contains(got, "Quarterly plan") || !strings.Contains(got, docxOf(t, "zebrafish")) {
		t.Fatal("the export misses the item or its file")
	}
	manager := w.user("manager@example.com", "use_product")
	w.owner.grant(w.space, "user", manager.id, "manager")
	w.owner.restrict(w.page, "view", w.owner.id)
	if got := exported(manager); strings.Contains(got, "Quarterly") || strings.Contains(got, "word/document.xml") {
		t.Fatal("the export holds an item its maker may not see")
	}
}

func TestOnlyWhoMayEditChangesTheFileOfAnOfficeDocument(t *testing.T) {
	w := newOfficeItemWorld(t)
	second := docxOf(t, "second")
	w.viewer.wantFile(http.StatusForbidden, "PUT", w.item+"/file?filename=plan.docx", second)
	w.viewer.want(http.StatusForbidden, "POST", w.item+"/versions/1/restore", nil)
	w.owner.restrict(w.page, "edit", w.owner.id)
	w.editor.wantFile(http.StatusForbidden, "PUT", w.item+"/file?filename=plan.docx", second)
	w.editor.want(http.StatusForbidden, "POST", w.item+"/versions/1/restore", nil)
	if w.versions() != 1 {
		t.Fatalf("%d versions", w.versions())
	}
	if f := w.openItem(w.editor, map[string]any{}); f.opened.Mode != officedocs.ModeView {
		t.Fatalf("who may not edit opens to %s", f.opened.Mode)
	}
}

// The routes for files and texts would go around the item, its session and its words for search.
func TestAnOfficeDocumentChangesOnlyThroughItsOwnRoutes(t *testing.T) {
	w := newOfficeItemWorld(t)
	page := "/api/v1/pages/" + w.page
	other := w.owner.page(w.space, nil, "Words", "text")
	loose := w.owner.file(other, "loose.docx", "loose")
	publish := map[string]any{"title": "Quarterly plan", "document": docOf(paraOf(textOf("x"))), "base_version": 1}
	w.owner.uploadVersion(w.file, "plan.docx", "from outside")
	w.owner.upload(w.page, "second.docx", "another file")
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{"POST", page + "/publish", publish}, {"PUT", page + "/draft", publish},
		{"POST", page + "/kind", map[string]any{"kind": "page"}}, {"PATCH", page + "/comments-closed", map[string]any{"closed": false}},
		{"PATCH", "/api/v1/attachments/" + w.file, map[string]any{"filename": "other.docx"}}, {"DELETE", "/api/v1/attachments/" + w.file, nil},
		{"POST", "/api/v1/attachments/" + w.file + "/versions/1/current", nil},
		{"POST", "/api/v1/attachments/" + w.file + "/move", map[string]any{"page_id": other}},
		{"POST", "/api/v1/attachments/" + loose + "/move", map[string]any{"page_id": w.page}},
		{"POST", "/api/v1/attachments/" + loose + "/copy", map[string]any{"page_id": w.page}},
		{"POST", page + "/comments", map[string]any{"body": docOf(paraOf(textOf("x")))}},
	} {
		if status, out := w.owner.do(call.method, call.path, call.body); status != http.StatusConflict {
			t.Errorf("%s %s: %d %s", call.method, call.path, status, out)
		}
	}
	if w.versions() != 1 || w.count("SELECT count(*) FROM attachments WHERE page_id = $1", w.page) != 1 || w.content() != docxOf(t, "zebrafish") {
		t.Fatal("the file of the item changed")
	}
	// A person who may not see the item is not told what it is.
	w.owner.restrict(w.page, "view", w.owner.id)
	w.editor.want(http.StatusNotFound, "DELETE", "/api/v1/attachments/"+w.file, nil)
	w.editor.want(http.StatusNotFound, "POST", page+"/publish", publish)
}

func TestTheFileOfAnOfficeDocumentIsNamedAfterItsTitle(t *testing.T) {
	w := newOfficeItemWorld(t)
	w.owner.ok("PATCH", "/api/v1/pages/"+w.page, map[string]any{"title": "Yearly plan"})
	resp, _ := w.do(w.viewer.c, "GET", w.item+"/file", "")
	if got := resp.Header.Get("Content-Disposition"); !strings.Contains(got, "Yearly plan.docx") && !strings.Contains(got, "Yearly%20plan.docx") {
		t.Errorf("the download is named %s", got)
	}
	if got := w.open(w.editor).info().field(t, "BaseFileName"); got != "Yearly plan.docx" {
		t.Errorf("the editor is told %v", got)
	}
}

func TestTheWordsOfAnOfficeDocumentAreFoundAndFollowItsFile(t *testing.T) {
	w := newOfficeItemWorld(t)
	found := func(word string) bool {
		return strings.Contains(w.viewer.want(http.StatusOK, "GET", "/api/v1/search?q="+word, nil), w.page)
	}
	if found("zebrafish") {
		t.Fatal("found before it was read")
	}
	w.runTask("read-office-words")
	if !found("zebrafish") {
		t.Fatal("the words of the file are not found")
	}
	if got := w.viewer.ok("GET", w.item+"/text", nil); got["text"] != "zebrafish" || got["title"] != "Quarterly plan" {
		t.Errorf("the text is %v", got)
	}
	w.editor.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=plan.docx", docxOf(t, "wallaby"))
	// A rename indexes the page again, and must keep the words of the file.
	w.owner.ok("PATCH", "/api/v1/pages/"+w.page, map[string]any{"title": "Yearly plan"})
	if !found("zebrafish") {
		t.Error("a rename lost the words of the file")
	}
	w.quarantine(2, "pending")
	w.runTask("read-office-words")
	if found("wallaby") || !found("zebrafish") {
		t.Error("the words of a file in quarantine are found, or those before it are gone")
	}
	w.sql("DELETE FROM file_quarantine")
	w.sql("UPDATE office_items SET read_due_at = now()")
	w.runTask("read-office-words")
	if !found("wallaby") || found("zebrafish") {
		t.Error("search did not follow the file")
	}
}

func TestADamagedOfficeDocumentHoldsNoOtherUpInSearch(t *testing.T) {
	w := newOfficeItemWorld(t)
	f := w.open(w.editor)
	wantStatus(t, "a save of what is no document", f.save("", f.stamp(), "broken"), 200)
	w.newItem(w.owner, w.space, "Second", "wallaby")
	w.runTask("read-office-words")
	if out := w.viewer.want(http.StatusOK, "GET", "/api/v1/search?q=wallaby", nil); !strings.Contains(out, "Second") {
		t.Errorf("the second item is not found: %s", out)
	}
	if n := w.count("SELECT count(*) FROM office_items WHERE read_due_at IS NOT NULL"); n != 0 {
		t.Errorf("%d files are still due", n)
	}
}

func TestAnOfficeDocumentWaitsForTheVirusScanner(t *testing.T) {
	s := newScannerSetup(t, withScanner(virusscantest.Down(t)))
	w := engineOn(s.env)
	w.turnOfficeOn()
	made := uploadedID(t, s.owner.wantFile(http.StatusCreated, "POST", officeItemsPath(s.space, "title", "Plan", "filename", "a.docx"), docxOf(t, "x")))
	if got := s.owner.ok("GET", officeItemPath(made), nil); got["state"] != "waiting" || got["clean_version"] != float64(0) {
		t.Errorf("the item is told as %v", got)
	}
	wantHeldBack(s.env, s.owner, officeItemPath(made)+"/file", "file_being_scanned")
	wantHeldBack(s.env, s.owner, officeItemPath(made)+"/file?version=1", "file_being_scanned")
	if out := s.owner.want(http.StatusNotFound, "POST", officeItemPath(made)+"/session", map[string]any{}); errorCode(t, out) != "file_being_scanned" {
		t.Errorf("opening it: %s", out)
	}
	if w.count("SELECT count(*) FROM office_tokens") != 0 {
		t.Error("a token was made for a file nobody has scanned")
	}
}

func TestAFileThatReplacesAnotherWaitsForTheScannerAnew(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	s := newScannerSetup(t, withScanner(clamd.Address))
	w := &officeItemWorld{officeWorld: engineOn(s.env)}
	w.turnOfficeOn()
	w.owner, w.space = s.owner, s.space
	w.page = w.newItem(s.owner, s.space, "Plan", "x")
	w.item, w.file = officeItemPath(w.page), w.fileOf(w.page)
	s.scan()
	f := w.openItem(s.owner, map[string]any{})
	for _, content := range []string{"one", "two"} {
		f.saveAs(automaticSave, content)
		wantHeldBack(s.env, s.owner, w.item+"/file?version=2", "file_being_scanned")
		// What was clean before is still there to read.
		wantServed(s.env, s.owner, w.item+"/file", docxOf(t, "x"))
		if n := w.count("SELECT count(*) FROM file_quarantine"); n != 1 {
			t.Fatalf("%d files wait after %q, want 1", n, content)
		}
	}
	s.scan()
	wantServed(s.env, s.owner, w.item+"/file", "two")
}

func TestThePassOverTheTextsKeepsTheWordsOfOfficeDocuments(t *testing.T) {
	w := newOfficeItemWorld(t)
	w.runTask("read-office-words")
	if _, err := w.app.Pages().RefreshSearchText(context.Background(), uuid.Nil, 100); err != nil {
		t.Fatal(err)
	}
	if out := w.viewer.want(http.StatusOK, "GET", "/api/v1/search?q=zebrafish", nil); !strings.Contains(out, w.page) {
		t.Errorf("the words of the file are gone: %s", out)
	}
}

func TestAnUploadPastTheLimitIsRefusedAndLeavesNothing(t *testing.T) {
	w := newOfficeItemWorld(t)
	admin(w.env).setLimit(w.space, 1)
	big := docxOf(t, "x") + strings.Repeat("\x00", 2<<20)
	removals := w.queuedRemovals()
	if status, out := w.editor.sendFile("PUT", w.item+"/file?filename=plan.docx", big); status < 400 || status > 499 {
		t.Fatalf("an upload past the limit of the space: %d %s", status, out)
	}
	if status, out := w.editor.sendFile("POST", officeItemsPath(w.space, "title", "Big", "filename", "a.docx"), big); status < 400 || status > 499 {
		t.Fatalf("a new item past the limit of the space: %d %s", status, out)
	}
	if w.versions() != 1 || w.count("SELECT count(*) FROM office_items") != 1 || w.queuedRemovals() < removals {
		t.Fatal("something of a refused file stayed")
	}
}
