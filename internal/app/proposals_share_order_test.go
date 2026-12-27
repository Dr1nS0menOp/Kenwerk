// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// A publish that shares proposals takes its locks in the order that a store of the editing service and
// a report of decisions take them: the shared draft, then every proposal in the order of their ids. The
// lock on the page does not keep those two waiting, so the order must: nodes can differ for a while in
// whether they have the editing service, when it is turned on or off.

// unlockedProposals lists the proposals that nobody holds a lock on, in the order of their ids.
func (e *env) unlockedProposals() []string {
	e.t.Helper()
	return e.unlockedRows("SELECT id::text FROM page_proposals ORDER BY id FOR UPDATE SKIP LOCKED")
}

// unlockedRows runs a query that skips locked rows, and lets go of the rows it found.
func (e *env) unlockedRows(query string) []string {
	e.t.Helper()
	ctx := context.Background()
	tx, err := e.app.Pool().Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, query)
	if err != nil {
		e.t.Fatal(err)
	}
	free, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		e.t.Fatal(err)
	}
	return free
}

// rejectsTheLast publishes, in the background, a text that keeps the shared proposals in kept and
// rejects the one with the highest id.
func (p turns) rejectsTheLast(kept map[string]any, last string) <-chan int {
	p.e.t.Helper()
	body := mustJSON(p.e.t, sharing(1, 1, kept, "proposal_decisions", deciding(nil, []string{last})))
	return inBackground(func() int { return p.e.statusOf(p.bruno, "POST", "/api/v1/pages/"+p.page+"/publish", body) })
}

func TestAPublishLocksTheProposalsItTouchesInTheOrderOfTheirIDs(t *testing.T) {
	p := newTurns(t)
	first, middle, last := added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id), added(proposalID(3), p.anna.id)
	p.share(p.anna, sharing(1, 0, proposing(first, middle, last)))
	tx, pid := p.e.holder()
	if _, err := tx.Exec(t.Context(), "SELECT 1 FROM page_proposals WHERE id = $1 FOR UPDATE", middle.id); err != nil {
		t.Fatal(err)
	}
	published := p.rejectsTheLast(proposing(first, middle), last.id)
	p.e.blockedBy(pid)
	if free := p.e.unlockedProposals(); !slices.Equal(free, []string{last.id}) {
		t.Fatalf("while it waits for the middle proposal, the publish leaves %v unlocked, want only the last", free)
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, published, "the publish", http.StatusOK)
	p.wantState(first.id, "open")
	p.wantState(last.id, "rejected")
}

func TestAPublishAndAReportOnNodesThatDifferBothEnd(t *testing.T) {
	i := newInstallation(t)
	first, last := added(proposalID(1), i.anna.id), added(proposalID(3), i.anna.id)
	i.share(i.anna, sharing(1, 0, proposing(first, last)))
	// The publish stops at its first audit event, with its decision on the last proposal written.
	tx, pid := i.e.holder()
	if _, err := tx.Exec(t.Context(), "LOCK TABLE audit_pending IN SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	published := i.rejectsTheLast(proposing(first), last.id)
	publisher := i.e.blockedBy(pid)
	owner, report := i.owner.at(i.with), mustJSON(t, reported([]string{first.id, last.id}, nil, nil))
	decided := inBackground(func() int { return i.with.statusOf(owner, "POST", decisionsPath(i.page), report) })
	i.e.waitsFor(publisher, "page_proposals")
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, published, "the publish", http.StatusOK)
	awaitStatus(t, decided, "the report", http.StatusOK)
	i.wantState(last.id, "rejected")
}

// A store takes the shared draft before the proposals. A publish that puts a text in the place of the
// one the service left removes that draft at its end, so it must hold the draft from its start.
func TestAPublishThatTakesOverTheSharedDraftAndAStoreBothEnd(t *testing.T) {
	i := newInstallation(t)
	first, last := added(proposalID(1), i.anna.id), added(proposalID(3), i.anna.id)
	i.mustStore(proposing(first, last), 1, i.anna.id)
	generation, _ := i.sharedText(i.bruno)
	// The publish stops at its first audit event, with the proposals locked and the draft still there.
	tx, pid := i.e.holder()
	if _, err := tx.Exec(t.Context(), "LOCK TABLE audit_pending IN SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	body := mustJSON(t, sharing(1, generation, proposing(first), "proposal_decisions", deciding(nil, []string{last.id})))
	published := inBackground(func() int { return i.e.statusOf(i.bruno, "POST", "/api/v1/pages/"+i.page+"/publish", body) })
	publisher := i.e.blockedBy(pid)
	stored := inBackground(func() int {
		status, _ := i.stored(proposing(first), 1, i.anna.id)
		return status
	})
	i.e.waitsFor(publisher, "")
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, published, "the publish", http.StatusOK)
	awaitStatus(t, stored, "the store", http.StatusNoContent)
	i.wantState(first.id, "open")
	i.wantState(last.id, "rejected")
}
