// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"slices"
	"testing"
)

// A move to another space changes the proposals of its pages and the comments on them, and so do a
// store of the editing service and a report of decisions, which hold no lock on the page. All three
// take the proposals first, in the order of their ids, and then the comments.

// movesTo moves the page of the team to another space, in the background.
func (c collabTeam) movesTo(space string) <-chan int {
	c.e.t.Helper()
	body := mustJSON(c.e.t, map[string]any{"space_id": space})
	return inBackground(func() int { return c.e.statusOf(c.editor, "POST", "/api/v1/pages/"+c.page+"/move", body) })
}

func TestAMoveLocksTheProposalsOfAllItsPagesInTheOrderOfTheirIDs(t *testing.T) {
	c := newCollabTeam(t)
	first, middle, last := added(proposalID(1), c.editor.id), added(proposalID(2), c.editor.id), added(proposalID(3), c.editor.id)
	below := c.editor.page(c.space, c.page, "Below", "x")
	// The rows are written in another order than that of their ids, and the middle one is of another page.
	c.mustStore(proposing(last, first), c.editor.id)
	if status, out := c.storeOn(below, proposing(middle), c.editor.id); status != http.StatusNoContent {
		t.Fatalf("store: %d %s", status, out)
	}
	target, _ := c.editor.space("DST")
	tx, pid := c.e.holder()
	if _, err := tx.Exec(t.Context(), "SELECT 1 FROM page_proposals WHERE id = $1 FOR UPDATE", middle.id); err != nil {
		t.Fatal(err)
	}
	moved := c.movesTo(target)
	c.e.blockedBy(pid)
	if free := c.e.unlockedProposals(); !slices.Equal(free, []string{last.id}) {
		t.Fatalf("while it waits for the middle proposal, the move leaves %v unlocked, want only the last", free)
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, moved, "the move", http.StatusOK)
	c.e.wantRows(3, "SELECT count(*) FROM page_proposals WHERE space_id = $1", target)
}

// meetsAMove stops a move of the page after it wrote the comments, starts another request that ends
// the proposal, and lets both go on.
func (c collabTeam) meetsAMove(what string, request func() int, want int) {
	c.e.t.Helper()
	target, _ := c.editor.space("DST")
	tx, pid := c.e.holder()
	if _, err := tx.Exec(c.e.t.Context(), "LOCK TABLE access_requests IN SHARE MODE"); err != nil {
		c.e.t.Fatal(err)
	}
	moved := c.movesTo(target)
	mover := c.e.blockedBy(pid)
	done := inBackground(request)
	c.e.waitsFor(mover, "")
	if err := tx.Rollback(c.e.t.Context()); err != nil {
		c.e.t.Fatal(err)
	}
	awaitStatus(c.e.t, moved, "the move", http.StatusOK)
	awaitStatus(c.e.t, done, what, want)
	c.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE space_id = $1", target)
	c.e.wantRows(1, "SELECT count(*) FROM comments WHERE space_id = $1 AND status = 'resolved'", target)
}

func TestAMoveAndAReportOfDecisionsBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id)), w.id)
	c.editor.commentOn(c.page, proposalID(1), "Why?")
	// The proposal has left the text already, so the report ends it, and its thread with it.
	c.mustStore(para("Start."), c.editor.id)
	report := mustJSON(t, reported(nil, []string{proposalID(1)}, nil))
	c.meetsAMove("the report", func() int { return c.e.statusOf(c.editor, "POST", decisionsPath(c.page), report) }, http.StatusOK)
	if state := c.stateOf(proposalID(1)); state != "rejected" {
		t.Fatalf("the proposal is %s", state)
	}
}

func TestAMoveAndAStoreBothEnd(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id)), w.id)
	c.editor.commentOn(c.page, proposalID(1), "Why?")
	c.meetsAMove("the store", func() int {
		status, _ := c.storeOn(c.page, para("Start."), c.editor.id)
		return status
	}, http.StatusNoContent)
	if state := c.stateOf(proposalID(1)); state != "closed" {
		t.Fatalf("the proposal is %s", state)
	}
}
