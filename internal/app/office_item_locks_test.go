// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/officedocs"
)

// What happens to an office document at the same moment as something else, and the room its files take
// (spec 126, D52, D56, D57).

// A rename indexes the page again with the words it read before, and the reading of the file writes
// newer ones. Whichever comes second must see what the first made of them.
func TestARenameDuringTheReadingOfAFileKeepsTheNewWords(t *testing.T) {
	w := newOfficeItemWorld(t)
	w.runTask("read-office-words")
	w.editor.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=plan.docx", docxOf(t, "wallaby"))
	w.slowInserts("search_documents", 1)
	renamed := make(chan int, 1)
	go func() {
		status, _ := w.owner.do("PATCH", "/api/v1/pages/"+w.page, map[string]any{"title": "Yearly plan"})
		renamed <- status
	}()
	w.waitForASleepingStatement()
	w.runTask("read-office-words")
	if status := <-renamed; status != http.StatusOK {
		t.Fatalf("the rename: %d", status)
	}
	for word, found := range map[string]bool{"wallaby": true, "zebrafish": false, "Yearly": true} {
		if got := strings.Contains(w.viewer.want(http.StatusOK, "GET", "/api/v1/search?q="+word, nil), w.page); got != found {
			t.Errorf("the item is found by %s: %v, want %v", word, got, found)
		}
	}
}

// officeWrites are the ways to write the file of an item, each started in the background.
var officeWrites = map[string]func(w *officeItemWorld) <-chan bool{
	"an upload": func(w *officeItemWorld) <-chan bool {
		return endsWell(func() bool {
			status, _ := w.owner.sendFile("PUT", w.item+"/file?filename=plan.docx", docxOf(w.t, "second"))
			return status == http.StatusOK
		})
	},
	"a restore": func(w *officeItemWorld) <-chan bool {
		return endsWell(func() bool {
			status, _ := w.owner.do("POST", w.item+"/versions/1/restore", nil)
			return status == http.StatusOK
		})
	},
	"a save": func(w *officeItemWorld) <-chan bool {
		f := w.openItem(w.owner, map[string]any{})
		body, result := f.saveSlowly("", f.stamp())
		close(body.rest)
		return endsWell(func() bool { return <-result == nil })
	},
}

// Every write takes the space, the file and then the page, as a move and a purge do. Any other order would
// lock them against each other.
func TestAWriteOfAnOfficeDocumentTakesTheSpaceThenTheFileThenThePage(t *testing.T) {
	for name, start := range officeWrites {
		for _, step := range []struct{ held, waits, next string }{
			{"SELECT 1 FROM spaces WHERE id = (SELECT space_id FROM pages WHERE id = $1) FOR UPDATE", "FROM spaces",
				"SELECT 1 FROM attachments WHERE page_id = $1 FOR NO KEY UPDATE NOWAIT"},
			{"SELECT 1 FROM attachments WHERE page_id = $1 FOR NO KEY UPDATE", "FROM attachments",
				"SELECT 1 FROM pages WHERE id = $1 FOR NO KEY UPDATE NOWAIT"},
		} {
			t.Run(name+" waits "+step.waits, func(t *testing.T) {
				w := newOfficeItemWorld(t)
				ctx := context.Background()
				holder, pid := w.holding(step.held, w.page)
				written := start(w)
				w.waitsFor(pid, step.waits)
				if _, err := holder.Exec(ctx, step.next, w.page); err != nil {
					t.Errorf("%s holds what comes later while it waits: %v", name, err)
				}
				if err := holder.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
				if !<-written || w.versions() != 2 {
					t.Errorf("%s did not end well: %d versions, want 2", name, w.versions())
				}
			})
		}
	}
}

// endsWell runs a write in the background and tells whether it ended well.
func endsWell(write func() bool) <-chan bool {
	ended := make(chan bool, 1)
	go func() { ended <- write() }()
	return ended
}

func TestAnUploadAndARestoreNeverLockThemselvesAgainstAMove(t *testing.T) {
	for name, write := range map[string]func(w *officeItemWorld) (int, string){
		"an upload": func(w *officeItemWorld) (int, string) {
			return w.owner.sendFile("PUT", w.item+"/file?filename=plan.docx", docxOf(w.t, "second"))
		},
		"a restore": func(w *officeItemWorld) (int, string) { return w.owner.do("POST", w.item+"/versions/1/restore", nil) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newOfficeItemWorld(t)
			target, _ := w.owner.space("OTH")
			w.slowInserts("attachment_versions", 0.5)
			written := make(chan int, 1)
			go func() {
				status, _ := write(w)
				written <- status
			}()
			w.waitForASleepingStatement()
			if status, out := w.owner.do("POST", "/api/v1/pages/"+w.page+"/move", map[string]any{"space_id": target}); status != http.StatusOK {
				t.Errorf("the move: %d %s", status, out)
			}
			if status := <-written; status != http.StatusOK {
				t.Errorf("%s: %d", name, status)
			}
			if w.versions() != 2 {
				t.Errorf("%d versions, want 2", w.versions())
			}
		})
	}
}

// The item goes to another space while a save waits for it. The save then waits for the limit of that
// space with nothing in its hands, as every write does, so nobody who holds the limit meets it in a
// circle.
func TestASaveTakesTheSpaceOfAnItemThatMovedBeforeThePage(t *testing.T) {
	w := newOfficeItemWorld(t)
	ctx := context.Background()
	target, _ := w.owner.space("OTH")
	admin(w.env).setLimit(target, 5)
	f := w.openItem(w.owner, map[string]any{})
	body, ended := f.saveSlowly("", f.stamp())
	move, movePID := w.holder()
	for _, statement := range []string{"UPDATE pages SET space_id = $1 WHERE id = $2",
		"UPDATE attachments SET space_id = $1 WHERE page_id = $2"} {
		if _, err := move.Exec(ctx, statement, target, w.page); err != nil {
			t.Fatal(err)
		}
	}
	close(body.rest)
	w.waitsFor(movePID, "FROM attachments")
	other, otherPID := w.holder()
	if _, err := other.Exec(ctx, "SELECT 1 FROM spaces WHERE id = $1 FOR NO KEY UPDATE", target); err != nil {
		t.Fatal(err)
	}
	if err := move.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	w.waitsFor(otherPID, "spaces")
	if _, err := other.Exec(ctx, "SELECT 1 FROM pages WHERE id = $1 FOR NO KEY UPDATE NOWAIT", w.page); err != nil {
		t.Errorf("the save waits for the space and holds the page: %v", err)
	}
	if err := other.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != nil || w.versions() != 2 {
		t.Fatalf("the save ended with %v in %d versions, want 2", err, w.versions())
	}
}

// The limit of a space can come down while a body is on the way, and a save that replaces a version
// is held to it as one that adds a version is.
func TestASaveThatReplacesAVersionKeepsToTheLimitOfTheSpace(t *testing.T) {
	w := newOfficeItemWorld(t)
	f := w.openItem(w.editor, map[string]any{})
	f.saveAs(automaticSave, "one")
	body := slowBodyOf("large", strings.Repeat("x", 2<<20))
	ended := f.startSave(body, officedocs.SaveRequest{LoadedStamp: f.stamp(), Cause: officedocs.SaveAutomatic})
	admin(w.env).setLimit(w.space, 1)
	close(body.rest)
	var refusal *apperr.Error
	if err := <-ended; !errors.As(err, &refusal) || refusal.Kind != apperr.KindTooLarge {
		t.Fatalf("the save ended with %v, want that the space is full", err)
	}
	w.wantVersions("a save that was refused", 2, "one")
}

// largeDocxOf is a Word file with a word and a picture of so many bytes.
func largeDocxOf(t *testing.T, word string, size int) string {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for name, content := range map[string]string{"word/document.xml": "<w:p><w:r><w:t>" + word + "</w:t></w:r></w:p>",
		"word/media/picture.bin": strings.Repeat("\x00", size)} {
		f, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// A copy takes the newest version that the scanner did not reject, so that one is what must fit.
func TestACopyNeedsRoomForTheVersionItTakes(t *testing.T) {
	small, large := docxOf(t, "small"), largeDocxOf(t, "large", 3<<19)
	for name, tc := range map[string]struct {
		taken, rejected string
		fits            bool
	}{
		"a large one below a small one that was rejected": {taken: large, rejected: small},
		"a small one below a large one that was rejected": {taken: small, rejected: large, fits: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOfficeItemWorld(t)
			w.owner.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=plan.docx", tc.taken)
			w.owner.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=plan.docx", tc.rejected)
			w.quarantine(3, "rejected")
			target, _ := w.owner.space("OTH")
			admin(w.env).setLimit(target, 1)
			status, out := w.owner.do("POST", "/api/v1/pages/"+w.page+"/copy", map[string]any{"space_id": target})
			if fits := status >= 200 && status <= 299; fits != tc.fits {
				t.Errorf("the copy: %d %s", status, out)
			}
			copies := w.count("SELECT count(*) FROM attachments WHERE space_id = $1", target)
			if want := map[bool]int{true: 1, false: 0}[tc.fits]; copies != want {
				t.Errorf("%d files in the other space, want %d", copies, want)
			}
		})
	}
}
