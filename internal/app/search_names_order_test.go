// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/search"
)

// The search finds a page by its text and by the names of its files as they are after every change, also when
// one change waited for another.

func TestAChangeOfAFileThatWaitedKeepsTheOneBeforeItInTheSearch(t *testing.T) {
	uploads := func(c collabTeam, _ string) <-chan int { return c.uploads("new.txt", "words") }
	deletes := func(c collabTeam, file string) <-chan int { return c.posts("DELETE", "/api/v1/attachments/"+file, "") }
	labels := func(c collabTeam, _ string) <-chan int {
		return c.posts("POST", "/api/v1/pages/"+c.page+"/labels", mustJSON(c.e.t, map[string]any{"label": "safety"}))
	}
	for _, order := range []struct {
		name          string
		first, second func(c collabTeam, file string) <-chan int
		want          string
	}{
		{"a new file after a delete", deletes, uploads, "new.txt"},
		{"a delete after a new file", uploads, deletes, "new.txt"},
		{"a label after a delete", deletes, labels, "safety"},
	} {
		t.Run(order.name, func(t *testing.T) {
			c := newCollabTeam(t)
			file := c.uploaded("old.txt", "words")
			tx, pid := c.e.holding("SELECT 1 FROM search_documents WHERE page_id = $1 FOR UPDATE", c.page)
			first := order.first(c, file)
			c.e.blockedBy(pid)
			second := order.second(c, file)
			c.e.awaitWaiting(2)
			c.e.letGo(tx)
			awaitStatus(t, first, "the first change", wentWell...)
			awaitStatus(t, second, "the second change", wentWell...)
			if got := c.e.scalar("SELECT attachment_names FROM search_documents WHERE page_id = $1", c.page); got != order.want {
				t.Errorf("the search finds the page by %q, want %q", got, order.want)
			}
		})
	}
}

// The delete stops between the two entries of the page: that of the readers and that of the working version.
func TestAWorkingVersionThatWaitedForADeleteOfAFileLeavesItsNameOutOfTheSearch(t *testing.T) {
	w := newControlWorld(newEnv(t), "SNAM")
	page, form := w.approvedWithFile("Form")
	extra := w.author.file(page, "extra.txt", "words")
	w.publishDoc(page, "Form", fileTile(form, "form.txt", "changed text"))
	const names = "SELECT attachment_names FROM search_working WHERE page_id = $1"
	if got := w.e.scalar(names, page); got != "extra.txt form.txt" {
		t.Fatalf("the working version starts with the names %q", got)
	}
	author := collabTeam{e: w.e, editor: w.author, space: w.space, page: page}
	body := mustJSON(t, map[string]any{"title": "Form", "document": fileTile(form, "form.txt", "changed again"), "base_version": w.head(page)})
	tx, pid := w.e.holding("SELECT 1 FROM search_working WHERE page_id = $1 FOR UPDATE", page)
	deleted := author.posts("DELETE", "/api/v1/attachments/"+extra, "")
	w.e.blockedBy(pid)
	published := author.posts("POST", "/api/v1/pages/"+page+"/publish", body)
	w.e.awaitWaiting(2)
	w.e.letGo(tx)
	awaitStatus(t, deleted, "the delete", http.StatusNoContent)
	awaitStatus(t, published, "the publish", http.StatusOK)
	if got := w.e.scalar(names, page); got != "form.txt" {
		t.Errorf("the search finds the working version by %q", got)
	}
}

// passesText runs the pass that brings the text of the entries up to date, in the background.
func (e *env) passesText() <-chan int {
	return inBackground(func() int {
		if err := e.app.RefreshSearchTextNowForTest(e.t.Context()); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
}

func TestTheTextPassKeepsWhatAPublishWroteMeanwhile(t *testing.T) {
	c := newCollabTeam(t)
	c.e.writtenBefore(c.page)
	body := mustJSON(t, map[string]any{"title": "Page", "document": para("fresh words"), "base_version": 1})
	// The publish stops after it wrote the entry.
	tx, pid := c.e.holding("LOCK TABLE audit_pending IN SHARE MODE")
	published := c.posts("POST", "/api/v1/pages/"+c.page+"/publish", body)
	publisher := c.e.blockedBy(pid)
	passed := c.e.passesText()
	c.e.waitsFor(publisher, "")
	c.e.letGo(tx)
	awaitStatus(t, published, "the publish", http.StatusOK)
	awaitStatus(t, passed, "the pass", http.StatusOK)
	if got := c.e.scalar("SELECT body FROM search_documents WHERE page_id = $1", c.page); got != "fresh words\n" {
		t.Errorf("the search holds the text %q", got)
	}
}

func TestTheTextPassKeepsTheWorkingVersionThatWasMadeMeanwhile(t *testing.T) {
	w := newControlWorld(newEnv(t), "SPAS")
	page := w.workingPage("Calibration", "approved words", "Calibration", "working words")
	w.e.sql("UPDATE search_working SET body = 'cell' WHERE page_id = $1", page)
	w.e.writtenBefore(page)
	author := collabTeam{e: w.e, editor: w.author, space: w.space, page: page}
	body := mustJSON(t, map[string]any{"title": "Calibration", "document": para("fresh words"), "base_version": w.head(page)})
	tx, pid := w.e.holding("SELECT 1 FROM search_working WHERE page_id = $1 FOR UPDATE", page)
	published := author.posts("POST", "/api/v1/pages/"+page+"/publish", body)
	w.e.blockedBy(pid)
	passed := w.e.passesText()
	w.e.awaitWaiting(2)
	w.e.letGo(tx)
	awaitStatus(t, published, "the publish", http.StatusOK)
	awaitStatus(t, passed, "the pass", http.StatusOK)
	if got := w.e.scalar("SELECT body FROM search_working WHERE page_id = $1", page); got != "fresh words\n" {
		t.Errorf("the search holds the working text %q", got)
	}
}

// The text pass takes many entries by page id, so whoever else writes many does too.
func TestManyEntriesAreWrittenInTheOrderOfTheirPages(t *testing.T) {
	c := newCollabTeam(t)
	later := c.editor.page(c.space, nil, "Later", "x")
	tx, pid := c.e.holding("SELECT 1 FROM search_documents WHERE page_id = $1 FOR UPDATE", c.page)
	written := inBackground(func() int {
		entries := []search.Entry{{PageID: uuid.MustParse(later), Title: "Later"}, {PageID: uuid.MustParse(c.page), Title: "Page"}}
		if err := search.IndexMany(t.Context(), c.e.app.Pool(), entries); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
	c.e.blockedBy(pid)
	if free := c.e.unlockedRows("SELECT page_id::text FROM search_documents FOR UPDATE SKIP LOCKED"); !slices.Contains(free, later) {
		t.Error("the later entry is held while the earlier one is not")
	}
	c.e.letGo(tx)
	awaitStatus(t, written, "the write", http.StatusOK)
}
