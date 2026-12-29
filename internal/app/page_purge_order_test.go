// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Deleting a page for good takes everything of the page and of the pages below it. Requests that began
// before the page went to the trash can still be on their way, and things of the page can be purged on
// their own. So a purge takes its locks in the order in which those take theirs: what is in the trash, the
// files, the page, the shared draft, the proposals and the comments.

// purges are the two ways in which something goes for good. Both answer as the request does.
var purges = map[string]func(c collabTeam, object string) <-chan int{
	"by hand": func(c collabTeam, object string) <-chan int { return c.onItem(c.e.itemOf(object), "purge") },
	"when its time ends": func(c collabTeam, object string) <-chan int {
		c.e.sql("UPDATE trash_items SET purge_after = now() - interval '1 second' WHERE object_id = $1", object)
		return inBackground(func() int {
			if n, err := c.e.app.Trash().PurgeExpired(context.Background()); n != 1 || err != nil {
				return http.StatusInternalServerError
			}
			return http.StatusNoContent
		})
	},
}

// holding runs a statement in a transaction of the test's own, which keeps its locks until it ends.
func (e *env) holding(query string, args ...any) (pgx.Tx, int) {
	e.t.Helper()
	tx, pid := e.holder()
	if _, err := tx.Exec(e.t.Context(), query, args...); err != nil {
		e.t.Fatal(err)
	}
	return tx, pid
}

func (e *env) letGo(tx pgx.Tx) {
	e.t.Helper()
	if err := tx.Rollback(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
}

// trashed sends a page to the trash and gives its trash item.
func (c collabTeam) trashed(page string) string {
	c.e.t.Helper()
	c.editor.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+page, nil)
	return c.e.itemOf(page)
}

// wantGone checks that nothing is left of the page of the team, also not in the trash.
func (c collabTeam) wantGone() {
	c.e.t.Helper()
	c.e.wantRows(0, "SELECT count(*) FROM pages WHERE id = $1", c.page)
	c.e.wantRows(0, "SELECT count(*) FROM collab_documents WHERE page_id = $1", c.page)
	c.e.wantRows(0, "SELECT count(*) FROM trash_items WHERE space_id = $1", c.space)
}

// withThreads stores proposals 1 and 3 of a writer on the page, each with a comment.
func (c collabTeam) withThreads() {
	c.e.t.Helper()
	w := c.writer("writer@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id), added(proposalID(3), w.id)), w.id)
	c.editor.commentOn(c.page, proposalID(1), "Why?")
	c.editor.commentOn(c.page, proposalID(3), "Why too?")
}

// stores ends every proposal of the page with a store of the editing service, in the background.
func (c collabTeam) stores() <-chan int {
	return inBackground(func() int {
		status, _ := c.storeOn(c.page, para("Start."), c.editor.id)
		return status
	})
}

func TestAPagePurgeWaitsForAStoreThatCameFirst(t *testing.T) {
	for how, purge := range purges {
		t.Run(how, func(t *testing.T) {
			c := newCollabTeam(t)
			c.withThreads()
			c.trashed(c.page)
			// The store stops with the shared draft held, before it reaches the comments.
			tx, pid := c.e.holding("SELECT 1 FROM page_proposals FOR UPDATE")
			stored := c.stores()
			storer := c.e.blockedBy(pid)
			purged := purge(c, c.page)
			c.e.waitsFor(storer, "")
			c.e.letGo(tx)
			awaitStatus(t, stored, "the store", http.StatusNoContent)
			awaitStatus(t, purged, "the purge", http.StatusNoContent)
			c.wantGone()
		})
	}
}

func TestAStoreThatComesDuringAPagePurgeFindsNoPage(t *testing.T) {
	for how, purge := range purges {
		t.Run(how, func(t *testing.T) {
			c := newCollabTeam(t)
			c.withThreads()
			c.trashed(c.page)
			// The purge stops after the comments went.
			tx, pid := c.e.holding("LOCK TABLE access_requests IN SHARE MODE")
			purged := purge(c, c.page)
			purger := c.e.blockedBy(pid)
			stored := c.stores()
			c.e.waitsFor(purger, "")
			c.e.letGo(tx)
			awaitStatus(t, purged, "the purge", http.StatusNoContent)
			awaitStatus(t, stored, "the store", http.StatusNotFound)
			c.wantGone()
		})
	}
}

// The first store of a page writes a shared draft that no lock on rows can find yet.
func TestAPagePurgeWaitsForTheFirstStoreOfThePage(t *testing.T) {
	c := newCollabTeam(t)
	c.withThreads()
	c.e.sql("DELETE FROM collab_documents WHERE page_id = $1", c.page)
	c.trashed(c.page)
	// The store stops between its new shared draft and the proposals.
	tx, pid := c.e.holding("LOCK TABLE page_proposal_texts IN EXCLUSIVE MODE")
	stored := c.stores()
	storer := c.e.blockedBy(pid)
	purged := c.onItem(c.e.itemOf(c.page), "purge")
	c.e.waitsFor(storer, "")
	c.e.letGo(tx)
	awaitStatus(t, stored, "the store", http.StatusNoContent)
	awaitStatus(t, purged, "the purge", http.StatusNoContent)
	c.wantGone()
}

func TestAPagePurgeWaitsForADecisionThatCameFirst(t *testing.T) {
	for how, purge := range purges {
		t.Run(how, func(t *testing.T) {
			c := newCollabTeam(t)
			c.withThreads()
			// The proposals have left the text already, so the report ends them, and their threads with them.
			c.mustStore(para("Start."), c.editor.id)
			report := mustJSON(t, reported(nil, []string{proposalID(1), proposalID(3)}, nil))
			// The report stops with the first proposal held.
			tx, pid := c.e.holding("SELECT 1 FROM page_proposals WHERE id = $1 FOR UPDATE", proposalID(3))
			decided := inBackground(func() int { return c.e.statusOf(c.editor, "POST", decisionsPath(c.page), report) })
			decider := c.e.blockedBy(pid)
			c.trashed(c.page)
			purged := purge(c, c.page)
			c.e.waitsFor(decider, "")
			c.e.letGo(tx)
			awaitStatus(t, decided, "the report", http.StatusOK)
			awaitStatus(t, purged, "the purge", http.StatusNoContent)
			c.wantGone()
		})
	}
}

// A new comment holds its proposal and then needs the page to stay, so the purge must not lock the page in
// a way that keeps that check waiting.
func TestAPagePurgeWaitsForACommentOnAProposalThatCameFirst(t *testing.T) {
	c := newCollabTeam(t)
	c.withThreads()
	body := mustJSON(t, about(proposalID(1), "One more."))
	tx, pid := c.e.holding("LOCK TABLE comments IN SHARE MODE")
	posted := inBackground(func() int { return c.e.statusOf(c.editor, "POST", "/api/v1/pages/"+c.page+"/comments", body) })
	c.e.blockedBy(pid)
	purged := c.onItem(c.trashed(c.page), "purge")
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, posted, "the comment", http.StatusCreated)
	awaitStatus(t, purged, "the purge", http.StatusNoContent)
	c.wantGone()
}

// Whichever of the two purges is first, the other waits for it. A file or comment that went with its page is
// no longer in the trash.
func TestAPagePurgeAndThePurgeOfAPartOfItBothEnd(t *testing.T) {
	parts := map[string]func(collabTeam) string{
		"comment": func(c collabTeam) string { return c.trashedComment("Words.") },
		"file":    collabTeam.trashedPicture,
	}
	for part, trashed := range parts {
		for how, purge := range purges {
			t.Run("the "+part+" first, "+how, func(t *testing.T) {
				c := newCollabTeam(t)
				item := c.e.itemOf(trashed(c))
				c.trashed(c.page)
				tx, pid := c.e.holding("SELECT 1 FROM trash_items WHERE id = $1 FOR UPDATE", item)
				gone := c.onItem(item, "purge")
				c.e.blockedBy(pid)
				purged := purge(c, c.page)
				c.e.awaitWaiting(2)
				c.e.letGo(tx)
				awaitStatus(t, gone, "the purge of the "+part, http.StatusNoContent)
				awaitStatus(t, purged, "the purge of the page", http.StatusNoContent)
				c.wantGone()
			})
		}
		t.Run("the page first, "+part, func(t *testing.T) {
			c := newCollabTeam(t)
			item := c.e.itemOf(trashed(c))
			c.trashed(c.page)
			tx, pid := c.e.holding("LOCK TABLE access_requests IN SHARE MODE")
			purged := c.onItem(c.e.itemOf(c.page), "purge")
			purger := c.e.blockedBy(pid)
			gone := c.onItem(item, "purge")
			c.e.waitsFor(purger, "")
			c.e.letGo(tx)
			awaitStatus(t, purged, "the purge of the page", http.StatusNoContent)
			awaitStatus(t, gone, "the purge of the "+part, http.StatusNotFound)
			c.wantGone()
		})
	}
}

// trashedPicture is a file in the trash that is the picture above the page of the team, so its purge
// writes the page.
func (c collabTeam) trashedPicture() string {
	c.e.t.Helper()
	picture := c.trashedFile()
	c.e.sql("UPDATE pages SET header_attachment_id = $2 WHERE id = $1", c.page, picture)
	return picture
}

// A comment can leave the trash while its page is in it. The purge waits for that, so the restore never finds
// its comment gone.
func TestAPagePurgeWaitsForTheRestoreOfACommentThatCameFirst(t *testing.T) {
	c := newCollabTeam(t)
	item := c.e.itemOf(c.trashedComment("Words."))
	c.trashed(c.page)
	tx, pid := c.e.holding("SELECT 1 FROM trash_items WHERE id = $1 FOR UPDATE", item)
	restored := c.onItem(item, "restore")
	c.e.blockedBy(pid)
	purged := c.onItem(c.e.itemOf(c.page), "purge")
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, restored, "the restore", http.StatusNoContent)
	awaitStatus(t, purged, "the purge", http.StatusNoContent)
	c.wantGone()
}

func TestAPagePurgeTakesTheTrashedCommentsOfItsPagesOutOfTheTrash(t *testing.T) {
	c := newCollabTeam(t)
	c.trashedComment("Words.")
	below := c.editor.page(c.space, c.page, "Below", "x")
	c.editor.want(http.StatusNoContent, "DELETE", "/api/v1/comments/"+c.editor.comment(below, "Below."), nil)
	awaitStatus(t, c.onItem(c.trashed(c.page), "purge"), "the purge", http.StatusNoContent)
	c.wantGone()
}

// A page below that went to the trash before the page above it has an item of its own. Its purge holds the tree
// of the space, so the purge above waits for that.
func TestAPagePurgeAndThePurgeOfAPageBelowBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	below := c.editor.page(c.space, c.page, "Below", "x")
	// The lowest page went first, so its item has the lowest id.
	c.trashed(c.editor.page(c.space, below, "Lowest", "x"))
	itemBelow := c.trashed(below)
	c.trashed(c.page)
	tx, pid := c.e.holding("SELECT 1 FROM trash_items WHERE id = $1 FOR UPDATE", itemBelow)
	first := c.onItem(itemBelow, "purge")
	c.e.blockedBy(pid)
	second := c.onItem(c.e.itemOf(c.page), "purge")
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, first, "the purge of the page below", http.StatusNoContent)
	awaitStatus(t, second, "the purge of the page above", http.StatusNoContent)
	c.wantGone()
}

// While an upgrade rolls out, a node of the release before this one can purge the page below. It holds only the
// item, not the tree of the space, and then takes what is below that page. The purge above waits at that item
// with nothing of what is below it held, and goes on with the pages that are left.
func TestAPagePurgeWaitsForThatOfAPageBelowByAnEarlierRelease(t *testing.T) {
	c := newCollabTeam(t)
	below := c.editor.page(c.space, c.page, "Below", "x")
	lowest := c.editor.page(c.space, below, "Lowest", "x")
	// The lowest page went first, so its item has the lowest id.
	itemLowest := c.trashed(lowest)
	itemBelow := c.trashed(below)
	c.trashed(c.page)
	earlier, pid := c.e.holding("SELECT 1 FROM trash_items WHERE id = $1 FOR UPDATE", itemBelow)
	purged := c.onItem(c.e.itemOf(c.page), "purge")
	c.e.blockedBy(pid)
	if free := c.e.unlockedRows("SELECT id::text FROM trash_items ORDER BY id FOR UPDATE SKIP LOCKED"); !slices.Contains(free, itemLowest) {
		t.Fatal("the purge holds the item of the lowest page while it waits for the page above that")
	}
	for _, purge := range []string{"DELETE FROM trash_items WHERE object_id = ANY($1)", "DELETE FROM pages WHERE id = ANY($1)"} {
		if _, err := earlier.Exec(t.Context(), purge, []string{below, lowest}); err != nil {
			t.Fatal(err)
		}
	}
	if err := earlier.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, purged, "the purge of the page above", http.StatusNoContent)
	c.wantGone()
}

// A file can still go to the trash, and be purged from it, after the page purge took the trash items. The
// purge of the file writes the page, so the page purge holds the files before the pages, and does not wait
// for an item that came later.
func TestAPagePurgeAndThePurgeOfAFileTrashedMeanwhileBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	picture := c.trashedPicture()
	item := c.e.itemOf(picture)
	c.trashed(c.page)
	c.e.sql("UPDATE trash_items SET object_id = gen_random_uuid() WHERE id = $1", item)
	tx, pid := c.e.holding("SELECT 1 FROM pages WHERE id = $1 FOR UPDATE", c.page)
	purged := c.onItem(c.e.itemOf(c.page), "purge")
	c.e.blockedBy(pid)
	c.e.sql("UPDATE trash_items SET object_id = $2 WHERE id = $1", item, picture)
	gone := c.onItem(item, "purge")
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, purged, "the purge of the page", http.StatusNoContent)
	awaitStatus(t, gone, "the purge of the file", http.StatusNoContent)
	c.wantGone()
}

// part is something of a page that can be deleted on its own.
type part struct {
	name, table string
	// stop holds a delete after it wrote the comment or the file.
	stop string
	make func(collabTeam) (id, path string)
}

var partsOfAPage = []part{
	{"comment", "comments", "LOCK TABLE audit_pending IN SHARE MODE", func(c collabTeam) (string, string) {
		id := c.editor.comment(c.page, "Words.")
		return id, "/api/v1/comments/" + id
	}},
	{"file", "attachments", "LOCK TABLE attachment_events IN SHARE MODE", func(c collabTeam) (string, string) {
		status, body := c.editor.upload(c.page, "part.txt", "words")
		id := fileID(c.e.t, status, body)
		return id, "/api/v1/attachments/" + id
	}},
}

// deletes sends a delete, in the background.
func (c collabTeam) deletes(path string) <-chan int {
	return inBackground(func() int { return c.e.statusOf(c.editor, "DELETE", path, "") })
}

// deleteBefore starts a delete of a part, holds it after it wrote the part, and sends the page to the trash
// meanwhile. It gives the delete, its process id, the trash item of the page and what holds the delete.
func (c collabTeam) deleteBefore(part part, path string) (deleted <-chan int, deleter int, item string, stop pgx.Tx) {
	c.e.t.Helper()
	hold := part.stop
	if part.name == "comment" {
		// The delete of the page writes to the audit log too, so only the entry of the comment waits.
		c.e.sql(`CREATE FUNCTION wait_at_comment() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN PERFORM pg_advisory_xact_lock(54); RETURN NEW; END $$`)
		c.e.sql("CREATE TRIGGER wait_at_comment BEFORE INSERT ON audit_pending FOR EACH ROW WHEN (NEW.action = 'comment.trashed') EXECUTE FUNCTION wait_at_comment()")
		hold = "SELECT pg_advisory_xact_lock(54)"
	}
	stop, stopped := c.e.holding(hold)
	deleted = c.deletes(path)
	deleter = c.e.blockedBy(stopped)
	return deleted, deleter, c.trashed(c.page), stop
}

// The page goes to the trash while the delete of a part waits. The part stays with its page.
func TestADeleteOfAPartThatWaitedWhileItsPageWentToTheTrashIsRefused(t *testing.T) {
	for _, part := range partsOfAPage {
		t.Run(part.name, func(t *testing.T) {
			c := newCollabTeam(t)
			id, path := part.make(c)
			tx, pid := c.e.holding("SELECT 1 FROM " + part.table + " FOR UPDATE")
			deleted := c.deletes(path)
			c.e.blockedBy(pid)
			item := c.trashed(c.page)
			c.e.letGo(tx)
			awaitStatus(t, deleted, "the delete", http.StatusNotFound)
			c.e.wantRows(0, "SELECT count(*) FROM trash_items WHERE object_id = $1", id)
			c.editor.want(http.StatusNoContent, "POST", "/api/v1/trash/"+item+"/restore", nil)
			c.e.wantRows(1, "SELECT count(*) FROM "+part.table+" WHERE id = $1 AND trash_item_id IS NULL", id)
		})
	}
}

// A delete that began before the page went to the trash finishes, and what it put in the trash goes too.
func TestAPagePurgeWaitsForADeleteOfAPartThatCameFirst(t *testing.T) {
	for _, part := range partsOfAPage {
		t.Run(part.name, func(t *testing.T) {
			c := newCollabTeam(t)
			_, path := part.make(c)
			deleted, deleter, item, stop := c.deleteBefore(part, path)
			purged := c.onItem(item, "purge")
			c.e.waitsFor(deleter, "")
			c.e.letGo(stop)
			awaitStatus(t, deleted, "the delete", http.StatusNoContent)
			awaitStatus(t, purged, "the purge", http.StatusNoContent)
			c.wantGone()
		})
	}
}

func TestADeleteOfAPartThatWentMeanwhileFindsNothing(t *testing.T) {
	for _, part := range partsOfAPage {
		t.Run(part.name, func(t *testing.T) {
			c := newCollabTeam(t)
			id, path := part.make(c)
			tx, pid := c.e.holding("DELETE FROM "+part.table+" WHERE id = $1", id)
			deleted := c.deletes(path)
			c.e.blockedBy(pid)
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			awaitStatus(t, deleted, "the delete", http.StatusNotFound)
			c.e.wantRows(0, "SELECT count(*) FROM trash_items")
		})
	}
}

// wantTrashedIn checks that a comment or a file is in the trash of one space, once.
func (c collabTeam) wantTrashedIn(space, table, id string) {
	c.e.t.Helper()
	c.e.wantRows(1, "SELECT count(*) FROM "+table+" WHERE id = $1 AND space_id = $2 AND trash_item_id IS NOT NULL", id, space)
	c.e.wantRows(1, "SELECT count(*) FROM trash_items WHERE object_id = $1 AND space_id = $2", id, space)
	c.e.wantRows(1, "SELECT count(*) FROM trash_items WHERE object_id = $1", id)
}

// What someone deletes while its page moves ends up in the trash of the space the page is in, whichever of
// the two comes first.
func TestADeleteDuringAMoveEndsInTheTrashOfTheNewSpace(t *testing.T) {
	for _, part := range partsOfAPage {
		t.Run(part.name, func(t *testing.T) {
			c := newCollabTeam(t)
			id, path := part.make(c)
			target, _ := c.editor.space("DST")
			// The move stops after it wrote the files and the comments.
			tx, pid := c.e.holding("LOCK TABLE access_requests IN SHARE MODE")
			moved := c.movesTo(target)
			mover := c.e.blockedBy(pid)
			deleted := c.deletes(path)
			c.e.waitsFor(mover, "")
			c.e.letGo(tx)
			awaitStatus(t, moved, "the move", http.StatusOK)
			awaitStatus(t, deleted, "the delete", http.StatusNoContent)
			c.wantTrashedIn(target, part.table, id)
		})
	}
}

func TestAMoveDuringADeleteTakesTheItemAlong(t *testing.T) {
	for _, part := range partsOfAPage {
		t.Run(part.name, func(t *testing.T) {
			c := newCollabTeam(t)
			id, path := part.make(c)
			target, _ := c.editor.space("DST")
			tx, pid := c.e.holding(part.stop)
			deleted := c.deletes(path)
			deleter := c.e.blockedBy(pid)
			moved := c.movesTo(target)
			c.e.waitsFor(deleter, "")
			c.e.letGo(tx)
			awaitStatus(t, deleted, "the delete", http.StatusNoContent)
			awaitStatus(t, moved, "the move", http.StatusOK)
			c.wantTrashedIn(target, part.table, id)
		})
	}
}
