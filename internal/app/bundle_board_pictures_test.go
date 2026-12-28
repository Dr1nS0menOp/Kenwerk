// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A bundle and the pictures inside its whiteboards, which no scanner sees (spec 111, D21).

// boardWithPicture is a drawing with one picture inside it.
func boardWithPicture() string {
	return strings.Replace(drawingOf("zebrafish"), `style="rounded=0;"`, `style="shape=image;image=data:image/png,iVBORw0KGgo=;"`, 1)
}

// importRows counts what an import can leave: spaces, pages, versions and files.
func importRows(e *env) int {
	e.t.Helper()
	var n int
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT (SELECT count(*) FROM spaces) + (SELECT count(*) FROM pages)
		+ (SELECT count(*) FROM page_versions) + (SELECT count(*) FROM attachments)`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// importCopy brings a bundle of the space of s in again as a copy, and answers the run after it.
func (s *scannerSetup) importCopy() map[string]any {
	s.t.Helper()
	status, got := s.admin.post("/api/v1/admin/bundles?filename=b.zip", bundleOf(s.t, s.owner, s.space))
	if status != http.StatusAccepted {
		s.t.Fatalf("%d %v", status, got)
	}
	s.runJobs()
	id := got["id"].(string)
	s.admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "COPY"})
	return s.admin.carryOut(id)
}

// addBoard puts a whiteboard in the space of s.
func (s *scannerSetup) addBoard(drawing string) string {
	s.t.Helper()
	body := whiteboardBody(s.space)
	body["diagram"] = drawing
	return s.owner.ok("POST", "/api/v1/pages", body)["id"].(string)
}

// wantPicturesRefused fails unless the import was refused for its pictures and left nothing.
func (s *scannerSetup) wantPicturesRefused() {
	s.t.Helper()
	before := importRows(s.env)
	run := s.importCopy()
	report := run["report"].(map[string]any)
	if run["state"] != "failed" || report["reason_code"] != "board_pictures_not_scanned" {
		s.t.Fatalf("the pictures of a whiteboard came in unscanned: %+v", run)
	}
	if reason, _ := report["reason"].(string); !strings.Contains(reason, "make the bundle again") {
		s.t.Errorf("the refusal does not say what to do: %q", reason)
	}
	if after := importRows(s.env); after != before {
		s.t.Errorf("a refused import left %d rows", after-before)
	}
}

func TestABundleWithPicturesOnAWhiteboardIsRefusedWhileFilesAreScanned(t *testing.T) {
	s := newScannerSetup(t, withDrawingService)
	s.addBoard(boardWithPicture())
	s.wantPicturesRefused()
}

// Readers can open every version, so a picture in an older one counts too.
func TestAPictureInTheHistoryOfAWhiteboardKeepsItsBundleOut(t *testing.T) {
	s := newScannerSetup(t, withDrawingService)
	board := s.addBoard(boardWithPicture())
	plain, err := json.Marshal(boardText("zebrafish"))
	if err != nil {
		t.Fatal(err)
	}
	s.sql(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id)
		SELECT gen_random_uuid(), origin_instance_id, page_id, 2, title, $1, schema_version, author_id FROM page_versions WHERE page_id = $2`, plain, board)
	s.sql(`UPDATE pages SET current_version = 2 WHERE id = $1`, board)
	s.wantPicturesRefused()
}

func TestABundleWithAWhiteboardWithoutPicturesComesInWhileFilesAreScanned(t *testing.T) {
	s := newScannerSetup(t, withDrawingService)
	s.addBoard(drawingOf("zebrafish"))
	if run := s.importCopy(); run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
}

func TestABundleWithPicturesOnAWhiteboardComesInWithoutAScanner(t *testing.T) {
	s := newScannerSetup(t, withDrawingService)
	setScanning(s.admin, false)
	s.addBoard(boardWithPicture())
	if run := s.importCopy(); run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
}
