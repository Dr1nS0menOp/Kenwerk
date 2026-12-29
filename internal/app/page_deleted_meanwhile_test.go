// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/permissions"
)

// A page in the trash stays there until someone restores it. Whoever writes a page can wait for someone who
// deletes it, and publishing sets its status, so a writer looks again after the wait.

// pageWrites are requests that write the page of the team, and first make what they need.
var pageWrites = map[string]func(c collabTeam) (method, path string, body map[string]any){
	"publish": func(c collabTeam) (string, string, map[string]any) {
		return "POST", "/pages/" + c.page + "/publish", map[string]any{"title": "Shared", "document": para("new words"), "base_version": 1}
	},
	"rename": func(c collabTeam) (string, string, map[string]any) {
		return "PATCH", "/pages/" + c.page, map[string]any{"title": "Another name"}
	},
	"restore of a version": func(c collabTeam) (string, string, map[string]any) {
		c.editor.publish(c.page, "Shared", 1, para("more words"))
		return "POST", "/pages/" + c.page + "/versions/1/restore", nil
	},
	"tick of a task": func(c collabTeam) (string, string, map[string]any) {
		c.editor.publish(c.page, "Shared", 1, taskDoc(map[string]any{"checked": false}, "Do it"))
		return "POST", "/tasks/" + tasksOf(c.editor, "tab=created")[0]["id"].(string) + "/done", map[string]any{"done": true}
	},
	"label": func(c collabTeam) (string, string, map[string]any) {
		return "POST", "/pages/" + c.page + "/labels", map[string]any{"label": "news"}
	},
	"kind": func(c collabTeam) (string, string, map[string]any) {
		return "POST", "/pages/" + c.page + "/kind", map[string]any{"kind": "folder"}
	},
	"closing the comments": func(c collabTeam) (string, string, map[string]any) {
		return "PATCH", "/pages/" + c.page + "/comments-closed", map[string]any{"closed": true}
	},
	"review date": func(c collabTeam) (string, string, map[string]any) {
		return "PUT", "/pages/" + c.page + "/review", map[string]any{"on": "2099-01-01"}
	},
	"verification": func(c collabTeam) (string, string, map[string]any) {
		return "PUT", "/pages/" + c.page + "/verification", map[string]any{"until": "2099-01-01"}
	},
	"end of a verification": func(c collabTeam) (string, string, map[string]any) {
		c.editor.ok("PUT", "/api/v1/pages/"+c.page+"/verification", map[string]any{"until": "2099-01-01"})
		return "DELETE", "/pages/" + c.page + "/verification", nil
	},
	"question for approval": func(c collabTeam) (string, string, map[string]any) {
		return "POST", "/pages/" + c.page + "/approvals", map[string]any{"user_ids": []string{c.reader.id}}
	},
}

func TestAWriteThatWaitedForTheDeleteOfItsPageLeavesItInTheTrash(t *testing.T) {
	for name, prepare := range pageWrites {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			method, path, body := prepare(c)
			tx, pid := c.e.holding("LOCK TABLE audit_pending IN SHARE MODE")
			deleted := c.deletes("/api/v1/pages/" + c.page)
			deleter := c.e.blockedBy(pid)
			written := c.sends(c.editor, method, "/api/v1"+path, body)
			c.e.waitsFor(deleter, "")
			c.e.letGo(tx)
			awaitStatus(t, deleted, "the delete", http.StatusNoContent)
			if status := endOf(t, written, name); status != http.StatusNotFound {
				t.Errorf("the %s ended with %d, want 404", name, status)
			}
			c.wantPageInTrash(c.page)
			c.editor.want(http.StatusNotFound, "GET", "/api/v1/pages/"+c.page, nil)
		})
	}
}

// wantPageInTrash checks that a page is in the trash under an item that is there.
func (c collabTeam) wantPageInTrash(page string) {
	c.e.t.Helper()
	c.e.wantRows(1, "SELECT count(*) FROM pages p JOIN trash_items t ON t.id = p.trash_item_id WHERE p.id = $1 AND p.status = 'trashed'", page)
}

func TestANewFileThatWaitedForTheDeleteOfItsPageIsRefused(t *testing.T) {
	c := newCollabTeam(t)
	tx, pid := c.e.holding("LOCK TABLE audit_pending IN SHARE MODE")
	deleted := c.deletes("/api/v1/pages/" + c.page)
	deleter := c.e.blockedBy(pid)
	uploaded := c.uploads("part.txt", "words")
	c.e.waitsFor(deleter, "")
	c.e.letGo(tx)
	awaitStatus(t, deleted, "the delete", http.StatusNoContent)
	if status := endOf(t, uploaded, "the upload"); status != http.StatusNotFound {
		t.Errorf("the upload ended with %d, want 404", status)
	}
	c.e.wantRows(0, "SELECT count(*) FROM attachments")
}

// Someone who lost the right while the request waited changes nothing.
func TestAWriteByOneWhoLosesTheRightMeanwhileIsRefused(t *testing.T) {
	for _, name := range []string{"publish", "rename"} {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			who := c.member(permissions.TemplateEditor)
			method, path, body := pageWrites[name](c)
			tx, pid := c.e.holding("SELECT 1 FROM pages WHERE id = $1 FOR UPDATE", c.page)
			written := c.sends(who, method, "/api/v1"+path, body)
			c.e.blockedBy(pid)
			c.e.sql("DELETE FROM space_grants WHERE subject_id = $1", who.id)
			c.e.letGo(tx)
			if status := endOf(t, written, name); status != http.StatusNotFound {
				t.Errorf("the %s ended with %d, want 404", name, status)
			}
			c.e.wantRows(1, "SELECT count(*) FROM pages WHERE id = $1 AND title = 'Shared' AND current_version = 1", c.page)
		})
	}
}

// The job that takes people off a review can end the round, which approves the page.
func TestAReviewDoesNotEndWhileItsPageIsInTheTrash(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "TRR")
	page := w.reviewedPage(w.workflowOf("All", reviewedDef(review("all", 0, entry("user", w.r1.id), entry("user", w.r2.id)))), "Procedure")
	if status, out := w.answer(w.r1, page, "approve"); status != http.StatusOK {
		t.Fatalf("the first answer: %d %s", status, out)
	}
	w.admin.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+page, nil)
	w.root.ok("POST", "/api/v1/admin/users/"+w.r2.id+"/disable", nil)
	e.dueJob()
	e.wantRows(1, "SELECT count(*) FROM pages p JOIN trash_items t ON t.id = p.trash_item_id WHERE p.id = $1 AND p.status = 'trashed'", page)
	e.wantRows(0, "SELECT count(*) FROM page_control WHERE page_id = $1 AND approved_version IS NOT NULL", page)
	// Back from the trash, the review goes on.
	w.admin.want(http.StatusNoContent, "POST", "/api/v1/trash/"+e.itemOf(page)+"/restore", nil)
	e.dueJob()
	e.wantRows(1, "SELECT count(*) FROM page_control WHERE page_id = $1 AND approved_version = 1", page)
}

// A page can be in use while an item of the trash still names it: an earlier release could publish a page that
// was just deleted. Neither the page nor what is around it goes for good then, and a restore puts all right.
func TestAPurgeLeavesAPageThatIsInUse(t *testing.T) {
	for _, inUse := range []string{"the page itself", "the page itself, without pages below it", "a page below it"} {
		for how, purge := range purgesBy {
			t.Run(inUse+" "+how, func(t *testing.T) {
				c := newCollabTeam(t)
				used, pages := c.page, 1
				if inUse != "the page itself, without pages below it" {
					below := c.editor.page(c.space, c.page, "Below", "x")
					pages = 2
					if inUse == "a page below it" {
						used = below
					}
				}
				item := c.trashed(c.page)
				// A draft that was published by then keeps the status it has now.
				c.e.sql("UPDATE pages SET status = 'published', pre_trash_status = 'draft' WHERE id = $1", used)
				want := http.StatusConflict
				if how == "when its time ends" {
					want = http.StatusNoContent
				}
				if status := purge(c, c.editor, item); status != want {
					t.Errorf("the purge ended with %d, want %d", status, want)
				}
				c.e.wantRows(pages, "SELECT count(*) FROM pages WHERE trash_item_id = $1", item)
				c.e.wantRows(1, "SELECT count(*) FROM trash_items WHERE id = $1", item)
				c.editor.want(http.StatusNoContent, "POST", "/api/v1/trash/"+item+"/restore", nil)
				c.e.wantRows(pages, "SELECT count(*) FROM pages WHERE title IN ('Shared', 'Below') AND status = 'published' AND trash_item_id IS NULL")
				// It goes to the trash and for good like any page after that.
				if n, err := c.e.app.Trash().PurgeExpired(context.Background()); n != 0 || err != nil {
					t.Errorf("%d item(s) went for good, %v", n, err)
				}
				awaitStatus(t, c.pageGoesForGood(), "the purge", http.StatusNoContent)
				c.wantGone()
			})
		}
	}
}

// deletedAgain deletes a page with a page below it, and deletes it again after it was in use: alone, or with the
// page above it. It gives both trash items, and how many pages have to come back.
func (c collabTeam) deletedAgain(withAbove bool) (older, newer string, pages int) {
	c.e.t.Helper()
	page := c.editor.page(c.space, c.page, "Below", "x")
	c.editor.page(c.space, page, "Deepest", "x")
	older = c.trashed(page)
	c.e.sql("UPDATE pages SET status = 'published' WHERE id = $1", page)
	again, pages := page, 2
	if withAbove {
		again, pages = c.page, 3
	}
	c.editor.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+again, nil)
	return older, c.e.scalar("SELECT id::text FROM trash_items WHERE id <> $1", older), pages
}

// Deleted again, such a page is in the trash under its new item. When the older item goes, the pages that were
// under it go on under the new one, and come back with it.
func TestThePagesOfAnOlderItemStayWithTheNewerOne(t *testing.T) {
	for _, withAbove := range []bool{false, true} {
		for how, purge := range purgesBy {
			t.Run(fmt.Sprintf("purge %s, with the page above: %t", how, withAbove), func(t *testing.T) {
				c := newCollabTeam(t)
				older, newer, pages := c.deletedAgain(withAbove)
				if status := purge(c, c.editor, older); status != http.StatusNoContent {
					t.Errorf("the purge of the older item ended with %d", status)
				}
				c.e.wantRows(pages, "SELECT count(*) FROM pages WHERE trash_item_id = $1 AND status = 'trashed'", newer)
				c.e.wantRows(1, "SELECT count(*) FROM trash_items")
				c.editor.want(http.StatusNoContent, "POST", "/api/v1/trash/"+newer+"/restore", nil)
				c.e.wantRows(0, "SELECT count(*) FROM pages WHERE status = 'trashed' OR trash_item_id IS NOT NULL")
				c.e.wantRows(2, "SELECT count(*) FROM pages WHERE title IN ('Below', 'Deepest') AND status = 'published'")
			})
		}
	}
}

// The older item cannot bring its page back while that is in the trash under the newer one, and says so. After the
// newer item it brings back its own pages.
func TestAnOlderItemIsRestoredAfterTheNewerOne(t *testing.T) {
	for _, withAbove := range []bool{false, true} {
		t.Run(fmt.Sprintf("with the page above: %t", withAbove), func(t *testing.T) {
			c := newCollabTeam(t)
			older, newer, _ := c.deletedAgain(withAbove)
			if out := c.editor.want(http.StatusConflict, "POST", "/api/v1/trash/"+older+"/restore", nil); !strings.Contains(out, `"deleted_again"`) {
				t.Errorf("the restore of the older item says %s", out)
			}
			c.e.wantRows(0, "SELECT count(*) FROM pages WHERE title IN ('Below', 'Deepest') AND status <> 'trashed'")
			c.editor.want(http.StatusNoContent, "POST", "/api/v1/trash/"+newer+"/restore", nil)
			if status := purgesBy["by hand"](c, c.editor, older); status != http.StatusConflict {
				t.Errorf("the purge of the older item ended with %d", status)
			}
			c.editor.want(http.StatusNoContent, "POST", "/api/v1/trash/"+older+"/restore", nil)
			c.e.wantRows(2, "SELECT count(*) FROM pages WHERE title IN ('Below', 'Deepest') AND status = 'published' AND trash_item_id IS NULL")
			c.e.wantRows(0, "SELECT count(*) FROM trash_items")
		})
	}
}

// Taken back at once, the last delete of the two is the one that is undone.
func TestAnUndoTakesBackTheLastDelete(t *testing.T) {
	c := newCollabTeam(t)
	older, newer, _ := c.deletedAgain(false)
	page := c.e.scalar("SELECT object_id::text FROM trash_items WHERE id = $1", newer)
	c.editor.want(http.StatusNoContent, "POST", "/api/v1/pages/"+page+"/undo-delete", nil)
	c.e.wantRows(1, "SELECT count(*) FROM pages WHERE id = $1 AND status = 'published'", page)
	c.e.wantRows(1, "SELECT count(*) FROM trash_items WHERE id = $1", older)
}
