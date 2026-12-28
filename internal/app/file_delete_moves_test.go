// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"testing"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// deletedDuringAMove moves a file to another page, has someone delete it while the move is under way, and gives
// how the delete ended.
func (c collabTeam) deletedDuringAMove(who *user, file, target string) int {
	c.e.t.Helper()
	// The move stops after it wrote the file.
	tx, pid := c.e.holding("LOCK TABLE attachment_events IN SHARE MODE")
	moved := c.movesFile(file, target)
	mover := c.e.blockedBy(pid)
	deleted := c.sends(who, "DELETE", "/api/v1/attachments/"+file, nil)
	c.e.waitsFor(mover, "")
	c.e.letGo(tx)
	awaitStatus(c.e.t, moved, "the move", http.StatusOK)
	return endOf(c.e.t, deleted, "the delete")
}

func TestADeleteOfAFileThatMovesMeanwhileIsOneOfItsNewPage(t *testing.T) {
	for _, place := range []string{"the same space", "another space"} {
		t.Run(place, func(t *testing.T) {
			c := newCollabTeam(t)
			space := c.space
			if place == "another space" {
				space, _ = c.editor.space("DST")
			}
			target := c.editor.page(space, nil, "Target", "x")
			file := c.uploaded("part.txt", "words")
			if status := c.deletedDuringAMove(c.editor, file, target); status != http.StatusNoContent {
				t.Fatalf("the delete ended with %d", status)
			}
			if names := c.e.scalar("SELECT attachment_names FROM search_documents WHERE page_id = $1", target); names != "" {
				t.Errorf("the search finds the new page by %q", names)
			}
			for what, query := range map[string]string{
				"history of the page": "SELECT page_id::text FROM attachment_events WHERE attachment_id = $1 AND action = 'removed'",
				"event":               "SELECT payload->>'page_id' FROM outbox_events WHERE type = 'attachment.trashed' AND payload->>'attachment_id' = $1::text",
			} {
				if page := c.e.scalar(query, file); page != target {
					t.Errorf("the %s names the page %s, want %s", what, page, target)
				}
			}
			c.wantOneDeleteAudited(space, target)
			c.wantTrashedIn(space, "attachments", file)
		})
	}
}

// wantOneDeleteAudited checks that the audit log has one delete of a file, of the given page.
func (c collabTeam) wantOneDeleteAudited(space, page string) {
	c.e.t.Helper()
	events, err := audit.List(c.e.t.Context(), c.e.app.Pool(), audit.Filter{Action: "attachment.trashed", Limit: 10})
	if err != nil {
		c.e.t.Fatal(err)
	}
	if len(events) != 1 || events[0].Details["page_id"] != page || events[0].SpaceID != space {
		c.e.t.Errorf("the audit log has %v, want one event of the new page", events)
	}
}

// The page of the file goes to the trash while the delete waits. The file stays with its page.
func TestADeleteOfAFileThatWaitedWhileItsPageWentToTheTrashIsRefused(t *testing.T) {
	c := newCollabTeam(t)
	file := c.uploaded("part.txt", "words")
	tx, pid := c.e.holding("SELECT 1 FROM attachments FOR UPDATE")
	deleted := c.deletes("/api/v1/attachments/" + file)
	c.e.blockedBy(pid)
	item := c.trashed(c.page)
	c.e.letGo(tx)
	awaitStatus(t, deleted, "the delete", http.StatusNotFound)
	c.e.wantRows(0, "SELECT count(*) FROM trash_items WHERE object_id = $1", file)
	c.editor.want(http.StatusNoContent, "POST", "/api/v1/trash/"+item+"/restore", nil)
	c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND status = 'active'", file)
}

// The rights that count are those on the page the file is on by then.
func TestADeleteOfAFileThatMovesOutOfReachIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		want   int
		target func(c collabTeam) string
	}{
		"a page the person may not see": {http.StatusNotFound, func(c collabTeam) string {
			space, _ := c.editor.space("DST")
			return c.editor.page(space, nil, "Target", "x")
		}},
		"a page the person may only read": {http.StatusForbidden, func(c collabTeam) string {
			page := c.editor.page(c.space, nil, "Target", "x")
			c.editor.restrict(page, "edit", c.editor.id)
			return page
		}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			who := c.member(permissions.TemplateManager)
			target := tc.target(c)
			file := c.uploaded("part.txt", "words")
			if status := c.deletedDuringAMove(who, file, target); status != tc.want {
				t.Errorf("the delete ended with %d, want %d", status, tc.want)
			}
			c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND page_id = $2 AND status = 'active'", file, target)
			c.e.wantRows(0, "SELECT count(*) FROM trash_items")
		})
	}
}

func TestADeleteOfAFileWithoutTheRightDoesNotWait(t *testing.T) {
	c := newCollabTeam(t)
	file := c.uploaded("part.txt", "words")
	tx, _ := c.e.holding("SELECT 1 FROM attachments WHERE id = $1 FOR UPDATE", file)
	deleted := c.sends(c.reader, "DELETE", "/api/v1/attachments/"+file, nil)
	c.e.endsOrWaits(deleted, 1)
	if len(deleted) == 0 {
		t.Error("the delete waits for the file")
	}
	c.e.letGo(tx)
	awaitStatus(t, deleted, "the delete", http.StatusForbidden)
}
