// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// An import run is written only by the job queued for it last: a read, a carry-out, a count or a
// hand-over. A job that comes late, such as an old job an administrator retried after the run went on
// in another job, ends nothing, writes no page and leaves the upload to the job that has the run. An
// upload goes only with an end that was written.

// carryOutJobs lists the carry-out jobs of a run, oldest first.
func (e *env) carryOutJobs(id string) []string {
	e.t.Helper()
	rows, err := e.app.Pool().Query(context.Background(),
		`SELECT id::text FROM jobs WHERE kind = 'markdown_import' AND payload->>'run_id' = $1 ORDER BY created_at`, id)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var job string
		if err := rows.Scan(&job); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, job)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// An import from Confluence whose first carry-out failed goes on in a second job, which another worker
// holds. An administrator retries the first job: it runs, and must leave the run to the second.
func TestARetriedCarryOutOfARunThatWentOnInAnotherJobEndsNothing(t *testing.T) {
	e, admin, dataDir := importsEnv(t)
	id := e.stoppedRun(admin)
	e.sql(`UPDATE import_runs SET state = 'ready', finished_at = now() WHERE id = $1`, id)
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	first := e.carryOutJobs(id)[0]
	// The first carry-out failed, as its own end would write it.
	e.sql(`UPDATE jobs SET status = 'failed', finished_at = now() WHERE id = $1`, first)
	e.sql(`UPDATE import_runs SET state = 'failed', finished_at = now() WHERE id = $1`, id)
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	second := e.carryOutJobs(id)[1]
	e.sql(`UPDATE jobs SET status = 'running', started_at = now(), heartbeat_at = now() WHERE id = $1`, second)
	admin.ok("POST", "/api/v1/admin/jobs/"+first+"/retry", nil)
	e.runJobs()
	if state := e.stateOfImport(id); state != "running" {
		t.Fatalf("a retried job ended a run that another job has: %s", state)
	}
	if !uploadExists(dataDir, id) {
		t.Fatal("a retried job removed the upload of a run that another job has")
	}
	if n := e.count(`SELECT count(*) FROM spaces WHERE key = 'STOPPED'`); n != 0 {
		t.Fatal("a retried job carried out a run that another job has")
	}
	if n := e.auditActions("import.finished"); n != 0 {
		t.Fatalf("a retried job recorded %d ends of a run that another job has", n)
	}
	// The job that has the run carries it out, and its end is written.
	e.sql(`UPDATE jobs SET status = 'queued', started_at = NULL WHERE id = $1`, second)
	e.runJobs()
	if state := e.stateOfImport(id); state != "done" {
		t.Fatalf("the job that has the run ended it %s", state)
	}
	if uploadExists(dataDir, id) {
		t.Fatal("the upload of a run that is done stays")
	}
	// Its removal is queued with the end, so a removal that failed is done later.
	if n := e.count(`SELECT count(*) FROM storage_deletions WHERE object_key = 'imports/' || $1`, id); n != 1 {
		t.Fatalf("the removal of the upload is queued %d times", n)
	}
}

// A read that fails after its run went on, here to a carry-out, leaves the upload to the run.
func TestAReadThatFailsAfterItsRunWentOnLeavesTheUpload(t *testing.T) {
	starts := map[string]func(admin *user) string{
		"a backup from Confluence": func(admin *user) string {
			status, got := admin.post(confluenceRoute, []byte("this is not a zip"))
			if status != http.StatusAccepted {
				t.Fatalf("upload: %d %v", status, got)
			}
			return got["id"].(string)
		},
		"a markdown file": func(admin *user) string {
			space, _ := admin.space("LATERD")
			return admin.startMarkdownRead(space, "broken.zip", []byte("this is not a zip"))
		},
	}
	for name, start := range starts {
		t.Run(name, func(t *testing.T) {
			e, admin, dataDir := importsEnv(t)
			id := start(admin)
			e.sql(`UPDATE import_runs SET state = 'running' WHERE id = $1`, id)
			e.runJobs()
			if state := e.stateOfImport(id); state != "running" {
				t.Fatalf("a read that failed late ended the run: %s", state)
			}
			if !uploadExists(dataDir, id) {
				t.Fatal("a read that failed late removed the upload of the run")
			}
		})
	}
}

// takeRunOver hands a run, in the transaction of the test that holds it, to another job, queued and of
// a kind no worker here takes, and commits.
func (e *env) takeRunOver(tx pgx.Tx, id string, by *user) {
	e.t.Helper()
	ctx := context.Background()
	if _, err := tx.Exec(ctx, `WITH other AS (INSERT INTO jobs (id, kind, status, payload, created_by)
			VALUES (gen_random_uuid(), 'fx22_other', 'queued', jsonb_build_object('run_id', $1::text), $2) RETURNING id)
		UPDATE import_runs SET job_id = (SELECT id FROM other) WHERE id::text = $1`, id, by.id); err != nil {
		e.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		e.t.Fatal(err)
	}
}

// A carry-out reaches its end while a transaction of the test holds the run, and in that transaction
// the run is taken over by another job. When the carry-out gets the run, it is no longer its own: it
// writes no end and leaves the upload.
func TestACarryOutThatEndsAfterAnotherJobTookTheRunWritesNothing(t *testing.T) {
	e, admin, dataDir := importsEnv(t)
	space, _ := admin.space("TAKEN")
	id := admin.startMarkdownRead(space, "a.md", []byte("# a"))
	e.runJobs()
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	tx, pid := e.holder()
	ctx := context.Background()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM import_runs WHERE id = $1 FOR NO KEY UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	carried := inBackground(func() int {
		if _, err := e.app.Jobs().RunOnce(context.Background()); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
	e.blockedBy(pid)
	e.takeRunOver(tx, id, admin)
	awaitStatus(t, carried, "the carry-out", http.StatusOK)
	if state := e.stateOfImport(id); state != "running" {
		t.Fatalf("a carry-out ended a run another job took: %s", state)
	}
	if !uploadExists(dataDir, id) {
		t.Fatal("a carry-out removed the upload of a run another job took")
	}
	if n := e.auditActions("import.finished"); n != 0 {
		t.Fatalf("a carry-out recorded %d ends of a run another job took", n)
	}
}

// A carry-out waits for its run while a transaction of the test holds it, and in that transaction its
// job is claimed again, as when it was failed as left behind, retried and taken by another worker. The
// carry-out still names the run's job, but its claim is gone: it writes no end and leaves the upload.
func TestACarryOutWhoseClaimWasTakenOverEndsNothing(t *testing.T) {
	e, admin, dataDir := importsEnv(t)
	space, _ := admin.space("CLAIMED")
	id := admin.startMarkdownRead(space, "a.md", []byte("# a"))
	e.runJobs()
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	tx, pid := e.holder()
	ctx := context.Background()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	carried := inBackground(func() int {
		if _, err := e.app.Jobs().RunOnce(context.Background()); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
	e.blockedBy(pid)
	if _, err := tx.Exec(ctx, `UPDATE jobs SET started_at = started_at - interval '1 second', heartbeat_at = now()
		WHERE kind = 'markdown_import' AND payload->>'run_id' = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, carried, "the carry-out", http.StatusOK)
	if state := e.stateOfImport(id); state != "running" {
		t.Fatalf("a carry-out whose claim was taken over ended the run: %s", state)
	}
	if !uploadExists(dataDir, id) {
		t.Fatal("a carry-out whose claim was taken over removed the upload")
	}
	if n := e.auditActions("import.finished"); n != 0 {
		t.Fatalf("a carry-out whose claim was taken over recorded %d ends", n)
	}
}

// An import from Confluence goes on in its next job, whose page waits for the run while a transaction
// of the test holds it, and in that transaction the run is taken over by another job. The page sees it
// when it gets the run, and is not written: a job that came late never writes beside the job that has
// the run.
func TestAPageOfAJobThatLostTheRunIsNotWritten(t *testing.T) {
	e, admin := confluenceSetup(t)
	e.app.Exchange().SetHandOverAfter(time.Nanosecond)
	s := newSyntheticSpace()
	s.b.Page("Extra", s.home, 1, "key-1", "<p>more</p>")
	id := admin.confluenceRead(s.b)["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "LOSTRUN"})
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	ctx := context.Background()
	// The first job writes one page and hands the rest to the next.
	if ran, err := e.app.Jobs().RunOnce(ctx); err != nil || !ran {
		t.Fatalf("%v %v", ran, err)
	}
	items := `SELECT count(*) FROM import_items WHERE run_id = $1`
	written := e.count(items, id)
	tx, pid := e.holder()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM import_runs WHERE id = $1 FOR NO KEY UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	next := inBackground(func() int {
		if _, err := e.app.Jobs().RunOnce(context.Background()); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
	e.blockedBy(pid)
	e.takeRunOver(tx, id, admin)
	awaitStatus(t, next, "the next job", http.StatusOK)
	if n := e.count(items, id); n != written {
		t.Fatalf("a job that lost the run wrote %d pages", n-written)
	}
	if state := e.stateOfImport(id); state != "running" {
		t.Fatalf("a job that lost the run ended it %s", state)
	}
	if n := e.count(`SELECT count(*) FROM jobs WHERE kind = 'markdown_import' AND payload->>'run_id' = $1 AND status = 'queued'`, id); n != 0 {
		t.Fatalf("a job that lost the run handed it over to %d jobs", n)
	}
}

// The first carry-out of an import from Confluence makes its space while a transaction of the test
// holds the run, and in that transaction the run is taken over by another job. The job sees it when it
// gets the run, and makes no space: only the job that owns a run makes what the run writes.
func TestAJobThatLostTheRunMakesNoSpace(t *testing.T) {
	e, admin := confluenceSetup(t)
	id := admin.confluenceRead(newSyntheticSpace().b)["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "NOSPACE"})
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	tx, pid := e.holder()
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM import_runs WHERE id = $1 FOR NO KEY UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	carried := inBackground(func() int {
		if _, err := e.app.Jobs().RunOnce(context.Background()); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
	e.blockedBy(pid)
	e.takeRunOver(tx, id, admin)
	awaitStatus(t, carried, "the carry-out", http.StatusOK)
	if n := e.count(`SELECT count(*) FROM spaces WHERE key = 'NOSPACE'`); n != 0 {
		t.Fatal("a job that lost the run made its space")
	}
	if n := e.count(`SELECT count(*) FROM import_items WHERE run_id = $1`, id); n != 0 {
		t.Fatalf("a job that lost the run wrote %d pages", n)
	}
}

// staleJobOf makes the queued job of a kind of a run one that a stopped worker left running.
func (e *env) staleJobOf(kind, id string) {
	e.t.Helper()
	e.sql(`UPDATE jobs SET status = 'running', started_at = now() - interval '3 minutes', heartbeat_at = now() - interval '3 minutes'
		WHERE kind = $1 AND payload->>'run_id' = $2 AND status = 'queued'`, kind, id)
}

func (e *env) failStale() {
	e.t.Helper()
	if err := e.app.Jobs().FailStale(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

// A carry-out that a stopped worker left ends its run as failed, in the transaction that fails the
// job, so the run never stays running with its upload. An import from Confluence keeps its upload, to
// go on where it stopped, until the clean-up takes it a day later; any other import cannot go on, and
// its upload goes at once.
func TestACarryOutAStoppedWorkerLeftEndsItsRunAsFailed(t *testing.T) {
	t.Run("an import from Confluence", func(t *testing.T) {
		e, admin, dataDir := importsEnv(t)
		id := e.stoppedRun(admin)
		e.sql(`UPDATE import_runs SET state = 'ready', finished_at = now() WHERE id = $1`, id)
		admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
		e.staleJobOf("markdown_import", id)
		e.failStale()
		if state := e.stateOfImport(id); state != "failed" {
			t.Fatalf("a carry-out a stopped worker left leaves its run %s", state)
		}
		if !uploadExists(dataDir, id) {
			t.Fatal("an import from Confluence that stopped lost the upload it goes on from")
		}
		if n := e.auditActions("import.finished"); n != 1 {
			t.Fatalf("%d ends recorded for a run a stopped worker left", n)
		}
		e.sql(`UPDATE import_runs SET finished_at = now() - interval '25 hours' WHERE id = $1`, id)
		e.purgeImports()
		if uploadExists(dataDir, id) {
			t.Fatal("the clean-up left the upload of a run a stopped worker left")
		}
	})
	t.Run("a markdown file", func(t *testing.T) {
		e, admin, dataDir := importsEnv(t)
		space, _ := admin.space("LEFTMD")
		id := admin.startMarkdownRead(space, "a.md", []byte("# a"))
		e.runJobs()
		admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
		e.staleJobOf("markdown_import", id)
		e.failStale()
		if state := e.stateOfImport(id); state != "failed" {
			t.Fatalf("a carry-out a stopped worker left leaves its run %s", state)
		}
		if uploadExists(dataDir, id) {
			t.Fatal("the upload of a run that cannot go on stays")
		}
	})
}

// A read that a stopped worker left is settled as a read that failed: a first read ends failed
// without its upload and says why, and a count goes back to its earlier report.
func TestAReadAStoppedWorkerLeftIsSettled(t *testing.T) {
	t.Run("a first read", func(t *testing.T) {
		e, admin, dataDir := importsEnv(t)
		id := admin.startConfluenceRead()
		e.staleJobOf("import_read", id)
		e.failStale()
		if state := e.stateOfImport(id); state != "failed" {
			t.Fatalf("a first read a stopped worker left leaves its run %s", state)
		}
		if uploadExists(dataDir, id) {
			t.Fatal("the upload of a first read a stopped worker left stays")
		}
		if n := e.count(`SELECT count(*) FROM import_runs WHERE id = $1 AND object_key = ''`, id); n != 1 {
			t.Fatal("a first read a stopped worker left can still be started")
		}
		run := admin.ok("GET", "/api/v1/imports/"+id, nil)
		if reason, _ := run["report"].(map[string]any)["reason"].(string); reason == "" {
			t.Fatalf("a read a stopped worker left says nothing of why: %v", run["report"])
		}
	})
	t.Run("a count", func(t *testing.T) {
		e, admin, dataDir := importsEnv(t)
		id := admin.confluenceRead(closedBackup())["id"].(string)
		admin.ok("POST", "/api/v1/imports/"+id+"/recount", map[string]any{})
		e.staleJobOf("import_read", id)
		e.failStale()
		if state := e.stateOfImport(id); state != "ready" {
			t.Fatalf("a count a stopped worker left leaves its run %s", state)
		}
		if !uploadExists(dataDir, id) {
			t.Fatal("a count a stopped worker left cost the run its upload")
		}
		if run := admin.ok("GET", "/api/v1/imports/"+id, nil); confluenceOf(run) == nil {
			t.Fatal("a count a stopped worker left cost the run its report")
		}
	})
}
