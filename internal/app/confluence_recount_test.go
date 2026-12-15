// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// The report of a backup is made once, when the file is read, with no choices. Counting it again
// after the choices shows how many pages stay closed before the run (spec 119, D45).

// closedBackup is a space of two pages, each restricted to a different account.
func closedBackup() *testutil.ConfluenceBackup {
	b := testutil.NewConfluenceBackup()
	b.Person("key-1", "account-1")
	b.Person("key-2", "account-2")
	b.Restrict(b.Page("First", 0, 0, "key-1", "<p>a</p>"), "View", "key-1", "")
	b.Restrict(b.Page("Second", 0, 1, "key-1", "<p>b</p>"), "View", "key-2", "")
	return b
}

func confluenceOf(run map[string]any) map[string]any {
	return run["report"].(map[string]any)["confluence"].(map[string]any)
}

// recount asks for the report again and lets the worker make it.
func (u *user) recount(id string) map[string]any {
	u.e.t.Helper()
	u.ok("POST", "/api/v1/imports/"+id+"/recount", map[string]any{})
	u.e.runJobs()
	return u.ok("GET", "/api/v1/imports/"+id, nil)
}

func TestTheReportCountsTheClosedPagesAgainAfterTheChoices(t *testing.T) {
	e, admin := confluenceSetup(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	run := admin.confluenceRead(closedBackup())
	id := run["id"].(string)
	if closed := confluenceOf(run)["closed_pages"]; closed != 2.0 {
		t.Fatalf("with no choices both pages are closed: %v", closed)
	}
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"accounts": map[string]any{"account-1": member.id}})
	if closed := confluenceOf(admin.ok("GET", "/api/v1/imports/"+id, nil))["closed_pages"]; closed != 2.0 {
		t.Fatalf("saving the choices does not read the backup again: %v", closed)
	}
	again := admin.recount(id)
	report := confluenceOf(again)
	people := report["people"].(map[string]any)
	if again["state"] != "ready" || report["closed_pages"] != 1.0 || people["mapped"] != 1.0 {
		t.Fatalf("state %v, closed %v, people %v", again["state"], report["closed_pages"], people)
	}
	if accounts, _ := report["accounts"].([]any); len(accounts) != 2 {
		t.Fatalf("the people step lost its accounts: %v", report["accounts"])
	}
	if got := storedChoices(t, e, id); !strings.Contains(got, member.id) {
		t.Fatalf("counting again lost the choices: %s", got)
	}
}

func TestCountingAgainNeedsAnAdministratorWhoMadeTheImport(t *testing.T) {
	e, admin := confluenceSetup(t)
	id := admin.confluenceRead(closedBackup())["id"].(string)
	path := "/api/v1/imports/" + id + "/recount"
	editor := e.user("editor@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	editor.want(http.StatusForbidden, "POST", path, map[string]any{})
	second := e.user("second@example.com", identity.AllGlobalPermissions...)
	second.want(http.StatusNotFound, "POST", path, map[string]any{})
	content := e.tokenWith(admin, []string{"content:read", "content:write", "admin:read"}, "")
	if status, out := e.bearer("POST", path, content, `{}`); status != http.StatusForbidden || !strings.Contains(out, "token_scope") {
		t.Fatalf("a token without admin:write: %d %s", status, out)
	}
	if run := admin.ok("GET", "/api/v1/imports/"+id, nil); run["state"] != "ready" {
		t.Fatalf("a refused request changed the run: %v", run["state"])
	}
	if n := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read'`); n != 1 {
		t.Fatalf("a refused request queued a job: %d", n)
	}
}

func TestCountingAgainIsOnlyForARunThatIsReady(t *testing.T) {
	e, admin := confluenceSetup(t)
	id := admin.confluenceRead(closedBackup())["id"].(string)
	path := "/api/v1/imports/" + id + "/recount"
	admin.ok("POST", path, map[string]any{})
	// The report is being made again: a second request, and a change of the choices, wait.
	admin.want(http.StatusConflict, "POST", path, map[string]any{})
	admin.want(http.StatusConflict, "PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "WAITING"})
	if n := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read' AND status = 'queued'`); n != 1 {
		t.Fatalf("%d jobs wait", n)
	}
	e.runJobs()
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	admin.want(http.StatusConflict, "POST", path, map[string]any{})
	e.runJobs()
	admin.want(http.StatusConflict, "POST", path, map[string]any{})
	second := admin.confluenceRead(closedBackup())["id"].(string)
	if status, _ := admin.do("POST", "/api/v1/imports/"+second+"/recount", map[string]any{}); status != http.StatusAccepted {
		t.Fatalf("a second run counts again too: %d", status)
	}
}

func TestACountThatFailsKeepsTheReportTheAccountsAndTheUpload(t *testing.T) {
	e, admin := confluenceSetup(t)
	run := admin.confluenceRead(closedBackup())
	id := run["id"].(string)
	var key string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT object_key FROM import_runs WHERE id = $1`, id).Scan(&key); err != nil {
		t.Fatal(err)
	}
	e.sql(`UPDATE import_runs SET object_key = 'imports/gone' WHERE id = $1`, id)
	admin.ok("POST", "/api/v1/imports/"+id+"/recount", map[string]any{})
	e.runJobs()
	after := admin.ok("GET", "/api/v1/imports/"+id, nil)
	report := confluenceOf(after)
	if after["state"] != "ready" || report["closed_pages"] != 2.0 {
		t.Fatalf("state %v, report %v", after["state"], report)
	}
	if accounts, _ := report["accounts"].([]any); len(accounts) != 2 {
		t.Fatalf("a failed count dropped the accounts: %v", report["accounts"])
	}
	var kept string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT object_key FROM import_runs WHERE id = $1`, id).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != "imports/gone" {
		t.Fatalf("a failed count removed the upload: %q", kept)
	}
	e.sql(`UPDATE import_runs SET object_key = $2 WHERE id = $1`, id, key)
	if got := admin.recount(id); confluenceOf(got)["closed_pages"] != 2.0 || got["state"] != "ready" {
		t.Fatalf("the run cannot be counted after a failure: %v", got["state"])
	}
}

// A count that is never made (its job was cancelled, the server stopped, a write failed) leaves
// the run reading with its upload and the accounts of the report, which nothing would ever clear.
func lostCount(e *env, admin *user, id string) {
	e.t.Helper()
	admin.ok("POST", "/api/v1/imports/"+id+"/recount", map[string]any{})
	e.sql(`UPDATE jobs SET status = 'failed' WHERE kind = 'import_read' AND status = 'queued' AND payload->>'run_id' = $1`, id)
}

func TestACountThatWasLostIsClearedWithItsUploadAfterTheLifetimeOfTheReport(t *testing.T) {
	e, admin := confluenceSetup(t)
	id := admin.confluenceRead(closedBackup())["id"].(string)
	lostCount(e, admin, id)
	purge := func() {
		t.Helper()
		if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	purge()
	if n := e.count(`SELECT count(*) FROM import_runs WHERE id = $1 AND state = 'reading' AND object_key <> ''`, id); n != 1 {
		t.Fatal("a count that was lost a moment ago was cleared before the report has lived its day")
	}
	e.sql(`UPDATE import_runs SET finished_at = now() - interval '25 hours' WHERE id = $1`, id)
	purge()
	if n := e.count(`SELECT count(*) FROM import_runs WHERE id = $1 AND state = 'failed' AND object_key = '' AND people_map = '{}'::jsonb`, id); n != 1 {
		t.Fatal("a count that was lost keeps the upload and the choices past the life of the report")
	}
	report := storedReport(t, e, id)
	for _, leak := range []string{"account-1", "account-2", "key-1", "key-2"} {
		if strings.Contains(report, leak) {
			t.Errorf("the list of accounts is kept past the life of the report: %q", leak)
		}
	}
	admin.want(http.StatusConflict, "POST", "/api/v1/imports/"+id+"/recount", map[string]any{})
}

func TestACountThatIsStillWaitingIsNeitherClearedNorStartedTwice(t *testing.T) {
	e, admin := confluenceSetup(t)
	id := admin.confluenceRead(closedBackup())["id"].(string)
	admin.ok("POST", "/api/v1/imports/"+id+"/recount", map[string]any{})
	e.sql(`UPDATE import_runs SET finished_at = now() - interval '25 hours' WHERE id = $1`, id)
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM import_runs WHERE id = $1 AND state = 'reading' AND object_key <> ''`, id); n != 1 {
		t.Fatal("the upload of a count that is queued was cleared under it")
	}
	admin.want(http.StatusConflict, "POST", "/api/v1/imports/"+id+"/recount", map[string]any{})
	if n := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read' AND status = 'queued'`); n != 1 {
		t.Fatalf("%d counts wait", n)
	}
}

func TestACountThatWasLostCanBeAskedForAgain(t *testing.T) {
	e, admin := confluenceSetup(t)
	id := admin.confluenceRead(closedBackup())["id"].(string)
	lostCount(e, admin, id)
	again := admin.recount(id)
	if again["state"] != "ready" || confluenceOf(again)["closed_pages"] != 2.0 {
		t.Fatalf("a run whose count was lost cannot be counted again: %v", again["state"])
	}
}

func TestACountThatFailsAgainAndAgainSaysSoOnceAndLeavesTheRunReady(t *testing.T) {
	e, admin := confluenceSetup(t)
	id := admin.confluenceRead(closedBackup())["id"].(string)
	e.sql(`UPDATE import_runs SET object_key = 'imports/gone' WHERE id = $1`, id)
	for range 3 {
		got := admin.recount(id)
		if got["state"] != "ready" {
			t.Fatalf("a count that failed left the run %v", got["state"])
		}
	}
	failures := 0
	for _, w := range warningsOf(admin.ok("GET", "/api/v1/imports/"+id, nil)) {
		if strings.Contains(w, "could not be counted again") {
			failures++
		}
	}
	if failures != 1 {
		t.Errorf("the report names the failed count %d times", failures)
	}
}

func TestACountDoesNotLengthenTheLifeOfTheReport(t *testing.T) {
	e, admin := confluenceSetup(t)
	id := admin.confluenceRead(closedBackup())["id"].(string)
	earlier := time.Now().Add(-23 * time.Hour).Truncate(time.Second)
	e.sql(`UPDATE import_runs SET finished_at = $2 WHERE id = $1`, id, earlier)
	admin.recount(id)
	var finished time.Time
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT finished_at FROM import_runs WHERE id = $1`, id).Scan(&finished); err != nil {
		t.Fatal(err)
	}
	if !finished.Equal(earlier) {
		t.Fatalf("a count moved the end of the read from %v to %v, so the accounts would stay longer than a day", earlier, finished)
	}
}

func TestACountThatEndsAfterTheRunMovedOnChangesNothing(t *testing.T) {
	e, admin := confluenceSetup(t)
	id := admin.confluenceRead(closedBackup())["id"].(string)
	admin.ok("POST", "/api/v1/imports/"+id+"/recount", map[string]any{})
	// Something else took the run over while the job waited.
	e.sql(`UPDATE import_runs SET state = 'failed' WHERE id = $1`, id)
	e.runJobs()
	if state := admin.ok("GET", "/api/v1/imports/"+id, nil)["state"]; state != "failed" {
		t.Fatalf("a late count wrote over the run: %v", state)
	}
}
