// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// confluenceRoute is where an administrator uploads a space backup from Confluence (spec 119).
const confluenceRoute = "/api/v1/admin/confluence-imports?filename=backup.zip"

// confluenceRead uploads a synthetic backup and returns the run once it is read.
func (u *user) confluenceRead(b *testutil.ConfluenceBackup) map[string]any {
	u.e.t.Helper()
	data, err := b.Zip()
	if err != nil {
		u.e.t.Fatal(err)
	}
	status, got := u.post(confluenceRoute, data)
	if status != http.StatusAccepted {
		u.e.t.Fatalf("upload: %d %v", status, got)
	}
	u.e.runJobs()
	return u.ok("GET", "/api/v1/imports/"+got["id"].(string), nil)
}

// syntheticSpace is a small invented space: a home page with a file and a label, a child with
// an older version, a thread of two comments and a restriction.
type syntheticSpace struct {
	b           *testutil.ConfluenceBackup
	home, child int64
}

func newSyntheticSpace() syntheticSpace {
	b := testutil.NewConfluenceBackup()
	b.Person("key-1", "account-1")
	b.Person("key-2", "account-2")
	home := b.Page("Home", 0, 0, "key-1", `<p>Welcome, see <ac:link><ri:page ri:content-title="Child"/></ac:link>.</p>`+
		`<ac:structured-macro ac:name="roadmap-planner"><ac:parameter ac:name="lanes">3</ac:parameter></ac:structured-macro>`)
	b.SetHome(home)
	child := b.Page("Child", home, 0, "key-2", "<p>child now</p>")
	b.SetVersion(child, 2)
	b.Version(child, 1, "Child", "key-1", "2024-01-01 10:00:00", "<p>child first</p>")
	question := b.Comment(child, 0, "key-1", "<p>a question</p>")
	b.Comment(child, question, "key-2", "<p>an answer</p>")
	b.File(home, "notes.txt", "key-1", []byte("plain notes"))
	b.Label(home, "kept-label")
	b.Restrict(child, "View", "key-2", "")
	return syntheticSpace{b: b, home: home, child: child}
}

func confluenceSetup(t *testing.T) (*env, *user) {
	t.Helper()
	e := newEnv(t)
	return e, e.user("admin@example.com", identity.AllGlobalPermissions...)
}

// spaceOfKey is the id of the space with this key.
func spaceOfKey(t *testing.T, e *env, key string) string {
	t.Helper()
	var id string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT id FROM spaces WHERE key = $1`, key).Scan(&id); err != nil {
		t.Fatalf("space %s: %v", key, err)
	}
	return id
}

// pageOfTitle is the id of the page with this title in a space.
func pageOfTitle(t *testing.T, e *env, space, title string) string {
	t.Helper()
	var id string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT id FROM pages WHERE space_id = $1 AND title = $2`, space, title).Scan(&id); err != nil {
		t.Fatalf("page %s: %v", title, err)
	}
	return id
}

// countCheck is a count the database must hold after an import.
type countCheck struct {
	what  string
	query string
	args  []any
	want  int
}

// wantCounts fails the test for each count that differs.
func (e *env) wantCounts(checks ...countCheck) {
	e.t.Helper()
	for _, c := range checks {
		if got := e.count(c.query, c.args...); got != c.want {
			e.t.Errorf("%s: %d, want %d", c.what, got, c.want)
		}
	}
	if e.t.Failed() {
		e.t.FailNow()
	}
}

// wantReport fails the test when a report does not hold these numbers.
func wantReport(t *testing.T, report map[string]any, want map[string]float64) {
	t.Helper()
	for key, n := range want {
		if got, _ := report[key].(float64); got != n {
			t.Fatalf("%s: %v, want %v in %+v", key, report[key], n, report)
		}
	}
}
func TestOnlyAnAdministratorImportsFromConfluence(t *testing.T) {
	e, _ := confluenceSetup(t)
	creator := e.user("creator@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	data, err := newSyntheticSpace().b.Zip()
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := creator.post(confluenceRoute, data); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Fatalf("someone who is no administrator started an import: %d", status)
	}
	if n := e.count(`SELECT count(*) FROM import_runs WHERE kind = 'confluence'`); n != 0 {
		t.Fatalf("%d runs were made", n)
	}
}

func TestAConfluenceSpaceComesInWithItsTreeHistoryAndFiles(t *testing.T) {
	e, admin := confluenceSetup(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	s := newSyntheticSpace()
	run := admin.confluenceRead(s.b)
	if run["state"] != "ready" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, run["report"].(map[string]any), map[string]float64{"pages": 2, "versions": 3, "comments": 2, "files": 1})
	e.wantCounts(countCheck{"spaces made by a report", `SELECT count(*) FROM spaces WHERE key = $1`, []any{testutil.ConfluenceSpaceKey}, 0})
	id := run["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "SYNCOPY", "accounts": map[string]any{"account-2": member.id}})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "SYNCOPY")
	home, child := pageOfTitle(t, e, space, "Home"), pageOfTitle(t, e, space, "Child")
	e.wantCounts(
		countCheck{"home page", `SELECT count(*) FROM spaces WHERE id = $1 AND home_page_id = $2`, []any{space, home}, 1},
		countCheck{"parent", `SELECT count(*) FROM pages WHERE id = $1 AND parent_id = $2`, []any{child, home}, 1},
		countCheck{"versions", `SELECT count(*) FROM page_versions WHERE page_id = $1 AND imported`, []any{child}, 2},
		countCheck{"mapped author", `SELECT count(*) FROM page_versions WHERE page_id = $1 AND number = 2 AND author_id = $2`, []any{child, member.id}, 1},
		countCheck{"unmapped author", `SELECT count(*) FROM page_versions WHERE page_id = $1 AND number = 1 AND author_id = $2`, []any{child, admin.id}, 1},
		countCheck{"comments", `SELECT count(*) FROM comments WHERE page_id = $1`, []any{child}, 2},
		countCheck{"reply", `SELECT count(*) FROM comments WHERE page_id = $1 AND parent_id IS NOT NULL`, []any{child}, 1},
		countCheck{"file", `SELECT count(*) FROM attachments WHERE page_id = $1 AND filename = 'notes.txt'`, []any{home}, 1},
		countCheck{"label", `SELECT count(*) FROM page_labels WHERE page_id = $1 AND label = 'kept-label'`, []any{home}, 1},
		countCheck{"restriction", `SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND kind = 'view' AND subject_id = $2`, []any{child, member.id}, 1},
		countCheck{"items", `SELECT count(*) FROM import_items WHERE run_id = $1`, []any{id}, 2},
		countCheck{"upload left after the end", `SELECT count(*) FROM import_runs WHERE id = $1 AND object_key <> ''`, []any{id}, 0},
	)
	var body string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT document::text FROM page_versions WHERE page_id = $1 ORDER BY number DESC LIMIT 1`, home).Scan(&body); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/pages/" + child, "Not carried over: ", "roadmap-planner"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the home page lost %q: %s", want, body)
		}
	}
}
func TestAnUnmatchedConfluenceRestrictionStaysClosed(t *testing.T) {
	e, admin := confluenceSetup(t)
	s := newSyntheticSpace()
	s.b.Restrict(s.home, "View", "", "nobody-here")
	run := admin.confluenceRead(s.b)
	id := run["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "CLOSEDSYN"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "CLOSEDSYN")
	for _, title := range []string{"Home", "Child"} {
		page := pageOfTitle(t, e, space, title)
		if e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND kind = 'view' AND subject_id = $2`, page, admin.id) != 1 {
			t.Errorf("%s is not closed to the importer alone", title)
		}
		if e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND subject_id <> $2`, page, admin.id) != 0 {
			t.Errorf("%s names someone else", title)
		}
	}
}

func TestSpaceAccessGoesToMatchedGroupsAtMostEditor(t *testing.T) {
	e, admin := confluenceSetup(t)
	readers := admin.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Readers"})["id"].(string)
	writers := admin.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Writers"})["id"].(string)
	s := newSyntheticSpace()
	s.b.Grant("VIEWSPACE", "readers", "", false)
	s.b.Grant("COMMENT", "readers", "", false)
	s.b.Grant("VIEWSPACE", "writers", "", false)
	s.b.Grant("EDITSPACE", "writers", "", false)
	s.b.Grant("SETSPACEPERMISSIONS", "writers", "", false)
	s.b.Grant("VIEWSPACE", "", "", true)
	run := admin.confluenceRead(s.b)
	id := run["id"].(string)
	warned := false
	for _, w := range run["report"].(map[string]any)["warnings"].([]any) {
		warned = warned || strings.Contains(w.(string), "open to everyone")
	}
	if !warned {
		t.Fatalf("a grant to everyone is not named: %v", run["report"])
	}
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "OPENSYN",
		"groups": map[string]any{"readers": readers, "writers": writers}})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "OPENSYN")
	grant := `SELECT count(*) FROM space_grants WHERE space_id = $1 AND subject_id = $2 AND permission = $3`
	if e.count(grant, space, readers, permissions.SpaceView) != 1 || e.count(grant, space, readers, permissions.PageEdit) != 0 {
		t.Error("readers did not get Viewer alone")
	}
	if e.count(grant, space, writers, permissions.PageEdit) != 1 || e.count(grant, space, writers, permissions.SpaceManageAccess) != 0 {
		t.Error("writers did not get Editor alone")
	}
	if n := e.count(`SELECT count(DISTINCT subject_id) FROM space_grants WHERE space_id = $1`, space); n != 3 {
		t.Errorf("%d subjects hold the space, want the importer and two groups", n)
	}
}

func TestAnImportThatStoppedGoesOnWithoutDoubles(t *testing.T) {
	e, admin := confluenceSetup(t)
	e.app.Exchange().SetHandOverAfter(time.Nanosecond)
	s := newSyntheticSpace()
	for i := range 3 {
		s.b.Page("Extra "+string(rune('A'+i)), s.home, i+1, "key-1", "<p>more</p>")
	}
	run := admin.confluenceRead(s.b)
	id := run["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "GOESON"})
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	// One job writes one page and hands the rest over; then the run is made to fail.
	if ran, err := e.app.Jobs().RunOnce(context.Background()); err != nil || !ran {
		t.Fatalf("%v %v", ran, err)
	}
	items := `SELECT count(*) FROM import_items WHERE run_id = $1`
	e.wantCounts(countCheck{"pages of the first job", items, []any{id}, 1})
	if _, err := e.app.Pool().Exec(context.Background(), `UPDATE jobs SET status = 'failed' WHERE status = 'queued'`); err != nil {
		t.Fatal(err)
	}
	admin.want(http.StatusConflict, "POST", "/api/v1/imports/"+id+"/undo", map[string]any{})
	// The worker stopped: no job is left, so the run can be started again, and goes on.
	done := admin.carryOut(id)
	if done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	e.wantCounts(
		countCheck{"pages", `SELECT count(*) FROM pages WHERE space_id = $1`, []any{spaceOfKey(t, e, "GOESON")}, 5},
		countCheck{"items", items, []any{id}, 5},
		countCheck{"spaces", `SELECT count(*) FROM spaces WHERE key LIKE 'GOESON%'`, nil, 1},
	)
	// The report of a run that went on is that of a run in one go.
	wantReport(t, done["report"].(map[string]any), map[string]float64{"pages": 5, "done": 5, "comments": 2})
}
func TestAFailedConfluenceImportCanBeStartedAgain(t *testing.T) {
	e, admin := confluenceSetup(t)
	s := newSyntheticSpace()
	run := admin.confluenceRead(s.b)
	id := run["id"].(string)
	// A space with the key is made after the report, so the run fails when it starts.
	admin.space("TAKEN")
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "TAKEN"})
	if failed := admin.carryOut(id); failed["state"] != "failed" {
		t.Fatalf("%+v", failed)
	}
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "FREE"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	if n := e.count(`SELECT count(*) FROM pages WHERE space_id = $1`, spaceOfKey(t, e, "FREE")); n != 2 {
		t.Fatalf("%d pages", n)
	}
}

func TestAConfluenceExportInTheSpaceImportPointsToTheAdministration(t *testing.T) {
	e, owner, space := importSetup(t)
	data, err := newSyntheticSpace().b.Zip()
	if err != nil {
		t.Fatal(err)
	}
	status, got := owner.post("/api/v1/spaces/"+space+"/imports?report=1&filename=backup.zip", data)
	if status != http.StatusAccepted {
		t.Fatalf("%d %v", status, got)
	}
	e.runJobs()
	run := owner.ok("GET", "/api/v1/imports/"+got["import_id"].(string), nil)
	reason, _ := run["report"].(map[string]any)["reason"].(string)
	if run["state"] != "failed" || !strings.Contains(reason, "Administration") {
		t.Fatalf("%+v", run)
	}
}

func TestAnXMLExportSentToTheConfluenceImportIsNamed(t *testing.T) {
	_, admin := confluenceSetup(t)
	data := zipOf(t, map[string]string{"entities.xml": "<hibernate-generic/>", "exportDescriptor.properties": "x"})
	status, got := admin.post(confluenceRoute, data)
	if status != http.StatusAccepted {
		t.Fatalf("%d %v", status, got)
	}
	admin.e.runJobs()
	run := admin.ok("GET", "/api/v1/imports/"+got["id"].(string), nil)
	reason, _ := run["report"].(map[string]any)["reason"].(string)
	if run["state"] != "failed" || !strings.Contains(reason, "XML export") {
		t.Fatalf("%+v", run)
	}
}

func TestAnAnnouncedUploadOverTheLimitIsRefusedAtOnce(t *testing.T) {
	e, admin := confluenceSetup(t)
	admin.want(http.StatusNoContent, "PUT", "/api/v1/admin/export-policy", map[string]any{"rules": []any{},
		"limits": map[string]any{"max_export_mib": 100, "max_import_mib": 1}})
	if got := admin.ok("GET", "/api/v1/import-limit", nil); got["max_import_mib"].(float64) != 1 {
		t.Fatalf("%v", got)
	}
	data := bytes.Repeat([]byte("x"), 2<<20)
	if status, _ := admin.post(confluenceRoute, data); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("an upload of 2 MiB over a limit of 1 MiB: %d", status)
	}
	space, _ := admin.space("LIMITS")
	if status, _ := admin.post("/api/v1/spaces/"+space+"/imports?report=1&filename=a.zip", data); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("the space import took an upload over the limit: %d", status)
	}
	if n := e.count(`SELECT count(*) FROM import_runs`); n != 0 {
		t.Fatalf("%d runs were made", n)
	}
}
