// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

// What a read of a site does with an item it cannot tell to be open (spec 125, D59 and D60): it comes in
// closed to everyone but the importer, and the report counts it. The invented site has one page with a
// restriction of its own (9102) and one smart link, which cannot say whether it is restricted.
const closedBefore = 2

func answerAt(path string, status int, body string) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != path {
			return false
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
		return true
	}
}

// closedCounts reads the report of a read: the pages that stay closed, and the counts of the site.
func closedCounts(t *testing.T, run map[string]any) (closed float64, site map[string]any) {
	t.Helper()
	if run["state"] != "ready" {
		t.Fatalf("%+v", run)
	}
	confluence := run["report"].(map[string]any)["confluence"].(map[string]any)
	closed, _ = confluence["closed_pages"].(float64)
	return closed, confluence["site"].(map[string]any)
}

func TestAnItemWhoseStateCannotBeReadComesInClosed(t *testing.T) {
	for name, answer := range map[string]struct {
		status int
		body   string
	}{
		"refused":             {http.StatusForbidden, ""},
		"not found":           {http.StatusNotFound, ""},
		"not JSON":            {http.StatusOK, "<html>"},
		"an answer of no use": {http.StatusOK, "{}"},
		"an unknown state":    {http.StatusOK, `{"state":"SOMETHING_NEW"}`},
	} {
		t.Run(name, func(t *testing.T) {
			_, admin, d, _ := importSiteEnv(t)
			d.setOverride(answerAt("/wiki/api/v2/pages/9101/restriction-state", answer.status, answer.body))
			run := admin.readSite(d)
			closed, site := closedCounts(t, run)
			if closed != closedBefore+1 || site["closed_unread"] != float64(1) {
				t.Fatalf("closed %v, site %+v", closed, site)
			}
			// It comes in, so it is not told as one that stays out as well.
			for _, warning := range run["report"].(map[string]any)["warnings"].([]any) {
				if w := warning.(string); strings.Contains(w, "with this token, and stay out") || strings.Contains(w, "not what was expected") {
					t.Fatalf("counted twice: %q", w)
				}
			}
		})
	}
}

func TestTheStateOfAWhiteboardAndOfADatabaseIsRead(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	board := answerAt("/wiki/api/v2/whiteboards/9401/restriction-state", http.StatusOK, `{"state":"VIEW_RESTRICTED"}`)
	table := answerAt("/wiki/api/v2/databases/9402/restriction-state", http.StatusOK, `{"state":"EDIT_RESTRICTED"}`)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool { return board(w, r) || table(w, r) })
	closed, site := closedCounts(t, admin.readSite(d))
	// Only the smart link cannot say: the states of the other two were asked and answered.
	if closed != closedBefore+2 || site["closed_no_state"] != float64(1) {
		t.Fatalf("closed %v, site %+v", closed, site)
	}
}

func TestASmartLinkInTheTreeComesInClosed(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	closed, site := closedCounts(t, admin.readSite(d))
	if closed != closedBefore || site["closed_no_state"] != float64(1) || site["closed_unread"] != float64(0) {
		t.Fatalf("closed %v, site %+v", closed, site)
	}
	if d.called("/wiki/api/v2/embeds/") != 0 {
		t.Fatal("an embed has no state to ask")
	}
}

func TestAPageBelowAnItemThatCannotBeReadComesInClosed(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	d.setOverride(answerAt("/wiki/api/v2/folders/9301", http.StatusNotFound, ""))
	// The page below the folder is closed. The smart link in the folder is never seen.
	closed, site := closedCounts(t, admin.readSite(d))
	if closed != 2 || site["closed_orphans"] != float64(1) || site["closed_no_state"] != float64(0) {
		t.Fatalf("closed %v, site %+v", closed, site)
	}
}

func TestAListWhoseAnswerIsTooLargeIsAskedForAgainInSmallerParts(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	huge := bytes.Repeat([]byte("a"), 33<<20)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/blogposts") || r.URL.Query().Get("limit") != "250" {
			return false
		}
		_, _ = w.Write(huge)
		return true
	})
	run := admin.readSite(d)
	closedCounts(t, run)
	wantReport(t, run["report"].(map[string]any)["confluence"].(map[string]any), map[string]float64{"posts": 1})
}

// An answer that does not hold the list asked for is not the end of the list: a space is not read as
// if it held less than it does.
func TestAnAnswerWithoutItsListIsNotReadAsAnEmptyOne(t *testing.T) {
	t.Run("the pages of the space", func(t *testing.T) {
		_, admin, d, _ := importSiteEnv(t)
		d.setOverride(answerAt("/wiki/api/v2/spaces/9001/pages", http.StatusOK, "{}"))
		if run := admin.readSite(d); run["state"] != "failed" {
			t.Fatalf("%+v", run)
		}
	})
	t.Run("the files of a page", func(t *testing.T) {
		_, admin, d, _ := importSiteEnv(t)
		d.setOverride(answerAt("/wiki/api/v2/pages/9101/attachments", http.StatusOK, "{}"))
		_, site := closedCounts(t, admin.readSite(d))
		if unusable, _ := site["unusable"].(map[string]any); len(unusable) != 1 {
			t.Fatalf("%+v", site)
		}
	})
}
