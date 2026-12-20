// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"testing"
)

// The files a write stored before it rolled back belong to nothing. They go to the queue of
// removals, which waits for the grace of a backup that may be reading them, rather than being
// removed at once (spec 118, D21).

// refuseInserts makes every insert into table fail from now on.
func (e *env) refuseInserts(table string) {
	e.t.Helper()
	e.sql(`CREATE FUNCTION refuse_insert() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION 'refused for the test';
		END $$`)
	e.sql("CREATE TRIGGER refuse_insert BEFORE INSERT ON " + table + " FOR EACH ROW EXECUTE FUNCTION refuse_insert()")
}

// queuedRemovals counts the stored files queued for removal, other than the uploads of imports, which
// the end of an import queues too (spec 119, D49).
func (e *env) queuedRemovals() int {
	e.t.Helper()
	return e.count("SELECT count(*) FROM storage_deletions WHERE object_key NOT LIKE 'imports/%'")
}

func TestAnUploadThatRollsBackQueuesItsFileForRemoval(t *testing.T) {
	e := newEnv(t)
	owner, _, _, space := e.team("ROLL")
	page := owner.page(space, nil, "Files", "text")
	before := e.queuedRemovals()
	e.refuseInserts("attachment_versions")
	if status, body := owner.upload(page, "a.txt", "hello"); status < http.StatusBadRequest {
		t.Fatalf("the upload went through: %d %s", status, body)
	}
	if got := e.queuedRemovals() - before; got != 1 {
		t.Fatalf("%d files are queued for removal, want the one the upload stored", got)
	}
}

func TestANewVersionThatRollsBackQueuesItsFileForRemoval(t *testing.T) {
	e := newEnv(t)
	owner, _, _, space := e.team("ROLL")
	page := owner.page(space, nil, "Files", "text")
	file := owner.file(page, "a.txt", "hello")
	before := e.queuedRemovals()
	e.refuseInserts("attachment_versions")
	if status, body := owner.uploadVersion(file, "a.txt", "hello again"); status < http.StatusBadRequest {
		t.Fatalf("the new version went through: %d %s", status, body)
	}
	if got := e.queuedRemovals() - before; got != 1 {
		t.Fatalf("%d files are queued for removal, want the one the new version stored", got)
	}
}

func TestABundleThatRollsBackQueuesItsFilesForRemoval(t *testing.T) {
	e, admin, owner, space := bundleSetup(t)
	data := bundleOf(t, owner, space)
	status, got := admin.post("/api/v1/admin/bundles?filename=b.zip", data)
	if status != http.StatusAccepted {
		t.Fatalf("%d %v", status, got)
	}
	e.runJobs()
	id := got["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "COPY"})
	before := e.queuedRemovals()
	// The comments are written after the files.
	e.refuseInserts("comments")
	if done := admin.carryOut(id); done["state"] != "failed" {
		t.Fatalf("the bundle went in: %+v", done)
	}
	if got := e.queuedRemovals() - before; got != 1 {
		t.Fatalf("%d files are queued for removal, want the one the bundle stored", got)
	}
}

func TestAConfluencePageThatRollsBackQueuesItsFilesForRemoval(t *testing.T) {
	e, admin := confluenceSetup(t)
	run := admin.confluenceRead(newSyntheticSpace().b)
	id := run["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "ROLLSYN"})
	before := e.queuedRemovals()
	// The labels of the home page are written after its file.
	e.refuseInserts("page_labels")
	if done := admin.carryOut(id); done["state"] != "failed" {
		t.Fatalf("the import went through: %+v", done)
	}
	if got := e.queuedRemovals() - before; got != 1 {
		t.Fatalf("%d files are queued for removal, want the one the home page stored", got)
	}
}
