// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"
)

// The clean-up of uploads changes a run only if it is still due when the clean-up holds the row of the
// run, however long it waited for that row, and a run whose upload was cleared is never started again.

// stoppedRun is a backup from Confluence that was read and then stopped a day ago, with its upload.
func (e *env) stoppedRun(admin *user) string {
	e.t.Helper()
	id := admin.confluenceRead(closedBackup())["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "STOPPED"})
	e.sql(`UPDATE import_runs SET state = 'failed', finished_at = now() - interval '25 hours' WHERE id = $1`, id)
	return id
}

// holdingRun locks the row of a run in a transaction of the test and answers it with its backend.
func (e *env) holdingRun(id string) (pgx.Tx, int) {
	e.t.Helper()
	tx, pid := e.holder()
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, id); err != nil {
		e.t.Fatal(err)
	}
	return tx, pid
}

// commitAfter runs statements in the transaction that holds a run, and then commits it.
func (e *env) commitAfter(tx pgx.Tx, id string, statements ...string) {
	e.t.Helper()
	ctx := context.Background()
	for _, query := range statements {
		if _, err := tx.Exec(ctx, query, id); err != nil {
			e.t.Fatalf("%s: %v", query, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		e.t.Fatal(err)
	}
}

// A count of a report that is ordered while the clean-up waits for the row is seen by the clean-up
// when it gets the row: the run is not ended and keeps its upload.
func TestACleanUpSeesACountThatWasOrderedWhileItWaitedForTheRun(t *testing.T) {
	e, admin, dataDir := importsEnv(t)
	id := e.stoppedRun(admin)
	tx, pid := e.holdingRun(id)
	cleaned := inBackground(func() int {
		if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
	e.blockedBy(pid)
	// The count is ordered the way a recount does it: the run reads again, and a job waits for it.
	e.commitAfter(tx, id,
		`UPDATE import_runs SET state = 'reading' WHERE id = $1`,
		`UPDATE jobs SET status = 'queued' WHERE kind = 'import_read' AND payload->>'run_id' = $1`)
	awaitStatus(t, cleaned, "the clean-up", http.StatusOK)
	if state := e.stateOfImport(id); state != "reading" {
		t.Fatalf("the clean-up ended a run whose count waits for a job: %s", state)
	}
	if !uploadExists(dataDir, id) {
		t.Fatal("the clean-up removed the upload of a run whose count waits for a job")
	}
	if n := e.auditActions("import.purged"); n != 0 {
		t.Fatalf("a run that was not cleared has %d entries of a clean-up", n)
	}
}

// A run that stopped and is started again just as the clean-up clears it is never started without its
// upload: it stays as the clean-up left it.
func TestARunWhoseUploadWasClearedMeanwhileIsNotStarted(t *testing.T) {
	e, admin, _ := importsEnv(t)
	id := e.stoppedRun(admin)
	tx, pid := e.holdingRun(id)
	started := inBackground(func() int {
		return e.statusOf(admin, "POST", "/api/v1/imports/"+id+"/run", `{}`)
	})
	e.blockedBy(pid)
	e.commitAfter(tx, id, `UPDATE import_runs SET object_key = '' WHERE id = $1`)
	awaitStatus(t, started, "the start of the run", http.StatusConflict)
	if state := e.stateOfImport(id); state != "failed" {
		t.Fatalf("a run without its upload is %s", state)
	}
	if n := e.count(`SELECT count(*) FROM jobs WHERE kind = 'markdown_import' AND payload->>'run_id' = $1 AND status = 'queued'`, id); n != 0 {
		t.Fatalf("%d jobs were queued for a run without its upload", n)
	}
}

// Every run that the clean-up ends is recorded in the audit log and in the events, with the import's
// id and no names, as the clean-up of exports is.
func TestTheCleanUpOfAnUploadIsRecordedWithoutNames(t *testing.T) {
	e, admin, dataDir := importsEnv(t)
	id := e.stoppedRun(admin)
	e.purgeImports()
	if uploadExists(dataDir, id) {
		t.Fatal("the upload stays")
	}
	if n := e.auditActions("import.purged"); n != 1 {
		t.Fatalf("%d audit entries for the clean-up of one run", n)
	}
	if n := e.outboxCount("import.purged"); n != 1 {
		t.Fatalf("%d events for the clean-up of one run", n)
	}
	e.purgeImports()
	if n := e.auditActions("import.purged"); n != 1 {
		t.Fatalf("a run that was cleared once has %d audit entries after a second clean-up", n)
	}
}
