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

// A verdict of the scanner makes the next save a version of its own. That is no new work, so rules and
// webhooks hear of the sitting once, and it still ends after half an hour (D50, D51).
func TestASittingIsAnnouncedOnceWhateverTheScannerSays(t *testing.T) {
	for name, verdict := range map[string]func([]byte) string{"it passes every version": nil, "it rejects every version": rejectAll} {
		t.Run(name, func(t *testing.T) {
			w := newScannedItemWorld(t)
			f := w.openItem(w.owner, map[string]any{})
			w.clamd.Answer(verdict)
			audited, heard := w.auditActions("attachment.uploaded"), w.outboxCount("attachment.uploaded")
			for i, step := range []struct {
				save      string
				cause     string
				minutes   int // that passed since the save before
				announced int // versions announced so far
			}{
				{save: "the first save", cause: automaticSave, announced: 1},
				{save: "a save after a verdict", cause: automaticSave, minutes: 20, announced: 1},
				{save: "a save after the next verdict", cause: automaticSave, announced: 1},
				{save: "a save after half an hour", cause: automaticSave, minutes: 11, announced: 2},
				{save: "the save at the end", cause: exitSave, announced: 2},
				{save: "a save after the end", cause: automaticSave, announced: 3},
			} {
				w.sql("UPDATE office_versions SET opened_at = opened_at - make_interval(mins => $1)", step.minutes)
				w.setup.scan()
				f.saveAs(step.cause, step.save)
				inAudit, toRules := w.auditActions("attachment.uploaded")-audited, w.outboxCount("attachment.uploaded")-heard
				if w.versions() != i+2 || inAudit != step.announced || toRules != step.announced {
					t.Errorf("%s: %d versions, want %d; %d announced in the audit log and %d to rules, want %d",
						step.save, w.versions(), i+2, inAudit, toRules, step.announced)
				}
			}
			if got := w.auditActions("office.file_saved"); got != 6 {
				t.Errorf("%d saves are in the audit log, want 6", got)
			}
		})
	}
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
