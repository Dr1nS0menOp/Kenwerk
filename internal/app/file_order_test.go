// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// Whoever adds or changes a file takes its locks in one order: the space, the file, the page, and then the
// names, the versions and the search rows it writes. The purge of a space and of a page, and the move of a
// page or a file, take them in that order too.

// wentWell are the answers of a change of a file that was made.
var wentWell = []int{http.StatusOK, http.StatusCreated, http.StatusNoContent}

// addsVersion puts a new version on a file by its id, in the background.
func (c collabTeam) addsVersion(file, content string) <-chan int {
	return inBackground(func() int {
		status, _ := c.editor.uploadVersion(file, "part.txt", content)
		return status
	})
}

// renames gives a file another name, in the background.
func (c collabTeam) renames(file, name string) <-chan int {
	c.e.t.Helper()
	return c.posts("PATCH", "/api/v1/attachments/"+file, mustJSON(c.e.t, map[string]any{"filename": name, "comment": ""}))
}

// movesFile puts a file on another page, in the background.
func (c collabTeam) movesFile(file, page string) <-chan int {
	c.e.t.Helper()
	return c.posts("POST", "/api/v1/attachments/"+file+"/move", mustJSON(c.e.t, map[string]any{"page_id": page}))
}

// goesAway ends a transaction of the test's own that deleted a row, so whoever waits for the row finds none.
func (c collabTeam) goesAway(table, id string, meanwhile func(pid int)) {
	c.e.t.Helper()
	tx, pid := c.e.holding("DELETE FROM "+table+" WHERE id = $1", id)
	meanwhile(pid)
	if err := tx.Commit(c.e.t.Context()); err != nil {
		c.e.t.Fatal(err)
	}
}

// fileChange is a request that changes a file.
type fileChange struct {
	name string
	// stop holds the change after it wrote the file.
	stop string
	send func(c collabTeam, file string) <-chan int
}

var fileChanges = []fileChange{
	{"new version", "LOCK TABLE attachment_events IN SHARE MODE", func(c collabTeam, _ string) <-chan int { return c.uploads("part.txt", "even more words") }},
	{"new version by its id", "LOCK TABLE attachment_events IN SHARE MODE", func(c collabTeam, file string) <-chan int { return c.addsVersion(file, "even more words") }},
	{"older version made current", "LOCK TABLE attachment_events IN SHARE MODE", func(c collabTeam, file string) <-chan int {
		return c.posts("POST", "/api/v1/attachments/"+file+"/versions/1/current", "")
	}},
	{"new name", "LOCK TABLE audit_pending IN SHARE MODE", func(c collabTeam, file string) <-chan int { return c.renames(file, "new.txt") }},
}

// twoVersions puts a file with two versions on the page of the team.
func (c collabTeam) twoVersions() string {
	c.e.t.Helper()
	file := c.uploaded("part.txt", "words")
	c.uploaded("part.txt", "more words")
	return file
}

func TestAChangeOfAFileAndANewFileOnItsPageBothEnd(t *testing.T) {
	for _, change := range fileChanges {
		t.Run(change.name, func(t *testing.T) {
			c := newCollabTeam(t)
			file := c.twoVersions()
			tx, pid := c.e.holding(change.stop)
			changed := change.send(c, file)
			c.e.blockedBy(pid)
			added := c.uploads("other.txt", "words")
			c.e.awaitWaiting(2)
			c.e.letGo(tx)
			awaitStatus(t, changed, "the change", wentWell...)
			awaitStatus(t, added, "the upload", http.StatusCreated)
			c.e.wantRows(2, "SELECT count(*) FROM attachments WHERE page_id = $1", c.page)
		})
	}
}

func TestAnOfficeSaveAndANewFileOnItsPageBothEnd(t *testing.T) {
	for name, limit := range map[string]int{"no limit": 0, "a space with a limit": 100} {
		t.Run(name, func(t *testing.T) {
			c, save := officeSaves(t)
			c.e.sql("UPDATE spaces SET storage_limit_mib = $2 WHERE id = $1", c.space, limit)
			tx, pid := c.e.holding("LOCK TABLE attachment_events IN SHARE MODE")
			saved := save()
			c.e.blockedBy(pid)
			added := c.uploads("other.txt", "words")
			c.e.awaitWaiting(2)
			c.e.letGo(tx)
			awaitStatus(t, saved, "the save", http.StatusOK)
			awaitStatus(t, added, "the upload", http.StatusCreated)
			c.e.wantRows(2, "SELECT count(*) FROM attachments WHERE page_id = $1", c.page)
		})
	}
}

// The save comes first and waits for the file, and an upload of the same file waits behind it.
func TestAnOfficeSaveAndAnUploadOfThatFileInASpaceWithALimitBothEnd(t *testing.T) {
	c, save := officeSaves(t)
	c.e.sql("UPDATE spaces SET storage_limit_mib = 100 WHERE id = $1", c.space)
	name := c.e.scalar("SELECT filename FROM attachments WHERE page_id = $1", c.page)
	tx, pid := c.e.holding("SELECT 1 FROM attachments WHERE page_id = $1 FOR UPDATE", c.page)
	saved := save()
	c.e.blockedBy(pid)
	uploaded := c.uploads(name, "even more words")
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, saved, "the save", http.StatusOK)
	awaitStatus(t, uploaded, "the upload", wentWell...)
	c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE page_id = $1 AND current_version = 3", c.page)
}

// Whoever holds a trash item can want its file, and whoever holds a file its page. So a move that waits for
// the one holds nothing that comes after it.
func TestAMoveTakesTheTrashThenTheFilesThenThePage(t *testing.T) {
	const files, pages = "SELECT id::text FROM attachments FOR UPDATE SKIP LOCKED", "SELECT id::text FROM pages FOR UPDATE SKIP LOCKED"
	for held, free := range map[string]map[string]string{
		"trash_items": {"the file in the trash": files, "the page": pages},
		"attachments": {"the page": pages},
	} {
		t.Run(held, func(t *testing.T) {
			c := newCollabTeam(t)
			target, _ := c.editor.space("DST")
			file := c.trashedFile()
			tx, pid := c.e.holding("SELECT 1 FROM " + held + " FOR UPDATE")
			moved := c.movesTo(target)
			c.e.blockedBy(pid)
			for what, query := range free {
				if rows := c.e.unlockedRows(query); !slices.Contains(rows, file) && !slices.Contains(rows, c.page) {
					t.Errorf("the move waits for %s and holds %s", held, what)
				}
			}
			c.e.letGo(tx)
			awaitStatus(t, moved, "the move", http.StatusOK)
		})
	}
}

func TestAMoveWaitsForAChangeOfAFileThatCameFirst(t *testing.T) {
	for _, change := range fileChanges {
		t.Run(change.name, func(t *testing.T) {
			c := newCollabTeam(t)
			target, _ := c.editor.space("DST")
			file := c.twoVersions()
			tx, pid := c.e.holding(change.stop)
			changed := change.send(c, file)
			changer := c.e.blockedBy(pid)
			moved := c.movesTo(target)
			c.e.waitsFor(changer, "")
			c.e.letGo(tx)
			awaitStatus(t, changed, "the change", wentWell...)
			awaitStatus(t, moved, "the move", http.StatusOK)
			c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND space_id = $2 AND (current_version = 3 OR filename = 'new.txt')", file, target)
		})
	}
}

// A change that waited for a move of its page starts again in the new space.
func TestAChangeOfAFileDuringAMoveIsMadeInTheNewSpace(t *testing.T) {
	for _, change := range fileChanges {
		t.Run(change.name, func(t *testing.T) {
			c := newCollabTeam(t)
			target, _ := c.editor.space("DST")
			file := c.twoVersions()
			tx, pid := c.e.holding("LOCK TABLE access_requests IN SHARE MODE")
			moved := c.movesTo(target)
			mover := c.e.blockedBy(pid)
			changed := change.send(c, file)
			c.e.waitsFor(mover, "")
			c.e.letGo(tx)
			awaitStatus(t, moved, "the move", http.StatusOK)
			awaitStatus(t, changed, "the change", wentWell...)
			c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE space_id = $1 AND (current_version = 3 OR filename = 'new.txt')", target)
			c.e.wantRows(0, "SELECT count(*) FROM attachments WHERE space_id = $1", c.space)
		})
	}
}

func TestANewFileDuringAMoveIsPutInTheNewSpace(t *testing.T) {
	c := newCollabTeam(t)
	target, _ := c.editor.space("DST")
	tx, pid := c.e.holding("LOCK TABLE access_requests IN SHARE MODE")
	moved := c.movesTo(target)
	mover := c.e.blockedBy(pid)
	uploaded := c.uploads("part.txt", "words")
	c.e.waitsFor(mover, "")
	c.e.letGo(tx)
	awaitStatus(t, moved, "the move", http.StatusOK)
	awaitStatus(t, uploaded, "the upload", http.StatusCreated)
	c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE space_id = $1", target)
	c.e.wantRows(0, "SELECT count(*) FROM attachments WHERE space_id = $1", c.space)
}

// The room that counts is that of the space the page is in by then.
func TestAnUploadDuringAMoveNeedsRoomInTheNewSpace(t *testing.T) {
	c := newCollabTeam(t)
	target, _ := c.editor.space("DST")
	c.e.sql("UPDATE spaces SET storage_limit_mib = 1 WHERE id = $1", target)
	tx, pid := c.e.holding("LOCK TABLE access_requests IN SHARE MODE")
	moved := c.movesTo(target)
	mover := c.e.blockedBy(pid)
	uploaded := c.uploads("part.txt", strings.Repeat("x", 1<<20+1))
	c.e.waitsFor(mover, "")
	c.e.letGo(tx)
	awaitStatus(t, moved, "the move", http.StatusOK)
	awaitStatus(t, uploaded, "the upload", http.StatusRequestEntityTooLarge)
	c.e.wantRows(0, "SELECT count(*) FROM attachments")
	c.e.wantRows(1, "SELECT count(*) FROM storage_deletions")
}

// Uploads to a space with a limit take turns at the space, so whoever adds a version takes it before the file.
func TestTwoNewVersionsInASpaceWithALimitBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	c.e.sql("UPDATE spaces SET storage_limit_mib = 100 WHERE id = $1", c.space)
	file := c.uploaded("part.txt", "words")
	tx, pid := c.e.holding("SELECT 1 FROM attachments WHERE id = $1 FOR UPDATE", file)
	first := c.addsVersion(file, "more words")
	c.e.blockedBy(pid)
	second := c.uploads("part.txt", "even more words")
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, first, "the first", wentWell...)
	awaitStatus(t, second, "the second", wentWell...)
	c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND current_version = 3", file)
}

// The move of a file to a space with a limit takes its turn at the space too, before the pages.
func TestAFileMoveToASpaceWithALimitAndAnUploadThereBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	limited, _ := c.editor.space("DST")
	c.e.sql("UPDATE spaces SET storage_limit_mib = 100 WHERE id = $1", limited)
	target := c.editor.page(limited, nil, "Target", "x")
	file := c.uploaded("part.txt", "words")
	tx, pid := c.e.holding("SELECT 1 FROM pages WHERE id = $1 FOR UPDATE", target)
	moved := c.movesFile(file, target)
	c.e.blockedBy(pid)
	uploaded := inBackground(func() int {
		status, _ := c.editor.upload(target, "other.txt", "words")
		return status
	})
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, moved, "the move", http.StatusOK)
	awaitStatus(t, uploaded, "the upload", http.StatusCreated)
}

// spaceGoesForGood deletes a space and has root purge it from the trash, in the background.
func (c collabTeam) spaceGoesForGood(root *user, space string) <-chan int {
	return inBackground(func() int {
		if status := c.e.statusOf(c.editor, "DELETE", "/api/v1/spaces/"+space, ""); status != http.StatusNoContent {
			return status
		}
		return c.e.statusOf(root, "DELETE", "/api/v1/trash/"+c.e.itemOf(space), "")
	})
}

func TestAFileThatComesToASpaceAndThePurgeOfThatSpaceBothEnd(t *testing.T) {
	ways := map[string]func(c collabTeam) (space string, done func() <-chan int){
		"upload": func(c collabTeam) (string, func() <-chan int) {
			return c.space, func() <-chan int { return c.uploads("part.txt", "words") }
		},
		"move": func(c collabTeam) (string, func() <-chan int) {
			space, _ := c.editor.space("DST")
			target, file := c.editor.page(space, nil, "Target", "x"), c.uploaded("part.txt", "words")
			return space, func() <-chan int { return c.movesFile(file, target) }
		},
	}
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			root := c.e.user("root@example.com", identity.AllGlobalPermissions...)
			space, send := way(c)
			// The request stops before it writes the row of the file.
			tx, pid := c.e.holding("LOCK TABLE attachments IN SHARE MODE")
			done := send()
			c.e.blockedBy(pid)
			purged := c.spaceGoesForGood(root, space)
			c.e.awaitWaiting(2)
			c.e.letGo(tx)
			awaitStatus(t, done, "the "+name, http.StatusOK, http.StatusCreated)
			awaitStatus(t, purged, "the purge", http.StatusNoContent)
			c.e.wantRows(0, "SELECT count(*) FROM spaces WHERE id = $1", space)
			c.e.wantRows(0, "SELECT count(*) FROM attachments")
			c.e.wantRows(1, "SELECT count(*) FROM storage_deletions")
		})
	}
}

func TestAChangeOfAFileAndThePurgeOfItsSpaceBothEnd(t *testing.T) {
	for _, change := range fileChanges {
		t.Run(change.name, func(t *testing.T) {
			c := newCollabTeam(t)
			root := c.e.user("root@example.com", identity.AllGlobalPermissions...)
			file := c.twoVersions()
			tx, pid := c.e.holding(change.stop)
			changed := change.send(c, file)
			c.e.blockedBy(pid)
			if free := c.e.unlockedRows("SELECT id::text FROM spaces FOR UPDATE SKIP LOCKED"); slices.Contains(free, c.space) {
				t.Error("the change does not hold its space, so a purge of the space can come between its locks")
			}
			gone := c.spaceGoesForGood(root, c.space)
			c.e.awaitWaiting(2)
			c.e.letGo(tx)
			awaitStatus(t, changed, "the change", wentWell...)
			awaitStatus(t, gone, "the purge", http.StatusNoContent)
			c.e.wantRows(0, "SELECT count(*) FROM attachments")
		})
	}
}

// A file that came to a page goes for good with that page, and so does its content.
func TestAFileMoveAndThePurgeOfItsNewPageBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	file := c.uploaded("part.txt", "words")
	target := c.editor.page(c.space, nil, "Target", "x")
	tx, pid := c.e.holding("LOCK TABLE attachment_events IN SHARE MODE")
	moved := c.movesFile(file, target)
	c.e.blockedBy(pid)
	gone := c.goesForGood("/api/v1/pages/"+target, target)
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, moved, "the move", http.StatusOK)
	awaitStatus(t, gone, "the purge", http.StatusNoContent)
	c.e.wantRows(0, "SELECT count(*) FROM attachments")
	c.e.wantRows(1, "SELECT count(*) FROM storage_deletions")
}

func TestAFileMoveToAPageThatWentMeanwhileFindsNothing(t *testing.T) {
	c := newCollabTeam(t)
	file := c.uploaded("part.txt", "words")
	target := c.editor.page(c.space, nil, "Target", "x")
	tx, pid := c.e.holding("SELECT 1 FROM attachments WHERE id = $1 FOR UPDATE", file)
	moved := c.movesFile(file, target)
	c.e.blockedBy(pid)
	awaitStatus(t, c.goesForGood("/api/v1/pages/"+target, target), "the purge", http.StatusNoContent)
	c.e.letGo(tx)
	awaitStatus(t, moved, "the move", http.StatusNotFound)
	c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND page_id = $2", file, c.page)
	c.e.wantRows(0, "SELECT count(*) FROM storage_deletions")
}

func TestAMoveOfAFileThatWentMeanwhileFindsNothing(t *testing.T) {
	c := newCollabTeam(t)
	file := c.uploaded("part.txt", "words")
	target := c.editor.page(c.space, nil, "Target", "x")
	var moved <-chan int
	c.goesAway("attachments", file, func(pid int) {
		moved = c.movesFile(file, target)
		c.e.blockedBy(pid)
	})
	awaitStatus(t, moved, "the move", http.StatusNotFound)
}

// The move waits for the file while its mover loses every right in the space.
func TestAFileMoveByOneWhoLosesTheRightMeanwhileIsRefused(t *testing.T) {
	c := newCollabTeam(t)
	file := c.uploaded("part.txt", "words")
	target := c.editor.page(c.space, nil, "Target", "x")
	tx, pid := c.e.holding("SELECT 1 FROM attachments WHERE id = $1 FOR UPDATE", file)
	moved := c.movesFile(file, target)
	c.e.blockedBy(pid)
	c.e.sql("DELETE FROM role_assignments WHERE space_id = $1", c.space)
	c.e.letGo(tx)
	awaitStatus(t, moved, "the move", http.StatusNotFound)
	c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND page_id = $2", file, c.page)
}

// waitsBehindAnotherThan waits until the connection pid got what holder held and stands behind another one. How
// many connections wait does not tell: as many did before.
func (e *env) waitsBehindAnotherThan(holder, pid int) {
	e.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if e.count("SELECT count(*) FROM (SELECT pg_blocking_pids($1) AS pids) b WHERE cardinality(pids) > 0 AND NOT $2 = ANY(pids)", pid, holder) > 0 {
			return
		}
	}
	e.t.Fatalf("%d did not come to wait behind another connection than %d", pid, holder)
}

// Two files change places. Each move writes both pages.
func TestTwoFileMovesThatCrossBothEnd(t *testing.T) {
	for what, hold := range map[string]string{
		"at the pages":       "SELECT 1 FROM pages WHERE id = $1 FOR UPDATE",
		"at the search rows": "SELECT 1 FROM search_documents WHERE page_id = $1 FOR UPDATE",
	} {
		t.Run(what, func(t *testing.T) {
			c := newCollabTeam(t)
			other := c.editor.page(c.space, nil, "Other", "x")
			here := c.uploaded("here.txt", "words")
			status, body := c.editor.upload(other, "there.txt", "words")
			there := fileID(t, status, body)
			atPage, pagePID := c.e.holding(hold, c.page)
			atOther, _ := c.e.holding(hold, other)
			first := c.movesFile(here, other)
			mover := c.e.blockedBy(pagePID)
			second := c.movesFile(there, c.page)
			c.e.awaitWaiting(2)
			c.e.letGo(atPage)
			// The first has its page before the second can go on, so each holds what the other wants if the order is wrong.
			c.e.waitsBehindAnotherThan(pagePID, mover)
			c.e.letGo(atOther)
			awaitStatus(t, first, "the first move", http.StatusOK)
			awaitStatus(t, second, "the second move", http.StatusOK)
			c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND page_id = $2", here, other)
			c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND page_id = $2", there, c.page)
		})
	}
}

func TestARestoreOfAPartThatWentMeanwhileFindsNothing(t *testing.T) {
	for _, part := range partsOfAPage {
		t.Run(part.name, func(t *testing.T) {
			c := newCollabTeam(t)
			id, path := part.make(c)
			c.editor.want(http.StatusNoContent, "DELETE", path, nil)
			item := c.e.itemOf(id)
			var restored <-chan int
			c.goesAway(part.table, id, func(pid int) {
				restored = c.onItem(item, "restore")
				c.e.blockedBy(pid)
			})
			awaitStatus(t, restored, "the restore", http.StatusNotFound)
		})
	}
}

func TestOfTwoUploadsThatBringTheSameNewNameTheSecondIsRefused(t *testing.T) {
	c := newCollabTeam(t)
	tx, _ := c.e.holding("SELECT 1 FROM pages WHERE id = $1 FOR UPDATE", c.page)
	first, second := c.uploads("part.txt", "words"), c.uploads("part.txt", "other words")
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	got := []int{<-first, <-second}
	slices.Sort(got)
	if !slices.Equal(got, []int{http.StatusCreated, http.StatusConflict}) {
		t.Errorf("the uploads ended with %v, want one 201 and one 409", got)
	}
	c.e.wantRows(1, "SELECT count(*) FROM attachments")
	// What the second one brought is not kept.
	c.e.wantRows(1, "SELECT count(*) FROM storage_deletions")
}

// A file that comes back from the trash takes its name while someone else gives that name to another file.
func TestANameThatARestoreTakesMeanwhileIsRefused(t *testing.T) {
	// Each makes what it needs, and gives the request.
	takes := map[string]func(c collabTeam) func() <-chan int{
		"upload": func(c collabTeam) func() <-chan int {
			return func() <-chan int { return c.uploads("part.txt", "words") }
		},
		"rename": func(c collabTeam) func() <-chan int {
			other := c.uploaded("other.txt", "words")
			return func() <-chan int { return c.renames(other, "part.txt") }
		},
		"move": func(c collabTeam) func() <-chan int {
			status, body := c.editor.upload(c.editor.page(c.space, nil, "Other", "x"), "part.txt", "words")
			other := fileID(c.e.t, status, body)
			return func() <-chan int { return c.movesFile(other, c.page) }
		},
	}
	for name, take := range takes {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			file := c.uploaded("part.txt", "words")
			c.editor.want(http.StatusNoContent, "DELETE", "/api/v1/attachments/"+file, nil)
			send := take(c)
			tx, pid := c.e.holding("SELECT 1 FROM search_documents WHERE page_id = $1 FOR UPDATE", c.page)
			restored := c.onItem(c.e.itemOf(file), "restore")
			restorer := c.e.blockedBy(pid)
			taken := send()
			c.e.waitsFor(restorer, "")
			c.e.letGo(tx)
			awaitStatus(t, restored, "the restore", http.StatusNoContent)
			awaitStatus(t, taken, "the "+name, http.StatusConflict)
			c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE page_id = $1 AND filename = 'part.txt' AND status = 'active'", c.page)
		})
	}
}

// deletesFiles sends several files to the trash at once, in the background.
func (c collabTeam) deletesFiles(files ...string) <-chan int {
	c.e.t.Helper()
	return c.posts("POST", "/api/v1/spaces/"+c.space+"/files/delete", mustJSON(c.e.t, map[string]any{"ids": files}))
}

func TestADeleteOfManyFilesAndANewVersionOfOneBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	first, second := c.uploaded("1.txt", "a"), c.uploaded("2.txt", "b")
	// The new version stops with its file held, before it writes the search row of the page.
	tx, pid := c.e.holding("LOCK TABLE attachment_versions IN SHARE MODE")
	uploaded := c.uploads("2.txt", "more words")
	c.e.blockedBy(pid)
	deleted := c.deletesFiles(first, second)
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, uploaded, "the upload", wentWell...)
	awaitStatus(t, deleted, "the delete", http.StatusOK)
	c.e.wantRows(2, "SELECT count(*) FROM trash_items")
}

// filesOnTwoPages puts two files on the page of the team and two on another page, whose id is the higher one.
func (c collabTeam) filesOnTwoPages() (other string, here, there [2]string) {
	c.e.t.Helper()
	other = c.editor.page(c.space, nil, "Other", "x")
	for i, name := range []string{"1.txt", "2.txt"} {
		here[i] = c.uploaded(name, "words")
		status, body := c.editor.upload(other, "other "+name, "words")
		there[i] = fileID(c.e.t, status, body)
	}
	return other, here, there
}

// Whoever writes the search rows of two pages takes them by id, whatever the order of what is asked.
func TestTwoWritersOfTheSearchRowsOfTwoPagesBothEnd(t *testing.T) {
	seconds := map[string]func(c collabTeam, here, there string) <-chan int{
		"two deletes":         func(c collabTeam, here, there string) <-chan int { return c.deletesFiles(there, here) },
		"a delete and a move": func(c collabTeam, _, there string) <-chan int { return c.movesFile(there, c.page) },
	}
	for name, second := range seconds {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			other, here, there := c.filesOnTwoPages()
			hold := "SELECT 1 FROM search_documents WHERE page_id = $1 FOR UPDATE"
			atPage, pagePID := c.e.holding(hold, c.page)
			atOther, _ := c.e.holding(hold, other)
			deleted := c.deletesFiles(here[0], there[0])
			deleter := c.e.blockedBy(pagePID)
			done := second(c, here[1], there[1])
			c.e.awaitWaiting(2)
			c.e.letGo(atPage)
			c.e.waitsBehindAnotherThan(pagePID, deleter)
			c.e.letGo(atOther)
			awaitStatus(t, deleted, "the first delete", http.StatusOK)
			awaitStatus(t, done, "the second request", http.StatusOK)
			// 1.txt left this page, and the one on the other page left that one.
			c.e.wantRows(0, "SELECT count(*) FROM search_documents WHERE page_id = ANY($1) AND attachment_names LIKE '%1.txt%'", []string{c.page, other})
		})
	}
}

func TestADeleteOfManyFilesAndThePurgeOfTheirSpaceBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	root := c.e.user("root@example.com", identity.AllGlobalPermissions...)
	first, second := c.uploaded("1.txt", "a"), c.uploaded("2.txt", "b")
	// The delete stops between the two files, before it puts anything in the trash of the space.
	tx, pid := c.e.holding("SELECT 1 FROM attachments WHERE id = $1 FOR UPDATE", second)
	deleted := c.deletesFiles(first, second)
	c.e.blockedBy(pid)
	if free := c.e.unlockedRows("SELECT id::text FROM spaces FOR UPDATE SKIP LOCKED"); slices.Contains(free, c.space) {
		t.Error("the delete does not hold its space, so a purge of the space can come between its locks")
	}
	gone := c.spaceGoesForGood(root, c.space)
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, deleted, "the delete", http.StatusOK)
	awaitStatus(t, gone, "the purge", http.StatusNoContent)
	c.e.wantRows(0, "SELECT count(*) FROM attachments")
	c.e.wantRows(2, "SELECT count(*) FROM storage_deletions")
}

func TestADeleteOfManyFilesLocksThemInTheOrderOfTheirIDs(t *testing.T) {
	c := newCollabTeam(t)
	first, middle, last := c.uploaded("1.txt", "a"), c.uploaded("2.txt", "b"), c.uploaded("3.txt", "c")
	// Written again, the first row comes after the others in the table.
	c.e.sql("UPDATE attachments SET updated_at = now() WHERE id = $1", first)
	tx, pid := c.e.holding("SELECT 1 FROM attachments WHERE id = $1 FOR UPDATE", middle)
	deleted := c.deletesFiles(last, middle, first)
	c.e.blockedBy(pid)
	if free := c.e.unlockedRows("SELECT id::text FROM attachments ORDER BY id FOR UPDATE SKIP LOCKED"); !slices.Equal(free, []string{last}) {
		t.Fatalf("while it waits for the middle file, the delete leaves %v unlocked, want only the last, %s", free, last)
	}
	c.e.letGo(tx)
	awaitStatus(t, deleted, "the delete", http.StatusOK)
	c.e.wantRows(3, "SELECT count(*) FROM trash_items")
}
