// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// scheduleFailedCount counts how often a person was told that their scheduled publish did not go
// out, for one reason (spec 106, D10).
func scheduleFailedCount(e *env, u *user, failure string) int {
	return e.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'schedule_failed'
		AND data->>'failure' = $2`, u.id, failure)
}

func headOf(u *user, page string) (int, string) {
	u.e.t.Helper()
	got := u.ok("GET", "/api/v1/pages/"+page, nil)
	return int(got["current_version"].(float64)), mustJSON(u.e.t, got["document"])
}

func runDue(e *env) {
	e.t.Helper()
	if err := e.app.Pages().PublishDue(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
	deliver(e.t, e)
}

// TestAScheduledPublishNeverReplacesAVersionMadeSince holds D7 of spec 106: a scheduled publish
// builds on the version its draft was made on, so a version that arrived in between stays, the
// draft stays, and the person is told why.
func TestAScheduledPublishNeverReplacesAVersionMadeSince(t *testing.T) {
	ways := map[string]func(owner *user, page string){
		"a rename": func(owner *user, page string) {
			owner.ok("PATCH", "/api/v1/pages/"+page, map[string]any{"title": "Renamed"})
		},
		"a restore from the history": func(owner *user, page string) {
			owner.ok("POST", "/api/v1/pages/"+page+"/versions/1/restore", nil)
		},
	}
	for name, arrive := range ways {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			owner, editor, _, space := e.team("ENG")
			page := owner.page(space, nil, "Plan", "first")
			owner.publish(page, "Plan", 1, para("second"))
			editor.saveDraft(page, "Plan", 2, "scheduled words")
			editor.ok("PUT", "/api/v1/pages/"+page+"/schedule", map[string]any{"at": "2099-01-01T00:00:00Z"})
			arrive(owner, page)
			before, _ := headOf(owner, page)
			e.makeDue(page)
			runDue(e)

			head, doc := headOf(owner, page)
			if head != before || strings.Contains(doc, "scheduled words") {
				t.Fatalf("the scheduled publish replaced version %d: now %d, %s", before, head, doc)
			}
			if e.count("SELECT count(*) FROM drafts WHERE page_id = $1 AND user_id = $2", page, editor.id) != 1 {
				t.Fatal("the draft that was not published must stay")
			}
			if e.count("SELECT count(*) FROM scheduled_publications WHERE page_id = $1", page) != 0 {
				t.Fatal("the schedule must end, or it fails again every minute")
			}
			if scheduleFailedCount(e, editor, "version_conflict") != 1 {
				t.Fatal("the person must be told that the page was changed in between")
			}
		})
	}
}

// TestAScheduleEndedBySomeoneElsesPublishIsTold holds D11: a publish ends a schedule, as spec 011
// says, and the person who scheduled hears of it instead of finding nothing at the due time.
func TestAScheduleEndedBySomeoneElsesPublishIsTold(t *testing.T) {
	e := newEnv(t)
	owner, editor, _, space := e.team("ENG")
	page := owner.page(space, nil, "Plan", "first")
	editor.saveDraft(page, "Plan", 1, "scheduled words")
	editor.ok("PUT", "/api/v1/pages/"+page+"/schedule", map[string]any{"at": "2099-01-01T00:00:00Z"})
	owner.publish(page, "Plan", 1, para("published first"))
	deliver(t, e)
	if e.count("SELECT count(*) FROM scheduled_publications WHERE page_id = $1", page) != 0 {
		t.Fatal("a publish must end the schedule")
	}
	if scheduleFailedCount(e, editor, "published") != 1 {
		t.Fatal("the person who scheduled must be told that someone published first")
	}
	if scheduleFailedCount(e, owner, "published") != 0 {
		t.Fatal("the person who published is told nothing")
	}

	// Their own publish ends their own schedule without a word.
	editor.ok("PUT", "/api/v1/pages/"+page+"/schedule", map[string]any{"at": "2099-01-01T00:00:00Z"})
	editor.publish(page, "Plan", 2, para("my own"))
	deliver(t, e)
	if scheduleFailedCount(e, editor, "published") != 1 {
		t.Fatal("a person is not told of their own publish")
	}
}

// storeShared stores a shared draft as the service does after people typed.
func (c collabTeam) storeShared(text string, base any, authors ...string) {
	c.e.t.Helper()
	if authors == nil {
		authors = []string{}
	}
	stored := map[string]any{"state": "AQID", "title": "Shared", "document": para(text), "authors": authors}
	if base != nil {
		stored["base"] = base
	}
	body, err := json.Marshal(stored)
	if err != nil {
		c.e.t.Fatal(err)
	}
	if status, out := c.service("PUT", "/collab/documents/"+c.page, string(body)); status != 204 {
		c.e.t.Fatalf("status %d: %s", status, out)
	}
}

func (c collabTeam) scheduleNow() {
	c.e.t.Helper()
	c.editor.ok("PUT", "/api/v1/pages/"+c.page+"/schedule", map[string]any{"at": time.Now().Add(time.Hour).Format(time.RFC3339)})
	c.e.makeDue(c.page)
	runDue(c.e)
}

// TestAScheduledPublishWithTheServicePublishesTheSharedDraft holds D8: editing together, the text
// of the due moment is the shared draft, never a private draft of the person, and the people who
// typed it are named (COL-092).
func TestAScheduledPublishWithTheServicePublishesTheSharedDraft(t *testing.T) {
	c := newCollabTeam(t)
	c.editor.saveDraft(c.page, "Shared", 1, "private words")
	c.storeShared("shared words", 1, c.reader.id)
	c.scheduleNow()
	head, doc := headOf(c.editor, c.page)
	if head != 2 || !strings.Contains(doc, "shared words") {
		t.Fatalf("the shared draft was not published: version %d, %s", head, doc)
	}
	authors := c.editor.ok("GET", "/api/v1/pages/"+c.page+"/version-authors", nil)["authors"].(map[string]any)
	if got, _ := authors["2"].([]any); len(got) != 2 {
		t.Fatalf("the scheduled version must name who typed it: %v", authors)
	}
}

// TestAScheduledSharedDraftBehindTheHeadIsNotPublished holds D7 and D8 together: the shared draft
// builds on the version it noted, so a version made since stays and the person is told.
func TestAScheduledSharedDraftBehindTheHeadIsNotPublished(t *testing.T) {
	c := newCollabTeam(t)
	c.storeShared("shared words", 1)
	c.editor.ok("PATCH", "/api/v1/pages/"+c.page, map[string]any{"title": "Renamed"})
	c.scheduleNow()
	if head, doc := headOf(c.editor, c.page); head != 2 || strings.Contains(doc, "shared words") {
		t.Fatalf("the rename was replaced: version %d, %s", head, doc)
	}
	if scheduleFailedCount(c.e, c.editor, "version_conflict") != 1 {
		t.Fatal("the person must be told")
	}
}

// TestAScheduledSharedDraftWhoseTextIsUnknownIsNotPublished holds D9: a shared draft that the API
// holds no text of, as one stored before this release, fails closed and never falls back to a
// private draft.
func TestAScheduledSharedDraftWhoseTextIsUnknownIsNotPublished(t *testing.T) {
	c := newCollabTeam(t)
	c.editor.saveDraft(c.page, "Shared", 1, "private words")
	c.e.sql("INSERT INTO collab_documents (page_id, state, title) VALUES ($1, '\\x010203', 'Shared')", c.page)
	c.scheduleNow()
	if head, _ := headOf(c.editor, c.page); head != 1 {
		t.Fatalf("something was published without the shared text: version %d", head)
	}
	if scheduleFailedCount(c.e, c.editor, "refused") != 1 {
		t.Fatal("the person must be told")
	}
}

// TestASharedDraftNotesOnlyAVersionNumber holds D4 on the server: a noted value that is not a
// whole number of zero or more is kept as 0, so a schedule of it never builds on a version.
func TestASharedDraftNotesOnlyAVersionNumber(t *testing.T) {
	c := newCollabTeam(t)
	for _, noted := range []any{-3, 1.5, "1", nil} {
		c.storeShared("shared words", 1)
		c.storeShared("shared words", noted)
		if got := c.e.count("SELECT base_version FROM collab_documents WHERE page_id = $1", c.page); got != 0 {
			t.Fatalf("%v was kept as %d", noted, got)
		}
	}
}

// TestOnlyAPublishOfTheSharedDraftNamesItsAuthors holds D12: a publish through the API, by a token
// or an assistant, is not the shared draft, so it names nobody who typed there and leaves their
// names for the publish that is.
func TestOnlyAPublishOfTheSharedDraftNamesItsAuthors(t *testing.T) {
	c := newCollabTeam(t)
	c.storeShared("shared words", nil, c.reader.id)
	path := "/api/v1/pages/" + c.page + "/publish"
	c.editor.ok("POST", path, map[string]any{"title": "Shared", "document": para("from a script"), "base_version": 1})
	if authors := c.editor.ok("GET", "/api/v1/pages/"+c.page+"/version-authors", nil)["authors"].(map[string]any); authors["2"] != nil {
		t.Fatalf("a publish through the API named the people of the shared draft: %v", authors)
	}

	ends := time.Now().Add(24 * time.Hour).Format(time.RFC3339)
	secret := c.editor.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "can_write": true, "expires_at": ends})["secret"].(string)
	body := `{"title":"Shared","document":{"type":"doc","content":[{"type":"paragraph"}]},"base_version":2,"shared_draft":true}`
	if resp, out := c.e.do(c.e.client(), "POST", path, body, "Authorization", "Bearer "+secret, "Content-Type", "application/json"); resp.StatusCode != 200 {
		t.Fatalf("the token's publish got %d: %s", resp.StatusCode, out)
	}

	authors := c.editor.ok("GET", "/api/v1/pages/"+c.page+"/version-authors", nil)["authors"].(map[string]any)
	if authors["2"] != nil || authors["3"] != nil {
		t.Fatalf("a publish that is not the shared draft named its authors: %v", authors)
	}
	if c.e.count("SELECT cardinality(authors) FROM collab_documents WHERE page_id = $1", c.page) != 1 {
		t.Fatal("the names of the people who typed must wait for the publish of the shared draft")
	}
	c.editor.ok("POST", path, map[string]any{"title": "Shared", "document": para("shared words"), "base_version": 3, "shared_draft": true})
	authors = c.editor.ok("GET", "/api/v1/pages/"+c.page+"/version-authors", nil)["authors"].(map[string]any)
	if got, _ := authors["4"].([]any); len(got) != 2 {
		t.Fatalf("the publish of the shared draft must name who typed: %v", authors)
	}
}
