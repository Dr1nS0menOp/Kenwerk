// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/mail"
)

// Spec 105, wave SG4: threads on proposals, the notifications about proposals, and how long decided
// proposals are kept. All of it is about working text, so none of it is for a reader.

// about is the body of a new thread on a proposal.
func about(id, words string) map[string]any {
	return map[string]any{"body": commentBody(words), "anchor": map[string]any{"kind": "proposal", "proposal_id": id}}
}

func (u *user) commentOn(page, proposal, words string) string {
	u.e.t.Helper()
	return u.ok("POST", "/api/v1/pages/"+page+"/comments", about(proposal, words))["id"].(string)
}

func (u *user) replyTo(page, thread, words string) string {
	u.e.t.Helper()
	return u.ok("POST", "/api/v1/pages/"+page+"/comments", map[string]any{"body": commentBody(words), "parent_id": thread})["id"].(string)
}

// tellProposals runs the task that tells people of proposals, and hands out its events.
func (e *env) tellProposals() {
	e.t.Helper()
	if err := e.app.Proposals().Tell(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
	e.deliver()
}

func (e *env) wantHeard(kind string, want map[*user]int) {
	e.t.Helper()
	for u, n := range want {
		if got := notificationCount(e, u, kind); got != n {
			e.t.Errorf("%s heard %s %d times, want %d", u.email, kind, got, n)
		}
	}
}

// proposalsAged makes the proposals of an installation older, as if the time had passed.
func (e *env) proposalsAged(by string) {
	e.t.Helper()
	e.sql("UPDATE page_proposals SET created_at = created_at - $1::interval, decided_at = decided_at - $1::interval", by)
}

// line is the one notification of a kind that a person has, as the panel reads it.
func (u *user) line(kind string) map[string]any {
	u.e.t.Helper()
	list := u.ok("GET", "/api/v1/me/notifications?excerpts=true&type="+kind, nil)["notifications"].([]any)
	if len(list) != 1 {
		u.e.t.Fatalf("%s has %d lines of %s", u.email, len(list), kind)
	}
	return list[0].(map[string]any)
}

func TestAThreadOnAProposalIsNotShownToAReader(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	thread := p.bruno.commentOn(p.page, proposalID(1), "why this")
	p.anna.replyTo(p.page, thread, "because of that")
	wantHidden := func(when string) {
		t.Helper()
		comments := "/api/v1/pages/" + p.page + "/comments"
		if _, out := p.reader.do("GET", comments, nil); strings.Contains(out, "why this") || strings.Contains(out, "because") || strings.Contains(out, "word01") {
			t.Fatalf("%s a reader is shown the thread: %s", when, out)
		}
		p.reader.want(http.StatusNotFound, "POST", comments, map[string]any{"body": commentBody("me too"), "parent_id": thread})
		if _, out := p.bruno.do("GET", comments, nil); !strings.Contains(out, "why this") {
			t.Fatalf("%s an editor lost the thread: %s", when, out)
		}
	}
	wantHidden("before the decision")
	p.share(p.bruno, sharing(1, 1, para("Start. word01 "), "proposal_decisions", deciding([]string{proposalID(1)}, nil)))
	p.wantVersions(2)
	wantHidden("after the publish")
}

func TestOnlySomeoneWhoMayEditCommentsOnAProposal(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	comments := "/api/v1/pages/" + p.page + "/comments"
	p.reader.want(http.StatusForbidden, "POST", comments, about(proposalID(1), "me"))
	// A reader learns nothing of which proposals there are.
	p.reader.want(http.StatusForbidden, "POST", comments, about(proposalID(9), "me"))
	p.bruno.want(http.StatusNotFound, "POST", comments, about(proposalID(9), "me"))
	other := p.owner.page(p.space, nil, "Other", "x")
	p.bruno.want(http.StatusNotFound, "POST", "/api/v1/pages/"+other+"/comments", about(proposalID(1), "me"))
	p.e.wantRows(0, "SELECT count(*) FROM comments")
}

func TestAThreadStartsOnlyOnAnOpenProposal(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.share(p.bruno, sharing(1, 1, para("Start. "), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	out := p.bruno.want(http.StatusConflict, "POST", "/api/v1/pages/"+p.page+"/comments", about(proposalID(1), "late"))
	if !strings.Contains(out, "proposal_closed") {
		t.Fatalf("refusal: %s", out)
	}
}

func TestAThreadHoldsTheWordsTheServerKnows(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	body := about(proposalID(1), "look")
	anchor := body["anchor"].(map[string]any)
	anchor["after"], anchor["by"], anchor["exact"], anchor["outcome"] = "invented", p.reader.id, "invented", "accepted"
	p.bruno.ok("POST", "/api/v1/pages/"+p.page+"/comments", body)
	_, out := p.anna.do("GET", "/api/v1/pages/"+p.page+"/comments", nil)
	if strings.Contains(out, "invented") || !strings.Contains(out, "word01") || strings.Contains(out, p.reader.id) || strings.Contains(out, `"outcome"`) {
		t.Fatalf("thread: %s", out)
	}
}

func (e *env) wantThread(id, status, outcome string) {
	e.t.Helper()
	e.wantRows(1, "SELECT count(*) FROM comments WHERE id = $1 AND status = $2 AND COALESCE(anchor->>'outcome', '') = $3", id, status, outcome)
}

func TestTheEndOfAProposalResolvesItsThreads(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	taken := p.bruno.commentOn(p.page, proposalID(1), "one")
	stays := p.bruno.commentOn(p.page, proposalID(2), "two")
	p.share(p.owner, sharing(1, 1, proposing(added(proposalID(2), p.anna.id)), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	p.e.wantThread(taken, "resolved", "rejected")
	p.e.wantThread(stays, "open", "")
	p.e.wantRows(1, "SELECT count(*) FROM comments WHERE id = $1 AND resolved_by = $2", taken, p.owner.id)
	if n := p.e.auditActions("comment.resolved_with_proposal"); n != 1 {
		t.Fatalf("%d audit events", n)
	}
	p.share(p.owner, sharing(1, 0, proposing(added(proposalID(3), p.owner.id)), "over_generation", 2))
	p.e.wantThread(stays, "resolved", "dropped")
}

func TestAnUndoOpensTheThreadsThatTheDecisionResolved(t *testing.T) {
	c := newCollabTeam(t)
	doc := proposedText(c.editor.id, proposalID(1), proposalID(2))
	c.mustStore(doc, c.editor.id)
	bruno := c.writer("bruno@example.com")
	open := bruno.commentOn(c.page, proposalID(1), "open")
	settled := bruno.commentOn(c.page, proposalID(2), "settled")
	bruno.ok("POST", "/api/v1/comments/"+settled+"/resolve", nil)
	c.decide(bruno, []string{proposalID(1), proposalID(2)}, nil, nil)
	c.e.wantThread(open, "open", "") // the words are still in the text
	c.mustStore(para("Start. word01 word02 "), bruno.id)
	c.e.wantThread(open, "resolved", "accepted")
	c.mustStore(doc, bruno.id)
	c.e.wantThread(open, "open", "")
	c.e.wantThread(settled, "resolved", "")
}

func TestAProposalsListCountsItsComments(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	thread := p.bruno.commentOn(p.page, proposalID(1), "one")
	p.anna.replyTo(p.page, thread, "two")
	gone := p.anna.replyTo(p.page, thread, "three")
	p.anna.ok("DELETE", "/api/v1/comments/"+gone, nil)
	for _, item := range p.anna.ok("GET", proposalsPath(p.page), nil)["proposals"].([]any) {
		got := item.(map[string]any)
		want := map[string]float64{proposalID(1): 2, proposalID(2): 0}[got["id"].(string)]
		if got["comments"] != want {
			t.Errorf("%s has %v comments, want %v", got["id"], got["comments"], want)
		}
	}
}

func TestACommentOnAProposalReachesItsAuthorAndTheThread(t *testing.T) {
	p := newTurns(t)
	p.owner.ok("PUT", "/api/v1/pages/"+p.page+"/watch", nil)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	thread := p.bruno.commentOn(p.page, proposalID(1), "why")
	p.e.deliver()
	p.e.wantHeard("comment", map[*user]int{p.anna: 1, p.bruno: 0, p.owner: 0, p.reader: 0})
	p.anna.replyTo(p.page, thread, "because")
	p.e.deliver()
	p.e.wantHeard("reply", map[*user]int{p.anna: 0, p.bruno: 1, p.owner: 0, p.reader: 0})
}

func TestAPersonWhoLostTheRightToEditHearsNothingOfAProposal(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	thread := p.bruno.commentOn(p.page, proposalID(1), "why")
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/watch", nil)
	p.e.proposalsAged("6 minutes")
	p.e.tellProposals()
	p.e.wantHeard("proposals_made", map[*user]int{p.bruno: 1, p.anna: 0})
	line := p.bruno.line("proposals_made")
	if !strings.Contains(mustJSON(t, line), "word01") {
		t.Fatalf("no excerpt for an editor: %v", line)
	}
	p.owner.restrict(p.page, "edit", p.owner.id)
	for _, u := range []*user{p.anna, p.bruno} {
		if out := u.want(http.StatusOK, "GET", "/api/v1/me/notifications?excerpts=true", nil); strings.Contains(out, "word01") || strings.Contains(out, "proposals_made") {
			t.Fatalf("%s still hears of it: %s", u.email, out)
		}
	}
	rendered := p.e.digestOf(p.bruno, "proposals_made")
	if !rendered.Drop {
		t.Fatalf("a mail was written: %+v", rendered)
	}
	// Nor of what comes after.
	p.owner.replyTo(p.page, thread, "later")
	p.share(p.owner, sharing(1, 1, para("Start. "), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	p.e.proposalsAged("11 minutes")
	p.e.tellProposals()
	p.e.wantHeard("reply", map[*user]int{p.bruno: 0, p.anna: 0})
	p.e.wantHeard("proposals_decided", map[*user]int{p.anna: 0, p.bruno: 0})
}

// digestOf is the digest of a person's notifications of a kind, written now.
func (e *env) digestOf(u *user, kind string) mail.Rendered {
	e.t.Helper()
	ids := []uuid.UUID{}
	if err := e.app.Pool().QueryRow(e.t.Context(), "SELECT array_agg(id) FROM notifications WHERE user_id = $1 AND type = $2", u.id, kind).Scan(&ids); err != nil {
		e.t.Fatal(err)
	}
	out, err := e.app.Notify().Render(e.t.Context(), mail.Job{UserID: uuid.MustParse(u.id), Kind: mail.KindDigest, NotificationIDs: ids})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestProposalsAreAnnouncedOnceAfterFiveMinutes(t *testing.T) {
	p := newTurns(t)
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/watch", nil)
	p.reader.ok("PUT", "/api/v1/pages/"+p.page+"/watch", nil)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id), added(proposalID(3), p.anna.id))))
	p.e.tellProposals()
	p.e.wantHeard("proposals_made", map[*user]int{p.owner: 0, p.bruno: 0})
	p.e.proposalsAged("6 minutes")
	p.e.tellProposals()
	p.e.tellProposals()
	// Nobody is told of their own act, and a reader who watches hears nothing.
	p.e.wantHeard("proposals_made", map[*user]int{p.owner: 1, p.bruno: 1, p.anna: 0, p.reader: 0})
	line := p.owner.line("proposals_made")
	if line["data"].(map[string]any)["count"] != float64(3) || len(line["proposals"].([]any)) != 2 {
		t.Fatalf("line: %v", line)
	}
	// Later ones of the same person join the line.
	p.share(p.anna, sharing(1, 1, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id), added(proposalID(3), p.anna.id), added(proposalID(4), p.anna.id))))
	p.e.proposalsAged("6 minutes")
	p.e.tellProposals()
	if line := p.owner.line("proposals_made"); line["data"].(map[string]any)["count"] != float64(4) {
		t.Fatalf("line: %v", line)
	}
}

func TestAProposalUndoneWithinFiveMinutesTellsNobody(t *testing.T) {
	c := newCollabTeam(t)
	bruno := c.writer("bruno@example.com")
	c.mustStore(proposedText(bruno.id, proposalID(1)), bruno.id)
	c.mustStore(para("Start. "), bruno.id)
	c.e.proposalsAged("6 minutes")
	c.e.tellProposals()
	c.e.wantHeard("proposals_made", map[*user]int{c.editor: 0})
	c.e.wantRows(0, "SELECT count(*) FROM outbox_events WHERE type = 'proposal.announced'")
}

func TestOldProposalsAreNotAnnouncedWhenThePartComesOn(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	root := admin(p.e)
	setSuggestMode(root, false)
	p.e.proposalsAged("6 minutes")
	p.e.tellProposals()
	p.e.wantHeard("proposals_made", map[*user]int{p.owner: 0})
	p.e.proposalsAged("2 days")
	setSuggestMode(root, true)
	p.e.tellProposals()
	p.e.wantHeard("proposals_made", map[*user]int{p.owner: 0})
}

func TestAnAuthorHearsWhatBecameOfTheirProposals(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	p.share(p.bruno, sharing(1, 1, para("Start. word01 "), "proposal_decisions", deciding([]string{proposalID(1)}, []string{proposalID(2)})))
	p.e.tellProposals()
	p.e.wantHeard("proposals_decided", map[*user]int{p.anna: 0}) // an Undo can still change it
	p.e.proposalsAged("11 minutes")
	p.e.tellProposals()
	p.e.tellProposals()
	p.e.wantHeard("proposals_decided", map[*user]int{p.anna: 1, p.bruno: 0, p.owner: 0, p.reader: 0})
	line := p.anna.line("proposals_decided")
	data := line["data"].(map[string]any)
	if data["accepted"] != float64(1) || data["rejected"] != float64(1) || mustJSON(t, line["actors"]) != `["Test bruno@example.com"]` {
		t.Fatalf("line: %v", line)
	}
	words := p.e.digestOf(p.anna, "proposals_decided").Message.Text
	if !strings.Contains(words, "accepted some of the changes you proposed on Page") || !strings.Contains(words, "/pages/"+p.page+"/edit?panel=proposals") {
		t.Fatalf("mail: %s", words)
	}
}

func TestNobodyHearsOfTheirOwnDecision(t *testing.T) {
	c := newCollabTeam(t)
	c.mustStore(proposedText(c.editor.id, proposalID(1), proposalID(2)), c.editor.id)
	c.decide(c.editor, []string{proposalID(1)}, nil, nil)
	c.mustStore(para("Start. word01 "), c.editor.id) // the other closed while only they were editing
	c.e.proposalsAged("11 minutes")
	c.e.tellProposals()
	c.e.wantHeard("proposals_decided", map[*user]int{c.editor: 0})
}

func TestAMailShowsExcerptsOnlyWhereTheInstallationAllowsThem(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), removed(proposalID(2), p.anna.id))))
	p.e.proposalsAged("6 minutes")
	p.e.tellProposals()
	if words := p.e.digestOf(p.owner, "proposals_made").Message.Text; strings.Contains(words, "word01") || !strings.Contains(words, "several changes on Page") {
		t.Fatalf("mail: %s", words)
	}
	root := p.e.user("settings@example.com", identity.AllGlobalPermissions...)
	values := root.ok("GET", "/api/v1/admin/settings", nil)
	values["mail_excerpts"] = true
	root.ok("PUT", "/api/v1/admin/settings", values)
	if words := p.e.digestOf(p.owner, "proposals_made").Message.Text; !strings.Contains(words, "Added: word01") || !strings.Contains(words, "Removed: word02") {
		t.Fatalf("mail: %s", words)
	}
}

func TestDecidedProposalsGoAfterNinetyDays(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	thread := p.bruno.commentOn(p.page, proposalID(1), "kept")
	p.share(p.bruno, sharing(1, 1, proposing(added(proposalID(2), p.anna.id)), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	p.e.proposalsAged("89 days")
	purge := func() {
		t.Helper()
		if err := p.e.app.Proposals().Purge(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	purge()
	p.e.wantRows(2, "SELECT count(*) FROM page_proposals")
	p.e.proposalsAged("2 days")
	purge()
	p.e.wantRows(0, "SELECT count(*) FROM page_proposals WHERE id = $1", proposalID(1))
	p.wantState(proposalID(2), "open")
	p.e.wantThread(thread, "resolved", "rejected")
	if n := p.e.auditActions("proposal.purged"); n != 1 {
		t.Fatalf("%d audit events", n)
	}
}

func TestTheOwnDataOfAPersonHoldsTheirProposals(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), removed(proposalID(2), p.anna.id))))
	p.share(p.bruno, sharing(2, 1, proposing(added(proposalID(1), p.anna.id), removed(proposalID(2), p.anna.id), added(proposalID(3), p.bruno.id))))
	own := func() string {
		return mustJSON(t, p.anna.ok("POST", "/api/v1/me/export", nil)["proposals"])
	}
	if got := own(); !strings.Contains(got, "word01") || !strings.Contains(got, "word02") || strings.Contains(got, "word03") || !strings.Contains(got, `"Page"`) {
		t.Fatalf("own data: %s", got)
	}
	// Without the right to edit the page it says that they proposed, and none of the words or the title.
	p.owner.restrict(p.page, "edit", p.owner.id)
	if got := own(); !strings.Contains(got, `"insert"`) || strings.Contains(got, "word0") || strings.Contains(got, `"Page"`) {
		t.Fatalf("own data: %s", got)
	}
}

func TestWhatLeavesTheInstallationHoldsNoThreadOnAProposal(t *testing.T) {
	p := newTurns(t)
	p.anna.comment(p.page, "for everyone")
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	thread := p.bruno.commentOn(p.page, proposalID(1), "private talk")
	p.anna.replyTo(p.page, thread, "private answer")
	texts := []string{zipNames(t, bundleOf(t, p.owner, p.space))["comments.json"]}
	run := p.owner.export(map[string]any{"space_id": p.space, "root_id": p.page, "format": "text", "options": map[string]any{"comments": true}})
	for _, text := range append(texts, string(p.owner.exportFile(run["id"].(string)))) {
		if !strings.Contains(text, "for everyone") || strings.Contains(text, "private") {
			t.Errorf("exported: %s", text)
		}
	}
}

func TestTheTrashShowsNoWordsOfACommentOnAProposal(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	gone := p.bruno.commentOn(p.page, proposalID(1), "thrown away")
	p.bruno.ok("DELETE", "/api/v1/comments/"+gone, nil)
	// Whoever runs the space sees that a comment was removed, and none of its words.
	if out := p.owner.want(http.StatusOK, "GET", "/api/v1/spaces/"+p.space+"/trash", nil); strings.Contains(out, "thrown away") {
		t.Fatalf("trash: %s", out)
	}
}

func TestEditsStartAsProposalsWhereTheSpaceSaysSo(t *testing.T) {
	p := newTurns(t)
	listed := func() bool {
		return strings.Contains(mustJSON(t, p.bruno.ok("GET", "/api/v1/pages/"+p.page, nil)["features"]), `"edits_start_as_proposals":true`)
	}
	if listed() {
		t.Fatal("on without anyone asking for it")
	}
	p.anna.want(http.StatusForbidden, "PUT", "/api/v1/spaces/"+p.space+"/features", map[string]any{"edits_start_as_proposals": true})
	p.owner.want(http.StatusNoContent, "PUT", "/api/v1/spaces/"+p.space+"/features", map[string]any{"edits_start_as_proposals": true})
	if !listed() {
		t.Fatal("still off")
	}
}

func TestADecisionThatWaitsForItsStoreKeepsTheProposal(t *testing.T) {
	c := newCollabTeam(t)
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	c.decide(c.writer("bruno@example.com"), []string{proposalID(1)}, nil, nil)
	c.e.proposalsAged("91 days")
	if err := c.e.app.Proposals().Purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE id = $1", proposalID(1))
}

func TestAThreadThatAPersonOpenedAgainStaysOpen(t *testing.T) {
	c := newCollabTeam(t)
	bruno := c.writer("bruno@example.com")
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	thread := bruno.commentOn(c.page, proposalID(1), "why")
	c.mustStore(para("Start. word01 "), bruno.id)
	c.e.wantThread(thread, "resolved", "closed")
	c.editor.ok("POST", "/api/v1/comments/"+thread+"/reopen", nil)
	c.decide(bruno, []string{proposalID(1)}, nil, nil)
	c.e.wantThread(thread, "open", "accepted")
}

func TestAnAnnouncementShowsOnlyWhatStillWaits(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	p.e.proposalsAged("6 minutes")
	p.e.tellProposals()
	p.share(p.bruno, sharing(1, 1, proposing(added(proposalID(2), p.anna.id)), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	if shown := mustJSON(t, p.owner.line("proposals_made")["proposals"]); strings.Contains(shown, "word01") || !strings.Contains(shown, "word02") {
		t.Fatalf("shown: %s", shown)
	}
}

func TestRemovingAVersionTakesTheWordsOfDecidedProposals(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	p.bruno.commentOn(p.page, proposalID(1), "why")
	p.share(p.bruno, sharing(1, 1, proposing(added(proposalID(2), p.anna.id)), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	// A word that is proposed to go is still published, so this makes version 2.
	p.share(p.owner, sharing(1, 2, proposing(added(proposalID(2), p.anna.id), removed(proposalID(3), p.owner.id))))
	p.wantVersions(2)
	admin(p.e).ok("DELETE", "/api/v1/admin/pages/"+p.page+"/versions/1", map[string]any{"reason": "A leaked password"})
	p.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE id = $1 AND before = '' AND after = ''", proposalID(1))
	p.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE id = $1 AND after <> ''", proposalID(2))
	if _, out := p.bruno.do("GET", "/api/v1/pages/"+p.page+"/comments", nil); strings.Contains(out, "word01") || !strings.Contains(out, "why") {
		t.Fatalf("thread: %s", out)
	}
}

func TestNoWebhookTellsOfACommentOnAProposal(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	setSuggestMode(admin(e), true)
	owner.ok("POST", "/api/v1/spaces/"+space+"/webhooks", map[string]any{"address": r.URL, "events": []string{"comment.created"}})
	owner.ok("POST", "/api/v1/pages/"+page+"/publish", sharing(1, 0, proposing(added(proposalID(1), owner.id))))
	thread := owner.commentOn(page, proposalID(1), "between editors")
	owner.replyTo(page, thread, "also")
	owner.comment(page, "for everyone")
	e.sendHooks()
	if len(r.requests) != 1 {
		t.Fatalf("%d requests, want the one of the comment for everyone", len(r.requests))
	}
}
