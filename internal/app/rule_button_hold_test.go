// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// While a node of the release before runs, no page gets its first rule button, whichever way its
// version is made (spec 121, D198).

const (
	heldCode       = "older_release_running"
	olderNodeLeave = "DELETE FROM nodes WHERE version = 'older'"
)

func TestARestoreBringsNoFirstRuleButtonWhileAnOlderReleaseRuns(t *testing.T) {
	e := newEnv(t)
	owner, _, _, page := ruleTeam(t, e)
	owner.publish(page, "Page", 1, ruleButton(uuid.NewString()))
	owner.publish(page, "Page", 2, para("Without a button."))
	restore := func(version string) (int, string) {
		return owner.do("POST", "/api/v1/pages/"+page+"/versions/"+version+"/restore", nil)
	}
	e.sql(olderNode)
	status, out := restore("2")
	wantRefusal(t, status, out, http.StatusConflict, heldCode)
	if status, out = restore("1"); status != http.StatusOK {
		t.Fatalf("a version without a button: %d %s", status, out)
	}
	e.sql(olderNodeLeave)
	if status, out = restore("2"); status != http.StatusOK {
		t.Fatalf("after the upgrade: %d %s", status, out)
	}
}

func TestACopyBringsNoRuleButtonWhileAnOlderReleaseRuns(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	owner.publish(page, "Page", 1, ruleButton(uuid.NewString()))
	before := pageCount(t, e, space)
	e.sql(olderNode)
	status, out := owner.do("POST", "/api/v1/pages/"+page+"/copy", map[string]any{"parent_id": nil})
	wantRefusal(t, status, out, http.StatusConflict, heldCode)
	if got := pageCount(t, e, space); got != before {
		t.Fatalf("a refused copy left %d pages", got-before)
	}
	// The page that has the button already is no first one: a new name for it goes through.
	owner.ok("PATCH", "/api/v1/pages/"+page, map[string]any{"title": "Renamed"})
	e.sql(olderNodeLeave)
	owner.ok("POST", "/api/v1/pages/"+page+"/copy", map[string]any{"parent_id": nil})
}

func TestABundleBringsNoRuleButtonWhileAnOlderReleaseRuns(t *testing.T) {
	e, admin, owner, space := bundleSetup(t)
	owner.publish(pageID(t, e, "Bundled"), "Bundled", 2, ruleButton(uuid.NewString()))
	data := bundleOf(t, owner, space)
	importAs := func(key string) map[string]any {
		id, run := importReport(t, e, admin, data)
		if run["state"] != "ready" {
			t.Fatalf("the bundle was not read: %+v", run)
		}
		admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": key})
		return admin.carryOut(id)
	}
	e.sql(olderNode)
	if run := importAs("HELD"); run["state"] != "failed" || !strings.Contains(mustJSON(t, run), "previous release") {
		t.Fatalf("a bundle with a button came in: %+v", run)
	}
	e.wantRows(0, "SELECT count(*) FROM spaces WHERE key = 'HELD'")
	e.sql(olderNodeLeave)
	if run := importAs("LATER"); run["state"] != "done" {
		t.Fatalf("after the upgrade: %+v", run)
	}
}

// A live document publishes by itself, so nobody would try again after the upgrade: it does so.
func TestALiveDocumentPublishesItsFirstRuleButtonAfterTheUpgrade(t *testing.T) {
	l := newLiveTeam(t)
	l.e.sql(olderNode)
	l.store("Notes", ruleButton(uuid.NewString()), l.editor)
	l.run()
	if n := l.versions(); n != 1 {
		t.Fatalf("a first button went out: %d versions", n)
	}
	if reason := l.paused(); reason != "" {
		t.Fatalf("the document waits for a change that nobody makes: %q", reason)
	}
	l.e.wantRows(1, "SELECT count(*) FROM live_documents WHERE page_id = $1 AND due_at > now() + interval '1 minute'", l.doc)
	l.e.sql(olderNodeLeave)
	l.run()
	if n := l.versions(); n != 2 {
		t.Fatalf("after the upgrade there are %d versions", n)
	}
	if _, doc := headOf(l.reader, l.doc); !strings.Contains(doc, "rule_button") {
		t.Fatalf("the button is not there: %s", doc)
	}
}
