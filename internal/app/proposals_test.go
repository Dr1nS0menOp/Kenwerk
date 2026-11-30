// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Spec 105, wave SG2: the index of proposals follows the shared draft and binds each to a person
// the server saw editing; the format level keeps a browser that does not know proposals away from
// every text that holds one; publishing leaves them out.

func proposalID(n int) string { return fmt.Sprintf("01937a1e-0000-7000-8000-%012x", n) }

// proposedText is a page of one paragraph with one word proposed to be added, for each id.
func proposedText(by string, ids ...string) map[string]any {
	content := []any{map[string]any{"type": "text", "text": "Start. "}}
	for _, id := range ids {
		content = append(content, map[string]any{"type": "text", "text": "word" + id[len(id)-2:] + " ",
			"marks": []any{map[string]any{"type": "proposedInsertion", "attrs": map[string]any{"id": id, "by": by}}}})
	}
	return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": content}}}
}

// storeOn is the service storing the shared draft of a page after the people named typed.
func (c collabTeam) storeOn(page string, doc map[string]any, authors ...string) (int, string) {
	c.e.t.Helper()
	if authors == nil {
		authors = []string{}
	}
	body, err := json.Marshal(map[string]any{"state": "AQID", "title": "Shared", "document": doc, "authors": authors})
	if err != nil {
		c.e.t.Fatal(err)
	}
	return c.service("PUT", "/collab/documents/"+page, string(body))
}

func (c collabTeam) mustStore(doc map[string]any, authors ...string) {
	c.e.t.Helper()
	if status, out := c.storeOn(c.page, doc, authors...); status != http.StatusNoContent {
		c.e.t.Fatalf("status %d: %s", status, out)
	}
}

func (c collabTeam) refusedStore(doc map[string]any, authors ...string) {
	c.e.t.Helper()
	if status, out := c.storeOn(c.page, doc, authors...); status != http.StatusUnprocessableEntity {
		c.e.t.Fatalf("a store the index must refuse got %d: %s", status, out)
	}
}

func (c collabTeam) stateOf(id string) string {
	c.e.t.Helper()
	var state string
	if err := c.e.app.Pool().QueryRow(context.Background(), "SELECT state FROM page_proposals WHERE id = $1", id).Scan(&state); err != nil {
		c.e.t.Fatalf("no row for %s: %v", id, err)
	}
	return state
}

// writer is one more person who may edit the page of the team.
func (c collabTeam) writer(email string) *user {
	c.e.t.Helper()
	w := c.e.user(email, identity.PermUseProduct)
	c.editor.grant(c.space, "user", w.id, permissions.TemplateEditor)
	return w
}

// setSuggestMode turns suggest mode on or off as an administrator does, with every other part off.
func setSuggestMode(root *user, on bool) {
	root.e.t.Helper()
	parts := []string{}
	if on {
		parts = append(parts, "suggest_mode")
	}
	root.want(http.StatusNoContent, "PUT", "/api/v1/admin/experimental", map[string]any{"on": parts})
}

// A node of the previous release refuses a shared draft that holds a proposal, and would close every
// connection to it, so suggest mode waits until none runs (spec 105, section 4.8, AC-8).
func TestSuggestModeStaysOffWhileAnOlderReleaseRuns(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	setSuggestMode(root, false)
	e.sql(`INSERT INTO nodes (id, role, version, max_migration, last_seen_at) VALUES (gen_random_uuid(), 'all', 'older', 86, now())`)
	out := root.want(http.StatusConflict, "PUT", "/api/v1/admin/experimental", map[string]any{"on": []string{"suggest_mode"}})
	if !strings.Contains(out, "older_release_running") {
		t.Fatalf("refusal: %s", out)
	}
	e.sql(`UPDATE nodes SET last_seen_at = now() - interval '1 hour' WHERE version = 'older'`)
	setSuggestMode(root, true)
}

func TestAProposalBelongsToSomeoneTheServiceSawEditing(t *testing.T) {
	c := newCollabTeam(t)
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	if got := c.stateOf(proposalID(1)); got != "open" {
		t.Fatalf("state %s", got)
	}
	if n := c.e.count("SELECT count(*) FROM page_proposals WHERE author_id = $1 AND kind = 'insert' AND after = 'word01'", c.editor.id); n != 1 {
		t.Fatal("the index does not hold who made it and what it adds")
	}
	if n := c.e.count("SELECT count(*) FROM audit_entries WHERE action = 'proposal.made' AND actor_id = $1", c.editor.id); n != 1 {
		t.Fatalf("%d events for making it", n)
	}
	// Someone who was not editing, and someone who may not edit, cannot be named as an author.
	c.refusedStore(proposedText(c.editor.id, proposalID(1), proposalID(2)))
	c.refusedStore(proposedText(c.reader.id, proposalID(2)), c.reader.id)
	if c.e.count("SELECT count(*) FROM page_proposals WHERE id = $1", proposalID(2)) != 0 {
		t.Fatal("a refused store left a row")
	}
}

func TestTheAuthorOfAProposalNeverChanges(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	c.refusedStore(proposedText(w.id, proposalID(1)), w.id, c.editor.id)
	other := c.editor.page(c.space, nil, "Other", "y")
	if status, out := c.storeOn(other, proposedText(c.editor.id, proposalID(1)), c.editor.id); status != http.StatusUnprocessableEntity {
		t.Fatalf("the id of another page's proposal was taken: %d %s", status, out)
	}
}

func TestAProposalThatLeavesTheTextIsClosedAndComesBackOnlyWithItsCloserOrAuthor(t *testing.T) {
	c := newCollabTeam(t)
	closer := c.writer("closer@example.com")
	stranger := c.writer("stranger@example.com")
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	c.mustStore(para("Start."), closer.id)
	if got := c.stateOf(proposalID(1)); got != "closed" {
		t.Fatalf("a vanished proposal is %s", got)
	}
	if c.e.count("SELECT count(*) FROM page_proposals WHERE id = $1 AND $2 = ANY(closed_by)", proposalID(1), closer.id) != 1 {
		t.Fatal("the people who were editing are not named")
	}
	if c.e.count("SELECT count(*) FROM audit_entries WHERE action = 'proposal.closed'") != 1 {
		t.Fatal("closing it is not audited")
	}
	// An Undo a day later, in a tab that stood open, still works for the person who closed it.
	c.e.sql("UPDATE page_proposals SET decided_at = now() - interval '1 day' WHERE id = $1", proposalID(1))
	c.refusedStore(proposedText(c.editor.id, proposalID(1)), stranger.id)
	if got := c.stateOf(proposalID(1)); got != "closed" {
		t.Fatalf("a stranger brought it back: %s", got)
	}
	c.mustStore(proposedText(c.editor.id, proposalID(1)), closer.id)
	if got := c.stateOf(proposalID(1)); got != "open" {
		t.Fatalf("the closer's Undo left it %s", got)
	}
	if c.e.count("SELECT count(*) FROM audit_entries WHERE action = 'proposal.reopened'") != 1 {
		t.Fatal("bringing it back is not audited")
	}
}

func TestWhileThePartIsOffProposalsAreKeptAndNoNewOneIsTaken(t *testing.T) {
	c := newCollabTeam(t)
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	setSuggestMode(admin(c.e), false)
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	c.refusedStore(proposedText(c.editor.id, proposalID(1), proposalID(2)), c.editor.id)
	if got := c.stateOf(proposalID(1)); got != "open" {
		t.Fatalf("a kept proposal is %s", got)
	}
}

// connectAt opens the socket of a page as a browser that states the given format level, or none.
func (c collabTeam) connectAt(u *user, level string) (int, http.Header) {
	c.e.t.Helper()
	c.reached.Store(nil)
	path := "/collab?page=" + c.page
	if level != "" {
		path += "&level=" + level
	}
	resp, _ := c.e.do(u.c, "GET", path, "", "Origin", "http://localhost")
	got := c.reached.Load()
	if got == nil {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, *got
}

func TestABrowserThatDoesNotKnowProposalsGetsNoSocketWhileThePartIsOn(t *testing.T) {
	c := newCollabTeam(t)
	if status, reached := c.connectAt(c.editor, ""); status != http.StatusConflict || reached != nil {
		t.Fatalf("a socket without the level got %d, passed on: %v", status, reached != nil)
	}
	if status, reached := c.connectAt(c.editor, "1"); status != http.StatusConflict || reached != nil {
		t.Fatalf("a socket of level 1 got %d, passed on: %v", status, reached != nil)
	}
	if out := c.editor.want(http.StatusConflict, "GET", "/api/v1/pages/"+c.page+"/collab", nil); !strings.Contains(out, "reload_needed") {
		t.Fatalf("the editor of an older browser loads: %s", out)
	}
	if status, reached := c.connectAt(c.editor, "2"); status != 202 || reached == nil {
		t.Fatalf("a socket of level 2 got %d", status)
	}
}

func TestASocketOpenedBeforeThePartWasTurnedOnEndsThen(t *testing.T) {
	c := newCollabTeam(t)
	root := admin(c.e)
	setSuggestMode(root, false)
	_, reached := c.connectAt(c.editor, "")
	if reached == nil {
		t.Fatal("with the part off and no proposal, an older browser may still edit")
	}
	ticket := reached.Get(ticketHeader)
	c.e.settle()
	before := c.checked.Load()
	setSuggestMode(root, true)
	c.e.settle()
	if c.checked.Load() <= before {
		t.Fatal("the service was not told to check every socket again")
	}
	if got := c.ask(c.page, ticket); got["allowed"] != false {
		t.Fatalf("a socket of an older browser outlived turning the part on: %v", got)
	}
	if got := c.ask(c.page, c.ticketOf(c.editor)); got["allowed"] != true {
		t.Fatalf("a socket of level 2 was refused: %v", got)
	}
}

func TestAPageThatHoldsAProposalNeedsTheLevelAlsoWithThePartOff(t *testing.T) {
	c := newCollabTeam(t)
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	setSuggestMode(admin(c.e), false)
	if status, reached := c.connectAt(c.editor, ""); status != http.StatusConflict || reached != nil {
		t.Fatalf("an older browser got the socket of a page with a proposal: %d", status)
	}
	if out := c.editor.want(http.StatusConflict, "GET", "/api/v1/pages/"+c.page+"/collab", nil); !strings.Contains(out, "reload_needed") {
		t.Fatalf("got %s", out)
	}
	other := c.editor.page(c.space, nil, "Other", "y")
	if got := c.editor.ok("GET", "/api/v1/pages/"+other+"/collab", nil); got["enabled"] != true {
		t.Fatalf("a page without proposals refused an older browser: %v", got)
	}
}

func TestADraftThatHoldsAProposalIsKeptFromABrowserThatDoesNotKnowThem(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	other := e.user("other@example.com", identity.PermUseProduct)
	space, _ := owner.space("DRF")
	page := owner.page(space, nil, "Mine", "x")
	draft := func(doc map[string]any, level int) map[string]any {
		return map[string]any{"title": "Mine", "document": doc, "base_version": 1, "level": level}
	}
	// A browser that does not know proposals cannot bring one.
	owner.want(http.StatusConflict, "PUT", "/api/v1/pages/"+page+"/draft", draft(proposedText(owner.id, proposalID(1)), 0))
	owner.want(http.StatusBadRequest, "PUT", "/api/v1/pages/"+page+"/draft", draft(proposedText(other.id, proposalID(1)), 2))
	owner.ok("PUT", "/api/v1/pages/"+page+"/draft", draft(proposedText(owner.id, proposalID(1)), 2))
	if out := owner.want(http.StatusConflict, "GET", "/api/v1/pages/"+page+"/draft", nil); !strings.Contains(out, "reload_needed") {
		t.Fatalf("an older browser read a draft with a proposal: %s", out)
	}
	owner.want(http.StatusConflict, "PUT", "/api/v1/pages/"+page+"/draft", draft(para("x"), 0))
	if got := owner.ok("GET", "/api/v1/pages/"+page+"/draft?level=2", nil); !strings.Contains(fmt.Sprint(got["document"]), "proposedInsertion") {
		t.Fatalf("the proposal was not kept: %v", got)
	}
	// With the part off, the proposal stays and a new one is not taken.
	setSuggestMode(admin(e), false)
	owner.ok("PUT", "/api/v1/pages/"+page+"/draft", draft(proposedText(owner.id, proposalID(1)), 2))
	owner.want(http.StatusBadRequest, "PUT", "/api/v1/pages/"+page+"/draft", draft(proposedText(owner.id, proposalID(1), proposalID(2)), 2))
}

// Approvals look at versions, so a round asked about a draft freezes it as readers would get it,
// and an approver never sees a proposal (spec 105, section 2.8).
func TestAnApprovalRoundAsksAboutADraftWithoutItsProposals(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	approver := e.user("approver@example.com", identity.PermUseProduct)
	space, _ := owner.space("APR")
	owner.grant(space, "user", approver.id, permissions.TemplateViewer)
	page := owner.page(space, nil, "Mine", "x")
	owner.ok("PUT", "/api/v1/pages/"+page+"/draft", map[string]any{"title": "Mine", "base_version": 1, "level": 2,
		"document": proposedText(owner.id, proposalID(1))})
	owner.ok("POST", "/api/v1/pages/"+page+"/approvals", map[string]any{"user_ids": []string{approver.id}})
	if e.count("SELECT count(*) FROM approval_rounds WHERE page_id = $1", page) != 1 {
		t.Fatal("no round was asked")
	}
	if e.count("SELECT count(*) FROM approval_rounds WHERE page_id = $1 AND document::text LIKE '%proposed%'", page) != 0 {
		t.Fatal("an approver would see a proposal")
	}
}

// The words of a proposal reach no reader: the version is the text without them, and the page,
// its history and search hold none of them (spec 105, principle 1, AC-1).
func TestPublishingLeavesEveryProposalOutOfTheVersion(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, _ := owner.space("PUB")
	page := owner.page(space, nil, "Plan", "Start.")
	owner.publish(page, "Plan", 1, proposedText(owner.id, proposalID(1), proposalID(2)))
	head, doc := headOf(owner, page)
	if head != 2 || strings.Contains(doc, "proposed") || strings.Contains(doc, "word0") {
		t.Fatalf("version %d holds a proposal: %s", head, doc)
	}
	if n := e.count("SELECT count(*) FROM page_versions WHERE page_id = $1 AND document::text LIKE '%proposed%'", page); n != 0 {
		t.Fatal("a stored version holds a proposal")
	}
}

// A scheduled publish of a shared draft that holds proposals publishes the text without them, and
// still never over a version made since (spec 105, section 2.8; spec 106, D7).
func TestAScheduledPublishOfASharedDraftLeavesItsProposalsOut(t *testing.T) {
	c := newCollabTeam(t)
	doc := proposedText(c.editor.id, proposalID(1))
	body, err := json.Marshal(map[string]any{"state": "AQID", "title": "Shared", "document": doc, "base": 1, "authors": []string{c.editor.id}})
	if err != nil {
		t.Fatal(err)
	}
	if status, out := c.service("PUT", "/collab/documents/"+c.page, string(body)); status != http.StatusNoContent {
		t.Fatalf("status %d: %s", status, out)
	}
	c.scheduleNow()
	head, published := headOf(c.editor, c.page)
	if head != 2 || strings.Contains(published, "proposed") || strings.Contains(published, "word01") || !strings.Contains(published, "Start.") {
		t.Fatalf("version %d: %s", head, published)
	}
	if got := c.stateOf(proposalID(1)); got != "open" {
		t.Fatalf("publishing touched the proposal: %s", got)
	}
}
