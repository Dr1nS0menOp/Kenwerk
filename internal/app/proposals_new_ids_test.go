// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"testing"
	"time"
)

// The ids of new proposals come from the browser, so two texts on two pages can bring the same ones
// at the same moment. The first to write them keeps them, and the other text is refused as it is when
// the id was there before. The rows are written in the order of their ids, so neither waits in a circle.

// awaitWaiting waits until n connections to the database wait for a lock.
func (e *env) awaitWaiting(n int) {
	e.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if e.count("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0") >= n {
			return
		}
	}
	e.t.Fatalf("fewer than %d connections wait", n)
}

// bringTheSameIDs starts two requests that each bring new proposals 1 and 2, one text in the order of
// their ids and one the other way round, with proposal 8 or 9 between them. Both stop halfway, because
// a transaction of the test's own is making 8 and 9 on page, and go on when it gives up.
func (e *env) bringTheSameIDs(page string, first, second func() int) (one, two <-chan int) {
	e.t.Helper()
	tx, pid := e.holder()
	if _, err := tx.Exec(e.t.Context(), `INSERT INTO page_proposals (id, origin_instance_id, page_id, space_id, author_id, kind)
		SELECT n, n, p.id, p.space_id, p.created_by, 'insert' FROM pages p, unnest($2::uuid[]) AS n WHERE p.id = $1`,
		page, []string{proposalID(8), proposalID(9)}); err != nil {
		e.t.Fatal(err)
	}
	one = inBackground(first)
	e.blockedBy(pid)
	two = inBackground(second)
	e.awaitWaiting(2)
	if err := tx.Rollback(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
	return one, two
}

// newInTwoOrders are two texts that bring proposals 1 and 2, each by its own author.
func newInTwoOrders(one, two string) (first, second map[string]any) {
	return proposing(added(proposalID(1), one), added(proposalID(8), one), added(proposalID(2), one)),
		proposing(added(proposalID(2), two), added(proposalID(9), two), added(proposalID(1), two))
}

func TestOfTwoPublishesThatBringTheSameNewProposalsTheSecondIsRefused(t *testing.T) {
	p := newTurns(t)
	other := p.owner.page(p.space, nil, "Other", "Start. ")
	one, two := newInTwoOrders(p.anna.id, p.bruno.id)
	publish := func(u *user, page string, text map[string]any) func() int {
		body := mustJSON(t, sharing(1, 0, text))
		return func() int { return p.e.statusOf(u, "POST", "/api/v1/pages/"+page+"/publish", body) }
	}
	first, second := p.e.bringTheSameIDs(p.page, publish(p.anna, p.page, one), publish(p.bruno, other, two))
	awaitStatus(t, first, "the first publish", http.StatusOK)
	awaitStatus(t, second, "the second publish", http.StatusBadRequest)
	p.e.wantRows(3, "SELECT count(*) FROM page_proposals WHERE page_id = $1", p.page)
	p.e.wantRows(0, "SELECT count(*) FROM page_proposals WHERE page_id = $1", other)
}

func TestOfTwoStoresThatBringTheSameNewProposalsTheSecondIsRefused(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	other := c.editor.page(c.space, nil, "Other", "x")
	one, two := newInTwoOrders(c.editor.id, w.id)
	store := func(u *user, page string, text map[string]any) func() int {
		return func() int {
			status, _ := c.storeOn(page, text, u.id)
			return status
		}
	}
	first, second := c.e.bringTheSameIDs(c.page, store(c.editor, c.page, one), store(w, other, two))
	awaitStatus(t, first, "the first store", http.StatusNoContent)
	awaitStatus(t, second, "the second store", http.StatusUnprocessableEntity)
	c.e.wantRows(3, "SELECT count(*) FROM page_proposals WHERE page_id = $1", c.page)
	c.e.wantRows(0, "SELECT count(*) FROM page_proposals WHERE page_id = $1", other)
}

func TestTheAuditLogNamesNewProposalsInTheOrderOfTheText(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(3), p.anna.id), added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	want := mustJSON(t, []string{proposalID(3), proposalID(1), proposalID(2)})
	p.e.wantRows(1, "SELECT count(*) FROM audit_entries WHERE action = 'proposal.made' AND strpos(replace(payload::text, ' ', ''), $1) > 0", want)
}
