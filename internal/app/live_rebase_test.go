// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func refusesToTurnLive(t *testing.T, c collabTeam, pages map[string]string) {
	t.Helper()
	for name, page := range pages {
		if got := c.editor.want(http.StatusConflict, "POST", "/api/v1/pages/"+page+"/kind", map[string]any{"kind": "live"}); !strings.Contains(got, "not_a_page") {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestOnlyAPageIsALiveDocument(t *testing.T) {
	c := newCollabTeam(t, withDrawingService)
	create := func(body map[string]any) string {
		return c.editor.ok("POST", "/api/v1/pages", body)["id"].(string)
	}
	board := create(whiteboardBody(c.space))
	entry := map[string]any{"space_id": c.space, "title": "Entry", "kind": "link", "link": "https://www.example.com/"}
	link := create(entry)
	entry["display"] = "card"
	card := create(entry)
	refusesToTurnLive(t, c, map[string]string{"a whiteboard": board, "a link entry": link, "a smart link": card})
	// Made live in one step, neither a drawing nor a card comes along.
	for name, extra := range map[string]map[string]any{"drawing": {"diagram": drawingOf("x")}, "card": {"display": "card"}} {
		body := map[string]any{"space_id": c.space, "title": "Both", "kind": "live"}
		for field, value := range extra {
			body[field] = value
		}
		if status, got := c.editor.do("POST", "/api/v1/pages", body); status != http.StatusBadRequest {
			t.Errorf("a live document with a %s: %d %s", name, status, got)
		}
	}
	live := create(map[string]any{"space_id": c.space, "title": "Notes", "kind": "live"})
	for _, body := range []map[string]any{{"kind": "whiteboard"}, {"kind": "link"}, {"kind": "link", "display": "card"}} {
		status, got := c.editor.do("POST", "/api/v1/pages/"+live+"/kind", body)
		if status != http.StatusBadRequest && status != http.StatusConflict {
			t.Errorf("a live document turned into %v: %d %s", body, status, got)
		}
	}
	if got := c.editor.ok("GET", "/api/v1/pages/"+live, nil); got["kind"] != "page" || got["live"] != true {
		t.Fatalf("the live document changed: %v", got)
	}
}

func TestMCPMakesNoLiveWhiteboardOrSmartLink(t *testing.T) {
	c := newCollabTeam(t, withDrawingService)
	scopes := []string{"read", "write"}
	secret := c.editor.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "assistant", "scopes": scopes})["secret"].(string)
	client := c.e.mcpClient(secret, scopes)
	for name, extra := range map[string]string{"diagram": drawingOf("x"), "link": "https://www.example.com/"} {
		if got, failed := client.call("create_page", map[string]any{"space_id": c.space, "title": "Both", "kind": "live", name: extra}); !failed {
			t.Errorf("a live document with a %s: %s", name, got)
		}
	}
	if n := c.e.count("SELECT count(*) FROM pages WHERE title = 'Both'"); n != 0 {
		t.Fatalf("%d pages were made", n)
	}
}

func TestAnAutomaticVersionLeavesEveryProposalAsItIs(t *testing.T) {
	l := newLiveTeam(t)
	writer := l.second()
	l.store("Notes", suggestion(writer.id, " proposed words"), writer)
	// A text shared while the editing service was away.
	l.exec(`INSERT INTO page_proposal_texts (page_id, generation, base_version, title, document)
		SELECT page_id, 1, 1, title, document FROM collab_documents WHERE page_id = $1`, l.doc)
	state := func() string {
		var out string
		if err := l.e.app.Pool().QueryRow(context.Background(), `SELECT
				(SELECT string_agg(concat_ws(':', id, decision, decided_by, closed_by::text), ',' ORDER BY id) FROM page_proposals WHERE page_id = $1)
				|| (SELECT concat_ws(':', generation, base_version, document::text) FROM page_proposal_texts WHERE page_id = $1)
				|| (SELECT document::text FROM collab_documents WHERE page_id = $1)`, l.doc).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	l.store("Notes", suggestion(writer.id, " proposed words"), writer)
	before := state()
	l.exec("DELETE FROM notifications")
	l.run()
	l.digest()
	if after := state(); after != before {
		t.Fatalf("an automatic version touched the proposals:\n%s\n%s", before, after)
	}
	if _, doc := headOf(l.reader, l.doc); strings.Contains(doc, "proposed") {
		t.Fatalf("a proposed text was published: %s", doc)
	}
	for _, n := range writer.notifications() {
		if strings.Contains(n["type"].(string), "proposal") || strings.Contains(n["type"].(string), "suggest") {
			t.Fatalf("the author is told of a proposal: %v", n)
		}
	}
}

func TestATrashedLiveDocumentPublishesNothingAndPublishesAgainOnceRestored(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("waiting"), l.editor)
	l.editor.ok("DELETE", "/api/v1/pages/"+l.doc, nil)
	l.run()
	l.digest()
	if l.versions() != 1 {
		t.Fatalf("a page in the trash got a version: %d", l.versions())
	}
	if l.e.auditActions("page.live_paused") != 0 {
		t.Fatal("a page in the trash is not paused, it waits for nothing")
	}
	item := l.editor.ok("GET", "/api/v1/spaces/"+l.space+"/trash", nil)["items"].([]any)[0].(map[string]any)["id"].(string)
	l.editor.ok("POST", "/api/v1/trash/"+item+"/restore", nil)
	// What waited stays in the shared draft and goes out with the next words.
	l.store("Notes", liveParagraph("waiting, and more"), l.editor)
	l.run()
	if l.versions() != 2 {
		t.Fatalf("a restored live document is not published any more: %d", l.versions())
	}
}
