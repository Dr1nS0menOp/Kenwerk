// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"
)

// Spec 105, D77 and D86 to D90: what counts as taking a proposal away, and what a shared text does
// when something beside it changes.

// proposingWords is a page with one addition by one person, in the words given.
func proposingWords(id, by, words string) map[string]any {
	doc := proposing(added(id, by))
	doc["content"].([]any)[0].(map[string]any)["content"].([]any)[1].(map[string]any)["text"] = words
	return doc
}

// withBlock is doc with one more block at its end.
func withBlock(doc, more map[string]any) map[string]any {
	doc["content"] = append(doc["content"].([]any), more["content"].([]any)...)
	return doc
}

// A decision is about the words the person saw. When their author changed them since, publishing
// would give the version one wording and the record another.
func TestADecisionAboutWordsThatChangedSinceIsAskedAgain(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposingWords(proposalID(1), p.anna.id, "Before.")))
	accepting := deciding([]string{proposalID(1)}, nil)
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/draft", map[string]any{"title": "Page", "document": para("Start. Before."),
		"base_version": 1, "level": 2, "proposal_generation": 1, "proposal_decisions": accepting})
	p.share(p.anna, sharing(1, 1, proposingWords(proposalID(1), p.anna.id, "After.")))

	mine := sharing(1, 1, para("Start. Before."), "proposal_decisions", accepting)
	told := p.refused(p.bruno, mine, "proposals_conflict")
	if told.param("author", "count") != "1" || told.param("author", "name") != "Test anna@example.com" {
		t.Fatalf("told: %+v", told)
	}
	p.wantVersions(1)
	// Publishing anyway publishes what he accepted, and records no decision about words he never saw.
	mine["over_generation"] = 2
	p.share(p.bruno, mine)
	p.wantVersions(2)
	p.wantState(proposalID(1), "dropped")
	p.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE id = $1 AND decision IS NULL AND after = 'After.'", proposalID(1))
	deliver(t, p.e)
	if n := notificationCount(p.e, p.anna, "proposals_dropped"); n != 1 {
		t.Fatalf("the author heard %d times", n)
	}
}

// Published anyway, a text that still holds the older words of someone else's proposal puts those
// back. The proposal stays open, and its author hears of it as the person was told.
func TestAnAuthorHearsThatTheirOlderWordsCameBack(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposingWords(proposalID(1), p.anna.id, "Before.")))
	p.share(p.anna, sharing(1, 1, proposingWords(proposalID(1), p.anna.id, "After.")))
	mine := sharing(1, 1, proposingWords(proposalID(1), p.anna.id, "Before."))
	if told := p.refused(p.bruno, mine, "proposals_conflict"); told.param("author", "name") != "Test anna@example.com" {
		t.Fatalf("told: %+v", told)
	}
	mine["over_generation"] = 2
	p.share(p.bruno, mine)
	p.wantState(proposalID(1), "open")
	p.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE id = $1 AND after = 'Before.'", proposalID(1))
	// Words a person changes in the text of now are their own edit, which nobody is told of (D77).
	p.share(p.owner, sharing(1, 3, proposingWords(proposalID(1), p.anna.id, "Reworded.")))

	details := p.e.auditDetails("proposal.put_back")
	if len(details) != 1 || details[0]["count"] != float64(1) || mustJSON(t, details[0]["ids"]) != `["`+proposalID(1)+`"]` ||
		mustJSON(t, details[0]["authors"]) != `["`+p.anna.id+`"]` {
		t.Fatalf("audit: %v", details)
	}
	p.e.wantRows(1, "SELECT count(*) FROM audit_entries WHERE action = 'proposal.put_back' AND actor_id = $1", p.bruno.id)
	deliver(t, p.e)
	for person, n := range map[*user]int{p.anna: 1, p.bruno: 0, p.owner: 0} {
		if got := notificationCount(p.e, person, "proposals_dropped"); got != n {
			t.Errorf("%s heard %d times, want %d", person.email, got, n)
		}
	}
}

// The index lists the first 300 characters of a proposal, and the comparison looks at all of it.
func TestAChangeFarIntoALongProposalCounts(t *testing.T) {
	p := newTurns(t)
	long := strings.Repeat("words ", 80)
	p.share(p.anna, sharing(1, 0, proposingWords(proposalID(1), p.anna.id, long+"first")))
	p.share(p.anna, sharing(1, 1, proposingWords(proposalID(1), p.anna.id, long+"second")))
	p.refused(p.bruno, sharing(1, 1, proposingWords(proposalID(1), p.anna.id, long+"first")), "proposals_conflict")
	p.refused(p.bruno, sharing(1, 1, para("Start. "), "proposal_decisions", deciding(nil, []string{proposalID(1)})), "proposals_conflict")
	p.share(p.bruno, sharing(1, 1, proposingWords(proposalID(1), p.anna.id, long+"second")))
}

// A decision stands when the shared text changed somewhere else, and so does a correction the
// person made in words they saw.
func TestAChangeElsewhereIsNoReasonToAskAgain(t *testing.T) {
	p := newTurns(t)
	one, two := added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id)
	p.share(p.anna, sharing(1, 0, proposing(one)))
	p.share(p.anna, sharing(1, 1, proposing(one, two)))
	p.share(p.bruno, sharing(1, 1, proposing(two), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	p.wantState(proposalID(1), "rejected")
	p.share(p.anna, sharing(1, 3, proposing(two, added(proposalID(3), p.anna.id))))
	corrected := proposing(two, added(proposalID(3), p.anna.id))
	words := corrected["content"].([]any)[0].(map[string]any)["content"].([]any)
	words[1].(map[string]any)["text"] = "corrected "
	p.share(p.bruno, sharing(1, 4, corrected))
	p.wantState(proposalID(2), "open")
}

// Also a person whose text started from the shared text of now is asked before proposals of others
// go without a decision, and their authors are told.
func TestLeavingOutTheProposalsOfOthersIsAlwaysAskedFirst(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.share(p.bruno, sharing(1, 1, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.bruno.id))))
	told := p.refused(p.bruno, sharing(1, 2, para("Start. ")), "proposals_conflict")
	if told.param("author", "count") != "1" || told.param("author", "name") != "Test anna@example.com" || told.param("proposals", "since") != "false" {
		t.Fatalf("told: %+v", told)
	}
	p.share(p.bruno, sharing(1, 2, para("Start. "), "over_generation", 2))
	p.wantState(proposalID(1), "dropped")
	p.wantState(proposalID(2), "closed") // his own, which he took back himself
	deliver(t, p.e)
	for u, n := range map[*user]int{p.anna: 1, p.bruno: 0} {
		if got := notificationCount(p.e, u, "proposals_dropped"); got != n {
			t.Errorf("%s heard %d times, want %d", u.email, got, n)
		}
	}
}

// An answer that got lost makes a browser send the same again.
func TestSharingAgainAfterALostAnswerIsNoConflict(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	mine := sharing(1, 1, proposing(added(proposalID(2), p.bruno.id)), "proposal_decisions", deciding(nil, []string{proposalID(1)}))
	p.share(p.bruno, mine)
	p.share(p.bruno, mine)
	p.wantState(proposalID(1), "rejected")
	p.wantState(proposalID(2), "open")
	// The other decision is not the same again.
	p.refused(p.bruno, sharing(1, 1, para("Start. word01 "), "proposal_decisions", deciding([]string{proposalID(1)}, nil)), "proposals_conflict")
}

// A space that requires approval compares the text with the one approved. A new task has no id yet
// when it is approved, and gets one with the version.
func TestAnApprovedTextWithANewTaskIsPublished(t *testing.T) {
	for name, on := range map[string]bool{"suggest mode on": true, "suggest mode off": false} {
		t.Run(name, func(t *testing.T) {
			p := newTurns(t)
			setSuggestMode(admin(p.e), on)
			p.owner.ok("PUT", "/api/v1/spaces/"+p.space+"/approvals", map[string]any{"required": true, "approvers": []string{p.bruno.id}})
			doc := taskDoc(map[string]any{"checked": false}, "Book the room")
			body := map[string]any{"title": "Page", "document": doc, "base_version": 1, "level": 2}
			if on {
				doc = withBlock(doc, proposing(added(proposalID(1), p.anna.id)))
				body["document"], body["proposal_generation"] = doc, 0
			}
			p.anna.ok("PUT", "/api/v1/pages/"+p.page+"/draft", body)
			round := p.anna.ok("POST", "/api/v1/pages/"+p.page+"/approvals", map[string]any{"user_ids": []string{p.bruno.id}})["round_id"].(string)
			delete(body, "level")
			p.refused(p.anna, body, "approval_required")
			p.bruno.ok("PUT", "/api/v1/approvals/"+round+"/answer", map[string]any{"answer": "approve"})
			p.share(p.anna, body)
			p.wantVersions(2)
			p.e.wantRows(1, "SELECT count(*) FROM approval_rounds WHERE page_id = $1 AND approved_version = 2", p.page)
			if on {
				p.wantState(proposalID(1), "open")
			}
		})
	}
}

// A tick publishes a version. The shared proposals go along with it, or the next person to publish
// them would replace the tick.
func TestATickGoesIntoTheSharedProposals(t *testing.T) {
	p := newTurns(t)
	doc := withBlock(taskDoc(map[string]any{"checked": false}, "Book the room"), proposing(added(proposalID(1), p.anna.id)))
	p.share(p.anna, sharing(1, 0, doc))
	task := tasksOf(p.anna, "tab=created")[0]["id"].(string)
	p.bruno.ok("POST", "/api/v1/tasks/"+task+"/done", map[string]any{"done": true})
	got := p.owner.ok("GET", sharedPath(p.page), nil)
	text := mustJSON(t, got["document"])
	if got["base_version"] != float64(3) || !strings.Contains(text, `"checked":true`) || !strings.Contains(text, "word01") {
		t.Fatalf("shared: %v", got)
	}
	if n := p.e.count("SELECT count(*) FROM page_proposals WHERE id = $1 AND state = 'open'", proposalID(1)); n != 1 {
		t.Fatal("the tick ended a proposal")
	}
	// A shared text that lacks more than the tick keeps the version it agrees with.
	p.owner.publish(p.page, "Page", 3, withBlock(taskDoc(map[string]any{"checked": true, "id": task}, "Book the room"), para("Another way.")))
	p.bruno.ok("POST", "/api/v1/tasks/"+task+"/done", map[string]any{"done": false})
	if got := p.owner.ok("GET", sharedPath(p.page), nil); got["base_version"] != float64(3) {
		t.Fatalf("the shared text says it holds what it does not: %v", got)
	}
}

// A publish that says nothing of proposals, such as a script's, ends the draft of its person as it
// always did, but not one that holds proposals nobody else has seen.
func TestAScriptsPublishKeepsADraftThatHoldsProposals(t *testing.T) {
	p := newTurns(t)
	secret := p.anna.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"read", "write"}})["secret"].(string)
	publish := func(base int, words string) {
		t.Helper()
		status, out := p.e.bearer("POST", "/api/v1/pages/"+p.page+"/publish", secret,
			mustJSON(t, map[string]any{"title": "Page", "document": para(words), "base_version": base}))
		if status != http.StatusOK {
			t.Fatalf("%d %s", status, out)
		}
	}
	draft := map[string]any{"title": "Page", "document": proposing(added(proposalID(1), p.anna.id)), "base_version": 1, "level": 2, "proposal_generation": 0}
	p.anna.ok("PUT", "/api/v1/pages/"+p.page+"/draft", draft)
	publish(1, "By a script.")
	kept := p.anna.ok("GET", "/api/v1/pages/"+p.page+"/draft?level=2", nil)
	if kept["base_version"] != float64(1) || !strings.Contains(mustJSON(t, kept["document"]), "word01") {
		t.Fatalf("draft: %v", kept)
	}
	draft["document"] = para("Plain.")
	p.anna.ok("PUT", "/api/v1/pages/"+p.page+"/draft", draft)
	publish(2, "By a script again.")
	p.e.wantRows(0, "SELECT count(*) FROM drafts WHERE page_id = $1", p.page)
}

// A node of the previous release would drop what a draft knows of the shared proposals.
func TestADraftTakesNoNewProposalWhileAnOlderReleaseRuns(t *testing.T) {
	p := newTurns(t)
	save := func(marks ...proposalMark) (int, string) {
		return p.anna.do("PUT", "/api/v1/pages/"+p.page+"/draft", map[string]any{"title": "Page", "document": proposing(marks...), "base_version": 1, "level": 2})
	}
	one, two := added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id)
	if status, out := save(one); status != http.StatusOK {
		t.Fatalf("%d %s", status, out)
	}
	p.e.sql(`INSERT INTO nodes (id, role, version, max_migration, last_seen_at) VALUES (gen_random_uuid(), 'all', 'older', 86, now())`)
	status, out := save(one, two)
	wantRefusal(t, status, out, http.StatusConflict, "older_release_running")
	if status, out := save(one); status != http.StatusOK {
		t.Fatalf("a draft without a new proposal is refused: %d %s", status, out)
	}
	p.e.sql(`UPDATE nodes SET last_seen_at = now() - interval '1 hour' WHERE version = 'older'`)
	if status, out := save(one, two); status != http.StatusOK {
		t.Fatalf("%d %s", status, out)
	}
}

// What a decision leaves passes the gate again: a proposed break whose block before it went has
// nothing to break from.
func TestATextPublishedAnywayPassesTheGateAgainAfterDecisions(t *testing.T) {
	p := newTurns(t)
	block := func(words, change, id, by string) map[string]any {
		doc := para(words)
		doc["content"].([]any)[0].(map[string]any)["attrs"] = map[string]any{"proposal": map[string]any{"change": change, "id": id, "by": by}}
		return doc
	}
	first := block("Anna's.", "insert", proposalID(1), p.anna.id)
	p.share(p.anna, sharing(1, 0, withBlock(first, para("Start. "))))
	p.share(p.owner, sharing(1, 1, para("Start. "), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	first = block("Anna's.", "insert", proposalID(1), p.anna.id)
	mine := withBlock(withBlock(first, block("Start. ", "split", proposalID(2), p.bruno.id)), proposing(added(proposalID(3), p.bruno.id)))
	p.share(p.bruno, sharing(1, 1, mine, "over_generation", 2))
	if _, text := p.sharedText(p.anna); strings.Contains(text, "split") || !strings.Contains(text, "word03") {
		t.Fatalf("shared: %s", text)
	}
	p.e.wantRows(0, "SELECT count(*) FROM page_proposals WHERE id = $1", proposalID(2))
}

func TestTheSharedProposalsGoWithTheirPage(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.e.wantRows(1, "SELECT count(*) FROM page_proposal_texts WHERE page_id = $1", p.page)
	p.owner.ok("DELETE", "/api/v1/pages/"+p.page, nil)
	item := p.owner.ok("GET", "/api/v1/spaces/"+p.space+"/trash", nil)["items"].([]any)[0].(map[string]any)["id"].(string)
	p.owner.ok("DELETE", "/api/v1/trash/"+item, nil)
	p.e.wantRows(0, "SELECT count(*) FROM pages WHERE id = $1", p.page)
	p.e.wantRows(0, "SELECT count(*) FROM page_proposal_texts")
	p.e.wantRows(0, "SELECT count(*) FROM page_proposals")
}

// The rest is about an installation that turns the editing service on or off.

// A shared draft that agrees with a newer version than the shared proposals holds what they lack.
func TestSharedProposalsOfAnOlderVersionDoNotReplaceANewerSharedDraft(t *testing.T) {
	i := newInstallation(t)
	i.share(i.anna, sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	i.owner.publish(i.page, "Page", 1, para("Newer."))
	i.mustStore(para("Newer."), 2, i.bruno.id)
	if !i.loads() {
		t.Fatal("the shared proposals of version 1 take the place of version 2")
	}
	i.wantState(proposalID(1), "open")
}

// With the service, proposals of the shared text can be decided one by one. Taken away, the next
// person does not get those back.
func TestTheSharedTextHoldsNothingThatWasDecidedSince(t *testing.T) {
	i := newInstallation(t)
	i.share(i.anna, sharing(1, 0, proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id), added(proposalID(3), i.anna.id))))
	i.bruno.at(i.with).ok("POST", decisionsPath(i.page), reported([]string{proposalID(1)}, []string{proposalID(2)}, nil))
	i.mustStore(para("Start. word01 "), 1, i.bruno.id)
	i.wantState(proposalID(1), "accepted")
	i.wantState(proposalID(2), "rejected")
	for _, u := range []*user{i.owner, i.anna} {
		_, text := i.sharedText(u)
		if strings.Contains(text, proposalID(1)) || strings.Contains(text, "word02") || !strings.Contains(text, "word01") || !strings.Contains(text, proposalID(3)) {
			t.Fatalf("shared: %s", text)
		}
	}
	// Whoever starts from it is asked nothing about them.
	i.share(i.owner, sharing(1, 1, proposing(added(proposalID(3), i.anna.id))))
	i.wantState(proposalID(3), "open")
}

// Both the shared text and what people typed together hold proposals: the person is told of the other.
func TestThePersonIsToldThatASecondTextHoldsProposals(t *testing.T) {
	i := newInstallation(t)
	i.share(i.anna, sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	also := func(u *user) any { return u.ok("GET", sharedPath(i.page), nil)["also_typed_together"] }
	if got := also(i.owner); got != false {
		t.Fatalf("told of a text that is not there: %v", got)
	}
	i.mustStore(proposing(added(proposalID(2), i.bruno.id)), 1, i.bruno.id)
	if got := also(i.owner); got != true {
		t.Fatalf("not told: %v", got)
	}
	if got := also(i.owner.at(i.with)); got != false {
		t.Fatalf("with the service the other text is the one on the screen: %v", got)
	}
	i.share(i.owner, sharing(1, 1, para("Start. "), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	if got := also(i.owner); got != false {
		t.Fatalf("the other text is the shared one now: %v", got)
	}
}

// Words can change in the shared draft while the service is there, so a decision from before that
// time is asked again.
func TestADecisionFromBeforeTheServiceIsAskedAgainAfterIt(t *testing.T) {
	i := newInstallation(t)
	i.share(i.anna, sharing(1, 0, proposingWords(proposalID(1), i.anna.id, "Before.")))
	i.mustStore(proposingWords(proposalID(1), i.anna.id, "After."), 1, i.anna.id)
	i.refused(i.bruno, sharing(1, 1, para("Start. Before."), "proposal_decisions", deciding([]string{proposalID(1)}, nil)), "proposals_conflict")
	// The first share after it does not make that forgotten.
	generation, _ := i.sharedText(i.owner)
	i.share(i.owner, sharing(1, generation, withMark(proposingWords(proposalID(1), i.anna.id, "After."), added(proposalID(2), i.owner.id))))
	mine := sharing(1, 1, para("Start. Before."), "proposal_decisions", deciding([]string{proposalID(1)}, nil))
	i.refused(i.bruno, mine, "proposals_conflict")
	// The other proposal alone would be asked about too, so what is recorded shows which words count.
	mine["over_generation"], _ = i.sharedText(i.bruno)
	i.share(i.bruno, mine)
	i.wantState(proposalID(1), "dropped")
}

// withMark is doc with one more proposed word at the end of its first paragraph.
func withMark(doc map[string]any, mark proposalMark) map[string]any {
	first := doc["content"].([]any)[0].(map[string]any)
	word := proposing(mark)["content"].([]any)[0].(map[string]any)["content"].([]any)[1]
	first["content"] = append(first["content"].([]any), word)
	return doc
}

// A person's own draft with proposals waits beside the shared draft, whoever publishes for them.
func TestAPublishWithTheServiceKeepsADraftThatHoldsProposals(t *testing.T) {
	i := newInstallation(t)
	i.anna.ok("PUT", "/api/v1/pages/"+i.page+"/draft", map[string]any{"title": "Page", "document": proposing(added(proposalID(1), i.anna.id)),
		"base_version": 1, "level": 2, "proposal_generation": 0})
	i.anna.at(i.with).publish(i.page, "Page", 1, para("Another way."))
	i.e.wantRows(1, "SELECT count(*) FROM drafts WHERE page_id = $1", i.page)
}
