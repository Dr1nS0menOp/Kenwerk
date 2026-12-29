// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/kenwerk/kenwerk/internal/audit"
)

// A move holds the tree of the space and then takes what its pages have in the trash. Whoever restores or purges
// a page takes the tree first too, so the two never wait for each other. A page that moves can only be in the
// trash itself when an earlier release published it there.

// fromTrash are the ways to act on the item of a page that is in use, their answer and how many items they leave.
var fromTrash = map[string]struct {
	want, left int
	send       func(c collabTeam, page string) <-chan int
}{
	"restore": {http.StatusNoContent, 0, func(c collabTeam, page string) <-chan int { return c.onItem(c.e.itemOf(page), "restore") }},
	"undo": {http.StatusNoContent, 0, func(c collabTeam, page string) <-chan int {
		return c.posts("POST", "/api/v1/pages/"+page+"/undo-delete", "")
	}},
	"purge": {http.StatusConflict, 1, purges["by hand"]},
	// The job leaves the item, which this helper answers as an error.
	"expiry": {http.StatusInternalServerError, 1, purges["when its time ends"]},
}

func TestAMoveAndTheTrashOfItsPageInUseBothEnd(t *testing.T) {
	for name, way := range fromTrash {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			target, _ := c.editor.space("DST")
			comment := c.e.itemOf(c.trashedComment("Words."))
			c.trashed(c.page)
			c.e.sql("UPDATE pages SET status = 'published' WHERE id = $1", c.page)
			// The move stops at the first of its two items, with the trees held.
			tx, pid := c.e.holding("SELECT 1 FROM trash_items WHERE id = $1 FOR UPDATE", comment)
			moved := c.movesTo(target)
			mover := c.e.blockedBy(pid)
			ended := way.send(c, c.page)
			c.e.waitsFor(mover, "")
			c.e.letGo(tx)
			awaitStatus(t, moved, "the move", http.StatusOK)
			awaitStatus(t, ended, "the "+name, way.want)
			c.e.wantRows(1, "SELECT count(*) FROM pages WHERE id = $1 AND space_id = $2 AND status = 'published'", c.page, target)
			c.e.wantRows(way.left, "SELECT count(*) FROM trash_items WHERE object_id = $1 AND space_id = $2", c.page, target)
			c.e.wantRows(way.left, "SELECT count(*) FROM trash_items WHERE object_id = $1", c.page)
			c.e.wantRows(1, "SELECT count(*) FROM trash_items WHERE id = $1 AND space_id = $2", comment, target)
		})
	}
}

// Someone who may not restore gets the answer at once.
func TestARestoreWithoutTheRightDoesNotWait(t *testing.T) {
	c := newCollabTeam(t)
	item := c.trashed(c.page)
	tx, _ := c.e.holding("SELECT 1 FROM spaces WHERE id = $1 FOR NO KEY UPDATE", c.space)
	restored := c.sends(c.reader, "POST", "/api/v1/trash/"+item+"/restore", nil)
	c.e.endsOrWaits(restored, 1)
	if len(restored) == 0 {
		t.Error("the restore waits for the space")
	}
	c.e.letGo(tx)
	awaitStatus(t, restored, "the restore", http.StatusForbidden, http.StatusNotFound)
	c.wantPageInTrash(c.page)
}

// The page is gone and its item stayed: the item just goes.
func TestAnItemWhosePageIsGoneGoesWhenItsTimeEnds(t *testing.T) {
	c := newCollabTeam(t)
	item := c.trashed(c.page)
	c.e.sql("DELETE FROM pages WHERE id = $1", c.page)
	c.editor.want(http.StatusNotFound, "POST", "/api/v1/trash/"+item+"/restore", nil)
	c.e.sql("UPDATE trash_items SET purge_after = now() - interval '1 second'")
	if n, err := c.e.app.Trash().PurgeExpired(context.Background()); n != 1 || err != nil {
		t.Errorf("%d item(s) went, %v", n, err)
	}
	c.e.wantRows(0, "SELECT count(*) FROM trash_items")
}

// A purge that waited for a move names the space that the item is in by then.
func TestAPurgeAfterAMoveNamesTheNewSpace(t *testing.T) {
	c := newCollabTeam(t)
	target, _ := c.editor.space("DST")
	c.trashedComment("Words.")
	c.e.sql("UPDATE trash_items SET purge_after = now() - interval '1 second'")
	tx, pid := c.e.holding("LOCK TABLE access_requests IN SHARE MODE")
	moved := c.movesTo(target)
	mover := c.e.blockedBy(pid)
	purged := inBackground(func() int {
		n, err := c.e.app.Trash().PurgeExpired(context.Background())
		if err != nil {
			return -1
		}
		return n
	})
	c.e.waitsFor(mover, "")
	c.e.letGo(tx)
	awaitStatus(t, moved, "the move", http.StatusOK)
	awaitStatus(t, purged, "the purge", 1)
	events, err := audit.List(t.Context(), c.e.app.Pool(), audit.Filter{Action: "comment.purged", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].SpaceID != target {
		t.Errorf("the audit log has %v, want one event of the new space", events)
	}
}
