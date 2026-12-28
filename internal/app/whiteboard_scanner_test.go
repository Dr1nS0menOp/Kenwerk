// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/virusscan/virusscantest"
)

// The pictures inside a whiteboard and the virus scanner (spec 128, 6.5 and D91 to D96).

// badPicture is the word the stand-in for the scanner finds a virus in.
const badPicture = "infected"

// pictureBoard is a drawing with the word as a text and a picture that holds seed.
func pictureBoard(word, seed string) string {
	svg := `<svg xmlns="http://www.w3.org/2000/svg"><title>` + seed + `</title></svg>`
	cell := `<mxCell id="pic" value="" style="shape=image;image=data:image/svg+xml,` + base64.StdEncoding.EncodeToString([]byte(svg)) +
		`;" vertex="1" parent="1"><mxGeometry width="9" height="9" as="geometry"/></mxCell>`
	return strings.Replace(drawingOf(word), "</root>", cell+"</root>", 1)
}

// scannedBoard is a board of an installation with the scanner on.
type scannedBoard struct {
	*boardSetup
	admin *user
	clamd *virusscantest.Clamd
}

func newScannedBoard(t *testing.T) *scannedBoard {
	t.Helper()
	clamd := virusscantest.NewClamd(t)
	clamd.Answer(func(file []byte) string {
		if bytes.Contains(file, []byte(badPicture)) {
			return "stream: Test.Virus FOUND"
		}
		return "stream: OK"
	})
	s := newScannerSetup(t, func(c *config.Config) {
		withScanner(clamd.Address)(c)
		withDrawingService(c)
	})
	b := &boardSetup{env: s.env, owner: s.owner, space: s.space,
		editor: s.user("editor@example.com", identity.PermUseProduct), viewer: s.user("viewer@example.com", identity.PermUseProduct)}
	b.owner.grant(b.space, "user", b.editor.id, permissions.TemplateEditor)
	b.owner.grant(b.space, "user", b.viewer.id, permissions.TemplateViewer)
	b.addBoard()
	return &scannedBoard{boardSetup: b, admin: s.admin, clamd: clamd}
}

func (b *scannedBoard) scan() {
	b.t.Helper()
	b.runTask("scan-files")
}

func (b *scannedBoard) hidden(id string) int {
	b.t.Helper()
	return b.count("SELECT count(*) FROM attachments WHERE page_id = $1 AND status = 'hidden'", id)
}

// wantPictures fails unless an answer names the pictures it waits for by their states.
func wantPictures(t *testing.T, answer map[string]any, states ...string) {
	t.Helper()
	list, _ := answer["pictures"].([]any)
	if len(list) != len(states) {
		t.Fatalf("the pictures are %v, want %v", list, states)
	}
	for i, state := range states {
		picture := list[i].(map[string]any)
		if shapes, _ := picture["shapes"].([]any); picture["state"] != state || len(shapes) != 1 || shapes[0] != "pic" {
			t.Fatalf("picture %d is %v, want %s", i, picture, state)
		}
	}
}

func TestANewPictureKeepsItsSaveFromReadersUntilItIsScanned(t *testing.T) {
	b := newScannedBoard(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "clean")
	saved := b.editor.ok("PUT", b.path+"/working", saveOf(token, pictureBoard("pictured", "a")))
	wantPictures(t, saved, "pending")
	b.wantShown("clean")
	if b.hidden(b.id) != 1 {
		t.Fatal("the picture is no hidden file of the board")
	}
	// No list shows it, and the scanner's worker reads it as it reads any file.
	if out := b.viewer.want(http.StatusOK, "GET", "/api/v1/pages/"+b.id+"/attachments", nil); strings.Contains(out, "board/") {
		t.Errorf("the files of the page show the picture: %s", out)
	}
	b.scan()
	if n := len(b.clamd.Scanned()); n != 1 {
		t.Fatalf("the scanner read %d files", n)
	}
	b.wantShown("clean")
	wantPictures(t, b.editor.ok("PUT", b.path+"/lock", map[string]any{"token": token}))
	b.wantShown("pictured")

	// A picture that passed is not read again, however often the board is saved.
	wantPictures(t, b.editor.ok("PUT", b.path+"/working", saveOf(token, pictureBoard("again", "a"))))
	b.wantShown("again")
	if b.hidden(b.id) != 1 {
		t.Error("the same picture is stored twice")
	}
}

func TestARejectedPictureNeverReachesReadersOrAVersion(t *testing.T) {
	b := newScannedBoard(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "clean")
	b.editor.ok("PUT", b.path+"/working", saveOf(token, pictureBoard("pictured", badPicture)))
	b.scan()
	b.sweep()
	wantPictures(t, b.editor.ok("PUT", b.path+"/lock", map[string]any{"token": token}), "rejected")
	b.wantShown("clean")
	// Saving it once more does not bring it in.
	wantPictures(t, b.editor.ok("PUT", b.path+"/working", saveOf(token, pictureBoard("pictured", badPicture))), "rejected")
	b.wantShown("clean")
	b.release(b.editor, token)
	b.wantVersions(2)
	b.wantInVersion(2, "clean")
	b.wantShown("clean")
	b.sql("UPDATE whiteboard_working SET latest_saved_at = now() - interval '6 minutes', session_started_at = now() - interval '31 minutes'")
	b.sweep()
	b.wantVersions(2)

	// The next editor starts from the latest work, and is told which shape to take out.
	session := b.owner.ok("POST", b.path+"/lock", map[string]any{})
	wantPictures(t, session, "rejected")
	if !strings.Contains(session["diagram"].(string), "pictured") {
		t.Errorf("the next editor starts from %v", session["diagram"])
	}
	wantPictures(t, b.save(b.owner, session["token"].(string), "without"))
	b.wantShown("without")
}

// The sweep brings a save to readers when its picture passed while nobody was editing.
func TestTheSweepShowsASaveWhosePicturePassed(t *testing.T) {
	b := newScannedBoard(t)
	token := b.take(b.editor)
	b.editor.ok("PUT", b.path+"/working", saveOf(token, pictureBoard("pictured", "a")))
	b.release(b.editor, token)
	b.wantVersions(1)
	b.sweep()
	b.wantShown("first")
	b.scan()
	b.sweep()
	b.wantShown("pictured")
	b.sql("UPDATE whiteboard_working SET latest_saved_at = now() - interval '6 minutes'")
	b.sweep()
	b.wantVersions(2)
}

// What a session left becomes a version before a write through the API replaces it, however the
// session ended, whatever the scanner and the sweep did since, and also when the same person writes.
// While the picture waits there can be no version, so the write is refused.
func TestAnAPIWriteNeverReplacesWhatASessionLeft(t *testing.T) {
	b := newScannedBoard(t)
	released := func(token string) { b.release(b.editor, token) }
	leaseOut := func(string) { b.lapse() }
	refused := func(writer *user) {
		wantRefused(writer, http.StatusConflict, "pictures_held", "PUT", b.path+"/diagram", map[string]any{"diagram": drawingOf("over")})
		b.wantVersions(1)
		b.scan()
	}
	passed := func(*user) { b.scan() }
	swept := func(*user) { b.scan(); b.sweep() }
	for _, c := range []struct {
		name  string
		end   func(token string)
		since func(writer *user)
	}{
		{"released, the picture waits", released, refused},
		{"released, the picture passed", released, passed},
		{"released, the picture passed and the sweep ran", released, swept},
		{"the lease ran out, the picture waits", leaseOut, refused},
		{"the lease ran out, the picture passed", leaseOut, passed},
		{"the lease ran out, the picture passed and the sweep ran", leaseOut, swept},
	} {
		for _, writer := range []*user{b.editor, b.owner} {
			t.Logf("%s, and %s writes", c.name, writer.id)
			b.addBoard()
			token := b.take(b.editor)
			b.editor.ok("PUT", b.path+"/working", saveOf(token, pictureBoard("pictured", "a")))
			c.end(token)
			c.since(writer)
			writer.ok("PUT", b.path+"/diagram", map[string]any{"diagram": drawingOf("over")})
			b.wantVersions(2)
			if author, _ := b.wantInVersion(2, "pictured"); author != b.editor.id {
				t.Errorf("version 2 is by %s", author)
			}
			b.wantShown("over")
		}
	}
}

// A write through the API that waits for a picture is not replaced either, not even by its writer.
func TestAWriteThatWaitsForAPictureIsNotReplacedByItsWriter(t *testing.T) {
	b := newScannedBoard(t)
	b.owner.ok("PUT", b.path+"/diagram", map[string]any{"diagram": pictureBoard("pictured", "a")})
	over := map[string]any{"diagram": drawingOf("over")}
	wantRefused(b.owner, http.StatusConflict, "pictures_held", "PUT", b.path+"/diagram", over)
	b.scan()
	b.owner.ok("PUT", b.path+"/diagram", over)
	b.wantInVersion(2, "pictured")
	b.wantShown("over")
}

// While a picture waits or was rejected, its save is in no version, so nothing replaces it but the
// screen of someone who has it before them.
func TestASaveThatWaitsForAPictureIsNeverReplacedUnseen(t *testing.T) {
	b := newScannedBoard(t)
	token := b.take(b.editor)
	b.editor.ok("PUT", b.path+"/working", saveOf(token, pictureBoard("pictured", badPicture)))
	b.release(b.editor, token)
	// Only of a rejected picture does the answer say how to go on: one that waits needs nobody.
	refused := func(namesWayOut bool) {
		t.Helper()
		for _, answer := range []string{
			b.editor.want(http.StatusConflict, "PUT", b.path+"/diagram", map[string]any{"diagram": drawingOf("over")}),
			b.owner.want(http.StatusConflict, "POST", b.path+"/elements", elementsOf("added")),
			b.owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+b.id+"/versions/1/restore", map[string]any{}),
		} {
			refusalDetails(t, "pictures_held", answer)
			if strings.Contains(answer, "take the lock and save the whiteboard without the rejected picture") != namesWayOut {
				t.Errorf("names the way out: want %v: %s", namesWayOut, answer)
			}
		}
		b.wantVersions(1)
	}
	refused(false)
	b.scan()
	refused(true)
	session := b.owner.ok("POST", b.path+"/lock", map[string]any{})
	if !strings.Contains(session["diagram"].(string), "pictured") {
		t.Fatalf("the save is gone: %v", session["diagram"])
	}
	token = session["token"].(string)
	b.save(b.owner, token, "without")
	b.release(b.owner, token)
	b.owner.ok("PUT", b.path+"/diagram", map[string]any{"diagram": drawingOf("over")})
	b.wantInVersion(2, "without")
}

// A picture that waits keeps the last clean save for readers, not the one before the wait began.
func TestReadersKeepTheLastCleanSaveOverManyThatWait(t *testing.T) {
	b := newScannedBoard(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "clean")
	first := b.viewer.ok("GET", b.path, nil)
	for _, seed := range []string{"a", "b"} {
		b.editor.ok("PUT", b.path+"/working", saveOf(token, pictureBoard("pictured", seed)))
		b.wantShown("clean")
	}
	if now := b.viewer.ok("GET", b.path, nil); now["saved_at"] != first["saved_at"] {
		t.Errorf("readers are told of a save they cannot see: %v, then %v", first, now)
	}
}

func TestANewBoardWithAPictureStartsEmptyWhileTheScannerIsOn(t *testing.T) {
	b := newScannedBoard(t)
	body := map[string]any{"space_id": b.space, "title": "Drawn", "kind": "whiteboard", "diagram": pictureBoard("pictured", "a")}
	b.id = b.owner.ok("POST", "/api/v1/pages", body)["id"].(string)
	b.path = "/api/v1/whiteboards/" + b.id
	if out := b.viewer.want(http.StatusOK, "GET", b.path+"/diagram", nil); strings.Contains(out, "pictured") {
		t.Fatal("readers see a picture that was not scanned")
	}
	b.scan()
	b.sweep()
	b.wantShown("pictured")
}

func TestARestoreWaitsForTheScannerAndRefusesARejectedPicture(t *testing.T) {
	b := newScannedBoard(t)
	setScanning(b.admin, false)
	token := b.take(b.editor)
	b.editor.ok("PUT", b.path+"/working", saveOf(token, pictureBoard("pictured", badPicture)))
	b.release(b.editor, token)
	b.wantInVersion(2, "pictured")
	if b.hidden(b.id) != 0 {
		t.Fatal("a hidden file is made while the scanner is off")
	}
	setScanning(b.admin, true)
	// The session brings the picture to the scanner and leaves without it, so only the version holds it.
	token = b.take(b.editor)
	b.editor.ok("PUT", b.path+"/working", saveOf(token, pictureBoard("again", badPicture)))
	b.save(b.editor, token, "without")
	b.release(b.editor, token)
	restore := "/api/v1/pages/" + b.id + "/versions/2/restore"
	wantRefused(b.owner, http.StatusConflict, "pictures_held", "POST", restore, map[string]any{})
	b.scan()
	wantRefused(b.owner, http.StatusConflict, "pictures_held", "POST", restore, map[string]any{})
	b.wantShown("without")
	b.owner.ok("POST", "/api/v1/pages/"+b.id+"/versions/1/restore", map[string]any{})
	b.wantShown("first")
}

// A save that began while the scanner was off, and is stored once it is on, waits for the scanner.
func TestASaveThatWaitedWhileTheScannerWasTurnedOnIsScanned(t *testing.T) {
	b := newScannedBoard(t)
	setScanning(b.admin, false)
	token := b.take(b.editor)
	tx, pid := b.holdPage()
	call := b.editor.later("PUT", b.path+"/working", saveOf(token, pictureBoard("pictured", "a")))
	b.blockedBy(pid)
	setScanning(b.admin, true)
	commit(t, tx)
	if got := <-call; got.status != http.StatusOK || !strings.Contains(got.body, `"state":"pending"`) {
		t.Fatalf("got %+v", got)
	}
	b.wantShown("first")
}

// A hidden file follows its board: into another space and out with a purge, but not into a copy.
func TestHiddenPicturesFollowTheirBoard(t *testing.T) {
	b := newScannedBoard(t)
	owner := b.owner
	owner.ok("PUT", b.path+"/diagram", map[string]any{"diagram": pictureBoard("pictured", "a")})
	copied := owner.ok("POST", "/api/v1/pages/"+b.id+"/copy", map[string]any{})["id"].(string)
	if b.hidden(copied) != 0 {
		t.Error("the copy took the hidden file")
	}
	other, _ := owner.space("OTH")
	owner.ok("POST", "/api/v1/pages/"+b.id+"/move", map[string]any{"space_id": other})
	if n := b.count("SELECT count(*) FROM attachments WHERE page_id = $1 AND space_id = $2 AND status = 'hidden'", b.id, other); n != 1 {
		t.Error("the hidden file stayed in the old space")
	}
	b.space = other
	owner.ok("DELETE", "/api/v1/pages/"+b.id, nil)
	owner.want(http.StatusNoContent, "DELETE", "/api/v1/trash/"+b.trashItem(), nil)
	if b.hidden(b.id) != 0 {
		t.Error("the hidden file outlived its board")
	}
}

// A board remembers the pictures it shows and the newest it no longer shows, and its files stay few.
func TestABoardForgetsOldPictures(t *testing.T) {
	b := newScannedBoard(t)
	for i := range 23 {
		b.owner.ok("PUT", b.path+"/diagram", map[string]any{"diagram": pictureBoard("pictured", strings.Repeat("a", i+1))})
		b.scan()
	}
	if n := b.hidden(b.id); n != 21 {
		t.Fatalf("the board keeps %d pictures, want the one it shows and 20 others", n)
	}
}

// Every refused save leaves its stored pictures to the cleaning of the storage.
func TestARefusedSaveLeavesNoPictureBehind(t *testing.T) {
	b := newScannedBoard(t)
	token := b.take(b.editor)
	taken, saved := b.inOrder(
		func() <-chan answered {
			return b.owner.later("POST", b.path+"/lock", map[string]any{"takeover": true})
		},
		func() <-chan answered {
			return b.editor.later("PUT", b.path+"/working", saveOf(token, pictureBoard("late", "a")))
		})
	if taken.status != http.StatusOK || saved.status != http.StatusConflict {
		t.Fatalf("got %+v and %+v", taken, saved)
	}
	if b.hidden(b.id) != 0 || b.count("SELECT count(*) FROM storage_deletions") != 1 {
		t.Error("the picture of a refused save stays")
	}
}
