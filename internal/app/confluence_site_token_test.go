// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Giving a space that was read from a site a token again, so that it can be written (spec 125, D50).

const writeToken = "synthetic-writer-credential-for-tests"

func tokenAgain() map[string]any {
	return map[string]any{"email": "reader@example.com", "token": writeToken}
}

// readRun reads the invented site and returns the id of the run, which is ready.
func readRun(t *testing.T, admin *user, d *importSiteDouble) string {
	t.Helper()
	run := admin.readSite(d)
	if run["state"] != "ready" {
		t.Fatalf("%+v", run)
	}
	return run["id"].(string)
}

func (u *user) setToken(id string) {
	u.e.t.Helper()
	u.ok("PUT", siteConnectionsRoute+"/"+id, tokenAgain())
}

func (e *env) purge() {
	e.t.Helper()
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func TestAReadRunTakesATokenAgainWhichIsKeptSealedAndRecorded(t *testing.T) {
	e, admin, d, logs := importSiteEnv(t)
	id := readRun(t, admin, d)
	before := d.called("/wiki/api/v2/spaces/9001")
	got := admin.ok("PUT", siteConnectionsRoute+"/"+id, tokenAgain())
	if got["id"] != id || got["account"] != "Invented Reader" {
		t.Fatalf("%+v", got)
	}
	if d.called("/wiki/api/v2/spaces/9001") == before {
		t.Fatal("the space was not asked for with the new token")
	}
	if e.connectionRows() != 1 || len(e.wherever(writeToken)) != 0 {
		t.Fatalf("%d connections, the token in %v", e.connectionRows(), e.wherever(writeToken))
	}
	if strings.Contains(logs.String(), writeToken) {
		t.Fatal("the token is in the log")
	}
	entries, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: "import.connection_set", Limit: 10})
	if err != nil || len(entries) != 2 {
		t.Fatalf("%d audit entries, %v", len(entries), err)
	}
	// Given twice, it is kept once.
	admin.setToken(id)
	if e.connectionRows() != 1 {
		t.Fatalf("%d connections", e.connectionRows())
	}
}

func TestOnlyTheAdministratorWhoReadTheSpaceMayGiveItAToken(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	other := e.user("other-admin@example.com", identity.AllGlobalPermissions...)
	member := e.user("member-only@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	other.want(http.StatusNotFound, "PUT", siteConnectionsRoute+"/"+id, tokenAgain())
	member.want(http.StatusForbidden, "PUT", siteConnectionsRoute+"/"+id, tokenAgain())
	if e.connectionRows() != 0 {
		t.Fatal("a token was kept")
	}
}

func TestARunThatDoesNotWaitForATokenTakesNone(t *testing.T) {
	for name, change := range map[string]string{
		"being written":            `UPDATE import_runs SET state = 'running'`,
		"done":                     `UPDATE import_runs SET state = 'done'`,
		"without its snapshot":     `UPDATE import_runs SET object_key = ''`,
		"of an upload, not a site": `UPDATE import_runs SET source = 'upload', source_site = ''`,
		"with a job that waits":    `UPDATE jobs SET status = 'queued' WHERE kind = 'import_read_site'`,
	} {
		t.Run(name, func(t *testing.T) {
			e, admin, d, _ := importSiteEnv(t)
			id := readRun(t, admin, d)
			e.sql(change)
			calls := d.called("/wiki/")
			status, body := admin.do("PUT", siteConnectionsRoute+"/"+id, tokenAgain())
			if status != http.StatusConflict && status != http.StatusNotFound {
				t.Fatalf("%d %s", status, body)
			}
			if e.connectionRows() != 0 || d.called("/wiki/") != calls {
				t.Fatal("the site was called, or a token was kept")
			}
		})
	}
}

func TestATokenOfAWriteThatTheSiteRefusesIsNotKept(t *testing.T) {
	for name, path := range map[string]string{
		"the account": "/wiki/rest/api/user/current",
		"the space":   "/wiki/api/v2/spaces/9001",
	} {
		t.Run(name, func(t *testing.T) {
			e, admin, d, _ := importSiteEnv(t)
			id := readRun(t, admin, d)
			d.setOverride(answerAt(path, http.StatusNotFound, ""))
			admin.want(http.StatusBadRequest, "PUT", siteConnectionsRoute+"/"+id, tokenAgain())
			if e.connectionRows() != 0 {
				t.Fatal("a token was kept")
			}
		})
	}
}

func TestATokenIsNotSentToAHostTakenOffTheList(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	e.sql(`DELETE FROM outgoing_hosts`)
	calls := d.called("/wiki/")
	// The refusal of the run names the host it read from; the client would refuse the call as well.
	out := admin.want(http.StatusConflict, "PUT", siteConnectionsRoute+"/"+id, tokenAgain())
	if !strings.Contains(out, "does not call") || !strings.Contains(out, "any more") {
		t.Fatal(out)
	}
	if d.called("/wiki/") != calls || e.connectionRows() != 0 {
		t.Fatal("the site was called, or a token was kept")
	}
}

func TestATokenThatWaitsForTheWriteIsWipedAfterAnHour(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	admin.setToken(id)
	e.sql(`UPDATE import_connections SET created_at = now() - interval '50 minutes'`)
	e.purge()
	if e.connectionRows() != 1 {
		t.Fatal("wiped before its hour")
	}
	e.sql(`UPDATE import_connections SET created_at = now() - interval '61 minutes'`)
	e.purge()
	if e.connectionRows() != 0 {
		t.Fatal("kept past its hour")
	}
	if e.runState(id) != "ready" {
		t.Fatalf("the run is %s", e.runState(id))
	}
}

func TestTheCleanUpKeepsTheTokenOfAWriteThatGoesOnAndEndsOneOlderThanADay(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	admin.setToken(id)
	e.sql(`UPDATE import_runs SET state = 'running'`)
	e.sql(`UPDATE import_connections SET created_at = now() - interval '23 hours'`)
	e.purge()
	if e.runState(id) != "running" || e.connectionRows() != 1 {
		t.Fatalf("the run is %s, %d connections", e.runState(id), e.connectionRows())
	}
	e.sql(`UPDATE import_connections SET created_at = now() - interval '25 hours'`)
	e.purge()
	if e.runState(id) != "failed" || e.connectionRows() != 0 {
		t.Fatalf("the run is %s, %d connections", e.runState(id), e.connectionRows())
	}
	// It can go on with a new token: what was read is kept.
	admin.setToken(id)
}

func TestRemovingTheConnectionOfAWriteStopsItAndKeepsWhatWasRead(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	admin.setToken(id)
	e.sql(`UPDATE import_runs SET state = 'running'`)
	admin.want(http.StatusNoContent, "DELETE", siteConnectionsRoute+"/"+id, nil)
	if e.runState(id) != "failed" || e.connectionRows() != 0 {
		t.Fatalf("the run is %s, %d connections", e.runState(id), e.connectionRows())
	}
	admin.setToken(id)
}

func TestCountingTheReportAgainKeepsTheTokenForTheWrite(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	admin.setToken(id)
	admin.ok("POST", "/api/v1/imports/"+id+"/recount", nil)
	e.runJobs()
	if e.runState(id) != "ready" || e.connectionRows() != 1 {
		t.Fatalf("the run is %s, %d connections", e.runState(id), e.connectionRows())
	}
}

func TestASiteWriteKeepsTheOneImportFromASiteAtATime(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	readRun(t, admin, d)
	e.sql(`UPDATE import_runs SET state = 'running'`)
	second := admin.connect(d)
	admin.want(http.StatusConflict, "POST", siteConnectionsRoute+"/"+second+"/imports", map[string]any{"space_id": importSiteSpaceID})
}

// A count calls nothing, so taking the token away does not end it: the run keeps what was read, and can
// be given a token again.
func TestRemovingTheConnectionLeavesACountOfTheReportToEnd(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	admin.setToken(id)
	admin.ok("POST", "/api/v1/imports/"+id+"/recount", nil)
	admin.want(http.StatusNoContent, "DELETE", siteConnectionsRoute+"/"+id, nil)
	if got := e.runState(id); got != "reading" || e.connectionRows() != 0 {
		t.Fatalf("the run is %s, %d connections", got, e.connectionRows())
	}
	e.runJobs()
	if got := e.runState(id); got != "ready" {
		t.Fatalf("the run is %s: %s", got, e.runReason(id))
	}
}

func TestAFailedWriteCannotBePutBackWhenItsImportIsOver(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	e.downloads()
	id := stoppedAfterFiles(t, e, admin, d)
	job := e.scalar(`SELECT job_id::text FROM import_runs WHERE id = $1`, id)
	e.sql(`UPDATE jobs SET status = 'failed', finished_at = now() WHERE id = $1`, job)
	out := admin.want(http.StatusConflict, "POST", "/api/v1/admin/jobs/"+job+"/retry", nil)
	if !strings.Contains(out, "site_write_over") {
		t.Fatal(out)
	}
}
