// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/officedocs"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Who changes the file of an office document, and when that is decided (spec 126, D37, D47, D48).

// rightsToChange are the two rights a change of the file takes.
var rightsToChange = []string{permissions.PageEdit, permissions.AttachmentAdd}

// takeRight leaves the editor of the world every right of an editor but one.
func (w *officeItemWorld) takeRight(missing string) {
	w.t.Helper()
	rights := slices.DeleteFunc(slices.Clone(permissions.Templates[permissions.TemplateEditor]), func(p string) bool { return p == missing })
	grantExactly(w.owner, w.space, w.editor.id, rights...)
}

func TestChangingTheFileOfAnOfficeDocumentTakesBothRights(t *testing.T) {
	for _, missing := range rightsToChange {
		t.Run("without "+missing, func(t *testing.T) {
			w := newOfficeItemWorld(t)
			w.takeRight(missing)
			w.editor.wantFile(http.StatusForbidden, "PUT", w.item+"/file?filename=plan.docx", docxOf(t, "second"))
			w.editor.want(http.StatusForbidden, "POST", w.item+"/versions/1/restore", nil)
			w.wantVersions("changes that were refused", 1, docxOf(t, "zebrafish"))
		})
	}
}

// routeCall is a request to the API and the status it is answered with.
type routeCall struct {
	method, path string
	body         any
	want         int
}

// callsThatChangeTheFile are the requests that would change, replace, move or remove the file of the
// item, with what someone who may only view it is answered. Loose is a file on the page other.
func (w *officeItemWorld) callsThatChangeTheFile(loose, other string) []routeCall {
	const refused = http.StatusForbidden
	page, file := "/api/v1/pages/"+w.page, "/api/v1/attachments/"+w.file
	text := map[string]any{"title": "Changed", "document": docOf(paraOf(textOf("x"))), "base_version": 1}
	toOther, toItem := map[string]any{"page_id": other}, map[string]any{"page_id": w.page}
	return []routeCall{
		{"POST", w.item + "/versions/1/restore", nil, refused},
		{"PATCH", file, map[string]any{"filename": "other.docx"}, refused},
		{"DELETE", file, nil, refused},
		{"DELETE", file + "/versions/1", nil, refused},
		{"POST", file + "/versions/1/current", nil, refused},
		{"POST", file + "/move", toOther, refused},
		{"POST", "/api/v1/attachments/" + loose + "/move", toItem, refused},
		{"POST", "/api/v1/attachments/" + loose + "/copy", toItem, refused},
		{"POST", "/api/v1/spaces/" + w.space + "/files/delete", map[string]any{"ids": []string{w.file}}, refused},
		{"PUT", page + "/draft", text, refused},
		{"POST", page + "/publish", text, refused},
		{"PATCH", page, map[string]any{"title": "Changed"}, refused},
		{"POST", page + "/kind", map[string]any{"kind": "page"}, refused},
		{"POST", page + "/versions/1/restore", nil, refused},
		{"POST", page + "/move", map[string]any{"parent_id": other}, refused},
		{"POST", page + "/archive", map[string]any{}, refused},
		{"DELETE", page, nil, refused},
	}
}

func TestWhoMayOnlyViewAnOfficeDocumentChangesItsFileOnNoRoute(t *testing.T) {
	w := newOfficeItemWorld(t)
	other := w.owner.page(w.space, nil, "Words", "text")
	loose := w.owner.file(other, "loose.docx", "loose")
	for _, call := range w.callsThatChangeTheFile(loose, other) {
		if status, out := w.viewer.do(call.method, call.path, call.body); status != call.want {
			t.Errorf("%s %s: %d %s, want %d", call.method, call.path, status, out, call.want)
		}
	}
	for method, path := range map[string]string{"PUT": w.item + "/file?filename=plan.docx",
		"POST": "/api/v1/attachments/" + w.file + "/versions?filename=plan.docx"} {
		w.viewer.wantFile(http.StatusForbidden, method, path, docxOf(t, "second"))
	}
	w.viewer.wantFile(http.StatusForbidden, "POST", "/api/v1/pages/"+w.page+"/attachments?filename=second.docx", "second")
	// These answer for each object by itself, and leave out what the person may not change.
	if out := w.viewer.ok("POST", "/api/v1/pages/bulk-move", map[string]any{"page_ids": []string{w.page}, "parent_id": other}); out["moved"] != float64(0) {
		t.Errorf("moving several pages: %v", out)
	}
	if out := w.viewer.ok("POST", "/api/v1/pages/"+w.page+"/attachments/clear-up", nil); out["deleted"] != float64(0) {
		t.Errorf("clearing up: %v", out)
	}
	w.wantUntouched("after every request of a viewer")
}

func TestWhoMayOnlyViewAnOfficeDocumentChangesItsFileInNoEngineAndThroughNoAssistant(t *testing.T) {
	w := newOfficeItemWorld(t)
	f := w.openItem(w.viewer, map[string]any{})
	if f.opened.Mode != officedocs.ModeView {
		t.Fatalf("a viewer opens to %s", f.opened.Mode)
	}
	wantStatus(t, "a save", f.save("", f.stamp(), docxOf(t, "second")), http.StatusUnauthorized)
	wantStatus(t, "a lock", f.lockCall("LOCK", "a"), http.StatusUnauthorized)
	token := assistantToken(w.viewer, []string{"content:read", "content:write"}, "")
	out, failed := w.mcpClient(token, everyChoosableScope).call("upload_office_version", map[string]any{"page_id": w.page,
		"filename": "plan.docx", "content": base64.StdEncoding.EncodeToString([]byte(docxOf(t, "second")))})
	if !failed || !strings.Contains(out, "forbidden") {
		t.Errorf("the tool of an assistant answers %q, failed: %v", out, failed)
	}
	w.wantUntouched("after the engine and an assistant")
}

// wantUntouched fails unless the item is as it was made: its one file, the name of that and its place.
func (w *officeItemWorld) wantUntouched(what string) {
	w.t.Helper()
	w.wantVersions(what, 1, docxOf(w.t, "zebrafish"))
	if w.count(`SELECT count(*) FROM pages p JOIN attachments a ON a.page_id = p.id
		WHERE p.id = $1 AND p.title = 'Quarterly plan' AND p.kind = 'office' AND p.parent_id IS NULL`, w.page) != 1 {
		w.t.Fatalf("%s: the item, its name, its place or its number of files changed", what)
	}
}

// Storing a large body takes long, so the rights are asked again when it is in.
func TestAnUploadIsRefusedWhenARightGoesDuringIt(t *testing.T) {
	for _, missing := range rightsToChange {
		t.Run("without "+missing, func(t *testing.T) {
			w := newOfficeItemWorld(t)
			body, ended := w.uploadSlowly(w.editor, docxOf(t, "late"))
			removals := w.queuedRemovals()
			w.takeRight(missing)
			close(body.rest)
			if err := <-ended; errorKindOf(err) != http.StatusForbidden {
				t.Fatalf("the upload ended with %v, want that it is forbidden", err)
			}
			w.wantVersions("an upload that was refused", 1, docxOf(t, "zebrafish"))
			if w.queuedRemovals() != removals+1 {
				t.Error("the bytes of the refused upload stay behind")
			}
		})
	}
}

// The files screen of a space deletes many files at once. It takes no file away from an item.
func TestDeletingManyFilesLeavesTheFileOfAnOfficeDocument(t *testing.T) {
	w := newOfficeItemWorld(t)
	loose := w.owner.file(w.owner.page(w.space, nil, "Words", "text"), "loose.docx", "loose")
	out := w.owner.ok("POST", "/api/v1/spaces/"+w.space+"/files/delete", map[string]any{"ids": []string{w.file, loose}})
	if out["deleted"] != float64(1) || out["skipped"] != float64(1) {
		t.Errorf("the answer is %v", out)
	}
	w.wantVersions("after many files were deleted", 1, docxOf(t, "zebrafish"))
}
