// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// Spec 106, D15: a publish of the shared draft builds on a version made from it, also when the
// browser that published never noted the number. Every publish here names version 1, the number a
// draft keeps when that note is lost.

// Writers of changes in the snapshots below, as Yjs numbers browsers.
const (
	aBrowser       = 7
	anotherBrowser = 8
)

// snapshotOf is what Yjs writes for a shared draft: how many changes each writer made, as pairs of
// a writer and a count, and nothing deleted.
func snapshotOf(made ...uint64) []byte {
	raw := binary.AppendUvarint([]byte{0}, uint64(len(made)/2))
	for _, n := range made {
		raw = binary.AppendUvarint(raw, n)
	}
	return raw
}

func (c collabTeam) publishShared(page, text string, base int, snapshot []byte, more ...string) (int, string) {
	c.e.t.Helper()
	body := map[string]any{"title": "Shared", "document": para(text), "base_version": base, "shared_draft": true, "snapshot": snapshot}
	for _, field := range more {
		body[field] = true
	}
	return c.editor.do("POST", "/api/v1/pages/"+page+"/publish", body)
}

func (c collabTeam) mustPublishShared(page, text string, base int, snapshot []byte, more ...string) {
	c.e.t.Helper()
	if status, got := c.publishShared(page, text, base, snapshot, more...); status != http.StatusOK {
		c.e.t.Fatalf("publishing %q from the shared draft: %d %s", text, status, got)
	}
}

func (c collabTeam) mustConflict(page, text string, base int, snapshot []byte) {
	c.e.t.Helper()
	before, _ := headOf(c.editor, page)
	if status, got := c.publishShared(page, text, base, snapshot); status != http.StatusConflict || !strings.Contains(got, "version_conflict") {
		c.e.t.Fatalf("publishing %q from the shared draft must ask first: %d %s", text, status, got)
	}
	if after, doc := headOf(c.editor, page); after != before || strings.Contains(doc, text) {
		c.e.t.Fatalf("a refused publish made version %d: %s", after, doc)
	}
}

// storeSnapshot stores a shared draft as the service does, with what it holds.
func (c collabTeam) storeSnapshot(page, title, text string, base int, snapshot []byte) (int, string) {
	c.e.t.Helper()
	body, err := json.Marshal(map[string]any{"state": "AQID", "title": title, "document": para(text), "base": base,
		"authors": []string{c.editor.id}, "snapshot": snapshot})
	if err != nil {
		c.e.t.Fatal(err)
	}
	return c.service("PUT", "/collab/documents/"+page, string(body))
}

func (c collabTeam) mustStoreSnapshot(page, title, text string, base int, snapshot []byte) {
	c.e.t.Helper()
	if status, got := c.storeSnapshot(page, title, text, base, snapshot); status != http.StatusNoContent {
		c.e.t.Fatalf("storing %q: %d %s", text, status, got)
	}
}

func TestAPublishBuildsOnAVersionMadeFromTheSameSharedDraft(t *testing.T) {
	c := newCollabTeam(t)
	c.mustPublishShared(c.page, "first", 1, snapshotOf(aBrowser, 5))
	c.mustPublishShared(c.page, "first, second", 1, snapshotOf(aBrowser, 9, anotherBrowser, 2))
	c.mustPublishShared(c.page, "first, second, third", 2, snapshotOf(aBrowser, 9, anotherBrowser, 3))
	if head, doc := headOf(c.editor, c.page); head != 4 || !strings.Contains(doc, "first, second, third") {
		t.Fatalf("the words typed after a publish are published: version %d, %s", head, doc)
	}
}

func TestTwoPublishesOfTheSameSharedDraftAtOnceAreNoConflict(t *testing.T) {
	c := newCollabTeam(t)
	var people sync.WaitGroup
	for range 4 {
		people.Go(func() {
			if status, got := c.publishShared(c.page, "same words", 1, snapshotOf(aBrowser, 5)); status != http.StatusOK {
				t.Errorf("a publish at the same time: %d %s", status, got)
			}
		})
	}
	people.Wait()
	if head, _ := headOf(c.editor, c.page); head != 5 {
		t.Fatalf("every publish makes its version, got %d", head)
	}
}

// otherWays make version 3 of the page of a team, none of them from its shared draft.
func otherWays() map[string]func(c collabTeam) {
	outside := func(more map[string]any) func(c collabTeam) {
		return func(c collabTeam) {
			body := map[string]any{"title": "Shared", "document": para("from elsewhere"), "base_version": 2}
			for field, value := range more {
				body[field] = value
			}
			c.editor.ok("POST", "/api/v1/pages/"+c.page+"/publish", body)
		}
	}
	return map[string]func(c collabTeam){
		"a private draft or a script": outside(nil),
		"someone who overwrites":      outside(map[string]any{"base_version": 1, "overwrite": true}),
		"a snapshot without the shared draft": outside(map[string]any{
			"snapshot": snapshotOf(aBrowser, 5)}),
		"a rename": func(c collabTeam) {
			c.editor.ok("PATCH", "/api/v1/pages/"+c.page, map[string]any{"title": "Renamed"})
		},
		"a restore": func(c collabTeam) {
			c.editor.ok("POST", "/api/v1/pages/"+c.page+"/versions/1/restore", nil)
		},
		"a token that claims the shared draft": func(c collabTeam) {
			secret := c.editor.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"read", "write"}})["secret"].(string)
			body := map[string]any{"title": "Shared", "document": para("from a token"), "base_version": 2, "shared_draft": true,
				"snapshot": snapshotOf(aBrowser, 5)}
			if status, got := c.e.doToken(secret, "POST", "/api/v1/pages/"+c.page+"/publish", body); status != http.StatusOK {
				c.e.t.Fatalf("the publish of the token: %d %s", status, got)
			}
		},
		// As a release, an import or a node of the previous release writes one.
		"a version this release knows nothing of": func(c collabTeam) {
			c.e.sql(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id)
				SELECT gen_random_uuid(), origin_instance_id, page_id, 3, title, document, schema_version, author_id
				FROM page_versions WHERE page_id = $1 AND number = 2`, c.page)
			c.e.sql("UPDATE pages SET current_version = 3 WHERE id = $1", c.page)
		},
	}
}

func TestAVersionMadeAnotherWayStillConflictsWithTheSharedDraft(t *testing.T) {
	for name, arrive := range otherWays() {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			c.mustPublishShared(c.page, "first", 1, snapshotOf(aBrowser, 5))
			arrive(c)
			for _, noted := range []int{0, 1, 2, 99} {
				c.mustConflict(c.page, "typed since", noted, snapshotOf(aBrowser, 9))
			}
			// Whoever chose to publish anyway put the shared draft in its place, so it agrees again.
			c.mustPublishShared(c.page, "chosen", 1, snapshotOf(aBrowser, 9), "overwrite")
			c.mustPublishShared(c.page, "chosen, and more", 1, snapshotOf(aBrowser, 10))
		})
	}
}

// TestASharedDraftThatLacksWhatWasPublishedAsks holds the case of a browser that published while its
// words did not reach the others: only the version has them.
func TestASharedDraftThatLacksWhatWasPublishedAsks(t *testing.T) {
	c := newCollabTeam(t)
	c.mustPublishShared(c.page, "words nobody else has", 1, snapshotOf(aBrowser, 5, anotherBrowser, 3))
	for name, held := range map[string][]byte{
		"without those words":        snapshotOf(aBrowser, 9),
		"with some of those words":   snapshotOf(aBrowser, 9, anotherBrowser, 2),
		"filled anew since":          snapshotOf(99, 50),
		"that says nothing of it":    nil,
		"that says it holds nothing": {},
	} {
		t.Run(name, func(t *testing.T) { c.mustConflict(c.page, "other words", 1, held) })
	}
	c.mustPublishShared(c.page, "all words", 1, snapshotOf(aBrowser, 9, anotherBrowser, 3))
}

// TestOnlyTheSharedDraftBuildsOnWhatItHolds: a snapshot says something of the shared draft only, so
// another text that comes with one is asked about like any other.
func TestOnlyTheSharedDraftBuildsOnWhatItHolds(t *testing.T) {
	c := newCollabTeam(t)
	c.mustPublishShared(c.page, "first", 1, snapshotOf(aBrowser, 5))
	path := "/api/v1/pages/" + c.page + "/publish"
	body := map[string]any{"title": "Shared", "document": para("another text"), "base_version": 1, "snapshot": snapshotOf(aBrowser, 9)}
	if got := c.editor.want(http.StatusConflict, "POST", path, body); !strings.Contains(got, "version_conflict") {
		t.Fatalf("a text that is not the shared draft: %s", got)
	}
	secret := c.editor.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"read", "write"}})["secret"].(string)
	body["shared_draft"] = true
	if status, got := c.e.doToken(secret, "POST", path, body); status != http.StatusConflict {
		t.Fatalf("a token that claims the shared draft: %d %s", status, got)
	}
}

func TestASnapshotThatCannotBeReadIsRefused(t *testing.T) {
	c := newCollabTeam(t)
	if status, got := c.publishShared(c.page, "words", 1, []byte{1, 2, 3}); status != http.StatusBadRequest {
		t.Fatalf("a publish: %d %s", status, got)
	}
	if status, got := c.storeSnapshot(c.page, "Shared", "words", 1, []byte{1, 2, 3}); status != http.StatusUnprocessableEntity {
		t.Fatalf("a store: %d %s", status, got)
	}
}

func TestAScheduleAndTheEditorTakeTurnsOnOneSharedDraft(t *testing.T) {
	c := newCollabTeam(t)
	c.mustPublishShared(c.page, "by hand", 1, snapshotOf(aBrowser, 5))
	c.mustStoreSnapshot(c.page, "Shared", "scheduled", 1, snapshotOf(aBrowser, 7))
	c.scheduleNow()
	if head, doc := headOf(c.editor, c.page); head != 3 || !strings.Contains(doc, "scheduled") {
		t.Fatalf("a schedule after a publish whose number was lost: version %d, %s", head, doc)
	}
	// A browser that was away does not have what the schedule published.
	c.mustConflict(c.page, "from before", 1, snapshotOf(aBrowser, 6))
	c.mustPublishShared(c.page, "scheduled, and by hand", 1, snapshotOf(aBrowser, 9))
	c.mustStoreSnapshot(c.page, "Shared", "scheduled again", 1, snapshotOf(aBrowser, 12))
	c.scheduleNow()
	if head, doc := headOf(c.editor, c.page); head != 5 || !strings.Contains(doc, "scheduled again") {
		t.Fatalf("a second schedule of the same draft: version %d, %s", head, doc)
	}
}

func TestAScheduleAsksForASharedDraftThatLacksWhatWasPublished(t *testing.T) {
	for name, store := range map[string]func(c collabTeam){
		"stored before those words came": func(c collabTeam) {
			c.mustStoreSnapshot(c.page, "Shared", "scheduled", 1, snapshotOf(aBrowser, 4))
		},
		"stored since by the previous release": func(c collabTeam) {
			c.mustStoreSnapshot(c.page, "Shared", "scheduled", 1, snapshotOf(aBrowser, 9))
			c.e.sql("UPDATE collab_documents SET updated_at = updated_at + interval '1 second' WHERE page_id = $1", c.page)
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			c.mustPublishShared(c.page, "by hand", 1, snapshotOf(aBrowser, 5))
			store(c)
			c.scheduleNow()
			if head, doc := headOf(c.editor, c.page); head != 2 || strings.Contains(doc, "scheduled") {
				t.Fatalf("the schedule replaced words: version %d, %s", head, doc)
			}
			if scheduleFailedCount(c.e, c.editor, "version_conflict") != 1 {
				t.Fatal("the person must be told")
			}
		})
	}
}

func TestALiveDocumentGoesOnAfterAPublishByHandWhoseNumberWasLost(t *testing.T) {
	l := newLiveTeam(t)
	l.mustPublishShared(l.doc, "by hand", 1, snapshotOf(aBrowser, 5))
	l.mustStoreSnapshot(l.doc, "Shared", "typed on", 1, snapshotOf(aBrowser, 9))
	l.run()
	if _, doc := headOf(l.reader, l.doc); !strings.Contains(doc, "typed on") || l.paused() != "" {
		t.Fatalf("the live document stopped publishing itself: %q, %s", l.paused(), doc)
	}
	// Turned back into a page, its automatic versions are still those of the shared draft.
	l.editor.ok("POST", "/api/v1/pages/"+l.doc+"/kind", map[string]any{"kind": "page"})
	l.mustPublishShared(l.doc, "by hand again", 1, snapshotOf(aBrowser, 12))
}

func TestALiveDocumentPausesWhenItsDraftLacksWhatWasPublished(t *testing.T) {
	l := newLiveTeam(t)
	l.mustPublishShared(l.doc, "by hand", 1, snapshotOf(aBrowser, 5))
	l.mustStoreSnapshot(l.doc, "Shared", "typed on", 1, snapshotOf(aBrowser, 4))
	l.run()
	if _, doc := headOf(l.reader, l.doc); !strings.Contains(doc, "by hand") || l.paused() != "changed" {
		t.Fatalf("words only the version has were replaced: %q, %s", l.paused(), doc)
	}
}

// TestAnAutomaticVersionThatKeptANewNameStillAsks: the shared draft has the old name, so a publish
// of it would undo the rename.
func TestAnAutomaticVersionThatKeptANewNameStillAsks(t *testing.T) {
	l := newLiveTeam(t)
	l.mustStoreSnapshot(l.doc, "Notes", "one", 1, snapshotOf(aBrowser, 5))
	l.run()
	l.editor.ok("PATCH", "/api/v1/pages/"+l.doc, map[string]any{"title": "Renamed"})
	l.mustStoreSnapshot(l.doc, "Notes", "two", 1, snapshotOf(aBrowser, 9))
	l.run()
	if head, doc := headOf(l.reader, l.doc); head != 4 || !strings.Contains(doc, "two") {
		t.Fatalf("the automatic version: %d, %s", head, doc)
	}
	l.mustConflict(l.doc, "three", 1, snapshotOf(aBrowser, 12))
}

func TestTurningAPageLiveAfterAPublishWhoseNumberWasLost(t *testing.T) {
	c := newCollabTeam(t)
	c.mustPublishShared(c.page, "by hand", 1, snapshotOf(aBrowser, 5))
	turnLive := map[string]any{"kind": "live", "publish_draft": true}
	c.mustStoreSnapshot(c.page, "Shared", "lacks words", 1, snapshotOf(aBrowser, 4))
	if got := c.editor.want(http.StatusConflict, "POST", "/api/v1/pages/"+c.page+"/kind", turnLive); !strings.Contains(got, "newer_content_replaced") {
		t.Fatalf("a draft that lacks published words: %s", got)
	}
	c.mustStoreSnapshot(c.page, "Shared", "typed on", 1, snapshotOf(aBrowser, 9))
	c.editor.ok("POST", "/api/v1/pages/"+c.page+"/kind", turnLive)
	c.editor.ok("POST", "/api/v1/pages/"+c.page+"/kind", map[string]any{"kind": "page"})
	c.mustPublishShared(c.page, "typed on, by hand", 1, snapshotOf(aBrowser, 12))
}
