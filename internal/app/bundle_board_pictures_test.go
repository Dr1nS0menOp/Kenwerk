// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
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

// bundledPage and bundledVersion are what these tests read of a page in a bundle.
type bundledPage struct {
	Kind     string           `json:"kind"`
	Versions []bundledVersion `json:"versions"`
}

type bundledVersion struct {
	Number   int             `json:"number"`
	Document json.RawMessage `json:"document"`
}

// bundleWithPicturesIn makes a bundle of the space of s, and fails unless exactly the versions named
// hold the picture of boardWithPicture. Without this an import of no picture would pass for one.
func (s *scannerSetup) bundleWithPicturesIn(versions ...int) []byte {
	s.t.Helper()
	bundle := bundleOf(s.t, s.owner, s.space)
	var pages []bundledPage
	if err := json.Unmarshal([]byte(zipNames(s.t, bundle)["pages.json"]), &pages); err != nil {
		s.t.Fatal(err)
	}
	var pictured []int
	for _, page := range pages {
		for _, v := range page.Versions {
			if page.Kind == "whiteboard" && strings.Contains(string(v.Document), "data:image/png,iVBORw0KGgo=") {
				pictured = append(pictured, v.Number)
			}
		}
	}
	if !slices.Equal(pictured, versions) {
		s.t.Fatalf("the bundle holds a picture in the versions %v, want %v", pictured, versions)
	}
	return bundle
}

// importCopy brings a bundle of the space of s in as a copy, and answers the run after it.
func (s *scannerSetup) importCopy(bundle []byte) map[string]any {
	s.t.Helper()
	status, got := s.admin.post("/api/v1/admin/bundles?filename=b.zip", bundle)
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

// addUnscannedBoard puts a whiteboard in the space of s whose first version holds a picture. With
// the scanner on that version would be empty until the picture passed (spec 128, D96), so the board
// is from before the scanner was turned on.
func (s *scannerSetup) addUnscannedBoard() string {
	s.t.Helper()
	setScanning(s.admin, false)
	board := s.addBoard(boardWithPicture())
	setScanning(s.admin, true)
	return board
}

// wantPicturesRefused fails unless the import of a bundle was refused for its pictures and left
// nothing.
func (s *scannerSetup) wantPicturesRefused(bundle []byte) {
	s.t.Helper()
	before := importRows(s.env)
	run := s.importCopy(bundle)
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
	s.addUnscannedBoard()
	s.wantPicturesRefused(s.bundleWithPicturesIn(1))
}

// Readers can open every version, so a picture in an older one counts too.
func TestAPictureInTheHistoryOfAWhiteboardKeepsItsBundleOut(t *testing.T) {
	s := newScannerSetup(t, withDrawingService)
	board := s.addUnscannedBoard()
	plain, err := json.Marshal(boardText("zebrafish"))
	if err != nil {
		t.Fatal(err)
	}
	s.sql(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id)
		SELECT gen_random_uuid(), origin_instance_id, page_id, 2, title, $1, schema_version, author_id FROM page_versions WHERE page_id = $2`, plain, board)
	s.sql(`UPDATE pages SET current_version = 2 WHERE id = $1`, board)
	s.wantPicturesRefused(s.bundleWithPicturesIn(1))
}

func TestABundleWithAWhiteboardWithoutPicturesComesInWhileFilesAreScanned(t *testing.T) {
	s := newScannerSetup(t, withDrawingService)
	s.addBoard(drawingOf("zebrafish"))
	if run := s.importCopy(s.bundleWithPicturesIn()); run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
}

func TestABundleWithPicturesOnAWhiteboardComesInWithoutAScanner(t *testing.T) {
	s := newScannerSetup(t, withDrawingService)
	setScanning(s.admin, false)
	s.addBoard(boardWithPicture())
	if run := s.importCopy(s.bundleWithPicturesIn(1)); run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
}
