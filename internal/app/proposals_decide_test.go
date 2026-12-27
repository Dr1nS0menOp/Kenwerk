// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Spec 105, wave SG3: the list of a page's proposals, and the record of what a browser decided in
// the editor. Only someone who may edit the page reaches either; the decider is always the caller;
// the store and the report may come in either order.

// proposalMark is one proposal on one word of a paragraph.
type proposalMark struct {
	id, by, mark string
}

func added(id, by string) proposalMark {
	return proposalMark{id: id, by: by, mark: "proposedInsertion"}
}
func removed(id, by string) proposalMark {
	return proposalMark{id: id, by: by, mark: "proposedDeletion"}
}

// proposing is a page of one paragraph with one proposed word for each mark.
func proposing(marks ...proposalMark) map[string]any {
	content := []any{map[string]any{"type": "text", "text": "Start. "}}
	for _, m := range marks {
		content = append(content, map[string]any{"type": "text", "text": "word" + m.id[len(m.id)-2:] + " ",
			"marks": []any{map[string]any{"type": m.mark, "attrs": map[string]any{"id": m.id, "by": m.by}}}})
	}
	return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": content}}}
}

func proposalsPath(page string) string { return "/api/v1/pages/" + page + "/proposals" }

func decisionsPath(page string) string { return proposalsPath(page) + "/decisions" }

// reported is the body of a browser that applied decisions in its editor.
func reported(accept, reject, withdraw []string) map[string]any {
	return map[string]any{"accept": accept, "reject": reject, "withdraw": withdraw, "applied": true}
}

// decide reports decisions as the browser of u does, and gives the counts it answered.
func (c collabTeam) decide(u *user, accept, reject, withdraw []string) map[string]any {
	c.e.t.Helper()
	return u.ok("POST", decisionsPath(c.page), reported(accept, reject, withdraw))
}

// decisionOf is the decision, its decider and the state of a proposal, "-" for none.
func (c collabTeam) decisionOf(id string) (decision, decider, state string) {
	c.e.t.Helper()
	err := c.e.app.Pool().QueryRow(c.e.t.Context(), `SELECT COALESCE(decision, '-'), COALESCE(decided_by::text, '-'), state
		FROM page_proposals WHERE id = $1`, id).Scan(&decision, &decider, &state)
	if err != nil {
		c.e.t.Fatalf("no row for %s: %v", id, err)
	}
	return decision, decider, state
}

// wantProposal fails unless a proposal holds this decision, decider and state, "-" for none.
func (c collabTeam) wantProposal(id, decision, decider, state string) {
	c.e.t.Helper()
	if d, by, s := c.decisionOf(id); d != decision || by != decider || s != state {
		c.e.t.Fatalf("%s: %s by %s, %s; want %s by %s, %s", id, d, by, s, decision, decider, state)
	}
}

// wantCounted fails unless the answer to a report counts n of a kind.
func wantCounted(t *testing.T, got map[string]any, kind string, n int) {
	t.Helper()
	if got[kind] != float64(n) {
		t.Fatalf("%s: %v, want %d", kind, got, n)
	}
}

// wantRows fails unless a query counts n.
func (e *env) wantRows(n int, query string, args ...any) {
	e.t.Helper()
	if got := e.count(query, args...); got != n {
		e.t.Fatalf("%d, want %d: %s", got, n, query)
	}
}

func TestOnlySomeoneWhoMayEditListsOrDecidesProposals(t *testing.T) {
	c := newCollabTeam(t)
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	stranger := c.e.user("stranger@example.com", identity.PermUseProduct)
	body := reported([]string{proposalID(1)}, nil, nil)
	c.reader.want(http.StatusForbidden, "GET", proposalsPath(c.page), nil)
	c.reader.want(http.StatusForbidden, "POST", decisionsPath(c.page), body)
	// Who may decide is asked before anything else is answered.
	c.reader.want(http.StatusForbidden, "POST", decisionsPath(c.page), map[string]any{"accept": []string{proposalID(1)}})
	stranger.want(http.StatusNotFound, "GET", proposalsPath(c.page), nil)
	stranger.want(http.StatusNotFound, "POST", decisionsPath(c.page), body)
	c.wantProposal(proposalID(1), "-", "-", "open")
	if n := c.e.auditActions("proposal.accepted"); n != 0 {
		t.Fatalf("%d events for refused reports", n)
	}
	wantCounted(t, c.editor.ok("GET", proposalsPath(c.page), nil), "total", 1)
}

func TestOnlyABrowserReportsDecisionsItApplied(t *testing.T) {
	c := newCollabTeam(t)
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	secret := c.editor.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"read", "write"}})["secret"].(string)
	one := `{"accept":["` + proposalID(1) + `"]`
	for _, body := range []string{one + `,"applied":true}`, one + `,"applied":false}`} {
		status, out := c.e.bearer("POST", decisionsPath(c.page), secret, body)
		wantRefusal(t, status, out, http.StatusBadRequest, "applied_from_a_browser_only")
	}
	// Without the word the server applies them itself, for which this service cannot be used.
	status, out := c.e.bearer("POST", decisionsPath(c.page), secret, one+"}")
	wantRefusal(t, status, out, http.StatusServiceUnavailable, "editing_service_unreachable")
	if status, out := c.e.bearer("GET", proposalsPath(c.page), secret, ""); status != http.StatusOK {
		t.Fatalf("a token with content:read cannot list: %d %s", status, out)
	}
	for _, body := range []map[string]any{{"accept": []string{proposalID(1)}}, {"accept": []string{proposalID(1)}, "applied": false}} {
		status, out := c.editor.do("POST", decisionsPath(c.page), body)
		wantRefusal(t, status, out, http.StatusServiceUnavailable, "editing_service_unreachable")
	}
	c.wantProposal(proposalID(1), "-", "-", "open")
}

func TestAReportOfDecisionsIsChecked(t *testing.T) {
	c := newCollabTeam(t)
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	tooMany := make([]string, 501)
	for i := range tooMany {
		tooMany[i] = proposalID(1000 + i)
	}
	for name, body := range map[string]map[string]any{
		"all in place of a list": {"accept": "all", "applied": true},
		"an id in two lists":     reported([]string{proposalID(1)}, []string{proposalID(1)}, nil),
		"more than 500 ids":      reported(tooMany, nil, nil),
		"a decider named":        {"accept": []string{proposalID(1)}, "applied": true, "decided_by": c.reader.id},
	} {
		if status, out := c.editor.do("POST", decisionsPath(c.page), body); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, status, out)
		}
	}
	c.wantProposal(proposalID(1), "-", "-", "open")
}

func TestTheRoutesOfProposalsAreOffWhileThePartIsOff(t *testing.T) {
	c := newCollabTeam(t)
	setSuggestMode(admin(c.e), false)
	status, out := c.editor.do("GET", proposalsPath(c.page), nil)
	wantRefusal(t, status, out, http.StatusNotFound, "experimental_off")
	status, out = c.editor.do("POST", decisionsPath(c.page), reported([]string{proposalID(1)}, nil, nil))
	wantRefusal(t, status, out, http.StatusNotFound, "experimental_off")
}

func TestAReportBeforeTheStoreThatSeesTheProposalLeaveMakesItAccepted(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id)), w.id)
	// An id the index does not know is skipped.
	got := c.decide(c.editor, []string{proposalID(1), proposalID(99)}, nil, nil)
	wantCounted(t, got, "accepted", 1)
	wantCounted(t, got, "rejected", 0)
	c.wantProposal(proposalID(1), "accepted", c.editor.id, "open")
	// A store whose snapshot predates the decision lands just after it: the decision stays, also when
	// the person who decided had just typed.
	c.mustStore(proposing(added(proposalID(1), w.id)), w.id, c.editor.id)
	c.wantProposal(proposalID(1), "accepted", c.editor.id, "open")
	c.mustStore(para("Start. word01"), c.editor.id)
	c.wantProposal(proposalID(1), "accepted", c.editor.id, "accepted")
	c.e.wantRows(1, "SELECT count(*) FROM audit_entries WHERE action = 'proposal.accepted' AND actor_id = $1", c.editor.id)
	details := c.e.auditDetails("proposal.accepted")[0]
	if details["count"] != float64(1) || details["own"] != float64(0) || details["applied_by"] != "editor" {
		t.Fatalf("details %v", details)
	}
	if c.e.auditActions("proposal.closed") != 0 {
		t.Fatal("a decided proposal was recorded as closed")
	}
	c.e.wantRows(1, "SELECT count(*) FROM outbox_events WHERE type = 'proposal.decided'")
	c.e.wantRows(1, "SELECT count(*) FROM outbox_events WHERE type = 'proposal.made'")
	// Every consumer takes both events.
	c.e.settle()
	c.e.wantRows(0, "SELECT count(*) FROM outbox_events WHERE published_at IS NULL")
	c.e.wantRows(0, "SELECT count(*) FROM event_failures")
}

func TestAReportAfterTheStoreClosedAProposalUpgradesItOnlyForItsCloserAndSoon(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	other := c.writer("other@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id), added(proposalID(2), w.id), added(proposalID(3), w.id)), w.id)
	c.mustStore(para("Start."), c.editor.id)
	for _, id := range []string{proposalID(1), proposalID(2), proposalID(3)} {
		c.wantProposal(id, "-", "-", "closed")
	}
	// Someone who was not editing when it closed cannot turn it into a decision.
	wantCounted(t, c.decide(other, nil, []string{proposalID(1)}, nil), "rejected", 0)
	c.wantProposal(proposalID(1), "-", "-", "closed")
	// The closer's report long after it closed is skipped too.
	c.e.sql("UPDATE page_proposals SET decided_at = now() - interval '11 minutes' WHERE id = $1", proposalID(2))
	wantCounted(t, c.decide(c.editor, nil, []string{proposalID(2)}, nil), "rejected", 0)
	c.wantProposal(proposalID(2), "-", "-", "closed")
	wantCounted(t, c.decide(c.editor, nil, []string{proposalID(3)}, nil), "rejected", 1)
	c.wantProposal(proposalID(3), "rejected", c.editor.id, "rejected")
}

func TestADecisionStillInTheTextAfterFiveSecondsWasUndone(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	other := c.writer("other@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id)), w.id)
	c.decide(c.editor, []string{proposalID(1)}, nil, nil)
	c.e.sql("UPDATE page_proposals SET decided_at = now() - interval '1 minute' WHERE id = $1", proposalID(1))
	c.mustStore(proposing(added(proposalID(1), w.id)), c.editor.id)
	c.wantProposal(proposalID(1), "-", "-", "open")
	if undone := c.e.auditDetails("proposal.reopened"); len(undone) != 1 || undone[0]["decision_undone"] != true {
		t.Fatalf("the undo recorded as %v", undone)
	}
	// Someone else then removes the words: that closes it, and nobody is credited with a decision.
	c.mustStore(para("Start."), other.id)
	c.wantProposal(proposalID(1), "-", "-", "closed")
	c.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE id = $1 AND $2 = ANY(closed_by)", proposalID(1), other.id)
}

// The report can come well before the edit, when the connection of the person who decided is slow.
// What others type meanwhile says nothing of an Undo by that person (spec 105, section 4.5).
func TestEveryoneEditingWhenAProposalClosedMayReportOrUndoIt(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	people := []*user{}
	ids := []string{}
	for i := range 7 {
		u := c.writer(fmt.Sprintf("person%d@example.com", i))
		people, ids = append(people, u), append(ids, u.id)
	}
	c.mustStore(proposing(added(proposalID(1), w.id), added(proposalID(2), w.id)), w.id)
	c.mustStore(para("Start."), ids...)
	c.wantProposal(proposalID(1), "-", "-", "closed")
	first, last := people[0], people[len(people)-1]
	wantCounted(t, c.decide(last, nil, []string{proposalID(1)}, nil), "rejected", 1)
	c.wantProposal(proposalID(1), "rejected", last.id, "rejected")
	c.mustStore(proposing(added(proposalID(2), w.id)), first.id)
	c.wantProposal(proposalID(2), "-", "-", "open")
}

func TestADecisionStaysWhileOnlyOthersEdit(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	other := c.writer("other@example.com")
	both := proposing(added(proposalID(1), w.id), added(proposalID(2), w.id))
	c.mustStore(both, w.id)
	c.decide(c.editor, []string{proposalID(1), proposalID(2)}, nil, nil)
	c.e.sql("UPDATE page_proposals SET decided_at = now() - interval '1 minute' WHERE id = $1", proposalID(1))
	c.e.sql("UPDATE page_proposals SET decided_at = now() - interval '11 minutes' WHERE id = $1", proposalID(2))
	c.mustStore(both, other.id)
	c.wantProposal(proposalID(1), "accepted", c.editor.id, "open")
	// An edit that never came: the words are still open for everyone.
	c.wantProposal(proposalID(2), "-", "-", "open")
	c.mustStore(proposing(added(proposalID(2), w.id)), c.editor.id)
	c.wantProposal(proposalID(1), "accepted", c.editor.id, "accepted")
}

func TestOfTwoDecisionsOnOneProposalTheOneThatRemovesWordsCounts(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	other := c.writer("other@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id), added(proposalID(2), w.id), removed(proposalID(3), w.id)), w.id)
	// An addition accepted and then rejected: the words go.
	c.decide(c.editor, []string{proposalID(1)}, nil, nil)
	c.decide(other, nil, []string{proposalID(1)}, nil)
	// An addition rejected and then accepted: the rejection stays.
	c.decide(c.editor, nil, []string{proposalID(2)}, nil)
	c.decide(other, []string{proposalID(2)}, nil, nil)
	// A removal rejected and then accepted: the words go.
	c.decide(c.editor, nil, []string{proposalID(3)}, nil)
	c.decide(other, []string{proposalID(3)}, nil, nil)
	c.mustStore(para("Start."), c.editor.id, other.id)
	c.wantProposal(proposalID(1), "rejected", other.id, "rejected")
	c.wantProposal(proposalID(2), "rejected", c.editor.id, "rejected")
	c.wantProposal(proposalID(3), "accepted", other.id, "accepted")
	// The record holds every report that changed a row; the acceptance that lost changed none.
	if a, r := c.e.auditActions("proposal.accepted"), c.e.auditActions("proposal.rejected"); a != 2 || r != 3 {
		t.Fatalf("%d acceptances and %d rejections recorded", a, r)
	}
}

// A final decision is taken over by another decider only soon after it, when two people decided at
// once; later, a stray report cannot undo it, restart its retention or take its author off a
// version.
func TestAFinalDecisionIsReplacedOnlySoonAfterIt(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	other := c.writer("other@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id), added(proposalID(2), w.id)), w.id)
	c.decide(c.editor, []string{proposalID(1), proposalID(2)}, nil, nil)
	c.mustStore(para("Start. word01 word02"), c.editor.id)
	c.wantProposal(proposalID(1), "accepted", c.editor.id, "accepted")
	c.e.sql("UPDATE page_proposals SET decided_at = now() - interval '11 minutes' WHERE id = $1", proposalID(1))
	wantCounted(t, c.decide(other, nil, []string{proposalID(1)}, nil), "rejected", 0)
	c.wantProposal(proposalID(1), "accepted", c.editor.id, "accepted")
	if c.e.auditActions("proposal.rejected") != 0 {
		t.Fatal("a report that changed nothing was audited")
	}
	c.e.wantRows(1, "SELECT count(*) FROM outbox_events WHERE type = 'proposal.decided'")
	// Within the time two people can decide at once, the one that removes words still counts.
	wantCounted(t, c.decide(other, nil, []string{proposalID(2)}, nil), "rejected", 1)
	c.wantProposal(proposalID(2), "rejected", other.id, "rejected")
}

// The same person may change their mind: their later decision replaces their earlier one, also
// where it keeps words the earlier one removed (spec 105, section 4.5, "Undo").
func TestThePersonWhoDecidedMayChangeTheirMind(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	other := c.writer("other@example.com")
	c.mustStore(proposing(removed(proposalID(1), w.id), added(proposalID(2), w.id), added(proposalID(3), w.id)), w.id)
	// A removal accepted, taken back with Undo, then rejected: the words stay.
	c.decide(c.editor, []string{proposalID(1)}, nil, nil)
	wantCounted(t, c.decide(c.editor, nil, []string{proposalID(1)}, nil), "rejected", 1)
	c.wantProposal(proposalID(1), "rejected", c.editor.id, "open")
	// An addition rejected, then accepted by the same person.
	c.decide(c.editor, nil, []string{proposalID(2)}, nil)
	wantCounted(t, c.decide(c.editor, []string{proposalID(2)}, nil, nil), "accepted", 1)
	c.wantProposal(proposalID(2), "accepted", c.editor.id, "open")
	// Two different people: the earlier rejection of an addition still stays.
	c.decide(c.editor, nil, []string{proposalID(3)}, nil)
	wantCounted(t, c.decide(other, []string{proposalID(3)}, nil, nil), "accepted", 0)
	c.wantProposal(proposalID(3), "rejected", c.editor.id, "open")
	c.mustStore(para("Start. word01 word02"), c.editor.id)
	c.wantProposal(proposalID(1), "rejected", c.editor.id, "rejected")
	c.wantProposal(proposalID(2), "accepted", c.editor.id, "accepted")
}

// A report sent twice records once: only a row that changes counts, is audited and is told.
func TestAReportThatChangesNothingRecordsNothing(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id)), w.id)
	wantCounted(t, c.decide(c.editor, []string{proposalID(1)}, nil, nil), "accepted", 1)
	wantCounted(t, c.decide(c.editor, []string{proposalID(1)}, nil, nil), "accepted", 0)
	if n := c.e.auditActions("proposal.accepted"); n != 1 {
		t.Fatalf("%d audit events for one decision", n)
	}
	c.e.wantRows(1, "SELECT count(*) FROM outbox_events WHERE type = 'proposal.decided'")
}

// A page moved to another space reports its decisions there.
func TestADecisionAfterAMoveIsRecordedInTheNewSpace(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id)), w.id)
	target, _ := c.editor.space("DST")
	c.editor.ok("POST", "/api/v1/pages/"+c.page+"/move", map[string]any{"space_id": target})
	c.decide(c.editor, []string{proposalID(1)}, nil, nil)
	c.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE id = $1 AND space_id::text = $2", proposalID(1), target)
	c.e.wantRows(1, "SELECT count(*) FROM audit_entries WHERE action = 'proposal.accepted' AND space_id::text = $1", target)
	c.e.wantRows(1, "SELECT count(*) FROM outbox_events WHERE type = 'proposal.decided' AND payload->>'space_id' = $1", target)
}

func TestOnlyItsAuthorWithdrawsAProposal(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id), added(proposalID(2), w.id)), w.id)
	status, out := c.editor.do("POST", decisionsPath(c.page), reported([]string{proposalID(2)}, nil, []string{proposalID(1)}))
	wantRefusal(t, status, out, http.StatusForbidden, "forbidden")
	// Nothing of a refused report is recorded.
	c.wantProposal(proposalID(2), "-", "-", "open")
	wantCounted(t, c.decide(w, nil, nil, []string{proposalID(1)}), "withdrawn", 1)
	c.mustStore(proposing(added(proposalID(2), w.id)), w.id)
	c.wantProposal(proposalID(1), "rejected", w.id, "withdrawn")
	if c.e.auditActions("proposal.withdrawn") != 1 {
		t.Fatal("the withdrawal is not audited")
	}
}

func TestAcceptingOnesOwnProposalIsRecordedAsOnesOwn(t *testing.T) {
	c := newCollabTeam(t)
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	c.decide(c.editor, []string{proposalID(1)}, nil, nil)
	if details := c.e.auditDetails("proposal.accepted"); len(details) != 1 || details[0]["own"] != float64(1) {
		t.Fatalf("details %v", details)
	}
}

// The version names everyone whose accepted proposal is in it, also someone who typed it in an
// earlier cycle and not in this one (spec 105, section 2.8).
func TestAVersionNamesTheAuthorOfAnAcceptedProposal(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	open := c.writer("open@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id), added(proposalID(2), open.id)), w.id, open.id)
	publish := func(base int) {
		c.editor.ok("POST", "/api/v1/pages/"+c.page+"/publish", map[string]any{"title": "Shared", "base_version": base,
			"shared_draft": true, "document": para("Start.")})
	}
	publish(1)
	c.decide(c.editor, []string{proposalID(1)}, nil, nil)
	c.mustStore(proposing(added(proposalID(2), open.id)), c.editor.id)
	publish(2)
	named := func(person string) bool {
		return c.e.count("SELECT count(*) FROM page_version_authors WHERE page_id = $1 AND number = 3 AND user_id = $2", c.page, person) == 1
	}
	if !named(w.id) || !named(c.editor.id) {
		t.Fatal("the version does not name the author of the accepted proposal and the publisher")
	}
	if named(open.id) {
		t.Fatal("the author of an open proposal is named on the version")
	}
}

// A decision is final once the text without the proposal is stored. A version published just before
// that names the author then, and the next one does not name them again (spec 105, section 2.8).
func TestAVersionNamesTheAuthorOfAnAcceptanceOnceItIsFinal(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id)), w.id)
	publish := func(base int, words string) {
		c.editor.ok("POST", "/api/v1/pages/"+c.page+"/publish", map[string]any{"title": "Shared", "base_version": base,
			"shared_draft": true, "document": para(words)})
	}
	named := func(number int, person string) int {
		return c.e.count("SELECT count(*) FROM page_version_authors WHERE page_id = $1 AND number = $2 AND user_id = $3", c.page, number, person)
	}
	publish(1, "Start.")
	c.decide(c.editor, []string{proposalID(1)}, nil, nil)
	publish(2, "Start. word01")
	if named(3, w.id) != 0 {
		t.Fatal("the version names the author of a proposal that is still open")
	}
	c.mustStore(para("Start. word01"), c.editor.id)
	if named(3, w.id) != 1 || named(3, c.editor.id) != 1 {
		t.Fatal("the version does not name the author of the accepted proposal and the publisher")
	}
	publish(3, "Start. word01 more")
	if named(4, w.id) != 0 || named(4, c.editor.id) != 1 {
		t.Fatal("the next version names the author again, or not its publisher")
	}
}

// A store that makes an acceptance final can run beside the publish of the next version. The version
// waits for it, so the author is named whichever comes first (spec 105, section 2.8).
func TestAVersionNamesTheAuthorOfAnAcceptanceStoredBesideIt(t *testing.T) {
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id)), w.id)
	publish := func(base int, words string) int {
		status, _ := c.editor.do("POST", "/api/v1/pages/"+c.page+"/publish", map[string]any{"title": "Shared", "base_version": base,
			"shared_draft": true, "document": para(words)})
		return status
	}
	if status := publish(1, "Start."); status != http.StatusOK {
		t.Fatalf("publish: %d", status)
	}
	c.decide(c.editor, []string{proposalID(1)}, nil, nil)

	store, pid := c.e.holder()
	for _, write := range []string{"UPDATE collab_documents SET updated_at = now()", "UPDATE page_proposals SET state = 'accepted'"} {
		if _, err := store.Exec(t.Context(), write+" WHERE page_id = $1", c.page); err != nil {
			t.Fatal(err)
		}
	}
	published := inBackground(func() int { return publish(2, "Start. word01") })
	c.e.waitsFor(pid, "collab_documents")
	if err := store.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, published, "the publish", http.StatusOK)
	if c.e.count("SELECT count(*) FROM page_version_authors WHERE page_id = $1 AND number = 3 AND user_id = $2", c.page, w.id) != 1 {
		t.Fatal("the version does not name the author of the proposal accepted beside it")
	}
}

// listedTeam is a page with an open proposal of a writer, one of the editor's, and one of the
// writer's that the editor accepted.
func listedTeam(t *testing.T) (collabTeam, *user) {
	t.Helper()
	c := newCollabTeam(t)
	w := c.writer("writer@example.com")
	c.mustStore(proposing(added(proposalID(1), w.id), added(proposalID(2), c.editor.id), added(proposalID(3), w.id)), w.id, c.editor.id)
	c.decide(c.editor, []string{proposalID(3)}, nil, nil)
	return c, w
}

// listedIDs joins the ids of a list in its order.
func listedIDs(got map[string]any) string {
	out := []string{}
	for _, item := range got["proposals"].([]any) {
		out = append(out, item.(map[string]any)["id"].(string))
	}
	return strings.Join(out, ",")
}

func TestTheListOfProposalsNamesTheirPeople(t *testing.T) {
	c, w := listedTeam(t)
	all := c.editor.ok("GET", proposalsPath(c.page), nil)
	wantCounted(t, all, "total", 3)
	wantCounted(t, all, "open_limit", 500)
	if got := listedIDs(all); got != proposalID(1)+","+proposalID(2)+","+proposalID(3) {
		t.Fatalf("the order: %s", got)
	}
	first := all["proposals"].([]any)[0].(map[string]any)
	var name string
	if err := c.e.app.Pool().QueryRow(t.Context(), "SELECT display_name FROM users WHERE id = $1", w.id).Scan(&name); err != nil {
		t.Fatal(err)
	}
	author := map[string]any{"id": w.id, "display_name": name, "active": true}
	got := fmt.Sprint(first["author"], first["kind"], first["after"], first["comments"], first["decision"])
	if want := fmt.Sprint(author, "insert", "word01", 0, nil); got != want {
		t.Fatalf("an open proposal: %s, want %s", got, want)
	}
	wantDecidedBy(t, all["proposals"].([]any)[2].(map[string]any), c.editor.id)
}

// wantDecidedBy fails unless a listed proposal was accepted by the person, named, at a time.
func wantDecidedBy(t *testing.T, item map[string]any, decider string) {
	t.Helper()
	by, _ := item["decided_by"].(map[string]any)
	if item["decision"] != "accepted" || by == nil || by["id"] != decider || by["display_name"] == "" || item["decided_at"] == nil {
		t.Fatalf("a decided proposal: %v", item)
	}
}

func TestTheListOfProposalsFilters(t *testing.T) {
	c, w := listedTeam(t)
	for query, want := range map[string]string{
		"?state=open":                   proposalID(1) + "," + proposalID(2),
		"?state=decided":                proposalID(3),
		"?author_id=" + w.id:            proposalID(1) + "," + proposalID(3),
		"?limit=1&offset=1":             proposalID(2),
		"?state=open&author_id=" + w.id: proposalID(1),
	} {
		if got := c.editor.ok("GET", proposalsPath(c.page)+query, nil); listedIDs(got) != want {
			t.Errorf("%s: %s, want %s", query, listedIDs(got), want)
		}
	}
	one := c.editor.ok("GET", proposalsPath(c.page)+"?limit=1", nil)
	wantCounted(t, one, "total", 3)
	if listedIDs(one) != proposalID(1) {
		t.Fatalf("one page of one: %v", one)
	}
	c.editor.want(http.StatusBadRequest, "GET", proposalsPath(c.page)+"?state=waiting", nil)
	c.editor.want(http.StatusBadRequest, "GET", proposalsPath(c.page)+"?author_id=someone", nil)
}

// fileSeenBy says whether u finds a file in the list of a page, and how fetching it is answered.
func fileSeenBy(u *user, page, file string) (bool, int) {
	u.e.t.Helper()
	listed := strings.Contains(fmt.Sprint(u.ok("GET", "/api/v1/pages/"+page+"/attachments", nil)), file)
	status, _ := u.do("GET", "/api/v1/attachments/"+file+"/content", nil)
	return listed, status
}

// A file put into a proposal shows to someone who may only view the page no sooner than a file
// put into a private draft does (spec 105, section 10, "A file added in a proposal").
func TestAFileInAProposalShowsNoSoonerThanAFileInADraft(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	viewer := e.user("viewer@example.com", identity.PermUseProduct)
	space, _ := owner.space("DRF")
	owner.grant(space, "user", viewer.id, permissions.TemplateViewer)
	page := owner.page(space, nil, "Mine", "x")
	_, up := owner.upload(page, "draft.png", "draft picture")
	inDraft := uploadedID(t, up)
	owner.ok("PUT", "/api/v1/pages/"+page+"/draft", map[string]any{"title": "Mine", "base_version": 1, "level": 2,
		"document": map[string]any{"type": "doc", "content": []any{
			map[string]any{"type": "image", "attrs": map[string]any{"attachment_id": inDraft, "alt": "x"}}}}})
	draftListed, draftStatus := fileSeenBy(viewer, page, inDraft)

	c := newCollabTeam(t)
	_, up = c.editor.upload(c.page, "proposal.png", "proposed picture")
	inProposal := uploadedID(t, up)
	c.mustStore(map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Start."}}},
		map[string]any{"type": "image", "attrs": map[string]any{"attachment_id": inProposal, "alt": "x",
			"proposal": map[string]any{"change": "insert", "id": proposalID(1), "by": c.editor.id}}}}}, c.editor.id)
	if _, _, state := c.decisionOf(proposalID(1)); state != "open" {
		t.Fatalf("the picture is not a proposal: %s", state)
	}
	proposalListed, proposalStatus := fileSeenBy(c.reader, c.page, inProposal)
	if proposalListed && !draftListed || proposalStatus != draftStatus {
		t.Fatalf("a proposal shows its file sooner than a draft: listed %v and %d, against %v and %d",
			proposalListed, proposalStatus, draftListed, draftStatus)
	}
}
