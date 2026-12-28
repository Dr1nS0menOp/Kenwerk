// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Something goes to the trash once, under one item. An item that its object is not in the trash under, such
// as the second one of a double delete, removes nothing when its time ends.

// trashKind is something that can go to the trash.
type trashKind struct {
	name, table string
	// hold stops two deletes that both passed their checks.
	hold string
	make func(collabTeam) (id, path string)
	// trashed is true of its row while it is in the trash, and gone once it was purged.
	trashed, gone string
}

// spaceKind is the place of a space among the kinds.
const spaceKind = 1

func trashKinds() []trashKind {
	kinds := []trashKind{
		{"page", "pages", "SELECT 1 FROM spaces FOR NO KEY UPDATE", func(c collabTeam) (string, string) {
			return c.page, "/api/v1/pages/" + c.page
		}, "status = 'trashed'", "false"},
		{"space", "spaces", "SELECT 1 FROM spaces FOR NO KEY UPDATE", func(c collabTeam) (string, string) {
			return c.space, "/api/v1/spaces/" + c.space
		}, "status = 'trashed'", "false"},
		// A comment with replies keeps its row when it is purged, without its words.
		{"comment with a reply", "comments", "SELECT 1 FROM comments FOR UPDATE", func(c collabTeam) (string, string) {
			id := c.editor.comment(c.page, "Words.")
			c.editor.ok("POST", "/api/v1/pages/"+c.page+"/comments", map[string]any{"body": commentBody("A reply."), "parent_id": id})
			return id, "/api/v1/comments/" + id
		}, "trash_item_id IS NOT NULL", "purged"},
	}
	for _, part := range partsOfAPage {
		kinds = append(kinds, trashKind{part.name, part.table, "SELECT 1 FROM " + part.table + " FOR UPDATE", part.make, "trash_item_id IS NOT NULL", "false"})
	}
	return kinds
}

// wantThere checks that something still exists, in the trash or not.
func (c collabTeam) wantThere(kind trashKind, id string, inTrash bool) {
	c.e.t.Helper()
	c.e.wantRows(1, "SELECT count(*) FROM "+kind.table+" WHERE id = $1 AND ("+kind.trashed+") = $2 AND NOT "+kind.gone, id, inTrash)
}

func TestTwoDeletesOfOneThingPutItInTheTrashOnce(t *testing.T) {
	for _, kind := range trashKinds() {
		t.Run(kind.name, func(t *testing.T) {
			c := newCollabTeam(t)
			id, path := kind.make(c)
			tx, _ := c.e.holding(kind.hold)
			first, second := c.deletes(path), c.deletes(path)
			c.e.awaitWaiting(2)
			c.e.letGo(tx)
			got := []int{<-first, <-second}
			slices.Sort(got)
			if !slices.Equal(got, []int{http.StatusNoContent, http.StatusNotFound}) {
				t.Errorf("the deletes ended with %v, want one 204 and one 404", got)
			}
			c.e.wantRows(1, "SELECT count(*) FROM trash_items WHERE object_id = $1", id)
			c.wantThere(kind, id, true)
		})
	}
}

// purgesBy are the two ways in which one item goes for good.
var purgesBy = map[string]func(c collabTeam, root *user, item string) int{
	"by hand": func(c collabTeam, root *user, item string) int {
		return c.e.statusOf(root, "DELETE", "/api/v1/trash/"+item, "")
	},
	"when its time ends": func(c collabTeam, _ *user, item string) int {
		c.e.sql("UPDATE trash_items SET purge_after = now() - interval '1 second' WHERE id = $1", item)
		if _, err := c.e.app.Trash().PurgeExpired(context.Background()); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusNoContent
	},
}

// twiceInTrash sends something to the trash and gives it an older item too, as a double delete did.
func (c collabTeam) twiceInTrash(kind trashKind) (id, older, item string) {
	c.e.t.Helper()
	id, path := kind.make(c)
	older = "01900000-0000-7000-8000-000000000001"
	c.editor.want(http.StatusNoContent, "DELETE", path, nil)
	item = c.e.itemOf(id)
	c.e.sql(`INSERT INTO trash_items (id, space_id, object_type, object_id, title, deleted_by, deleted_at, purge_after)
		SELECT $2, space_id, object_type, object_id, title, deleted_by, deleted_at - interval '1 second', purge_after FROM trash_items WHERE id = $1`, item, older)
	return id, older, item
}

// Restored through one of its two items, it is in use again. The other item can only go away.
func TestAPurgeLeavesWhatWasRestoredThroughAnotherItem(t *testing.T) {
	for _, kind := range trashKinds() {
		for how, purge := range purgesBy {
			t.Run(kind.name+" "+how, func(t *testing.T) {
				c := newCollabTeam(t)
				root := c.e.user("root@example.com", identity.AllGlobalPermissions...)
				c.editor.grant(c.space, "user", root.id, permissions.TemplateSpaceAdmin)
				id, older, item := c.twiceInTrash(kind)
				if status := c.e.statusOf(root, "POST", "/api/v1/trash/"+item+"/restore", ""); status != http.StatusNoContent {
					t.Fatalf("the restore ended with %d", status)
				}
				if status := purge(c, root, older); status != http.StatusNoContent {
					t.Errorf("the purge ended with %d", status)
				}
				c.wantThere(kind, id, false)
				c.e.wantRows(0, "SELECT count(*) FROM trash_items")
				c.e.wantRows(0, "SELECT count(*) FROM storage_deletions")
			})
		}
	}
}

// While it is in the trash, only the item it is there under removes it.
func TestAPurgeOfAnOlderItemLeavesWhatIsInTheTrash(t *testing.T) {
	for _, kind := range trashKinds() {
		for how, purge := range purgesBy {
			t.Run(kind.name+" "+how, func(t *testing.T) {
				c := newCollabTeam(t)
				root := c.e.user("root@example.com", identity.AllGlobalPermissions...)
				c.editor.grant(c.space, "user", root.id, permissions.TemplateSpaceAdmin)
				id, older, item := c.twiceInTrash(kind)
				if status := purge(c, root, older); status != http.StatusNoContent {
					t.Errorf("the purge of the older item ended with %d", status)
				}
				c.wantThere(kind, id, true)
				c.e.wantRows(1, "SELECT count(*) FROM trash_items WHERE id = $1", item)
				if status := purge(c, root, item); status != http.StatusNoContent {
					t.Errorf("the purge of its own item ended with %d", status)
				}
				c.e.wantRows(0, "SELECT count(*) FROM "+kind.table+" WHERE id = $1 AND NOT "+kind.gone, id)
			})
		}
	}
}

// The restore comes first, and the purge of the other item waits for it at the space.
func TestAPurgeOfASpaceWaitsForItsRestoreThroughAnotherItem(t *testing.T) {
	c := newCollabTeam(t)
	root := c.e.user("root@example.com", identity.AllGlobalPermissions...)
	kind := trashKinds()[spaceKind]
	id, older, item := c.twiceInTrash(kind)
	tx, pid := c.e.holding("LOCK TABLE audit_pending IN SHARE MODE")
	restored := inBackground(func() int { return c.e.statusOf(root, "POST", "/api/v1/trash/"+older+"/restore", "") })
	restorer := c.e.blockedBy(pid)
	purged := inBackground(func() int { return c.e.statusOf(root, "DELETE", "/api/v1/trash/"+item, "") })
	c.e.waitsFor(restorer, "")
	c.e.letGo(tx)
	awaitStatus(t, restored, "the restore", http.StatusNoContent)
	awaitStatus(t, purged, "the purge", http.StatusNoContent)
	c.wantThere(kind, id, false)
}

// A page that moves while someone deletes it is in another space by the time the delete goes on. The delete
// is refused, and says nothing of the page to someone who has no access there.
func TestADeleteOfAPageThatMovesMeanwhileIsRefused(t *testing.T) {
	for name, want := range map[string]int{"with access to the new space": http.StatusConflict, "without": http.StatusNotFound} {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			target, _ := c.editor.space("DST")
			who := c.editor
			if want == http.StatusNotFound {
				who = c.e.user("manager@example.com", identity.PermUseProduct)
				c.editor.grant(c.space, "user", who.id, permissions.TemplateManager)
			}
			tx, pid := c.e.holding("LOCK TABLE access_requests IN SHARE MODE")
			moved := c.movesTo(target)
			mover := c.e.blockedBy(pid)
			deleted := inBackground(func() int { return c.e.statusOf(who, "DELETE", "/api/v1/pages/"+c.page, "") })
			c.e.waitsFor(mover, "")
			c.e.letGo(tx)
			awaitStatus(t, moved, "the move", http.StatusOK)
			awaitStatus(t, deleted, "the delete", want)
			c.e.wantRows(0, "SELECT count(*) FROM trash_items")
			c.e.wantRows(1, "SELECT count(*) FROM pages WHERE id = $1 AND space_id = $2 AND status = 'published'", c.page, target)
			c.editor.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+c.page, nil)
			c.e.wantRows(1, "SELECT count(*) FROM trash_items WHERE object_id = $1 AND space_id = $2", c.page, target)
		})
	}
}

func TestAMoveOfAPageThatIsDeletedMeanwhileIsRefused(t *testing.T) {
	c := newCollabTeam(t)
	target, _ := c.editor.space("DST")
	tx, pid := c.e.holding("LOCK TABLE audit_pending IN SHARE MODE")
	deleted := c.deletes("/api/v1/pages/" + c.page)
	deleter := c.e.blockedBy(pid)
	moved := c.movesTo(target)
	c.e.waitsFor(deleter, "")
	c.e.letGo(tx)
	awaitStatus(t, deleted, "the delete", http.StatusNoContent)
	awaitStatus(t, moved, "the move", http.StatusNotFound, http.StatusConflict)
	c.e.wantRows(1, "SELECT count(*) FROM pages p JOIN trash_items t ON t.id = p.trash_item_id AND t.space_id = p.space_id WHERE p.id = $1 AND p.space_id = $2", c.page, c.space)
}

// A new version of a file and a text that shows the file do not exclude each other at the file.
func TestAnUploadAndAPublishThatShowsTheFileBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	file := c.uploaded("part.txt", "words")
	shown := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "file", "attrs": map[string]any{"attachment_id": file, "filename": "part.txt"}}}}
	body := mustJSON(t, map[string]any{"title": "Shared", "document": shown, "base_version": 1})
	tx, pid := c.e.holding("LOCK TABLE attachment_events IN SHARE MODE")
	uploaded := c.uploads("part.txt", "more words")
	c.e.blockedBy(pid)
	// A row that points at the file takes this lock on it.
	if free := c.e.unlockedRows("SELECT id::text FROM attachments FOR KEY SHARE SKIP LOCKED"); !slices.Contains(free, file) {
		t.Error("the upload keeps a text that shows the file waiting")
	}
	published := c.posts("POST", "/api/v1/pages/"+c.page+"/publish", body)
	c.e.endsOrWaits(published, 2)
	c.e.letGo(tx)
	awaitStatus(t, uploaded, "the upload", http.StatusOK, http.StatusCreated)
	awaitStatus(t, published, "the publish", http.StatusOK)
}
