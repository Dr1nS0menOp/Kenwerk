// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Writing a space that was read from a site (spec 125, wave CI2b), against the invented site.

// writtenSite adds to the invented site what the write asks beyond the read: the versions of the home
// page, a reply to its comment and a reply to that.
func writtenSite(w http.ResponseWriter, r *http.Request) bool {
	switch r.URL.Path {
	case "/wiki/api/v2/pages/9101/versions":
		_, _ = fmt.Fprintf(w, `{"results":[%s,%s,%s],"_links":{}}`, siteVersion(3, "acct-a", "<p>third, as listed</p>"),
			siteVersion(2, "acct-c", "<p>second</p>"), siteVersion(1, "acct-a", "<p>first</p>"))
	case "/wiki/api/v2/footer-comments/9501/children":
		_, _ = w.Write([]byte(siteReplies("9502", "9501", "an answer")))
	case "/wiki/api/v2/footer-comments/9502/children":
		_, _ = w.Write([]byte(siteReplies("9503", "9502", "an answer to that")))
	default:
		return false
	}
	return true
}

func siteVersion(number int, author, body string) string {
	b, _ := json.Marshal(body)
	return fmt.Sprintf(`{"number":%d,"authorId":%q,"createdAt":"2024-01-0%dT10:00:00.000Z","message":"change %d",
		"page":{"id":"9101","title":"Home","body":{"storage":{"value":%s}}}}`, number, author, min(number, 9), number, b)
}

func siteReplies(id, parent, text string) string {
	return fmt.Sprintf(`{"results":[{"id":%q,"parentCommentId":%q,"status":"current","version":{"number":1,"authorId":"acct-d",
		"createdAt":"2024-03-02T10:00:00.000Z"},"body":{"storage":{"value":"<p>%s</p>"}}}],"_links":{}}`, id, parent, text)
}

// writeRun gives a read run a token again, starts it and works off the queue.
func (u *user) writeRun(id string) map[string]any {
	u.e.t.Helper()
	u.setToken(id)
	u.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	u.e.runJobs()
	return u.ok("GET", "/api/v1/imports/"+id, nil)
}

func siteOfReport(run map[string]any) map[string]any {
	return run["report"].(map[string]any)["confluence"].(map[string]any)["site"].(map[string]any)
}

const (
	versionsOfPage     = `SELECT count(*) FROM page_versions v JOIN pages p ON p.id = v.page_id WHERE p.title = $1`
	restrictionsOfPage = `SELECT count(*) FROM page_restrictions r JOIN pages p ON p.id = r.page_id WHERE p.title = $1 AND r.kind = $2`
)

func TestASpaceReadFromASiteIsWrittenWithItsHistoryRepliesAndRestrictions(t *testing.T) {
	e, admin, d, logs := importSiteEnv(t)
	d.setOverride(writtenSite)
	run := admin.writeRun(readRun(t, admin, d))
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, run["report"].(map[string]any), map[string]float64{"pages": 8, "versions": 10, "comments": 3, "files": 0})
	e.wantCounts(
		countCheck{"the space", `SELECT count(*) FROM spaces WHERE key = 'EXA'`, nil, 1},
		countCheck{"its pages", `SELECT count(*) FROM pages p JOIN spaces s ON s.id = p.space_id WHERE s.key = 'EXA'`, nil, 8},
		countCheck{"the versions of the home page", versionsOfPage, []any{"Home"}, 3},
		countCheck{"the replies", `SELECT count(*) FROM comments WHERE parent_id IS NOT NULL`, nil, 2},
		countCheck{"the restricted page", restrictionsOfPage, []any{"Guide", "view"}, 1},
		countCheck{"the smart link", restrictionsOfPage, []any{"A link", "view"}, 1},
		countCheck{"an open page", restrictionsOfPage, []any{"Home", "view"}, 0},
		countCheck{"the post", `SELECT count(*) FROM pages WHERE title = 'News' AND kind = 'post'`, nil, 1},
		countCheck{"the label", `SELECT count(*) FROM page_labels WHERE label = 'kept-label'`, nil, 1},
		countCheck{"connections", `SELECT count(*) FROM import_connections`, nil, 0},
	)
	// The current version is the one that was read, not the copy of it in the list of versions.
	if n := e.count(`SELECT count(*) FROM page_versions WHERE document::text LIKE '%as listed%'`); n != 0 {
		t.Fatalf("the current version came from the list, %d times", n)
	}
	if len(e.wherever(writeToken)) != 0 || strings.Contains(logs.String(), writeToken) {
		t.Fatal("the token stayed")
	}
}

func TestAWriteWithoutATokenDoesNotStart(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	out := admin.want(http.StatusConflict, "POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	if !strings.Contains(out, "import_token_needed") {
		t.Fatal(out)
	}
	if n := e.count(`SELECT count(*) FROM jobs WHERE kind IN ('import_write_site', 'markdown_import')`); n != 0 {
		t.Fatalf("%d jobs queued", n)
	}
}

func TestAPageRestrictedSinceTheReadComesInRestricted(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/wiki/api/v2/pages/9103/restriction-state":
			_, _ = w.Write([]byte(`{"state":"EDIT_RESTRICTED"}`))
		case "/wiki/api/v2/blogposts/9201/restriction-state":
			w.WriteHeader(http.StatusForbidden)
		case "/wiki/api/v2/pages/9102/restriction-state":
			// Opened further since the read: what was closed to view then stays closed to view.
			_, _ = w.Write([]byte(`{"state":"EDIT_RESTRICTED"}`))
		default:
			return false
		}
		return true
	})
	run := admin.writeRun(id)
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	e.wantCounts(
		countCheck{"restricted since", restrictionsOfPage, []any{"Below the folder", "edit"}, 1},
		countCheck{"cannot be read now", restrictionsOfPage, []any{"News", "view"}, 1},
		countCheck{"closed then", restrictionsOfPage, []any{"Guide", "view"}, 1},
	)
	wantReport(t, siteOfReport(run), map[string]float64{"closed_unread": 1})
}

func TestAPageChangedSinceTheReadComesInAsItIsNowAndIsCounted(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/pages/9101/versions" {
			return false
		}
		_, _ = fmt.Fprintf(w, `{"results":[%s,%s],"_links":{}}`, siteVersion(4, "acct-a", "<p>changed since</p>"),
			siteVersion(3, "acct-a", "<p>as read</p>"))
		return true
	})
	run := admin.writeRun(id)
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, siteOfReport(run), map[string]float64{"changed_during": 1})
	e.wantCounts(countCheck{"the versions of the home page", versionsOfPage, []any{"Home"}, 2})
	if n := e.count(`SELECT count(*) FROM page_versions v JOIN pages p ON p.id = v.page_id
		WHERE p.title = 'Home' AND v.number = 2 AND v.document::text LIKE '%changed since%'`); n != 1 {
		t.Fatal("the newest version is not the current one")
	}
}

func TestVersionsThatCannotBeReadAreCountedAndThePageComesIn(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/pages/9101/versions" {
			return false
		}
		w.WriteHeader(http.StatusForbidden)
		return true
	})
	run := admin.writeRun(id)
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, siteOfReport(run), map[string]float64{"versions_unread": 1})
	e.wantCounts(countCheck{"the home page", versionsOfPage, []any{"Home"}, 1})
}

func TestAnArchivedPageComesInArchived(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/spaces/9001/pages" {
			return false
		}
		old := strings.Replace(importSitePage("9102", "Guide", "9101", "page", 1, 1, "<p>guide</p>"), `"status":"current"`, `"status":"archived"`, 1)
		_, _ = w.Write([]byte(`{"results":[` + importSitePage("9101", "Home", "", "", 0, 1, "<p>home</p>") + `,` + old + `],"_links":{}}`))
		return true
	})
	run := admin.writeRun(readRun(t, admin, d))
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	e.wantCounts(
		countCheck{"archived", `SELECT count(*) FROM pages WHERE title = 'Guide' AND archived_at IS NOT NULL AND archived_by IS NOT NULL`, nil, 1},
		countCheck{"not archived", `SELECT count(*) FROM pages WHERE title = 'Home' AND archived_at IS NOT NULL`, nil, 0},
	)
}

// comparable is what of a report must not depend on how many jobs the write took.
func comparable(run map[string]any) map[string]any {
	report := run["report"].(map[string]any)
	confluence := report["confluence"].(map[string]any)
	site := confluence["site"].(map[string]any)
	// What the pace went through belongs to the run of the test.
	delete(site, "retried")
	return map[string]any{"pages": report["pages"], "versions": report["versions"], "comments": report["comments"], "warnings": report["warnings"],
		"authors": confluence["authors"], "people": confluence["people"], "labels": confluence["labels"],
		"restrictions": confluence["restrictions"], "closed": confluence["closed_pages"], "macros": confluence["macros"], "site": site}
}

func TestAWriteThatWentOnInManyJobsReportsAsOneInOneGoDoes(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	d.setOverride(writtenSite)
	whole := admin.writeRun(readRun(t, admin, d))

	e, other, again, _ := importSiteEnv(t)
	again.setOverride(writtenSite)
	id := readRun(t, other, again)
	e.app.Exchange().SetHandOverAfter(time.Nanosecond)
	parts := other.writeRun(id)
	if whole["state"] != "done" || parts["state"] != "done" {
		t.Fatalf("%+v %+v", whole, parts)
	}
	if got := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_write_site'`); got < 8 {
		t.Fatalf("%d jobs wrote the space", got)
	}
	if !reflect.DeepEqual(comparable(whole), comparable(parts)) {
		t.Fatalf("in one go: %+v\nin parts: %+v", comparable(whole), comparable(parts))
	}
	e.wantCounts(
		countCheck{"pages", `SELECT count(*) FROM pages p JOIN spaces s ON s.id = p.space_id WHERE s.key = 'EXA'`, nil, 8},
		countCheck{"replies", `SELECT count(*) FROM comments WHERE parent_id IS NOT NULL`, nil, 2},
	)
}

func TestAWriteTheSiteRefusesStopsAndGoesOnWithANewTokenWithNothingTwice(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/wiki/api/v2/pages/9103/versions" {
			w.WriteHeader(http.StatusUnauthorized)
			return true
		}
		return writtenSite(w, r)
	})
	run := admin.writeRun(id)
	reason, _ := run["report"].(map[string]any)["reason"].(string)
	if run["state"] != "failed" || !strings.Contains(reason, "token was refused") || e.connectionRows() != 0 {
		t.Fatalf("%+v", run)
	}
	written := e.count(`SELECT count(*) FROM import_items WHERE run_id = $1`, id)
	if written == 0 || written >= 8 {
		t.Fatalf("%d pages written before the stop", written)
	}
	// A day later a page that is not written yet has got a restriction: the state is asked again.
	e.sql(`UPDATE import_runs SET finished_at = now() - interval '23 hours' WHERE id = $1`, id)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/wiki/api/v2/pages/9103/restriction-state" {
			_, _ = w.Write([]byte(`{"state":"VIEW_RESTRICTED"}`))
			return true
		}
		return writtenSite(w, r)
	})
	run = admin.writeRun(id)
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, run["report"].(map[string]any), map[string]float64{"pages": 8, "versions": 10, "comments": 3})
	e.wantCounts(countCheck{"restricted since the stop", restrictionsOfPage, []any{"Below the folder", "view"}, 1})
	if warnings, _ := json.Marshal(run["report"].(map[string]any)["warnings"]); !strings.Contains(string(warnings), "is not followed") {
		t.Fatalf("warnings: %s", warnings)
	}
	e.wantCounts(
		countCheck{"pages", `SELECT count(*) FROM pages p JOIN spaces s ON s.id = p.space_id WHERE s.key = 'EXA'`, nil, 8},
		countCheck{"versions of the home page", versionsOfPage, []any{"Home"}, 3},
		countCheck{"comments", `SELECT count(*) FROM comments`, nil, 3},
	)
}

func TestAWriteThatAStoppedWorkerLeftGoesOnByItselfAndAsksAfterThreeTries(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	admin.setToken(id)
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	leave := func() {
		e.sql(`UPDATE jobs SET status = 'running', started_at = now() - interval '3 minutes', heartbeat_at = now() - interval '3 minutes'
			WHERE kind = 'import_write_site' AND status = 'queued'`)
		e.failStaleJobs()
	}
	const queued = `SELECT count(*) FROM jobs WHERE kind = 'import_write_site' AND status = 'queued'`
	for try := 1; try <= 3; try++ {
		leave()
		if e.count(queued) != 1 || e.connectionRows() != 1 {
			t.Fatalf("try %d: %d jobs, %d connections", try, e.count(queued), e.connectionRows())
		}
	}
	leave()
	run := admin.ok("GET", "/api/v1/imports/"+id, nil)
	if run["state"] != "failed" || e.connectionRows() != 0 || e.count(queued) != 0 {
		t.Fatalf("%+v", run)
	}
	if reason, _ := run["report"].(map[string]any)["reason"].(string); !strings.Contains(reason, "Give a token") {
		t.Fatalf("reason: %q", reason)
	}
}

func TestACancelledWriteEndsAndWipesTheToken(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	admin.setToken(id)
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	var job string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT id::text FROM jobs WHERE kind = 'import_write_site' AND status = 'queued'`).Scan(&job); err != nil {
		t.Fatal(err)
	}
	admin.want(http.StatusNoContent, "POST", "/api/v1/admin/jobs/"+job+"/cancel", nil)
	run := admin.ok("GET", "/api/v1/imports/"+id, nil)
	if run["state"] != "failed" || e.connectionRows() != 0 {
		t.Fatalf("%+v", run)
	}
}

// Archived items come in as archived in one action, also when several jobs write them, so that
// bringing one back brings back what was archived below it.
func TestBringingBackAnImportedArchivedPageBringsBackWhatIsBelowIt(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/spaces/9001/pages" {
			return false
		}
		archived := func(id, title, parent string) string {
			return strings.Replace(importSitePage(id, title, parent, "page", 1, 1, "<p>old</p>"), `"status":"current"`, `"status":"archived"`, 1)
		}
		_, _ = w.Write([]byte(`{"results":[` + importSitePage("9101", "Home", "", "", 0, 1, "<p>home</p>") + `,` +
			archived("9102", "Guide", "9101") + `,` + archived("9104", "Part", "9102") + `],"_links":{}}`))
		return true
	})
	id := readRun(t, admin, d)
	e.app.Exchange().SetHandOverAfter(time.Nanosecond)
	if run := admin.writeRun(id); run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	const archivedPages = `SELECT count(*) FROM pages WHERE title IN ('Guide', 'Part') AND archived_at IS NOT NULL`
	e.wantCounts(countCheck{"archived", archivedPages, nil, 2})
	admin.ok("POST", "/api/v1/pages/"+e.scalar(`SELECT id::text FROM pages WHERE title = 'Guide'`)+"/unarchive", map[string]any{})
	e.wantCounts(countCheck{"still archived", archivedPages, nil, 0})
}
