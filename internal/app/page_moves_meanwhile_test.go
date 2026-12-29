// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Whoever changes the tree of a space takes its lock, and can wait there for someone who moves the same page.
// What was read before that wait no longer holds: the space of the page, its parent, whether it is archived,
// and what the person may do with it.

// endOf waits for a request and gives its status, so a test can go on to look at what the request did.
func endOf(t *testing.T, done <-chan int, what string) int {
	t.Helper()
	select {
	case status := <-done:
		return status
	case <-time.After(30 * time.Second):
		t.Fatalf("%s never ended", what)
		return 0
	}
}

// treeChange is a request about the page of the team that takes the lock of its space.
type treeChange struct {
	name string
	// prepare makes what the request needs, and gives its method, path and body.
	prepare func(c collabTeam, who *user) (method, path string, body map[string]any)
	// done counts rows that are there only when the request changed something.
	done string
}

func treeChanges() []treeChange {
	post := func(path string, body map[string]any) func(collabTeam, *user) (string, string, map[string]any) {
		return func(c collabTeam, _ *user) (string, string, map[string]any) {
			return "POST", "/api/v1/pages/" + c.page + path, body
		}
	}
	return []treeChange{
		{"delete", func(c collabTeam, _ *user) (string, string, map[string]any) {
			return "DELETE", "/api/v1/pages/" + c.page, nil
		}, "SELECT count(*) FROM trash_items"},
		{"archive", post("/archive", map[string]any{"include_children": true}), "SELECT count(*) FROM pages WHERE archived_at IS NOT NULL"},
		{"unarchive", func(c collabTeam, _ *user) (string, string, map[string]any) {
			below := c.editor.page(c.space, c.page, "Below", "x")
			c.editor.ok("POST", "/api/v1/pages/"+below+"/archive", map[string]any{"include_children": true})
			return "POST", "/api/v1/pages/" + below + "/unarchive", map[string]any{}
		}, "SELECT count(*) FROM pages WHERE title = 'Below' AND archived_at IS NULL"},
		{"page workflow", func(c collabTeam, _ *user) (string, string, map[string]any) {
			made := c.editor.ok("POST", "/api/v1/spaces/"+c.space+"/workflows", map[string]any{"name": "Review", "definition": reviewFlow()})
			return "PUT", "/api/v1/pages/" + c.page + "/workflow", map[string]any{"workflow_id": made["id"]}
		}, "SELECT count(*) FROM page_workflows"},
		{"start from a placeholder", func(c collabTeam, _ *user) (string, string, map[string]any) {
			c.editor.publish(c.page, "Shared", 1, inlineDoc(placeholder("Meeting notes")))
			return "POST", "/api/v1/pages/" + c.page + "/placeholders", map[string]any{"title": "Meeting notes"}
		}, "SELECT count(*) FROM pages WHERE title = 'Meeting notes'"},
		{"sort", func(c collabTeam, _ *user) (string, string, map[string]any) {
			c.editor.page(c.space, c.page, "Zebra", "x")
			c.editor.page(c.space, c.page, "Apple", "x")
			return "POST", "/api/v1/pages/" + c.page + "/sort-children", map[string]any{"by": "title"}
		}, "SELECT count(*) FROM pages WHERE title = 'Apple' AND position = 0"},
		{"move within the space", func(c collabTeam, _ *user) (string, string, map[string]any) {
			return "POST", "/api/v1/pages/" + c.page + "/move", map[string]any{"parent_id": c.editor.page(c.space, nil, "Parent", "x")}
		}, "SELECT count(*) FROM pages WHERE title = 'Shared' AND parent_id IS NOT NULL"},
		{"move to a third space", func(c collabTeam, who *user) (string, string, map[string]any) {
			third, _ := c.editor.space("THR")
			if who != c.editor {
				c.editor.grant(third, "user", who.id, permissions.TemplateManager)
			}
			return "POST", "/api/v1/pages/" + c.page + "/move", map[string]any{"space_id": third}
		}, "SELECT count(*) FROM pages p JOIN spaces s ON s.id = p.space_id WHERE p.title = 'Shared' AND s.key = 'THR'"},
		{"copy", post("/copy", map[string]any{}), "SELECT count(*) FROM pages WHERE title LIKE 'Copy of %'"},
	}
}

// sends starts a request of someone in the background.
func (c collabTeam) sends(who *user, method, path string, body map[string]any) <-chan int {
	c.e.t.Helper()
	request := ""
	if body != nil {
		request = mustJSON(c.e.t, body)
	}
	return inBackground(func() int { return c.e.statusOf(who, method, path, request) })
}

// member makes a person with one role in the space of the team, and with nothing in any other.
func (c collabTeam) member(template string) *user {
	c.e.t.Helper()
	who := c.e.user("member@example.com", identity.PermUseProduct)
	c.editor.grant(c.space, "user", who.id, template)
	return who
}

// The page goes to another space while the request waits. The request is refused, and says nothing of the page
// to someone who has no access there.
func TestAChangeOfTheTreeThatWaitedForAMoveToAnotherSpaceIsRefused(t *testing.T) {
	for _, change := range treeChanges() {
		for access, want := range map[string]int{"with access to the new space": http.StatusConflict, "without": http.StatusNotFound} {
			t.Run(change.name+" "+access, func(t *testing.T) {
				c := newCollabTeam(t)
				target, _ := c.editor.space("DST")
				who := c.editor
				if want == http.StatusNotFound {
					who = c.member(permissions.TemplateManager)
				}
				method, path, body := change.prepare(c, who)
				tx, pid := c.e.holding("LOCK TABLE access_requests IN SHARE MODE")
				moved := c.movesTo(target)
				mover := c.e.blockedBy(pid)
				done := c.sends(who, method, path, body)
				c.e.waitsFor(mover, "")
				c.e.letGo(tx)
				awaitStatus(t, moved, "the move", http.StatusOK)
				if status := endOf(t, done, change.name); status != want {
					t.Errorf("%s ended with %d, want %d", change.name, status, want)
				}
				if n := c.e.count(change.done); n != 0 {
					t.Errorf("%s changed the page in its new space", change.name)
				}
				if n := c.e.count("SELECT count(*) FROM pages p JOIN pages above ON above.id = p.parent_id WHERE p.space_id <> above.space_id"); n != 0 {
					t.Errorf("%s left %d page(s) below a page of another space", change.name, n)
				}
				c.e.wantRows(1, "SELECT count(*) FROM pages WHERE id = $1 AND space_id = $2", c.page, target)
			})
		}
	}
}

// Someone who may only read gets the answer at once, and so keeps nobody from the tree of the space.
func TestAChangeOfTheTreeWithoutTheRightDoesNotWait(t *testing.T) {
	for _, change := range treeChanges() {
		t.Run(change.name, func(t *testing.T) {
			c := newCollabTeam(t)
			method, path, body := change.prepare(c, c.editor)
			tx, _ := c.e.holding("SELECT 1 FROM spaces WHERE id = $1 FOR NO KEY UPDATE", c.space)
			done := c.sends(c.reader, method, path, body)
			c.e.endsOrWaits(done, 1)
			if len(done) == 0 {
				t.Errorf("%s waits for the space", change.name)
			}
			c.e.letGo(tx)
			awaitStatus(t, done, change.name, http.StatusForbidden)
		})
	}
}

// underAnotherPage moves the page of the team below a page of the same space, starts a request that waits for
// that move, and gives how the request ended.
func (c collabTeam) underAnotherPage(parent string, request func() <-chan int) int {
	c.e.t.Helper()
	tx, pid := c.e.holding("LOCK TABLE audit_pending IN SHARE MODE")
	moved := c.sends(c.editor, "POST", "/api/v1/pages/"+c.page+"/move", map[string]any{"parent_id": parent})
	mover := c.e.blockedBy(pid)
	done := request()
	c.e.waitsFor(mover, "")
	c.e.letGo(tx)
	awaitStatus(c.e.t, moved, "the move", http.StatusOK)
	return endOf(c.e.t, done, "the request")
}

// The page comes below a page that few may see. To take it, or a copy, out of there needs the right to manage
// restrictions, also for someone who asked before it came there.
func TestARestrictionThatAPageGetsMeanwhileIsNotLifted(t *testing.T) {
	for name, prepare := range map[string]func(c collabTeam, who *user) (action string, body map[string]any){
		"copy": func(collabTeam, *user) (string, map[string]any) { return "copy", map[string]any{} },
		"move within the space": func(c collabTeam, _ *user) (string, map[string]any) {
			return "move", map[string]any{"parent_id": c.editor.page(c.space, nil, "Open", "x")}
		},
		"move to another space": func(c collabTeam, who *user) (string, map[string]any) {
			target, _ := c.editor.space("DST")
			c.editor.grant(target, "user", who.id, permissions.TemplateEditor)
			return "move", map[string]any{"space_id": target}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			who := c.member(permissions.TemplateEditor)
			closed := c.editor.page(c.space, nil, "Closed", "x")
			c.editor.restrict(closed, "view", c.editor.id, who.id)
			action, body := prepare(c, who)
			status := c.underAnotherPage(closed, func() <-chan int { return c.sends(who, "POST", "/api/v1/pages/"+c.page+"/"+action, body) })
			if status != http.StatusForbidden {
				t.Errorf("the %s ended with %d, want 403", action, status)
			}
			c.e.wantRows(1, "SELECT count(*) FROM pages WHERE id = $1 AND parent_id = $2", c.page, closed)
			c.e.wantRows(0, "SELECT count(*) FROM pages WHERE title LIKE 'Copy of %'")
		})
	}
}

func TestAPageBelowOneThatIsArchivedGoesUpToWhereThatOneIsByThen(t *testing.T) {
	c := newCollabTeam(t)
	below, above := c.editor.page(c.space, c.page, "Below", "x"), c.editor.page(c.space, nil, "Above", "x")
	status := c.underAnotherPage(above, func() <-chan int {
		return c.sends(c.editor, "POST", "/api/v1/pages/"+c.page+"/archive", map[string]any{"include_children": false})
	})
	if status != http.StatusOK && status != http.StatusNoContent {
		t.Errorf("the archive ended with %d", status)
	}
	c.e.wantRows(1, "SELECT count(*) FROM pages WHERE id = $1 AND parent_id = $2", below, above)
}

// Of two people who do the same, the second is told that it is done already, and the audit log has it once.
func TestAPageIsArchivedAndBroughtBackOnce(t *testing.T) {
	for _, action := range []string{"archive", "unarchive"} {
		t.Run(action, func(t *testing.T) {
			c := newCollabTeam(t)
			path := "/api/v1/pages/" + c.page + "/"
			body := map[string]any{"include_children": true}
			if action == "unarchive" {
				c.editor.ok("POST", path+"archive", body)
				body = map[string]any{}
			}
			tx, pid := c.e.holding("LOCK TABLE audit_pending IN SHARE MODE")
			first := c.sends(c.editor, "POST", path+action, body)
			holder := c.e.blockedBy(pid)
			second := c.sends(c.editor, "POST", path+action, body)
			c.e.waitsFor(holder, "")
			c.e.letGo(tx)
			awaitStatus(t, first, "the first", wentWell...)
			if status := endOf(t, second, "the second"); status != http.StatusConflict {
				t.Errorf("the second ended with %d, want 409", status)
			}
			if n := c.e.auditActions("page." + action + "d"); n != 1 {
				t.Errorf("the audit log has it %d times", n)
			}
		})
	}
}

// Two people follow one placeholder, and the second waits for the first.
func TestAPlaceholderBecomesOnePage(t *testing.T) {
	c := newCollabTeam(t)
	c.editor.publish(c.page, "Shared", 1, inlineDoc(placeholder("Meeting notes")))
	follows := func() <-chan int {
		return c.sends(c.editor, "POST", "/api/v1/pages/"+c.page+"/placeholders", map[string]any{"title": "Meeting notes"})
	}
	tx, pid := c.e.holding("LOCK TABLE audit_pending IN SHARE MODE")
	first := follows()
	holder := c.e.blockedBy(pid)
	second := follows()
	c.e.waitsFor(holder, "")
	c.e.letGo(tx)
	awaitStatus(t, first, "the first", wentWell...)
	awaitStatus(t, second, "the second", wentWell...)
	c.e.wantRows(1, "SELECT count(*) FROM pages WHERE title = 'Meeting notes'")
}

// A large copy goes page by page. The branch moves out of reach of the person who asked for it while the copy
// waits for its next page, and nothing more is copied.
func TestALargeCopyStopsAtPagesThatMovedOutOfReach(t *testing.T) {
	c := newCollabTeam(t)
	who := c.member(permissions.TemplateManager)
	target, _ := c.editor.space("DST")
	for range 51 {
		c.editor.page(c.space, c.page, "Part", "x")
	}
	c.e.sql(`CREATE FUNCTION wait_at_first_part() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_advisory_xact_lock(53); RETURN NEW; END $$`)
	c.e.sql("CREATE TRIGGER wait_at_first_part BEFORE INSERT ON pages FOR EACH ROW WHEN (NEW.title = 'New Part') EXECUTE FUNCTION wait_at_first_part()")
	job := who.ok("POST", "/api/v1/pages/"+c.page+"/copy", map[string]any{"include_children": true, "prefix": "New "})["job_id"].(string)
	tx, pid := c.e.holding("SELECT pg_advisory_xact_lock(53)")
	ran := c.e.worksOffQueue()
	copier := c.e.blockedBy(pid)
	moved := c.movesTo(target)
	c.e.waitsFor(copier, "")
	// The move goes on until here, with both spaces held, and the copy waits for it at one of the parts.
	stop, stopped := c.e.holding("LOCK TABLE access_requests IN SHARE MODE")
	c.e.letGo(tx)
	c.e.waitsFor(stopped, "")
	c.e.awaitWaiting(2)
	const parts = "SELECT count(*) FROM pages WHERE title = 'New Part'"
	before := c.e.count(parts)
	c.e.letGo(stop)
	awaitStatus(t, moved, "the move", http.StatusOK)
	awaitStatus(t, ran, "the copy", http.StatusOK)
	if after := c.e.count(parts); after != before {
		t.Errorf("%d part(s) were copied after they moved out of reach", after-before)
	}
	result := who.ok("GET", "/api/v1/jobs/"+job, nil)["result"].(map[string]any)
	if failed := len(result["failed"].([]any)); failed != 51-before {
		t.Errorf("the report names %d pages that were not copied, want %d", failed, 51-before)
	}
}

// A release reads a twin before it waits for the published space too. That is safe: a release holds the pair,
// so another release waits, and nothing but a release changes the place of a twin.
func TestNobodyChangesATwinWhileItsReleaseWaits(t *testing.T) {
	w := newPubWorld(newEnv(t), "TWN")
	page, other := w.page(w.writer, w.draftHome, "Guide", "one"), w.page(w.writer, w.draftHome, "Other", "one")
	w.release(w.admin, page, "first")
	w.release(w.admin, other, "first")
	w.edit(w.writer, page, "Guide", para("two"))
	w.edit(w.writer, other, "Other", para("two"))
	// A preview waits for a release, so both are made before.
	bodies := map[string]string{}
	for _, id := range []string{page, other} {
		bodies[id] = mustJSON(t, map[string]any{"preview_id": w.preview(w.admin, id)["id"], "note": "second"})
	}
	releases := func(page string) <-chan int {
		return inBackground(func() int { return w.e.statusOf(w.admin, "POST", "/api/v1/pages/"+page+"/release", bodies[page]) })
	}
	twin := w.twin(page)
	tx, pid := w.e.holding("SELECT 1 FROM spaces WHERE id = $1 FOR NO KEY UPDATE", w.published)
	first := releases(page)
	releaser := w.e.blockedBy(pid)
	second := releases(other)
	w.e.waitsFor(releaser, "")
	for action, body := range map[string]map[string]any{"move": {"parent_id": w.twin(other)}, "archive": {"include_children": true}} {
		done := inBackground(func() int {
			return w.e.statusOf(w.admin, "POST", "/api/v1/pages/"+twin+"/"+action, mustJSON(t, body))
		})
		if status := endOf(t, done, action); status < http.StatusBadRequest || status >= http.StatusInternalServerError {
			t.Errorf("the %s of a twin ended with %d, want a refusal", action, status)
		}
	}
	_, err := w.e.app.Pool().Exec(t.Context(), "UPDATE pages SET parent_id = $2 WHERE id = $1", twin, w.twin(other))
	if refused := (*pgconn.PgError)(nil); !errors.As(err, &refused) || refused.Code != "DF073" {
		t.Errorf("the database took another parent for a twin: %v", err)
	}
	w.e.letGo(tx)
	awaitStatus(t, first, "the first release", http.StatusOK)
	awaitStatus(t, second, "the second release", http.StatusOK)
}

// draftBelow makes a page below the page of the team that was never published.
func (c collabTeam) draftBelow() string {
	c.e.t.Helper()
	return c.editor.ok("POST", "/api/v1/pages", map[string]any{"space_id": c.space, "parent_id": c.page, "title": "Draft"})["id"].(string)
}

// A page that becomes a post leaves the tree, so the change and a move of the page take the same locks first.
func TestAPageThatBecomesAPostAndItsMoveBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	draft := c.draftBelow()
	other := c.editor.page(c.space, nil, "Other", "x")
	tx, pid := c.e.holding("SELECT 1 FROM pages WHERE id = $1 FOR UPDATE", draft)
	changed := c.sends(c.editor, "POST", "/api/v1/pages/"+draft+"/kind", map[string]any{"kind": "post"})
	c.e.blockedBy(pid)
	moved := c.sends(c.editor, "POST", "/api/v1/pages/"+draft+"/move", map[string]any{"parent_id": other})
	c.e.awaitWaiting(2)
	c.e.letGo(tx)
	awaitStatus(t, changed, "the change", http.StatusOK)
	if status := endOf(t, moved, "the move"); status < http.StatusBadRequest || status >= http.StatusInternalServerError {
		t.Errorf("the move of a post ended with %d, want a refusal", status)
	}
	c.e.wantRows(1, "SELECT count(*) FROM pages WHERE id = $1 AND kind = 'post' AND parent_id IS NULL", draft)
	c.e.wantRows(1, "SELECT count(*) FROM page_tree WHERE descendant_id = $1", draft)
}
