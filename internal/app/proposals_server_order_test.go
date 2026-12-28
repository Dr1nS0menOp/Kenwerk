// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kenwerk/kenwerk/internal/permissions"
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

// answerAtOnce is one answer to one of many requests at the same moment.
type answerAtOnce struct {
	what, out string
	status    int
}

// atOnce sends every request at the same moment and gives the answers.
func atOnce(requests map[string][]func() (int, string)) []answerAtOnce {
	var mu sync.Mutex
	var got []answerAtOnce
	var all sync.WaitGroup
	for what, list := range requests {
		for _, request := range list {
			all.Go(func() {
				status, out := request()
				mu.Lock()
				defer mu.Unlock()
				got = append(got, answerAtOnce{what: what, status: status, out: out})
			})
		}
	}
	all.Wait()
	return got
}

// besideDecisions are what people and the editing service do on a page of i that holds the proposals of
// marks, beside the decisions of the server: all that locks the page, its texts or its proposals.
func (i installation) besideDecisions(service *editingService, marks []proposalMark) map[string][]func() (int, string) {
	other, _ := i.owner.space("ELS")
	for _, u := range []*user{i.anna, i.bruno} {
		i.owner.grant(other, "user", u.id, permissions.TemplateEditor)
	}
	page := "/api/v1/pages/" + i.page
	send := func(u *user, method, path string, body any) func() (int, string) {
		return func() (int, string) { return u.do(method, path, body) }
	}
	store := func() (int, string) {
		body := heldState{Title: "Page", Base: 1, Document: []byte(mustJSON(i.e.t, proposing(marks...)))}.body()
		body["authors"] = []string{i.anna.id}
		status, out := service.call("PUT", i.page, "", body)
		return status, string(out)
	}
	requests := map[string][]func() (int, string){}
	for n := range marks {
		one, last := []string{marks[n].id}, []string{marks[len(marks)-1-n].id}
		space := []string{i.space, other}[n%2]
		for what, request := range map[string]func() (int, string){
			"a decision by the server": send(i.bruno, "POST", decisionsPath(i.page), asking(one, nil, nil)),
			"a report of an editor":    send(i.anna, "POST", decisionsPath(i.page), reported(nil, last, nil)),
			"a publish": send(i.owner, "POST", page+"/publish",
				map[string]any{"title": "Page", "document": para("Published."), "base_version": 1, "overwrite": true}),
			"a new title":             send(i.owner, "PATCH", page, map[string]any{"title": "Again"}),
			"a version put back":      send(i.owner, "POST", page+"/versions/1/restore", map[string]any{}),
			"a store of typing":       store,
			"a move to another space": send(i.owner, "POST", page+"/move", map[string]any{"space_id": space}),
		} {
			requests[what] = append(requests[what], request)
		}
	}
	requests[trashAndBack] = append(requests[trashAndBack], i.trashedAndBack)
	return requests
}

// trashAndBack is the one request beside the decisions that has to succeed: when the page did not go to
// the trash, bringing it back tests nothing.
const trashAndBack = "the trash and back"

// trashedAndBack moves the page to the trash and restores it.
func (i installation) trashedAndBack() (int, string) {
	status, out := i.owner.do("DELETE", "/api/v1/pages/"+i.page, nil)
	for tries := 0; strings.Contains(out, `"code":"page_moved"`) && tries < 20; tries++ {
		status, out = i.owner.do("DELETE", "/api/v1/pages/"+i.page, nil) // a move beside it asks to try again
	}
	if status >= http.StatusBadRequest {
		return status, out
	}
	var item string
	if err := i.e.app.Pool().QueryRow(i.e.t.Context(), "SELECT id::text FROM trash_items WHERE object_id = $1", i.page).Scan(&item); err != nil {
		return http.StatusInternalServerError, err.Error()
	}
	return i.owner.do("POST", "/api/v1/trash/"+item+"/restore", map[string]any{})
}

// failed says whether an answer beside the decisions is wrong at any moment.
func (a answerAtOnce) failed() bool {
	return a.status == http.StatusInternalServerError || strings.Contains(a.out, `"code":"internal`) ||
		a.what == trashAndBack && a.status >= http.StatusBadRequest
}

// Whatever else happens on the page at the same moment, each request gets an answer that fits, and
// none ends in an error of the server, which is what a deadlock would give. The service hands the answer
// to a store on as its own, so what the API said to it counts as well.
func TestDecisionsByTheServerRunBesideEverythingElseOnAPage(t *testing.T) {
	i, service := typedTwo(t)
	var marks []proposalMark
	for n := 1; n <= 8; n++ {
		marks = append(marks, added(proposalID(n), i.anna.id))
	}
	service.typed(i.page, proposing(marks...), 1, i.anna.id)
	got := atOnce(i.besideDecisions(service, marks))
	late := 0
	for _, out := range service.answers {
		got = append(got, answerAtOnce{what: "a store with a decision", out: out})
		late += strings.Count(out, "decision_too_late")
	}
	unreachable := 0
	for _, a := range got {
		if a.failed() {
			t.Errorf("%s: %d %s", a.what, a.status, a.out)
		}

		if a.status == http.StatusServiceUnavailable && !strings.Contains(a.out, `"code":"busy"`) {
			unreachable++
		}
	}
	// Only a computer that is too slow for the time a decision has explains such an answer.
	if unreachable > late {
		t.Errorf("%d answers say that the service gave none, and %d decisions came too late: %v", unreachable, late, service.answers)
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
