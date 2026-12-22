// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// liveTeam is a team with editing together, and a live document that its editor made.
type liveTeam struct {
	collabTeam
	doc string
}

func newLiveTeam(t *testing.T) liveTeam {
	t.Helper()
	c := newCollabTeam(t)
	doc := c.editor.ok("POST", "/api/v1/pages", map[string]any{"space_id": c.space, "title": "Notes", "kind": "live"})["id"].(string)
	return liveTeam{collabTeam: c, doc: doc}
}

// store is what the service does after people typed in the live document.
func (l liveTeam) store(title string, document any, writers ...*user) {
	l.e.t.Helper()
	authors := []string{}
	for _, w := range writers {
		authors = append(authors, w.id)
	}
	body, err := json.Marshal(map[string]any{"state": "AQID", "title": title, "document": document, "authors": authors})
	if err != nil {
		l.e.t.Fatal(err)
	}
	if status, out := l.service("PUT", "/collab/documents/"+l.doc, string(body)); status != 204 {
		l.e.t.Fatalf("status %d: %s", status, out)
	}
}

func (l liveTeam) exec(query string, args ...any) {
	l.e.t.Helper()
	if _, err := l.e.app.Pool().Exec(context.Background(), query, args...); err != nil {
		l.e.t.Fatal(err)
	}
}

// run lets the quiet time pass and runs the publish task.
func (l liveTeam) run() {
	l.e.t.Helper()
	l.exec("UPDATE live_documents SET due_at = now() - interval '1 second' WHERE page_id = $1 AND due_at IS NOT NULL", l.doc)
	l.publishTask()
}

func (l liveTeam) publishTask() {
	l.e.t.Helper()
	if err := l.e.app.Pages().PublishLive(context.Background()); err != nil {
		l.e.t.Fatal(err)
	}
}

func (l liveTeam) digest() {
	l.e.t.Helper()
	l.exec("UPDATE live_documents SET digest_due = now() - interval '1 second' WHERE page_id = $1 AND digest_due IS NOT NULL", l.doc)
	if err := l.e.app.Pages().SendLiveDigests(context.Background()); err != nil {
		l.e.t.Fatal(err)
	}
	deliver(l.e.t, l.e)
}

func (l liveTeam) versions() int {
	l.e.t.Helper()
	return l.e.count("SELECT count(*) FROM page_versions WHERE page_id = $1", l.doc)
}

func (l liveTeam) paused() string {
	l.e.t.Helper()
	var reason string
	if err := l.e.app.Pool().QueryRow(context.Background(), "SELECT paused FROM live_documents WHERE page_id = $1", l.doc).Scan(&reason); err != nil {
		l.e.t.Fatal(err)
	}
	return reason
}

// second is another person who may edit the space.
func (l liveTeam) second() *user {
	l.e.t.Helper()
	u := l.e.user("second@example.com", identity.PermUseProduct)
	l.editor.grant(l.space, "user", u.id, permissions.TemplateEditor)
	return u
}

func liveParagraph(text string) map[string]any { return para(text) }

// automaticAudits counts the publications that the audit log names as automatic.
func (l liveTeam) automaticAudits() int {
	l.e.t.Helper()
	events, err := audit.List(context.Background(), l.e.app.Pool(), audit.Filter{Action: "page.published", Limit: 500})
	if err != nil {
		l.e.t.Fatal(err)
	}
	n := 0
	for _, event := range events {
		if event.ObjectID == l.doc && event.Details["automatic"] == true {
			n++
		}
	}
	return n
}

func TestALiveDocumentIsReadableFromTheStart(t *testing.T) {
	l := newLiveTeam(t)
	got := l.reader.ok("GET", "/api/v1/pages/"+l.doc, nil)
	if got["live"] != true || got["kind"] != "page" || got["status"] != "published" || got["current_version"].(float64) != 1 {
		t.Fatalf("a new live document: %v", got)
	}
	// A reader never joins the service (OTH-053).
	if info := l.reader.ok("GET", "/api/v1/pages/"+l.doc+"/collab?level=2", nil); info["enabled"] != false {
		t.Fatalf("a reader must not join: %v", info)
	}
}

func TestALiveDocumentNeedsTheServiceAndNoDocumentControl(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, _ := owner.space("ENG")
	body := map[string]any{"space_id": space, "title": "Notes", "kind": "live"}
	if got := owner.want(409, "POST", "/api/v1/pages", body); !strings.Contains(got, "live_needs_service") {
		t.Fatalf("without the service: %s", got)
	}
	page := owner.page(space, nil, "Plan", "text")
	if got := owner.want(409, "POST", "/api/v1/pages/"+page+"/kind", map[string]any{"kind": "live"}); !strings.Contains(got, "live_needs_service") {
		t.Fatalf("converting without the service: %s", got)
	}

	c := newCollabTeam(t)
	flow := c.editor.ok("POST", "/api/v1/spaces/"+c.space+"/workflows", map[string]any{"name": "Review", "definition": reviewFlow()})["id"].(string)
	c.editor.ok("PUT", "/api/v1/spaces/"+c.space+"/workflow", map[string]any{"workflow_id": flow, "kinds": []string{"page"}})
	body = map[string]any{"space_id": c.space, "title": "Notes", "kind": "live"}
	if got := c.editor.want(409, "POST", "/api/v1/pages", body); !strings.Contains(got, "live_controlled") {
		t.Fatalf("in a controlled space: %s", got)
	}
}

func TestAChangeBecomesOneAutomaticVersion(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("first words"), l.editor)
	l.publishTask()
	if l.versions() != 1 {
		t.Fatal("no version before the text has been quiet for two minutes")
	}
	before := l.e.outboxCount("page.published")
	l.run()
	if l.versions() != 2 {
		t.Fatalf("one version after the quiet time, got %d", l.versions())
	}
	_, doc := headOf(l.reader, l.doc)
	if !strings.Contains(doc, "first words") {
		t.Fatalf("readers see it: %s", doc)
	}
	if l.e.outboxCount("page.published") != before {
		t.Fatal("an automatic version writes no event for rules, webhooks or watchers")
	}
	if l.automaticAudits() != 1 {
		t.Fatal("an automatic version is audited as one")
	}
	if l.e.count("SELECT count(*) FROM page_version_authors WHERE page_id = $1 AND number = 2 AND user_id = $2", l.doc, l.editor.id) != 1 {
		t.Fatal("the version names who typed")
	}

	// The same text again, and a store that changes nothing, make no version.
	l.store("Notes", liveParagraph("first words"), l.editor)
	l.run()
	if l.versions() != 2 {
		t.Fatal("never two versions for the same text")
	}
}

func TestTheQuietTimeIsTwoMinutesAndNeverMoreThanFifteen(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("a"), l.editor)
	if l.e.count(`SELECT count(*) FROM live_documents WHERE page_id = $1 AND due_at - pending_since = interval '2 minutes'`, l.doc) != 1 {
		t.Fatal("due two minutes after the change")
	}
	l.exec("UPDATE live_documents SET pending_since = pending_since - interval '14 minutes' WHERE page_id = $1", l.doc)
	l.store("Notes", liveParagraph("b"), l.editor)
	if l.e.count(`SELECT count(*) FROM live_documents WHERE page_id = $1 AND due_at - pending_since = interval '15 minutes'`, l.doc) != 1 {
		t.Fatal("while writing goes on, a version is due fifteen minutes after the first change")
	}
}

func suggestion(by, text string) map[string]any {
	return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{
		map[string]any{"type": "text", "text": "kept"},
		map[string]any{"type": "text", "text": text, "marks": []any{map[string]any{"type": "proposedInsertion",
			"attrs": map[string]any{"id": uuid.NewString(), "by": by}}}},
	}}}}
}

func TestASuggestionNeverReachesReadersByItself(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("kept"), l.editor)
	l.run()
	l.store("Notes", suggestion(l.editor.id, " proposed words"), l.editor)
	l.run()
	_, doc := headOf(l.reader, l.doc)
	if strings.Contains(doc, "proposed") {
		t.Fatalf("a pending suggestion reached readers: %s", doc)
	}
	if l.versions() != 2 {
		t.Fatalf("a suggestion alone makes no version: %d", l.versions())
	}
}

func taskList(text string) map[string]any {
	return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "taskList", "content": []any{
		map[string]any{"type": "taskItem", "attrs": map[string]any{"checked": false}, "content": []any{
			map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}}}}}}}}
}

func TestATaskKeepsItsIdentityFromOneVersionToTheNext(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", taskList("ship it"), l.editor)
	l.run()
	var id string
	if err := l.e.app.Pool().QueryRow(context.Background(), "SELECT id::text FROM page_tasks WHERE page_id = $1", l.doc).Scan(&id); err != nil {
		t.Fatal(err)
	}
	// The same task without an id is the same text: no version.
	l.store("Notes", taskList("ship it"), l.editor)
	l.run()
	if l.versions() != 2 {
		t.Fatalf("versions: %d", l.versions())
	}
	// Changed words around it keep the task.
	doc := taskList("ship it")
	doc["content"] = append(doc["content"].([]any), map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "more"}}})
	l.store("Notes", doc, l.editor)
	l.run()
	if l.e.count("SELECT count(*) FROM page_tasks WHERE page_id = $1 AND id::text = $2", l.doc, id) != 1 {
		t.Fatal("the task is another one now, and its people would hear of it again")
	}
	if got := l.editor.want(409, "POST", "/api/v1/tasks/"+id+"/done", map[string]any{"done": true}); !strings.Contains(got, "live_document") {
		t.Fatalf("a task of a live document is ticked in its editor: %s", got)
	}
}

func TestANewMentionIsToldAtOnceAndOnce(t *testing.T) {
	l := newLiveTeam(t)
	doc := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph",
		"content": []any{map[string]any{"type": "text", "text": "hi "}, mention(l.reader.id, "R")}}}}
	l.store("Notes", doc, l.editor)
	l.run()
	deliver(t, l.e)
	if l.e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'mention'", l.reader.id) != 1 {
		t.Fatal("the mentioned person hears of it at once")
	}
	doc["content"] = append(doc["content"].([]any), liveParagraph("x")["content"].([]any)...)
	l.store("Notes", doc, l.editor)
	l.run()
	deliver(t, l.e)
	if l.e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'mention'", l.reader.id) != 1 {
		t.Fatal("and only once")
	}
}

func TestTheLastWriterPublishesWithTheRightsOfTheMoment(t *testing.T) {
	lose := map[string]func(l liveTeam, writer *user){
		"lost the right to edit": func(l liveTeam, writer *user) {
			l.editor.grant(l.space, "user", writer.id, permissions.TemplateViewer)
		},
		"was deactivated": func(l liveTeam, writer *user) {
			l.exec("UPDATE users SET status = 'disabled' WHERE id = $1", writer.id)
		},
		"is past the end date": func(l liveTeam, writer *user) {
			l.exec("UPDATE users SET expires_at = now() - interval '1 minute' WHERE id = $1", writer.id)
		},
		"does not exist any more": func(l liveTeam, writer *user) {
			l.exec("UPDATE live_documents SET writer_id = $2 WHERE page_id = $1", l.doc, uuid.NewString())
		},
		"met an edit restriction": func(l liveTeam, writer *user) {
			l.editor.ok("PUT", "/api/v1/pages/"+l.doc+"/restrictions", map[string]any{"kind": "edit",
				"subjects": []any{map[string]any{"type": "user", "id": l.editor.id}}})
		},
	}
	for name, take := range lose {
		t.Run(name, func(t *testing.T) {
			l := newLiveTeam(t)
			writer := l.second()
			l.store("Notes", liveParagraph("waiting words"), l.editor, writer)
			take(l, writer)
			l.run()
			if l.versions() != 1 || l.paused() != "writer" {
				t.Fatalf("no version under anyone else's name: %d, %q", l.versions(), l.paused())
			}
			l.publishTask()
			if l.e.auditActions("page.live_paused") != 1 {
				t.Fatal("the audit log says it once")
			}
			// Somebody who may edit writes on: the text goes out under that name.
			l.store("Notes", liveParagraph("waiting words, and more"), l.editor)
			l.run()
			if l.versions() != 2 || l.paused() != "" {
				t.Fatalf("the next change publishes: %d, %q", l.versions(), l.paused())
			}
		})
	}
}

func TestAStoreByAnOlderNodeWaitsForAWriter(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("a"), l.editor)
	l.exec("UPDATE collab_documents SET updated_at = now() + interval '1 second' WHERE page_id = $1", l.doc)
	l.run()
	if l.versions() != 1 || l.paused() != "stale_draft" {
		t.Fatalf("who wrote is unknown: %d, %q", l.versions(), l.paused())
	}
}

func TestAVersionMadeAnotherWayPausesAndARenameDoesNot(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("typed"), l.editor)
	l.run()
	l.editor.ok("PATCH", "/api/v1/pages/"+l.doc, map[string]any{"title": "Renamed"})
	l.store("Notes", liveParagraph("typed more"), l.editor)
	l.run()
	got := l.reader.ok("GET", "/api/v1/pages/"+l.doc, nil)
	if got["title"] != "Renamed" || !strings.Contains(mustJSON(t, got["document"]), "typed more") {
		t.Fatalf("a rename stays and the text goes out: %v %v", got["title"], got["document"])
	}

	head := int(got["current_version"].(float64))
	l.editor.publish(l.doc, "Renamed", head, liveParagraph("through the API"))
	l.store("Notes", liveParagraph("typed even more"), l.editor)
	l.run()
	_, doc := headOf(l.reader, l.doc)
	if !strings.Contains(doc, "through the API") || l.paused() != "changed" {
		t.Fatalf("what came another way is never replaced by itself: %s, %q", doc, l.paused())
	}
}

func TestPublishingTheSharedDraftAfterAutomaticVersionsIsNoConflict(t *testing.T) {
	l := newLiveTeam(t)
	for _, words := range []string{"one", "two"} {
		l.store("Notes", liveParagraph(words), l.editor)
		l.run()
	}
	body := map[string]any{"title": "Notes", "document": liveParagraph("three"), "base_version": 1}
	if got := l.editor.want(409, "POST", "/api/v1/pages/"+l.doc+"/publish", body); !strings.Contains(got, "version_conflict") {
		t.Fatalf("a script that builds on an old version is still told: %s", got)
	}
	body["shared_draft"] = true
	l.editor.ok("POST", "/api/v1/pages/"+l.doc+"/publish", body)

	// A new name is somebody's work too: it is never replaced by an editor that has not seen it.
	l.editor.ok("PATCH", "/api/v1/pages/"+l.doc, map[string]any{"title": "Renamed"})
	body["base_version"] = 3
	if got := l.editor.want(409, "POST", "/api/v1/pages/"+l.doc+"/publish", body); !strings.Contains(got, "version_conflict") {
		t.Fatalf("a publish over a rename: %s", got)
	}
}

func TestTwoNodesMakeOneVersion(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("once"), l.editor)
	l.exec("UPDATE live_documents SET due_at = now() - interval '1 second' WHERE page_id = $1", l.doc)
	var nodes sync.WaitGroup
	for range 6 {
		nodes.Go(func() {
			if err := l.e.app.Pages().PublishLive(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	nodes.Wait()
	if l.versions() != 2 {
		t.Fatalf("one version, got %d", l.versions())
	}
}

// changedInFeed counts the feed entries that say the live document changed.
func (l liveTeam) changedInFeed(u *user) int {
	l.e.t.Helper()
	n := 0
	for _, raw := range u.ok("GET", "/api/v1/feed?tab=recent", nil)["items"].([]any) {
		item := raw.(map[string]any)
		if item["page_id"] == l.doc && item["kind"] == "changed" {
			n++
		}
	}
	return n
}

func TestWatchersHearOnceAnHourAndTheFeedShowsTheDigest(t *testing.T) {
	l := newLiveTeam(t)
	l.reader.ok("PUT", "/api/v1/pages/"+l.doc+"/watch", map[string]any{"watching": true})
	deliver(t, l.e)
	l.exec("DELETE FROM notifications")
	writer := l.second()
	l.store("Notes", liveParagraph("one"), writer)
	l.run()
	l.store("Notes", liveParagraph("two"), l.editor)
	l.run()
	if l.changedInFeed(l.reader) != 0 {
		t.Fatal("an automatic version is no feed entry")
	}
	if err := l.e.app.Pages().SendLiveDigests(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l.e.outboxCount("page.live_digest") != 0 {
		t.Fatal("not before the hour is over")
	}
	l.digest()
	l.digest()
	if l.e.outboxCount("page.live_digest") != 1 {
		t.Fatalf("one digest for the hour: %d", l.e.outboxCount("page.live_digest"))
	}
	got := l.reader.notifications()
	if len(got) != 1 || len(got[0]["actors"].([]any)) != 2 {
		t.Fatalf("one notice that names both: %v", got)
	}
	if got := l.changedInFeed(l.reader); got != 1 {
		t.Fatalf("the feed shows the digest once, got %d", got)
	}
}

func TestTurningAPageIntoALiveDocumentAndBack(t *testing.T) {
	c := newCollabTeam(t)
	l := liveTeam{collabTeam: c, doc: c.page}
	l.store("Shared", liveParagraph("unpublished words"), c.editor)
	body := map[string]any{"kind": "live"}
	if got := c.editor.want(409, "POST", "/api/v1/pages/"+c.page+"/kind", body); !strings.Contains(got, "publish_needed") {
		t.Fatalf("unpublished text is not published unasked: %s", got)
	}
	_, doc := headOf(c.reader, c.page)
	if strings.Contains(doc, "unpublished words") || c.reader.ok("GET", "/api/v1/pages/"+c.page, nil)["live"] != false {
		t.Fatalf("a refused conversion changes nothing: %s", doc)
	}
	body["publish_draft"] = true
	c.reader.want(403, "POST", "/api/v1/pages/"+c.page+"/kind", body)
	got := c.editor.ok("POST", "/api/v1/pages/"+c.page+"/kind", body)
	if got["live"] != true || got["current_version"].(float64) != 2 {
		t.Fatalf("converted and published once: %v", got)
	}
	if _, doc := headOf(c.reader, c.page); !strings.Contains(doc, "unpublished words") {
		t.Fatalf("readers have it: %s", doc)
	}
	l.store("Shared", liveParagraph("live words"), c.editor)
	l.run()
	back := c.editor.ok("POST", "/api/v1/pages/"+c.page+"/kind", map[string]any{"kind": "page"})
	if back["live"] != false || l.versions() != 3 {
		t.Fatalf("back to a page with its history: %v, %d versions", back["live"], l.versions())
	}
	l.store("Shared", liveParagraph("not yet published"), c.editor)
	l.run()
	if l.versions() != 3 {
		t.Fatal("a page is published by hand")
	}
	c.editor.ok("POST", "/api/v1/pages/"+c.page+"/publish",
		map[string]any{"title": "Shared", "document": liveParagraph("by hand"), "base_version": 3, "shared_draft": true})
}

func TestThinningKeepsOneAutomaticVersionADayAndEveryPersonsVersion(t *testing.T) {
	l := newLiveTeam(t)
	for _, words := range []string{"a", "b", "c", "d", "e", "f"} {
		l.store("Notes", liveParagraph(words), l.editor)
		l.run()
	}
	// Versions 2 to 7 are automatic. Put 2 to 5 on one old day, and 6 and 7 on another.
	for number, at := range map[int]string{2: "08:00", 3: "09:00", 4: "10:00", 5: "11:00", 6: "08:00", 7: "09:00"} {
		day := 20
		if number > 5 {
			day = 19
		}
		l.exec("ALTER TABLE page_versions DISABLE TRIGGER page_versions_no_update")
		l.exec("UPDATE page_versions SET created_at = date_trunc('day', now() - make_interval(days => $3)) + $4::time WHERE page_id = $1 AND number = $2",
			l.doc, number, day, at)
		l.exec("ALTER TABLE page_versions ENABLE TRIGGER page_versions_no_update")
	}
	// Version 4 was published by a person.
	l.exec("ALTER TABLE page_versions DISABLE TRIGGER page_versions_no_update")
	l.exec("UPDATE page_versions SET automatic = false WHERE page_id = $1 AND number = 4", l.doc)
	l.exec("ALTER TABLE page_versions ENABLE TRIGGER page_versions_no_update")
	// Version 3 is what a comment names, and 7 is current.
	l.exec("INSERT INTO recent_pages (user_id, page_id, seen_version) VALUES ($1, $2, 3) ON CONFLICT (user_id, page_id) DO UPDATE SET seen_version = 3",
		l.reader.id, l.doc)
	if err := l.e.app.Pages().ThinLiveVersions(context.Background()); err != nil {
		t.Fatal(err)
	}
	var left []int
	if err := l.e.app.Pool().QueryRow(context.Background(), "SELECT array_agg(number ORDER BY number) FROM page_versions WHERE page_id = $1", l.doc).Scan(&left); err != nil {
		t.Fatal(err)
	}
	// 1 and 4 are a person's, 3 is pointed to, 5 is the last automatic one of its day, 7 of the other.
	want := []int{1, 3, 4, 5, 7}
	if mustJSON(t, left) != mustJSON(t, want) {
		t.Fatalf("left %v, want %v", left, want)
	}
	if l.e.auditActions("page.versions_thinned") != 1 {
		t.Fatal("one audit event for the document")
	}
}

func TestASpaceSaysWhetherItTakesLiveDocuments(t *testing.T) {
	c := newCollabTeam(t)
	offered := func(u *user, space string) any {
		return u.ok("GET", "/api/v1/spaces/"+space, nil)["can"].(map[string]any)["page.live"]
	}
	if offered(c.editor, c.space) != true {
		t.Fatal("offered where a page can be made")
	}
	if offered(c.reader, c.space) != nil {
		t.Fatal("nothing for a reader")
	}
	flow := c.editor.ok("POST", "/api/v1/spaces/"+c.space+"/workflows", map[string]any{"name": "Review", "definition": reviewFlow()})["id"].(string)
	c.editor.ok("PUT", "/api/v1/spaces/"+c.space+"/workflow", map[string]any{"workflow_id": flow, "kinds": []string{"page"}})
	if offered(c.editor, c.space) != false {
		t.Fatal("never in a controlled space")
	}

	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, _ := owner.space("ENG")
	if offered(owner, space) != false {
		t.Fatal("not without the service")
	}
}

func TestARestrictedLiveDocumentIsHiddenLikeARestrictedPage(t *testing.T) {
	l := newLiveTeam(t)
	l.reader.ok("PUT", "/api/v1/pages/"+l.doc+"/watch", nil)
	l.store("Notes", liveParagraph("zanzibar"), l.editor)
	l.run()
	found := func(u *user) bool {
		return strings.Contains(mustJSON(t, u.ok("GET", "/api/v1/search?q=zanzibar", nil)["results"]), l.doc)
	}
	if !found(l.reader) {
		t.Fatal("an automatic version is found by its words")
	}
	l.editor.ok("PUT", "/api/v1/pages/"+l.doc+"/restrictions", map[string]any{"kind": "view",
		"subjects": []any{map[string]any{"type": "user", "id": l.editor.id}}})
	l.digest()
	if found(l.reader) {
		t.Fatal("search shows a restricted live document")
	}
	l.reader.want(404, "GET", "/api/v1/pages/"+l.doc, nil)
	if feed := mustJSON(t, l.reader.ok("GET", "/api/v1/feed?tab=recent", nil)); strings.Contains(feed, l.doc) {
		t.Fatalf("the feed shows a restricted live document: %s", feed)
	}
	if got := l.reader.notifications(); len(got) != 0 {
		t.Fatalf("a watcher who may not see it hears of it: %v", got)
	}
}

// aged puts the automatic versions 2 to 4 on days a number of weeks ago.
func (l liveTeam) aged(weeks int) {
	l.e.t.Helper()
	for _, words := range []string{"a", "b", "c", "d"} {
		l.store("Notes", liveParagraph(words), l.editor)
		l.run()
	}
	l.exec("ALTER TABLE page_versions DISABLE TRIGGER page_versions_no_update")
	l.exec(`UPDATE page_versions SET created_at = date_trunc('week', now() - make_interval(weeks => $2)) + make_interval(days => number - 2, hours => 8)
		WHERE page_id = $1 AND number BETWEEN 2 AND 4`, l.doc, weeks)
	l.exec("ALTER TABLE page_versions ENABLE TRIGGER page_versions_no_update")
}

func (l liveTeam) thinned() int {
	l.e.t.Helper()
	if err := l.e.app.Pages().ThinLiveVersions(context.Background()); err != nil {
		l.e.t.Fatal(err)
	}
	return l.versions()
}

func TestThinningKeepsOneAWeekAfterNinetyDaysAndNothingOfAControlledPage(t *testing.T) {
	recent := newLiveTeam(t)
	recent.aged(3)
	if got := recent.thinned(); got != 5 {
		t.Fatalf("three days of one week are three versions within ninety days: %d", got)
	}
	old := newLiveTeam(t)
	old.aged(20)
	if got := old.thinned(); got != 3 {
		t.Fatalf("one of that week is left: %d", got)
	}
	governed := newLiveTeam(t)
	governed.aged(20)
	flow := governed.editor.ok("POST", "/api/v1/spaces/"+governed.space+"/workflows", map[string]any{"name": "Review", "definition": reviewFlow()})["id"].(string)
	governed.editor.ok("PUT", "/api/v1/pages/"+governed.doc+"/workflow", map[string]any{"workflow_id": flow})
	// Its first approval round would protect it by itself; document control alone has to as well.
	governed.exec("DELETE FROM workflow_rounds WHERE page_id = $1", governed.doc)
	if got := governed.thinned(); got != 5 {
		t.Fatalf("a controlled page keeps every version: %d", got)
	}
}

// govern puts the team's space under a workflow.
func (l liveTeam) govern() {
	l.e.t.Helper()
	flow := l.editor.ok("POST", "/api/v1/spaces/"+l.space+"/workflows", map[string]any{"name": "Review", "definition": reviewFlow()})["id"].(string)
	l.editor.ok("PUT", "/api/v1/spaces/"+l.space+"/workflow", map[string]any{"workflow_id": flow, "kinds": []string{"page"}})
}

func TestALiveDocumentThatComesUnderControlStopsPublishingByItself(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("waiting"), l.editor)
	l.govern()
	l.run()
	if l.versions() != 1 || l.paused() != "controlled" {
		t.Fatalf("versions %d, paused %q", l.versions(), l.paused())
	}
}

func TestALiveDocumentIsNeitherScheduledNorTurnedIntoAFolder(t *testing.T) {
	l := newLiveTeam(t)
	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	body := map[string]any{"at": at}
	if got := l.editor.want(409, "PUT", "/api/v1/pages/"+l.doc+"/schedule", body); !strings.Contains(got, "live_document") {
		t.Fatalf("a schedule: %s", got)
	}
	if got := l.editor.want(409, "POST", "/api/v1/pages/"+l.doc+"/kind", map[string]any{"kind": "folder"}); !strings.Contains(got, "live_document") {
		t.Fatalf("a folder: %s", got)
	}
}

func TestOnlyASessionPublishesOverAutomaticVersionsAsTheSharedDraft(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("typed"), l.editor)
	l.run()
	secret := l.editor.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"read", "write"}})["secret"].(string)
	body := map[string]any{"title": "Notes", "document": liveParagraph("script"), "base_version": 1, "shared_draft": true}
	if status, got := l.e.doToken(secret, "POST", "/api/v1/pages/"+l.doc+"/publish", body); status != 409 {
		t.Fatalf("a token that claims the shared draft: %d %s", status, got)
	}
}

func TestALiveDocumentIsNeverOnAPublicSite(t *testing.T) {
	s := siteSetup(t)
	page := s.owner.page(s.space, nil, "Running notes", "not for the world")
	s.choose(page)
	if _, err := s.app.Pool().Exec(context.Background(), "UPDATE pages SET live = true WHERE id = $1", page); err != nil {
		t.Fatal(err)
	}
	s.publish()
	if s.live("running-notes.html") != "" || strings.Contains(s.live("index.html"), "Running notes") {
		t.Fatal("a live document is on a public site")
	}
	if choices := mustJSON(t, s.owner.ok("GET", "/api/v1/sites/"+s.site+"/pages", nil)); strings.Contains(choices, page) {
		t.Fatalf("a live document is offered for a site: %s", choices)
	}
}

func TestAPageTurnedBackRefusesAStaleSharedDraft(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("typed"), l.editor)
	l.run()
	l.editor.ok("POST", "/api/v1/pages/"+l.doc+"/kind", map[string]any{"kind": "page"})
	body := map[string]any{"title": "Notes", "document": liveParagraph("stale"), "base_version": 1, "shared_draft": true}
	if got := l.editor.want(409, "POST", "/api/v1/pages/"+l.doc+"/publish", body); !strings.Contains(got, "version_conflict") {
		t.Fatalf("an ordinary page takes no stale shared draft: %s", got)
	}
}
