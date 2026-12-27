// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// A request can be under way when its page or file goes to the trash and is then deleted for good. A row it
// added keeps the page or the file in place, but does not keep the purge from taking its locks. So whoever
// adds something and then writes the page or the file locks that first.

// goesForGood deletes something and then purges it from the trash, in the background.
func (c collabTeam) goesForGood(path, object string) <-chan int {
	return inBackground(func() int {
		if status := c.e.statusOf(c.editor, "DELETE", path, ""); status != http.StatusNoContent {
			return status
		}
		return c.e.statusOf(c.editor, "DELETE", "/api/v1/trash/"+c.e.itemOf(object), "")
	})
}

func (c collabTeam) pageGoesForGood() <-chan int {
	return c.goesForGood("/api/v1/pages/"+c.page, c.page)
}

// posts sends a request in the background.
func (c collabTeam) posts(method, path, body string) <-chan int {
	return inBackground(func() int { return c.e.statusOf(c.editor, method, path, body) })
}

// uploads puts a file on the page of the team, in the background.
func (c collabTeam) uploads(name, content string) <-chan int {
	return inBackground(func() int {
		status, _ := c.editor.upload(c.page, name, content)
		return status
	})
}

// uploaded puts a file on the page of the team, and gives its id.
func (c collabTeam) uploaded(name, content string) string {
	c.e.t.Helper()
	status, body := c.editor.upload(c.page, name, content)
	return fileID(c.e.t, status, body)
}

// endsOrWaits waits until a request ended, or until n connections wait for a lock.
func (e *env) endsOrWaits(done <-chan int, n int) {
	e.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if len(done) > 0 || e.count("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0") >= n {
			return
		}
	}
	e.t.Fatalf("the request did not end, and fewer than %d connections wait", n)
}

func TestAnUploadUnderWayAndThePurgeOfItsPageBothEnd(t *testing.T) {
	for name, stored := range map[string]int{"new file": 1, "new version": 2} {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			if name == "new version" {
				c.uploaded("part.txt", "words")
			}
			// The upload stops after it wrote the file.
			tx, pid := c.e.holding("LOCK TABLE attachment_events IN SHARE MODE")
			uploaded := c.uploads("part.txt", "more words")
			c.e.blockedBy(pid)
			gone := c.pageGoesForGood()
			c.e.awaitWaiting(2)
			c.e.letGo(tx)
			awaitStatus(t, uploaded, "the upload", http.StatusOK, http.StatusCreated)
			awaitStatus(t, gone, "the purge", http.StatusNoContent)
			c.wantGone()
			c.e.wantRows(stored, "SELECT count(*) FROM storage_deletions")
		})
	}
}

func TestAnOlderVersionMadeCurrentAndAPurgeBothEnd(t *testing.T) {
	for _, what := range []string{"page", "file"} {
		t.Run("the "+what, func(t *testing.T) {
			c := newCollabTeam(t)
			file := c.uploaded("part.txt", "words")
			c.uploaded("part.txt", "more words")
			// The request stops at its new version, and the purge at the stored files.
			version, pid := c.e.holding(`INSERT INTO attachment_versions (id, attachment_id, number, object_key, sha256, size, content_type, uploaded_by)
				SELECT gen_random_uuid(), attachment_id, 3, object_key, sha256, size, content_type, uploaded_by
				FROM attachment_versions WHERE attachment_id = $1 AND number = 1`, file)
			made := c.posts("POST", "/api/v1/attachments/"+file+"/versions/1/current", "")
			c.e.blockedBy(pid)
			queue, _ := c.e.holding("LOCK TABLE storage_deletions IN SHARE MODE")
			gone := c.pageGoesForGood
			if what == "file" {
				gone = func() <-chan int { return c.goesForGood("/api/v1/attachments/"+file, file) }
			}
			purged := gone()
			c.e.awaitWaiting(2)
			c.e.letGo(version)
			c.e.endsOrWaits(made, 2)
			c.e.letGo(queue)
			awaitStatus(t, made, "the request", http.StatusNoContent)
			awaitStatus(t, purged, "the purge", http.StatusNoContent)
			c.e.wantRows(0, "SELECT count(*) FROM attachments")
			c.e.wantRows(0, "SELECT count(*) FROM trash_items")
		})
	}
}

func TestARemovedVersionAndAPurgeBothEnd(t *testing.T) {
	for _, what := range []string{"page", "file"} {
		t.Run("the "+what, func(t *testing.T) {
			c := newCollabTeam(t)
			file := c.uploaded("part.txt", "words")
			c.uploaded("part.txt", "more words")
			tx, pid := c.e.holding("SELECT 1 FROM attachment_versions WHERE attachment_id = $1 AND number = 1 FOR SHARE", file)
			removed := c.posts("DELETE", "/api/v1/attachments/"+file+"/versions/1", "")
			c.e.blockedBy(pid)
			gone := c.pageGoesForGood
			if what == "file" {
				gone = func() <-chan int { return c.goesForGood("/api/v1/attachments/"+file, file) }
			}
			purged := gone()
			c.e.awaitWaiting(2)
			c.e.letGo(tx)
			awaitStatus(t, removed, "the request", http.StatusNoContent)
			awaitStatus(t, purged, "the purge", http.StatusNoContent)
			c.e.wantRows(0, "SELECT count(*) FROM attachments")
			c.e.wantRows(0, "SELECT count(*) FROM trash_items")
			c.e.wantRows(2, "SELECT count(*) FROM storage_deletions")
		})
	}
}

// The files are named in another order than that of their ids, in which a purge takes them.
func TestADeleteOfManyFilesAndThePurgeOfTheirPageBothEnd(t *testing.T) {
	for _, at := range []string{"first", "second"} {
		t.Run("stopped at the "+at, func(t *testing.T) {
			c := newCollabTeam(t)
			files := map[string]string{"first": c.uploaded("1.txt", "a"), "second": c.uploaded("2.txt", "b")}
			// The delete stops once it may delete a file, before it writes that one.
			c.e.sql(`CREATE FUNCTION stop_here() RETURNS trigger LANGUAGE plpgsql AS
				$$ BEGIN PERFORM pg_advisory_xact_lock(38); RETURN NEW; END $$`)
			c.e.sql("CREATE TRIGGER stop_here BEFORE INSERT ON trash_items FOR EACH ROW WHEN (NEW.object_id = '" + files[at] + "') EXECUTE FUNCTION stop_here()")
			tx, pid := c.e.holding("SELECT pg_advisory_xact_lock(38)")
			deleted := c.posts("POST", "/api/v1/spaces/"+c.space+"/files/delete", mustJSON(t, map[string]any{"ids": []string{files["second"], files["first"]}}))
			c.e.blockedBy(pid)
			gone := c.pageGoesForGood()
			c.e.awaitWaiting(2)
			c.e.letGo(tx)
			awaitStatus(t, deleted, "the delete", http.StatusOK)
			awaitStatus(t, gone, "the purge", http.StatusNoContent)
			c.wantGone()
		})
	}
}

// officeSaves gives the team of an office file, and a save of that file by an office editor, which runs in
// the background once it is called.
func officeSaves(t *testing.T) (collabTeam, func() <-chan int) {
	t.Helper()
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	headers := f.signed("/contents", saveHeaders("", f.stamp())...)
	save := func() int {
		answer, err := w.trySend("POST", f.uri("/contents"), headers, strings.NewReader("more words"))
		if err != nil {
			return 0
		}
		return answer.status
	}
	return collabTeam{e: w.env, editor: w.owner, space: w.space, page: w.page}, func() <-chan int { return inBackground(save) }
}

func TestAnOfficeSaveUnderWayAndThePurgeOfItsPageBothEnd(t *testing.T) {
	c, save := officeSaves(t)
	// The save stops with the file and its session held.
	tx, pid := c.e.holding("LOCK TABLE attachment_events IN SHARE MODE")
	saved := save()
	c.e.blockedBy(pid)
	gone := c.pageGoesForGood()
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, saved, "the save", http.StatusOK)
	awaitStatus(t, gone, "the purge", http.StatusNoContent)
	c.wantGone()
}
