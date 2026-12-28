// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Spec 105, wave SG6, section 4.9: decisions of the server beside everything else that happens on a
// page, the clock they end by, and a person who approves one.

func TestADecisionByTheServerLocksTheProposalsOfTheTextInTheOrderOfTheirIDs(t *testing.T) {
	p := newTurns(t)
	first, middle, last := added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id), added(proposalID(3), p.anna.id)
	p.share(p.anna, sharing(1, 0, proposing(first, middle, last)))
	tx, pid := p.e.holder()
	if _, err := tx.Exec(t.Context(), "SELECT 1 FROM page_proposals WHERE id = $1 FOR UPDATE", middle.id); err != nil {
		t.Fatal(err)
	}
	body := mustJSON(t, asking(nil, []string{last.id}, nil))
	decided := inBackground(func() int { return p.e.statusOf(p.bruno, "POST", decisionsPath(p.page), body) })
	p.e.blockedBy(pid)
	if free := p.e.unlockedProposals(); !slices.Equal(free, []string{last.id}) {
		t.Fatalf("while it waits for the middle proposal, the decision leaves %v unlocked, want only the last", free)
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, decided, "the decision", http.StatusOK)
	p.wantState(first.id, "open")
	p.wantState(last.id, "rejected")
}

// Whatever else happens on the page at the same moment, each request gets an answer that fits, and
// none ends in an error of the server, which is what a deadlock would give.
func TestDecisionsByTheServerRunBesideEverythingElseOnAPage(t *testing.T) {
	i, service := typedTwo(t)
	marks := []proposalMark{added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id), added(proposalID(3), i.anna.id), added(proposalID(4), i.anna.id)}
	service.typed(i.page, proposing(marks...), 1, i.anna.id)
	send := func(u *user, method, path string, body map[string]any) func() int {
		raw := mustJSON(t, body)
		return func() int { return i.with.statusOf(u, method, path, raw) }
	}
	store := func() int {
		body := heldState{Title: "Page", Base: 1, Document: []byte(mustJSON(t, proposing(marks...)))}.body()
		body["authors"] = []string{i.anna.id}
		status, _ := service.call("PUT", i.page, "", body)
		return status
	}
	kinds := map[string]func() int{
		"a decision by the server": send(i.bruno, "POST", decisionsPath(i.page), asking([]string{proposalID(1)}, []string{proposalID(3)}, nil)),
		"another decision":         send(i.owner, "POST", decisionsPath(i.page), asking([]string{proposalID(4)}, []string{proposalID(2)}, nil)),
		"a report of an editor":    send(i.anna, "POST", decisionsPath(i.page), reported([]string{proposalID(4), proposalID(1)}, nil, nil)),
		"a store of typing":        store,
		"a publish": send(i.owner, "POST", "/api/v1/pages/"+i.page+"/publish",
			map[string]any{"title": "Page", "document": para("Published."), "base_version": 1}),
	}
	var mu sync.Mutex
	got := map[string][]int{}
	var all sync.WaitGroup
	for name, request := range kinds {
		for range 6 {
			all.Go(func() {
				status := request()
				mu.Lock()
				defer mu.Unlock()
				got[name] = append(got[name], status)
			})
		}
	}
	all.Wait()
	wantNoServerErrors(t, got)
}

func wantNoServerErrors(t *testing.T, got map[string][]int) {
	t.Helper()
	for name, statuses := range got {
		for _, status := range statuses {
			if status < http.StatusOK || status == http.StatusInternalServerError {
				t.Errorf("%s: %v", name, statuses)
				break
			}
		}
	}
}

// A decision that waits for the editing service holds a place, and the store it waits for needs one.
func TestManyDecisionsAtOnceLeaveRoomForPeopleToSave(t *testing.T) {
	i, service := togetherOn(t, testutil.Database(t), smallPool(4))
	service.typed(i.page, proposing(added(proposalID(1), i.anna.id)), 1, i.anna.id)
	page := i.owner.page(i.space, nil, "Elsewhere", "x")
	decide, rename := mustJSON(t, asking([]string{proposalID(1)}, nil, nil)), mustJSON(t, map[string]any{"title": "Renamed"})
	decided, saved := make([]int, 10), make([]int, 6)
	var all sync.WaitGroup
	for n := range decided {
		all.Go(func() { decided[n] = i.with.statusOf(i.bruno, "POST", decisionsPath(i.page), decide) })
	}
	for n := range saved {
		all.Go(func() { saved[n] = i.with.statusOf(i.owner, "PATCH", "/api/v1/pages/"+page, rename) })
	}
	all.Wait()
	if countOf(decided, http.StatusOK) != 1 {
		t.Errorf("decisions: %v", decided)
	}
	if countOf(saved, http.StatusOK) != len(saved) {
		t.Errorf("people who saved: %v", saved)
	}
}

// The nodes and the database can each have a clock of their own. Only that of the database counts.
func TestADecisionEndsByTheClockOfTheDatabase(t *testing.T) {
	for name, off := range map[string]string{"an hour behind": "-1 hour", "an hour ahead": "1 hour"} {
		t.Run(name, func(t *testing.T) {
			tdb := testutil.Database(t)
			i, service := togetherOn(t, tdb, smallPool(8))
			service.typed(i.page, proposing(added(proposalID(1), i.anna.id)), 1, i.anna.id)
			for _, change := range []string{
				"CREATE SCHEMA other_clock",
				`CREATE FUNCTION other_clock.clock_timestamp() RETURNS timestamptz LANGUAGE sql VOLATILE
					AS $f$ SELECT pg_catalog.clock_timestamp() + interval '` + off + `' $f$`,
				`DO $do$ BEGIN EXECUTE format('ALTER DATABASE %I SET search_path = other_clock, pg_catalog, public', current_database()); END $do$`,
			} {
				if _, err := tdb.Pool.Exec(t.Context(), change); err != nil {
					t.Fatal(err)
				}
			}
			i.with.app.Pool().Reset()
			var ahead float64
			if err := i.with.app.Pool().QueryRow(t.Context(), "SELECT extract(epoch FROM clock_timestamp() - now())::float8").Scan(&ahead); err != nil {
				t.Fatal(err)
			}
			if math.Abs(ahead) < 3000 {
				t.Fatalf("the clock is only %v seconds off", ahead)
			}
			i.bruno.ok("POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
			i.wantState(proposalID(1), "accepted")
		})
	}
}

// People can decide one by one on what was shared before the service was there. The server then does
// not bring those back when it decides on the rest.
func TestTheServerLeavesOutWhatWasDecidedBeforeItFillsTheSharedDraft(t *testing.T) {
	i, service := newTogether(t)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id))))
	i.e.sql("UPDATE page_proposals SET state = 'rejected', decision = 'rejected', decided_by = $2, decided_at = now() WHERE id = $1", proposalID(1), i.bruno.id)
	i.bruno.ok("POST", decisionsPath(i.page), asking([]string{proposalID(2)}, nil, nil))
	held, _, _ := service.load(i.page)
	if text := string(held.Document); strings.Contains(text, "word01") || !strings.Contains(text, "word02") {
		t.Fatalf("draft: %s", text)
	}
}

func TestAPersonApprovesWhatTheirAssistantWantsToDecide(t *testing.T) {
	i, _ := typedTwo(t)
	assistant := assistantToken(i.bruno, []string{"content:read", "content:write"}, "")
	asked := i.with.ask(assistant, "POST", decisionsPath(i.page), `{"accept":["`+proposalID(1)+`"]}`)
	i.wantState(proposalID(1), "open")
	status, out := i.bruno.approve(asked.ID, map[string]any{})
	if status != http.StatusOK || !strings.Contains(out, `"result_status":200`) {
		t.Fatalf("approving: %d %s", status, out)
	}
	i.wantState(proposalID(1), "accepted")
	i.wantState(proposalID(2), "open")
	// The store of the service has no credential, and the audit log still names it and the approval.
	if n := i.e.audited(`action = 'proposal.accepted' AND actor_id = $1 AND payload LIKE '%"pending_action_id":"`+asked.ID+`"%'`, i.bruno.id); n != 1 {
		t.Fatalf("%d events name the approved action", n)
	}
	if _, out := i.with.bearer("GET", "/api/v1/pending-actions/"+asked.ID+"/result", assistant, ""); !strings.Contains(out, `accepted`) {
		t.Fatalf("the assistant does not hear the outcome: %s", out)
	}
}
