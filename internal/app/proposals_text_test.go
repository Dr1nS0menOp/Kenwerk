// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Spec 105, wave SG6, section 5.1: the working text of a page for a script, and withdrawing one's own
// proposal without a browser.

func textPath(page, query string) string { return proposalsPath(page) + "/text?" + query }

// wantText fails unless the text read in a way holds some words and lacks others.
func (p turns) wantText(u *user, query string, holds, lacks []string) map[string]any {
	p.e.t.Helper()
	got := u.ok("GET", textPath(p.page, query), nil)
	text := mustJSON(p.e.t, got["document"])
	for _, words := range holds {
		if !strings.Contains(text, words) {
			p.e.t.Fatalf("%s lacks %q: %s", query, words, text)
		}
	}
	for _, words := range lacks {
		if strings.Contains(text, words) {
			p.e.t.Fatalf("%s holds %q: %s", query, words, text)
		}
	}
	return got
}

func TestTheWorkingTextIsReadInThreeWays(t *testing.T) {
	i, service := typedTwo(t)
	shared := sharedTwo(t)
	for name, p := range map[string]turns{"typed together": i.turns, "shared by turns": shared} {
		marked := p.wantText(p.bruno, "as=marked&level=2", []string{"Start.", "word01", "proposedInsertion"}, nil)
		if marked["as"] != "marked" || marked["base_version"] != float64(1) || marked["title"] != "Page" {
			t.Errorf("%s: %v", name, marked)
		}
		if at, err := time.Parse(time.RFC3339, marked["stored_at"].(string)); err != nil || time.Since(at) > time.Hour {
			t.Errorf("%s: stored at %v, %v", name, marked["stored_at"], err)
		}
		p.wantText(p.bruno, "as=proposed", []string{"Start.", "word01"}, []string{"proposedInsertion"})
		p.wantText(p.bruno, "as=current", []string{"Start."}, []string{"word01", "proposedInsertion"})
	}
	// Proposals from before the service, which it does not hold yet, are the text a decision changes.
	service.typed(i.page, para("Start. "), 1, i.bruno.id)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(5), i.anna.id))))
	i.wantText(i.bruno, "as=proposed", []string{"word05"}, nil)
}

func TestAPageWithoutAWorkingTextGivesItsNewestVersion(t *testing.T) {
	p := newTurns(t)
	p.share(p.bruno, map[string]any{"title": "Page", "document": para("Second."), "base_version": 1})
	got := p.wantText(p.anna, "as=current", []string{"Second."}, nil)
	if got["base_version"] != float64(2) {
		t.Fatalf("got %v", got)
	}
}

func TestTheWorkingTextIsOnlyForWhoMayEdit(t *testing.T) {
	p := sharedTwo(t)
	p.reader.want(http.StatusForbidden, "GET", textPath(p.page, "as=current"), nil)
	p.e.user("stranger@example.com", identity.PermUseProduct).want(http.StatusNotFound, "GET", textPath(p.page, "as=current"), nil)
	p.bruno.want(http.StatusBadRequest, "GET", textPath(p.page, ""), nil)
	// A program that does not know proposals would take their marks for plain words.
	status, out := p.bruno.do("GET", textPath(p.page, "as=marked"), nil)
	wantRefusal(t, status, out, http.StatusConflict, "reload_needed")
}

func TestAPersonWithdrawsTheirOwnProposalWithoutABrowser(t *testing.T) {
	for name, p := range map[string]turns{"shared by turns": sharedTwo(t), "typed together": func() turns { i, _ := typedTwo(t); return i.turns }()} {
		path := proposalsPath(p.page) + "/" + proposalID(1)
		p.bruno.want(http.StatusNotFound, "DELETE", path, nil)
		p.reader.want(http.StatusForbidden, "DELETE", path, nil)
		p.anna.want(http.StatusNotFound, "DELETE", proposalsPath(p.page)+"/"+proposalID(9), nil)
		p.wantState(proposalID(1), "open")
		if got := p.anna.ok("DELETE", path, nil); got["withdrawn"] != float64(1) {
			t.Errorf("%s: %v", name, got)
		}
		p.wantState(proposalID(1), "withdrawn")
		p.wantState(proposalID(2), "open")
		p.anna.want(http.StatusConflict, "DELETE", path, nil)
	}
}

func TestAnAssistantWithdrawsNothingItsPersonMade(t *testing.T) {
	p := sharedTwo(t)
	status, out := p.e.bearer("DELETE", proposalsPath(p.page)+"/"+proposalID(1), assistantToken(p.anna, []string{"content:read", "content:write"}, ""), "")
	wantRefusal(t, status, out, http.StatusForbidden, "not_an_assistants_proposal")
	p.wantState(proposalID(1), "open")
}

func TestDecidingCostsTheSameForOneProposalAndForMany(t *testing.T) {
	// The load budget of the plan of SG6, with the statements of the session, the rights and the transaction.
	const budget = 34
	statements := func(n int) int64 {
		p := newTurns(t)
		root := admin(p.e)
		lowest := int64(math.MaxInt64)
		// Work in the background can add some, never take them away.
		for range 3 {
			p.page = p.owner.page(p.space, nil, "Page", "Start. ")
			p.e.sql("DELETE FROM page_proposals")
			marks, ids := make([]proposalMark, n), make([]string, n)
			for i := range marks {
				marks[i], ids[i] = added(proposalID(i+1), p.anna.id), proposalID(i+1)
			}
			p.share(p.anna, sharing(1, 0, proposing(marks...)))
			// A node reads the state of maintenance again after five seconds. Setting it starts them anew.
			root.ok("PUT", "/api/v1/admin/maintenance", map[string]any{"on": false, "message": ""})
			before := db.Queries(p.e.app.Pool())
			p.bruno.ok("POST", decisionsPath(p.page), asking(ids, nil, nil))
			lowest = min(lowest, db.Queries(p.e.app.Pool())-before)
		}
		return lowest
	}
	few, many := statements(1), statements(500)
	if few > budget || many > few {
		t.Fatalf("%d statements for one proposal and %d for 500, the budget is %d", few, many, budget)
	}
}
