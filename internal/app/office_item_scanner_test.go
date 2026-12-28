// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/officedocs"
	"github.com/kenwerk/kenwerk/internal/virusscan/virusscantest"
)

// What the virus scanner does to office documents and their versions (spec 126, D14, D50, D54, D57).

// scannedItemWorld is an installation with an office document whose files go through a scanner. The
// first version, which holds the word zebrafish, has passed.
type scannedItemWorld struct {
	*officeItemWorld
	setup *scannerSetup
	clamd *virusscantest.Clamd
}

func newScannedItemWorld(t *testing.T) *scannedItemWorld {
	t.Helper()
	clamd := virusscantest.NewClamd(t)
	s := newScannerSetup(t, withScanner(clamd.Address))
	w := &officeItemWorld{officeWorld: engineOn(s.env)}
	w.turnOfficeOn()
	w.owner, w.space = s.owner, s.space
	w.page = w.newItem(s.owner, s.space, "Plan", "zebrafish")
	w.item, w.file = officeItemPath(w.page), w.fileOf(w.page)
	s.scan()
	return &scannedItemWorld{officeItemWorld: w, setup: s, clamd: clamd}
}

func rejectAll([]byte) string { return "stream: Test-Finding FOUND" }

func TestASaveNeverReplacesAVersionTheScannerLetThrough(t *testing.T) {
	w := newScannedItemWorld(t)
	f := w.openItem(w.owner, map[string]any{})
	f.saveAs(automaticSave, "one")
	w.setup.scan()
	f.saveAs(automaticSave, string(virusscantest.EICAR()))
	w.setup.scan()
	if got := w.owner.ok("GET", w.item, nil); got["state"] != "rejected" || got["version"] != float64(3) || got["clean_version"] != float64(2) {
		t.Errorf("after a save that the scanner rejects the item is told as %v", got)
	}
	wantServed(w.env, w.owner, w.item+"/file", "one")
}

// The scanner passes a version at the moment a save looks at it. The save waits for that verdict, or it
// would replace what has just passed.
func TestASaveThatMeetsTheVerdictOfTheScannerKeepsWhatPassed(t *testing.T) {
	w := newScannedItemWorld(t)
	f := w.openItem(w.owner, map[string]any{})
	f.saveAs(automaticSave, "one")
	verdict, pid := w.holder()
	if _, err := verdict.Exec(t.Context(), "DELETE FROM file_quarantine"); err != nil {
		t.Fatal(err)
	}
	body := newSlowBody()
	ended := f.startSave(body, officedocs.SaveRequest{LoadedStamp: f.stamp(), Cause: officedocs.SaveAutomatic})
	close(body.rest)
	w.waitsFor(pid, "file_quarantine")
	if err := verdict.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	if w.versions() != 3 {
		t.Fatalf("%d versions, want 3: the one that passed stays", w.versions())
	}
	wantServed(w.env, w.owner, w.item+"/file", "one")
}

// finds says whether the owner finds the item by a word.
func (w *scannedItemWorld) finds(word string) bool {
	w.t.Helper()
	return strings.Contains(w.owner.want(http.StatusOK, "GET", "/api/v1/search?q="+word, nil), w.page)
}

// A file that was rejected once may pass later, with new signatures or with the scanner turned off
// while it waits again. Search then finds its words.
func TestTheWordsOfAFileThatIsLetOutLaterAreFound(t *testing.T) {
	for name, letOut := range map[string]func(w *scannedItemWorld){
		"by a scan that passes it": func(w *scannedItemWorld) { w.clamd.Answer(nil) },
		"by turning the scanner off": func(w *scannedItemWorld) {
			w.sql(`UPDATE settings SET value = jsonb_set(value, '{on}', (value->'on') - 'virus_scanner') WHERE key = 'experimental'`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newScannedItemWorld(t)
			w.runTask("read-office-words")
			w.clamd.Answer(rejectAll)
			w.owner.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=plan.docx", docxOf(t, "wallaby"))
			w.setup.scan()
			w.runTask("read-office-words")
			if w.finds("wallaby") || !w.finds("zebrafish") {
				t.Fatal("search does not keep the words of the version before a rejected one")
			}
			w.setup.admin.want(http.StatusNoContent, "POST", "/api/v1/admin/virus-scanner/files/"+w.setup.heldFiles()[0]["id"].(string)+"/scan", nil)
			letOut(w)
			w.setup.scan()
			w.runTask("read-office-words")
			if !w.finds("wallaby") || w.finds("zebrafish") {
				t.Error("search keeps the old words after the file was let out")
			}
		})
	}
}

func TestACopyOfAVersionThatWaitsWaitsToo(t *testing.T) {
	w := newScannedItemWorld(t)
	second := docxOf(t, "second")
	w.owner.wantFile(http.StatusOK, "PUT", w.item+"/file?filename=plan.docx", second)
	target, _ := w.owner.space("OTH")
	copied := officeItemPath(w.owner.ok("POST", "/api/v1/pages/"+w.page+"/copy", map[string]any{"space_id": target})["id"].(string))
	if got := w.owner.ok("GET", copied, nil); got["state"] != "waiting" || got["clean_version"] != float64(0) {
		t.Errorf("the copy is told as %v", got)
	}
	wantHeldBack(w.env, w.owner, copied+"/file", "file_being_scanned")
	w.owner.want(http.StatusNotFound, "POST", copied+"/session", map[string]any{})
	w.setup.scan()
	wantServed(w.env, w.owner, copied+"/file", second)
	wantServed(w.env, w.owner, w.item+"/file", second)
}
