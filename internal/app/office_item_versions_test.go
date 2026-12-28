// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/officedocs"
)

const (
	automaticSave = "X-COOL-WOPI-IsAutosave"
	exitSave      = "X-COOL-WOPI-IsExitSave"
)

// openItem opens the item of the world through its route, as the browser does.
func (w *officeItemWorld) openItem(u *user, body map[string]any) openFile {
	w.t.Helper()
	return w.openItemAt(u, w.item, body)
}

func (w *officeItemWorld) openItemAt(u *user, item string, body map[string]any) openFile {
	w.t.Helper()
	var opened struct {
		FramePage       string            `json:"frame_page"`
		Fields          map[string]string `json:"fields"`
		Mode            officedocs.Mode   `json:"mode"`
		Version         int               `json:"version"`
		RejectedVersion int               `json:"rejected_version"`
	}
	if err := json.Unmarshal([]byte(u.want(http.StatusOK, "POST", item+"/session", body)), &opened); err != nil {
		w.t.Fatal(err)
	}
	page, err := url.Parse(opened.FramePage)
	if err != nil {
		w.t.Fatal(err)
	}
	return openFile{w: w.officeWorld, token: opened.Fields["access_token"], name: strings.TrimPrefix(page.Query().Get("WOPISrc"), engineHost+"/wopi/files/"),
		opened: officedocs.Opened{Mode: opened.Mode, Version: opened.Version, RejectedVersion: opened.RejectedVersion}}
}

// saveAs is a save that says why it is made; cause is the name of a header, or empty.
func (f openFile) saveAs(cause, content string) {
	f.w.t.Helper()
	headers := saveHeaders("", f.stamp())
	if cause != "" {
		headers = append(headers, cause, "true")
	}
	got := f.w.send("POST", f.uri("/contents"), f.signed("/contents", headers...), strings.NewReader(content))
	wantStatus(f.w.t, "a save of "+content, got, 200)
}

// wantVersions fails unless the file has so many versions and the newest holds content.
func (w *officeItemWorld) wantVersions(what string, n int, content string) {
	w.t.Helper()
	if got := w.versions(); got != n || w.content() != content {
		w.t.Fatalf("%s: %d versions with %q as the newest, want %d with %q", what, got, w.content(), n, content)
	}
}

func TestTheSavesOfOneSittingAreOneVersion(t *testing.T) {
	w := newOfficeItemWorld(t)
	f := w.openItem(w.editor, map[string]any{})
	announced := func() int { return w.auditActions("attachment.uploaded") }
	before := announced()

	f.saveAs(automaticSave, "one")
	w.wantVersions("the first save", 2, "one")
	removals := w.queuedRemovals()
	f.saveAs(automaticSave, "two")
	w.wantVersions("the second automatic save", 2, "two")
	if w.queuedRemovals() != removals+1 {
		t.Error("the bytes that were replaced stay behind")
	}
	f.saveAs("", "three")
	w.wantVersions("a save someone asked for", 2, "three")
	f.saveAs(automaticSave, "four")
	w.wantVersions("a save after one that was asked for", 3, "four")
	f.saveAs(exitSave, "five")
	w.wantVersions("the save at the end", 3, "five")
	f.saveAs(automaticSave, "six")
	w.wantVersions("a save after the end", 4, "six")

	if got := announced() - before; got != 3 {
		t.Errorf("%d versions were announced, want 3", got)
	}
	if got := w.auditActions("office.file_saved"); got != 6 {
		t.Errorf("%d saves are in the audit log, want 6", got)
	}
	wantServed(w.env, w.viewer, w.item+"/file?version=2", "three")
}

func TestASittingEndsByItself(t *testing.T) {
	for name, tc := range map[string]struct {
		between func(w *officeItemWorld, f openFile) openFile
		want    int
	}{
		"not while it lasts": {func(_ *officeItemWorld, f openFile) openFile { return f }, 2},
		"after half an hour": {func(w *officeItemWorld, f openFile) openFile {
			w.sql("UPDATE office_versions SET opened_at = now() - interval '31 minutes'")
			return f
		}, 3},
		"when the session is ended": {func(w *officeItemWorld, _ openFile) openFile {
			w.endSession(w.owner)
			return w.openItem(w.editor, map[string]any{})
		}, 3},
		"when nobody who edits is left": {func(w *officeItemWorld, _ openFile) openFile {
			w.sql("UPDATE office_tokens SET expires_at = now()")
			return w.openItem(w.editor, map[string]any{})
		}, 3},
		"not when another joins": {func(w *officeItemWorld, _ openFile) openFile { return w.openItem(w.owner, map[string]any{}) }, 2},
		"when the scanner rejects its version": {func(w *officeItemWorld, f openFile) openFile {
			w.quarantine(2, "rejected")
			return f
		}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOfficeItemWorld(t)
			f := w.openItem(w.editor, map[string]any{})
			f.saveAs(automaticSave, "one")
			tc.between(w, f).saveAs(automaticSave, "two")
			if w.versions() != tc.want {
				t.Fatalf("%d versions, want %d", w.versions(), tc.want)
			}
		})
	}
}

func TestAVersionNamesEveryoneWhoWorkedOnIt(t *testing.T) {
	w := newOfficeItemWorld(t)
	f, g, reader := w.openItem(w.editor, map[string]any{}), w.openItem(w.owner, map[string]any{}), w.openItem(w.viewer, map[string]any{})
	reader.info()
	f.saveAs(automaticSave, "one")
	g.saveAs(automaticSave, "two")
	list := w.viewer.ok("GET", w.item+"/versions", nil)["versions"].([]any)
	if len(list) != 2 {
		t.Fatalf("%d versions", len(list))
	}
	newest, first := list[0].(map[string]any), list[1].(map[string]any)
	names := map[string]bool{}
	for _, p := range newest["contributors"].([]any) {
		names[p.(map[string]any)["id"].(string)] = true
	}
	if !names[w.editor.id] || !names[w.owner.id] || len(names) != 2 || newest["state"] != "ready" {
		t.Errorf("the newest version is %v", newest)
	}
	if people := first["contributors"].([]any); len(people) != 0 {
		t.Errorf("a version from outside the engine names %v", people)
	}
	if got := w.scalar("SELECT uploaded_by::text FROM attachment_versions WHERE attachment_id = $1 AND number = 2", w.file); got != w.owner.id {
		t.Error("the author is not the person of the last save")
	}
	if got := w.scalar("SELECT updated_by::text FROM pages WHERE id = $1", w.page); got != w.owner.id {
		t.Error("the item is not dated by the save")
	}
}

// A token stays known for an hour after it ended, so someone who left can still be found there when a
// later version is made (D50).
func TestAVersionNamesNobodyWhoLeftBeforeItsWork(t *testing.T) {
	for name, tc := range map[string]struct {
		// How many minutes ago the version before was stored, the editor opened the file, and the
		// token of the owner ended.
		versionBefore, editorOpened, ownerLeft int
		namesOwner                             bool
	}{
		"who left before anyone came back":           {versionBefore: 180, editorOpened: 0, ownerLeft: 30},
		"who left before the version before it":      {versionBefore: 5, editorOpened: 60, ownerLeft: 10},
		"but who left after that and worked on this": {versionBefore: 20, editorOpened: 60, ownerLeft: 10, namesOwner: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOfficeItemWorld(t)
			w.openItem(w.owner, map[string]any{}).info()
			f := w.openItem(w.editor, map[string]any{})
			w.sql("UPDATE attachment_versions SET created_at = now() - make_interval(mins => $1)", tc.versionBefore)
			w.sql("UPDATE office_tokens SET created_at = now() - make_interval(mins => $1) WHERE user_id = $2", tc.editorOpened, w.editor.id)
			w.sql(`UPDATE office_tokens SET created_at = now() - interval '4 hours', expires_at = now() - make_interval(mins => $1), closing = true
				WHERE user_id = $2`, tc.ownerLeft, w.owner.id)
			f.saveAs(automaticSave, "one")
			f.saveAs(automaticSave, "two")
			w.wantVersions("two automatic saves", 2, "two")
			newest := w.viewer.ok("GET", w.item+"/versions", nil)["versions"].([]any)[0].(map[string]any)
			var names []string
			for _, p := range newest["contributors"].([]any) {
				names = append(names, p.(map[string]any)["id"].(string))
			}
			if !slices.Contains(names, w.editor.id) || slices.Contains(names, w.owner.id) != tc.namesOwner {
				t.Errorf("the version names %v; the editor is %s, the owner %s", names, w.editor.id, w.owner.id)
			}
		})
	}
}

// The time of a version moves on with every save that replaces it, or the engine and the check before
// a save would take two different files for one (D35).
func TestASaveOfWhatASaveReplacedIsRefused(t *testing.T) {
	w := newOfficeItemWorld(t)
	f, g := w.openItem(w.editor, map[string]any{}), w.openItem(w.owner, map[string]any{})
	f.saveAs(automaticSave, "one")
	old := f.stamp()
	g.saveAs(automaticSave, "two")
	headers := append(saveHeaders("", old), automaticSave, "true")
	got := w.send("POST", f.uri("/contents"), f.signed("/contents", headers...), strings.NewReader("three"))
	wantStatus(t, "a save of what is no longer there", got, http.StatusConflict)
	w.wantVersions("a save that was refused", 2, "two")
}

func TestAnUploadAndARestoreWaitForNobodyWhilePeopleEdit(t *testing.T) {
	w := newOfficeItemWorld(t)
	second := docxOf(t, "second")
	w.editor.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=other.DOCX", second)
	w.wantVersions("an upload", 2, second)
	f := w.openItem(w.editor, map[string]any{})
	wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
	removals := w.queuedRemovals()
	if out := w.owner.wantFile(http.StatusConflict, "PUT", w.item+"/file?filename=plan.docx", docxOf(t, "third")); errorCode(t, out) != "office_file_in_use" {
		t.Errorf("the refusal does not say why: %s", out)
	}
	if out := w.owner.want(http.StatusConflict, "POST", w.item+"/versions/1/restore", nil); errorCode(t, out) != "office_file_in_use" {
		t.Errorf("the refusal does not say why: %s", out)
	}
	w.wantVersions("refused while people edit", 2, second)
	if w.queuedRemovals() != removals {
		t.Error("the body was stored before it was refused")
	}
	wantStatus(t, "letting the lock go", f.lockCall("UNLOCK", "a"), 200)
	w.owner.want(http.StatusOK, "POST", w.item+"/versions/1/restore", nil)
	w.wantVersions("a restore", 3, docxOf(t, "zebrafish"))
	for _, number := range []string{"0", "9", "x", "-1"} {
		w.owner.want(http.StatusNotFound, "POST", w.item+"/versions/"+number+"/restore", nil)
	}
	w.quarantine(2, "rejected")
	w.owner.want(http.StatusNotFound, "POST", w.item+"/versions/2/restore", nil)
	w.wantVersions("restores that were refused", 3, docxOf(t, "zebrafish"))
}

// uploadSlowly starts an upload to the item of the world and returns when it was allowed and half of
// content was read.
func (w *officeItemWorld) uploadSlowly(u *user, content string) (body *slowBody, result <-chan error) {
	w.t.Helper()
	body = slowBodyOf(content[:len(content)/2], content[len(content)/2:])
	caller := officeCaller(u)
	return body, w.untilHalfway(body, func() error {
		_, err := w.app.Office().Upload(context.Background(), caller, uuid.MustParse(w.page), "plan.docx", body)
		return err
	})
}

func TestAnUploadIsRefusedWhenSomeoneStartsToEditDuringIt(t *testing.T) {
	w := newOfficeItemWorld(t)
	f := w.openItem(w.editor, map[string]any{})
	body, ended := w.uploadSlowly(w.owner, docxOf(t, "late"))
	wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
	close(body.rest)
	if err := <-ended; errorKindOf(err) != http.StatusConflict {
		t.Fatalf("the upload ended with %v, want a conflict", err)
	}
	w.wantVersions("an upload that met an editor", 1, docxOf(t, "zebrafish"))
}

func TestAfterARejectionTheNewestCleanVersionOpensToView(t *testing.T) {
	w := newOfficeItemWorld(t)
	w.editor.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=plan.docx", docxOf(t, "second"))
	w.quarantine(2, "pending")
	if out := w.editor.want(http.StatusNotFound, "POST", w.item+"/session", map[string]any{}); errorCode(t, out) != "file_being_scanned" {
		t.Errorf("while it waits: %s", out)
	}
	w.sql("UPDATE file_quarantine SET state = 'rejected'")
	f := w.openItem(w.editor, map[string]any{})
	if f.opened.Mode != officedocs.ModeView || f.opened.Version != 1 || f.opened.RejectedVersion != 2 {
		t.Fatalf("it opened as %+v", f.opened)
	}
	if got := f.read(); got.status != 200 || got.body != docxOf(t, "zebrafish") {
		t.Errorf("the engine read %d", got.status)
	}
	wantStatus(t, "a save of it", f.save("", "", "x"), 401)
	w.editor.want(http.StatusNotFound, "POST", w.item+"/session", map[string]any{"version": 2})
	if got := w.viewer.ok("GET", w.item, nil); got["state"] != "rejected" || got["clean_version"] != float64(1) || got["version"] != float64(2) {
		t.Errorf("the item is told as %v", got)
	}
	wantServed(w.env, w.viewer, w.item+"/file", docxOf(t, "zebrafish"))
	w.sql(`INSERT INTO file_quarantine (id, object_key, attachment_id, state)
		SELECT gen_random_uuid(), object_key, attachment_id, 'rejected' FROM attachment_versions WHERE attachment_id = $1 AND number = 1`, w.file)
	w.editor.want(http.StatusNotFound, "POST", w.item+"/session", map[string]any{})
	w.editor.want(http.StatusNotFound, "GET", w.item+"/file", nil)
}

// live counts the tokens of a person that still hold a place, for one file.
func (w *officeItemWorld) live(u *user, item string) int {
	w.t.Helper()
	return w.count(`SELECT count(*) FROM office_tokens t JOIN office_items o ON o.attachment_id = t.attachment_id
		WHERE t.user_id = $1 AND o.page_id = $2 AND NOT t.closing AND t.expires_at > now()`, u.id, strings.TrimPrefix(item, officeItemPath("")))
}

func TestLoadingATabAgainReplacesItsTokenAndCostsNoOtherTab(t *testing.T) {
	w := newOfficeItemWorld(t)
	items := []string{w.item}
	for _, title := range []string{"Two", "Three", "Four", "Five"} {
		items = append(items, officeItemPath(w.newItem(w.owner, w.space, title, "x")))
	}
	tabs := map[string]string{}
	for _, item := range items {
		tabs[item] = uuid.NewString()
		w.openItemAt(w.editor, item, map[string]any{"tab": tabs[item]})
	}
	before := w.openItemAt(w.editor, items[0], map[string]any{"tab": tabs[items[0]]})
	for range 6 {
		w.openItemAt(w.editor, items[0], map[string]any{"tab": tabs[items[0]]})
	}
	for i, item := range items {
		if got := w.live(w.editor, item); got != 1 {
			t.Errorf("file %d has %d live tokens, want 1", i+1, got)
		}
	}
	// The engine still saves with the token before, for a moment.
	wantStatus(t, "the token that was replaced", before.info(), 200)
	if left := w.count("SELECT count(*) FROM office_tokens WHERE closing AND expires_at > now() + interval '3 minutes'"); left != 0 {
		t.Errorf("%d replaced tokens live on", left)
	}
}

func TestAnotherTabFileLoginOrPersonKeepsItsToken(t *testing.T) {
	w := newOfficeItemWorld(t)
	tab := uuid.NewString()
	w.openItem(w.editor, map[string]any{"tab": tab})
	w.openItem(w.editor, map[string]any{"tab": uuid.NewString()})
	w.openItem(w.editor, map[string]any{})
	w.openItem(w.editor, map[string]any{})
	w.openItem(w.owner, map[string]any{"tab": tab})
	second := officeItemPath(w.newItem(w.owner, w.space, "Second", "x"))
	w.openItemAt(w.editor, second, map[string]any{"tab": tab})
	if got := w.live(w.editor, w.item); got != 4 {
		t.Errorf("%d live tokens of the editor, want 4", got)
	}
	if got := w.live(w.owner, w.item); got != 1 {
		t.Errorf("%d live tokens of the owner, want 1", got)
	}
	again := w.client()
	if got := w.login(again, w.editor.email, adminPassword); got != 200 {
		t.Fatal(got)
	}
	other := &user{e: w.env, c: again, id: w.editor.id, email: w.editor.email}
	w.sql("DELETE FROM office_tokens WHERE tab_id IS NULL")
	w.openItem(other, map[string]any{"tab": tab})
	if got := w.live(w.editor, w.item); got != 3 {
		t.Errorf("%d live tokens after another login opened the same tab, want 3", got)
	}
	w.editor.want(http.StatusBadRequest, "POST", w.item+"/session", map[string]any{"tab": "not an id"})
}

func TestLeavingATabLetsItsTokenGoAndNoApiTokenOpensOne(t *testing.T) {
	w := newOfficeItemWorld(t)
	f, g := w.openItem(w.editor, map[string]any{}), w.openItem(w.editor, map[string]any{})
	w.owner.want(http.StatusNoContent, "DELETE", w.item+"/session", map[string]any{"token": f.token})
	if got := w.live(w.editor, w.item); got != 2 {
		t.Fatal("another person let a token go")
	}
	w.editor.want(http.StatusNoContent, "DELETE", w.item+"/session", map[string]any{"token": f.token})
	if got := w.live(w.editor, w.item); got != 1 {
		t.Fatalf("%d live tokens after one tab left", got)
	}
	wantStatus(t, "the other tab", g.info(), 200)

	secret := w.owner.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"read", "write"}})["secret"].(string)
	if status, out := w.bearer("GET", w.item, secret, ""); status != http.StatusOK {
		t.Errorf("a token reads an item: %d %s", status, out)
	}
	if status, out := w.bearer("POST", w.item+"/session", secret, "{}"); status != http.StatusForbidden {
		t.Errorf("an API token opened the editor: %d %s", status, out)
	}
}

func TestTrashingAnOfficeDocumentEndsItsSessionAndRestoringKeepsItsFile(t *testing.T) {
	w := newOfficeItemWorld(t)
	folder := w.owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": w.space, "title": "Group", "kind": "folder"})["id"].(string)
	w.owner.ok("POST", "/api/v1/pages/"+w.page+"/move", map[string]any{"parent_id": folder})
	f := w.openItem(w.editor, map[string]any{})
	f.saveAs("", "second")
	stamp := f.stamp()
	w.owner.ok("DELETE", "/api/v1/pages/"+folder, nil)
	wantStatus(t, "a save after the item went to the trash", f.save("", stamp, "late"), 401)
	if n := len(w.auditDetails("office.session_ended")); n != 1 {
		t.Errorf("%d ends of a session are recorded, want 1", n)
	}
	w.owner.want(http.StatusNotFound, "GET", w.item, nil)
	w.owner.want(http.StatusNotFound, "GET", w.item+"/file", nil)

	items := w.owner.ok("GET", "/api/v1/spaces/"+w.space+"/trash", nil)["items"].([]any)
	w.owner.ok("POST", "/api/v1/trash/"+items[0].(map[string]any)["id"].(string)+"/restore", nil)
	w.wantVersions("after a restore", 2, "second")
	wantStatus(t, "the old token after a restore", f.save("", stamp, "late"), 401)
	w.openItem(w.editor, map[string]any{}).saveAs("", "third")
	w.wantVersions("a save after a restore", 3, "third")

	keys := w.count("SELECT count(DISTINCT object_key) FROM attachment_versions WHERE attachment_id = $1", w.file)
	removals := w.queuedRemovals()
	w.owner.ok("DELETE", "/api/v1/pages/"+w.page, nil)
	items = w.owner.ok("GET", "/api/v1/spaces/"+w.space+"/trash", nil)["items"].([]any)
	w.owner.ok("DELETE", "/api/v1/trash/"+items[0].(map[string]any)["id"].(string), nil)
	for _, table := range []string{"office_items", "office_versions", "attachments", "attachment_versions"} {
		column := "attachment_id"
		if table == "attachments" {
			column = "id"
		}
		if n := w.count("SELECT count(*) FROM "+table+" WHERE "+column+" = $1", w.file); n != 0 {
			t.Errorf("%d rows of %s are left after a purge", n, table)
		}
	}
	if got := w.queuedRemovals() - removals; got != keys {
		t.Errorf("%d files are queued for removal, want %d", got, keys)
	}
}

func TestACopyAndAMoveKeepAnOfficeDocumentWhole(t *testing.T) {
	w := newOfficeItemWorld(t)
	w.editor.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=plan.docx", docxOf(t, "second"))
	w.editor.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=plan.docx", docxOf(t, "third"))
	w.quarantine(3, "rejected")
	target, _ := w.owner.space("OTH")
	copied := w.owner.ok("POST", "/api/v1/pages/"+w.page+"/copy", map[string]any{"space_id": target})["id"].(string)
	item := w.owner.ok("GET", officeItemPath(copied), nil)
	if item["version"] != float64(1) || item["state"] != "ready" || item["format"] != "text" || item["space_id"] != target {
		t.Errorf("the copy is %v", item)
	}
	wantServed(w.env, w.owner, officeItemPath(copied)+"/file", docxOf(t, "second"))
	if w.fileOf(copied) == w.file {
		t.Fatal("the copy shares the file of the original")
	}
	w.runTask("read-office-words")
	if out := w.owner.want(http.StatusOK, "GET", "/api/v1/search?q=second", nil); !strings.Contains(out, copied) {
		t.Error("the words of the copy are not found")
	}
	w.viewer.want(http.StatusNotFound, "GET", officeItemPath(copied), nil)

	w.owner.ok("POST", "/api/v1/pages/"+w.page+"/move", map[string]any{"space_id": target})
	if got := w.owner.ok("GET", w.item, nil); got["space_id"] != target || got["version"] != float64(3) {
		t.Errorf("the moved item is %v", got)
	}
	w.viewer.want(http.StatusNotFound, "GET", w.item, nil)
	w.viewer.want(http.StatusNotFound, "GET", w.item+"/file", nil)
	w.viewer.want(http.StatusNotFound, "GET", contentOf(w.file), nil)
}

func TestAnOfficeDocumentIsNotMovedOrCopiedIntoAControlledSpace(t *testing.T) {
	w := newOfficeItemWorld(t)
	controlled, _ := w.owner.space("CTL")
	controlSpace(w.owner, controlled)
	folder := w.owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": w.space, "title": "Group", "kind": "folder"})["id"].(string)
	w.owner.ok("POST", "/api/v1/pages/"+w.page+"/move", map[string]any{"parent_id": folder})
	for _, id := range []string{w.page, folder} {
		w.owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+id+"/move", map[string]any{"space_id": controlled})
		w.owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+id+"/copy", map[string]any{"space_id": controlled, "include_children": true})
	}
	w.owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+w.page+"/save-as-template", map[string]any{"name": "Plan"})
}

// A save holds the page, the file and the session, in that order. A trash, a move and an upload take
// the same rows, so any other order would lock two of them against each other (D52).
func TestASaveNeverLocksItselfAgainstWhatElseHappensToTheItem(t *testing.T) {
	for name, change := range map[string]func(w *officeItemWorld, target string) (int, string){
		"a move": func(w *officeItemWorld, target string) (int, string) {
			return w.owner.do("POST", "/api/v1/pages/"+w.page+"/move", map[string]any{"space_id": target})
		},
		"a rename": func(w *officeItemWorld, _ string) (int, string) {
			return w.owner.do("PATCH", "/api/v1/pages/"+w.page, map[string]any{"title": "Renamed"})
		},
		"a trash": func(w *officeItemWorld, _ string) (int, string) {
			return w.owner.do("DELETE", "/api/v1/pages/"+w.page, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOfficeItemWorld(t)
			target, _ := w.owner.space("OTH")
			f := w.openItem(w.owner, map[string]any{})
			body, result := f.saveSlowly("", f.stamp())
			w.slowInserts("attachment_versions", 0.5)
			close(body.rest)
			w.waitForASleepingStatement()
			if status, out := change(w, target); status < 200 || status > 299 {
				t.Errorf("the change that came second: %d %s", status, out)
			}
			if err := <-result; err != nil {
				t.Fatalf("the save that came first ended with %v", err)
			}
			if w.versions() != 2 {
				t.Fatalf("%d versions, want 2", w.versions())
			}
		})
	}
}
