// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// A move to another space takes along what its pages have in the trash. Restoring or purging takes the
// trash item first and then what it stands for, so a move takes the trash items first too, in the order
// of their ids, before it writes a page, a file or a comment.

// itemOf is the trash item of something in the trash.
func (e *env) itemOf(object string) string {
	e.t.Helper()
	return e.scalar("SELECT id::text FROM trash_items WHERE object_id = $1", object)
}

// trashedComment makes a comment on the page of the team and sends it to the trash.
func (c collabTeam) trashedComment(words string) string {
	c.e.t.Helper()
	id := c.editor.comment(c.page, words)
	c.editor.want(http.StatusNoContent, "DELETE", "/api/v1/comments/"+id, nil)
	return id
}

// trashedFile puts a file on the page of the team and sends it to the trash.
func (c collabTeam) trashedFile() string {
	c.e.t.Helper()
	status, body := c.editor.upload(c.page, "gone.txt", "words")
	id := fileID(c.e.t, status, body)
	c.editor.want(http.StatusNoContent, "DELETE", "/api/v1/attachments/"+id, nil)
	return id
}

// onItem restores or purges a trash item, in the background.
func (c collabTeam) onItem(item, action string) <-chan int {
	method, path := "POST", "/api/v1/trash/"+item+"/restore"
	if action == "purge" {
		method, path = "DELETE", "/api/v1/trash/"+item
	}
	return inBackground(func() int { return c.e.statusOf(c.editor, method, path, "") })
}

func TestAMoveAndTheTrashOfItsPageBothEnd(t *testing.T) {
	kinds := []struct {
		name, left string
		trashed    func(collabTeam) string
	}{
		{"comment", "SELECT count(*) FROM comments WHERE id = $1 AND space_id = $2 AND trash_item_id IS NULL",
			func(c collabTeam) string { return c.trashedComment("Words.") }},
		{"file", "SELECT count(*) FROM attachments WHERE id = $1 AND space_id = $2 AND trash_item_id IS NULL", collabTeam.trashedFile},
	}
	for _, kind := range kinds {
		for action, left := range map[string]int{"restore": 1, "purge": 0} {
			t.Run(action+" a "+kind.name, func(t *testing.T) {
				c := newCollabTeam(t)
				object := kind.trashed(c)
				item := c.e.itemOf(object)
				target, _ := c.editor.space("DST")
				// The move stops after it wrote the files and the comments.
				tx, pid := c.e.holder()
				if _, err := tx.Exec(t.Context(), "LOCK TABLE access_requests IN SHARE MODE"); err != nil {
					t.Fatal(err)
				}
				moved := c.movesTo(target)
				mover := c.e.blockedBy(pid)
				done := c.onItem(item, action)
				c.e.waitsFor(mover, "")
				if err := tx.Rollback(t.Context()); err != nil {
					t.Fatal(err)
				}
				awaitStatus(t, moved, "the move", http.StatusOK)
				awaitStatus(t, done, "the "+action, http.StatusNoContent)
				c.e.wantRows(left, kind.left, object, target)
				c.e.wantRows(0, "SELECT count(*) FROM trash_items WHERE id = $1", item)
			})
		}
	}
}

// Purging the picture above a page writes the page, which loses its picture, so a move must hold the
// trash items before it writes a page.
func TestAMoveAndThePurgeOfThePictureAboveItsPageBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	picture := c.trashedFile()
	c.e.sql("UPDATE pages SET header_attachment_id = $2 WHERE id = $1", c.page, picture)
	target, _ := c.editor.space("DST")
	// The purge stops with its trash item locked and the file still there.
	tx, pid := c.e.holder()
	if _, err := tx.Exec(t.Context(), "SELECT 1 FROM attachments WHERE id = $1 FOR UPDATE", picture); err != nil {
		t.Fatal(err)
	}
	purged := c.onItem(c.e.itemOf(picture), "purge")
	purger := c.e.blockedBy(pid)
	moved := c.movesTo(target)
	c.e.waitsFor(purger, "")
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, purged, "the purge", http.StatusNoContent)
	awaitStatus(t, moved, "the move", http.StatusOK)
	c.e.wantRows(1, "SELECT count(*) FROM pages WHERE id = $1 AND space_id = $2 AND header_attachment_id IS NULL", c.page, target)
}

func TestAMoveLocksTheTrashItemsOfItsPagesInTheOrderOfTheirIDs(t *testing.T) {
	c := newCollabTeam(t)
	first := c.e.itemOf(c.trashedComment("One."))
	middle := c.e.itemOf(c.trashedFile())
	last := c.e.itemOf(c.trashedComment("Three."))
	// Written again, the first row comes after the others in the table.
	c.e.sql("UPDATE trash_items SET title = 'One again' WHERE id = $1", first)
	target, _ := c.editor.space("DST")
	tx, pid := c.e.holder()
	if _, err := tx.Exec(t.Context(), "SELECT 1 FROM trash_items WHERE id = $1 FOR UPDATE", middle); err != nil {
		t.Fatal(err)
	}
	moved := c.movesTo(target)
	c.e.blockedBy(pid)
	if free := c.e.unlockedRows("SELECT id::text FROM trash_items ORDER BY id FOR UPDATE SKIP LOCKED"); !slices.Equal(free, []string{last}) {
		t.Fatalf("while it waits for the middle trash item, the move leaves %v unlocked, want only the last, %s", free, last)
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, moved, "the move", http.StatusOK)
	c.e.wantRows(3, "SELECT count(*) FROM trash_items WHERE space_id = $1", target)
}

// trashedMeanwhile starts a move of the page and sends a comment to the trash after the move took the
// trash items. meet then runs while the move is held after it wrote the comments, with the comment, its
// trash item and the process id of the move; the move goes on when meet returns.
func (c collabTeam) trashedMeanwhile(move func() int, meet func(comment, item string, mover int)) (comment string, moved <-chan int) {
	c.e.t.Helper()
	ctx := c.e.t.Context()
	c.mustStore(proposing(added(proposalID(1), c.editor.id)), c.editor.id)
	comment = c.editor.comment(c.page, "Words.")
	// The move stops at the proposals, before it writes the comments.
	atProposals, first := c.e.holder()
	if _, err := atProposals.Exec(ctx, "SELECT 1 FROM page_proposals FOR UPDATE"); err != nil {
		c.e.t.Fatal(err)
	}
	moved = inBackground(move)
	mover := c.e.blockedBy(first)
	c.editor.want(http.StatusNoContent, "DELETE", "/api/v1/comments/"+comment, nil)
	// It stops again after it wrote the comments.
	afterComments, second := c.e.holder()
	if _, err := afterComments.Exec(ctx, "LOCK TABLE access_requests IN SHARE MODE"); err != nil {
		c.e.t.Fatal(err)
	}
	if err := atProposals.Rollback(ctx); err != nil {
		c.e.t.Fatal(err)
	}
	c.e.blockedBy(second)
	meet(comment, c.e.itemOf(comment), mover)
	if err := afterComments.Rollback(ctx); err != nil {
		c.e.t.Fatal(err)
	}
	return comment, moved
}

// wantIn checks that the page, a comment of it and what it has in the trash are all in one space.
func (c collabTeam) wantIn(space, comment string, trashed int) {
	c.e.t.Helper()
	c.e.wantRows(1, "SELECT count(*) FROM pages WHERE id = $1 AND space_id = $2", c.page, space)
	c.e.wantRows(1, "SELECT count(*) FROM comments WHERE id = $1 AND space_id = $2", comment, space)
	c.e.wantRows(trashed, "SELECT count(*) FROM trash_items WHERE object_id = $1 AND space_id = $2", comment, space)
	c.e.wantRows(trashed, "SELECT count(*) FROM trash_items WHERE object_id = $1", comment)
}

func TestAMoveTakesAlongACommentTrashedMeanwhile(t *testing.T) {
	c := newCollabTeam(t)
	target, _ := c.editor.space("DST")
	body := mustJSON(t, map[string]any{"space_id": target})
	comment, moved := c.trashedMeanwhile(func() int { return c.e.statusOf(c.editor, "POST", "/api/v1/pages/"+c.page+"/move", body) },
		func(string, string, int) {})
	awaitStatus(t, moved, "the move", http.StatusOK)
	c.wantIn(target, comment, 1)
}

// movesPast asks for a move while someone holds a comment that was trashed meanwhile, and lets that
// holder give up after the move answered. The move must leave everything where it was, and succeed when
// it is asked again. The answer to the first request is given back.
func (c collabTeam) movesPast(path string, in map[string]any, want int) string {
	c.e.t.Helper()
	target, _ := c.editor.space("DST")
	in["space_id"] = target
	request := mustJSON(c.e.t, in)
	var answer string
	move := func() int {
		resp, out := c.e.do(c.editor.c, "POST", "/api/v1/pages/"+path, request, "Content-Type", "application/json")
		answer = out
		return resp.StatusCode
	}
	holder, _ := c.e.holder()
	comment, moved := c.trashedMeanwhile(move, func(_, item string, _ int) {
		if _, err := holder.Exec(c.e.t.Context(), "SELECT 1 FROM trash_items WHERE id = $1 FOR UPDATE", item); err != nil {
			c.e.t.Fatal(err)
		}
	})
	awaitStatus(c.e.t, moved, "the move", want)
	if err := holder.Rollback(c.e.t.Context()); err != nil {
		c.e.t.Fatal(err)
	}
	refused := answer
	c.wantIn(c.space, comment, 1)
	if status := move(); status != http.StatusOK {
		c.e.t.Fatalf("the second move: %d %s", status, answer)
	}
	c.wantIn(target, comment, 1)
	return refused
}

// Whoever holds a trash item can still be refused and leave it in the trash. The move can neither wait
// for that nor leave the item in the old space, so it is refused as a whole and can be asked again.
func TestAMoveIsRefusedWhileSomeoneHoldsWhatWasTrashedMeanwhile(t *testing.T) {
	t.Run("one page", func(t *testing.T) {
		c := newCollabTeam(t)
		answer := c.movesPast(c.page+"/move", map[string]any{}, http.StatusConflict)
		if !strings.Contains(answer, `"trash_in_use"`) || !strings.Contains(answer, "Try the move again") {
			t.Fatalf("the move does not say that it can be asked again: %s", answer)
		}
	})
	t.Run("several pages", func(t *testing.T) {
		c := newCollabTeam(t)
		answer := c.movesPast("bulk-move", map[string]any{"page_ids": []string{c.page}}, http.StatusOK)
		if !strings.Contains(answer, `"moved":0`) || !strings.Contains(answer, "Try the move again") {
			t.Fatalf("the bulk move does not name the page and the reason: %s", answer)
		}
	})
}

// The restore waits for the comment, which the move holds, so the move must not wait for the restore.
func TestAMoveGivesWayToTheRestoreOfACommentTrashedMeanwhile(t *testing.T) {
	c := newCollabTeam(t)
	target, _ := c.editor.space("DST")
	body := mustJSON(t, map[string]any{"space_id": target})
	move := func() int { return c.e.statusOf(c.editor, "POST", "/api/v1/pages/"+c.page+"/move", body) }
	var restored <-chan int
	comment, moved := c.trashedMeanwhile(move, func(_, item string, mover int) {
		restored = c.onItem(item, "restore")
		c.e.waitsFor(mover, "")
	})
	awaitStatus(t, moved, "the move", http.StatusConflict)
	awaitStatus(t, restored, "the restore", http.StatusNoContent)
	c.wantIn(c.space, comment, 0)
	if status := move(); status != http.StatusOK {
		t.Fatalf("the second move ended with %d", status)
	}
	c.wantIn(target, comment, 0)
}
