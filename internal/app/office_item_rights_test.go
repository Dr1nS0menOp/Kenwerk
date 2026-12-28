// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"slices"
	"testing"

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
