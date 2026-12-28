// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Spec 105, wave SG6, section 4.9: the server applies decisions to the text people share where the
// editing service is not installed.

// asking is the body of a request that the server decides.
func asking(accept, reject, withdraw []string) map[string]any {
	return map[string]any{"accept": accept, "reject": reject, "withdraw": withdraw}
}

// sharedTwo is a page on which anna shared two proposals.
func sharedTwo(t *testing.T) turns {
	t.Helper()
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	return p
}

func TestTheServerDecidesInTheSharedText(t *testing.T) {
	p := sharedTwo(t)
	got := p.bruno.ok("POST", decisionsPath(p.page), asking([]string{proposalID(1)}, nil, nil))
	wantCounted(t, got, "accepted", 1)
	p.wantState(proposalID(1), "accepted")
	p.wantState(proposalID(2), "open")
	p.wantVersions(1)
	generation, text := p.sharedText(p.anna)
	if generation != 2 || !strings.Contains(text, "word01") || strings.Contains(text, proposalID(1)) || !strings.Contains(text, proposalID(2)) {
		t.Fatalf("generation %d, %s", generation, text)
	}
	details := p.e.auditDetails("proposal.accepted")[0]
	if details["applied_by"] != "server" || details["count"] != float64(1) || details["replaced_reports"] != nil {
		t.Fatalf("event: %v", details)
	}
	p.e.wantRows(1, "SELECT count(*) FROM outbox_events WHERE type = 'proposal.decided'")
}

func TestWhatTheServerAcceptedLastStaysInTheSharedText(t *testing.T) {
	p := sharedTwo(t)
	p.bruno.ok("POST", decisionsPath(p.page), asking([]string{proposalID(1)}, []string{proposalID(2)}, nil))
	generation, text := p.sharedText(p.anna)
	if generation != 2 || !strings.Contains(text, "word01") || strings.Contains(text, "word02") {
		t.Fatalf("generation %d, %s", generation, text)
	}
	// Whoever goes on from it publishes the accepted words, and the version names who wrote them.
	got := p.share(p.bruno, sharing(1, 2, para("Start. word01 ")))
	if got["current_version"] != float64(2) {
		t.Fatalf("answer: %v", got)
	}
	p.e.wantRows(1, "SELECT count(*) FROM page_version_authors WHERE page_id = $1 AND number = 2 AND user_id = $2", p.page, p.anna.id)
}

func TestWhatTheServerRejectedLastLeavesNoSharedText(t *testing.T) {
	p := sharedTwo(t)
	p.bruno.ok("POST", decisionsPath(p.page), asking(nil, []string{proposalID(1), proposalID(2)}, nil))
	if _, text := p.sharedText(p.anna); text != "null" {
		t.Fatalf("left over: %s", text)
	}
}

func TestAnOlderTextIsNotPublishedOverWhatTheServerAccepted(t *testing.T) {
	p := sharedTwo(t)
	p.bruno.ok("POST", decisionsPath(p.page), asking([]string{proposalID(1), proposalID(2)}, nil, nil))
	// The owner started before anything was shared, so nothing in this text points to a proposal.
	refused := p.refused(p.owner, sharing(1, 0, para("Start. Mine.")), "proposals_conflict")
	if got := refused.param("proposals", "unpublished"); got != "true" {
		t.Fatalf("unpublished: %s", got)
	}
	p.wantVersions(1)
	// Over it all the same, the version has none of those words, so it does not name who wrote them.
	p.share(p.owner, sharing(1, 0, para("Start. Mine."), "over_generation", 2))
	p.wantVersions(2)
	p.e.wantRows(0, "SELECT count(*) FROM page_version_authors WHERE page_id = $1 AND user_id = $2", p.page, p.anna.id)
}

func TestTheServerDecidesAllOrNothing(t *testing.T) {
	p := sharedTwo(t)
	p.bruno.ok("POST", decisionsPath(p.page), asking(nil, []string{proposalID(1)}, nil))
	for name, ids := range map[string][]string{
		"one that was decided":  {proposalID(2), proposalID(1)},
		"one that never was":    {proposalID(2), proposalID(99)},
		"only one that is gone": {proposalID(1)},
	} {
		status, out := p.bruno.do("POST", decisionsPath(p.page), asking(ids, nil, nil))
		if status != http.StatusConflict || !strings.Contains(out, "proposal_closed") {
			t.Errorf("%s: %d %s", name, status, out)
		}
	}
	p.wantState(proposalID(2), "open")
	if generation, _ := p.sharedText(p.anna); generation != 2 {
		t.Fatalf("generation %d", generation)
	}
	if n := p.e.auditActions("proposal.accepted"); n != 0 {
		t.Fatalf("%d events for refused requests", n)
	}
}

func TestADecisionByTheServerNeedsTheRightOfThatMoment(t *testing.T) {
	p := sharedTwo(t)
	body := asking([]string{proposalID(1)}, nil, nil)
	p.reader.want(http.StatusForbidden, "POST", decisionsPath(p.page), body)
	p.owner.grant(p.space, "user", p.bruno.id, permissions.TemplateViewer)
	p.bruno.want(http.StatusForbidden, "POST", decisionsPath(p.page), body)
	// Nobody withdraws what someone else proposed.
	p.owner.want(http.StatusForbidden, "POST", decisionsPath(p.page), asking(nil, nil, []string{proposalID(1)}))
	p.wantState(proposalID(1), "open")
	p.anna.ok("POST", decisionsPath(p.page), asking(nil, nil, []string{proposalID(1)}))
	p.wantState(proposalID(1), "withdrawn")
}

func TestARequestThatDecidesNothingIsRefused(t *testing.T) {
	p := sharedTwo(t)
	p.bruno.want(http.StatusBadRequest, "POST", decisionsPath(p.page), map[string]any{})
	p.bruno.want(http.StatusBadRequest, "POST", decisionsPath(p.page), asking([]string{}, nil, nil))
}

func TestOfTwoDecisionsAtOnceOneHolds(t *testing.T) {
	p := sharedTwo(t)
	statuses := make([]int, 8)
	var all sync.WaitGroup
	for i := range statuses {
		all.Add(1)
		go func() {
			defer all.Done()
			who, body := p.bruno, asking([]string{proposalID(1), proposalID(2)}, nil, nil)
			if i%2 == 1 {
				who, body = p.owner, asking(nil, []string{proposalID(2), proposalID(1)}, nil)
			}
			statuses[i], _ = who.do("POST", decisionsPath(p.page), body)
		}()
	}
	all.Wait()
	if countOf(statuses, http.StatusOK) != 1 || countOf(statuses, http.StatusConflict) != len(statuses)-1 {
		t.Fatalf("answers: %v", statuses)
	}
	p.e.wantRows(1, "SELECT count(DISTINCT state) FROM page_proposals WHERE page_id = $1", p.page)
}
