// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// A run changes state only from the states its change belongs to: a read ends a run that is reading, a
// carry-out one that is running, and the clean-up of uploads clears only a run that is still due when
// it changes it. A job or a clean-up that comes late leaves a run that moved on alone.

// importsEnv is a test installation whose data folder the test knows, so it can see an upload go.
func importsEnv(t *testing.T) (e *env, admin *user, dataDir string) {
	t.Helper()
	dataDir = t.TempDir()
	e = newEnvWith(t, func(c *config.Config) { c.DataDir = dataDir })
	return e, e.user("admin@example.com", identity.AllGlobalPermissions...), dataDir
}

// uploadExists says whether the upload of a run is still stored.
func uploadExists(dataDir, run string) bool {
	_, err := os.Stat(filepath.Join(dataDir, "objects", "imports", run))
	return err == nil
}

// startConfluenceRead uploads a backup and leaves its job queued, so the run stays reading.
func (u *user) startConfluenceRead() string {
	u.e.t.Helper()
	data, err := closedBackup().Zip()
	if err != nil {
		u.e.t.Fatal(err)
	}
	status, got := u.post(confluenceRoute, data)
	if status != http.StatusAccepted {
		u.e.t.Fatalf("upload: %d %v", status, got)
	}
	return got["id"].(string)
}

// startMarkdownRead uploads a file for a report and leaves its job queued, so the run stays reading.
func (u *user) startMarkdownRead(space, filename string, body []byte) string {
	u.e.t.Helper()
	status, got := u.post("/api/v1/spaces/"+space+"/imports?report=1&filename="+url.QueryEscape(filename), body)
	if status != http.StatusAccepted {
		u.e.t.Fatalf("upload: %d %v", status, got)
	}
	return got["import_id"].(string)
}

func (e *env) purgeImports() {
	e.t.Helper()
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) stateOfImport(id string) string {
	e.t.Helper()
	var state string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT state FROM import_runs WHERE id = $1`, id).Scan(&state); err != nil {
		e.t.Fatal(err)
	}
	return state
}

// A clean-up lists the runs that are due, and then clears each. A run that went on in between, such as
// an import that stopped and was started again, is no longer due and keeps its upload.
func TestACleanUpLeavesARunThatWasTakenUpAgainAfterItWasListed(t *testing.T) {
	e, admin, dataDir := importsEnv(t)
	id := admin.confluenceRead(closedBackup())["id"].(string)
	e.sql(`UPDATE import_runs SET state = 'failed', finished_at = now() - interval '25 hours' WHERE id = $1`, id)
	if !uploadExists(dataDir, id) {
		t.Fatal("the upload is not stored")
	}
	tx, pid := e.holder()
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	cleaned := inBackground(func() int {
		if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
	e.blockedBy(pid)
	// The run is started again while the clean-up waits for its row.
	if _, err := tx.Exec(context.Background(), `UPDATE import_runs SET state = 'running' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, cleaned, "the clean-up", http.StatusOK)
	if state := e.stateOfImport(id); state != "running" {
		t.Fatalf("the clean-up ended a run that was running: %s", state)
	}
	if !uploadExists(dataDir, id) {
		t.Fatal("the clean-up removed the upload of a run that was running")
	}
}

// A first read that no job makes any more would stay reading for good, with its upload: it has no end
// to count a day from. It is cleared once it has waited longer than a job may run, and never while a
// job of it waits or runs.
func TestAFirstReadThatNoJobMakesIsClearedWithItsUpload(t *testing.T) {
	starts := map[string]func(admin *user) string{
		"a backup from Confluence": func(admin *user) string { return admin.startConfluenceRead() },
		"a markdown file": func(admin *user) string {
			space, _ := admin.space("STUCK")
			return admin.startMarkdownRead(space, "a.md", []byte("# a"))
		},
	}
	for name, start := range starts {
		t.Run(name, func(t *testing.T) {
			e, admin, dataDir := importsEnv(t)
			id := start(admin)
			age := func(interval string) {
				e.sql(`UPDATE import_runs SET created_at = now() - $2::interval WHERE id = $1`, id, interval)
			}
			// Its job waits: however old the run is, the job will end it.
			age("30 hours")
			e.purgeImports()
			if state := e.stateOfImport(id); state != "reading" || !uploadExists(dataDir, id) {
				t.Fatalf("a read that a job still waits to make was cleared: %s", state)
			}
			// The job is gone (cancelled, lost to a crash): nothing will end the run.
			e.sql(`UPDATE jobs SET status = 'failed' WHERE kind = 'import_read' AND payload->>'run_id' = $1`, id)
			age("90 minutes")
			e.purgeImports()
			if state := e.stateOfImport(id); state != "reading" || !uploadExists(dataDir, id) {
				t.Fatalf("a read was cleared before a job could have made it: %s", state)
			}
			age("3 hours")
			e.purgeImports()
			if state := e.stateOfImport(id); state != "failed" {
				t.Fatalf("a read that no job makes stays %s", state)
			}
			if uploadExists(dataDir, id) {
				t.Fatal("the upload of a read that no job makes stays")
			}
			run := admin.ok("GET", "/api/v1/imports/"+id, nil)
			if reason, _ := run["report"].(map[string]any)["reason"].(string); reason == "" {
				t.Fatalf("a read that failed says nothing of why: %v", run["report"])
			}
		})
	}
}

// A read that fails ends only a run that is reading: a run that is carried out meanwhile stays so.
func TestAReadThatFailsDoesNotEndARunThatIsBeingCarriedOut(t *testing.T) {
	e, admin, _ := importsEnv(t)
	space, _ := admin.space("READS")
	id := admin.startMarkdownRead(space, "broken.zip", []byte("this is not a zip"))
	e.sql(`UPDATE import_runs SET state = 'running' WHERE id = $1`, id)
	e.runJobs()
	if state := e.stateOfImport(id); state != "running" {
		t.Fatalf("a read that failed ended a run that is carried out: %s", state)
	}
	if n := e.auditActions("import.finished"); n != 0 {
		t.Fatalf("a read that came late recorded %d ends", n)
	}
}

// A carry-out job of a run that is not running, such as one that was undone, writes no page.
func TestACarryOutThatComesLateWritesNoPages(t *testing.T) {
	e, admin, dataDir := importsEnv(t)
	space, _ := admin.space("LATEPG")
	id := admin.startMarkdownRead(space, "a.md", []byte("# a"))
	e.runJobs()
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	e.sql(`UPDATE import_runs SET state = 'undone' WHERE id = $1`, id)
	before := e.count(`SELECT count(*) FROM pages WHERE space_id = $1`, space)
	e.runJobs()
	if after := e.count(`SELECT count(*) FROM pages WHERE space_id = $1`, space); after != before {
		t.Fatalf("a carry-out that came late wrote %d pages", after-before)
	}
	if !uploadExists(dataDir, id) {
		t.Fatal("a carry-out that came late removed the upload of a run that moved on")
	}
}

// A job that ends after its run moved on, such as a retry after an undo, writes nothing: not its end
// and not an audit entry.
func TestAJobThatEndsAfterItsRunMovedOnChangesNothing(t *testing.T) {
	t.Run("a read that fails", func(t *testing.T) {
		e, admin, _ := importsEnv(t)
		space, _ := admin.space("LATE")
		id := admin.startMarkdownRead(space, "broken.zip", []byte("this is not a zip"))
		e.sql(`UPDATE import_runs SET state = 'undone' WHERE id = $1`, id)
		e.runJobs()
		if state := e.stateOfImport(id); state != "undone" {
			t.Fatalf("a read that came late wrote over an undone run: %s", state)
		}
		if n := e.auditActions("import.finished"); n != 0 {
			t.Fatalf("a read that came late recorded %d ends", n)
		}
	})
	t.Run("a carry-out", func(t *testing.T) {
		e, admin, _ := importsEnv(t)
		space, _ := admin.space("LATE")
		id := admin.startMarkdownRead(space, "a.md", []byte("# a"))
		e.runJobs()
		admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
		e.sql(`UPDATE import_runs SET state = 'undone' WHERE id = $1`, id)
		e.runJobs()
		if state := e.stateOfImport(id); state != "undone" {
			t.Fatalf("a carry-out that came late wrote over an undone run: %s", state)
		}
		if n := e.auditActions("import.finished"); n != 0 {
			t.Fatalf("a carry-out that came late recorded %d ends", n)
		}
	})
}
