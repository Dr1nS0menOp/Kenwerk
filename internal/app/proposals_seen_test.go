// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/proposals"
)

// Spec 105, wave SG6, D107, D122 and D123: a decision is about the proposals and the words that the
// person saw, and holds only while the credential that asked for it does.

// asksToAccept has an assistant of bruno ask to accept the first proposal, in an installation.
func (p turns) asksToAccept(e *env) (assistant string, asked askedAction) {
	p.e.t.Helper()
	assistant = assistantToken(p.bruno, []string{"content:read", "content:write"}, "")
	return assistant, e.ask(assistant, "POST", decisionsPath(p.page), `{"accept":["`+proposalID(1)+`"]}`)
}

// wantRunRefused approves a request and wants its run refused with a code, which the assistant hears.
func (p turns) wantRunRefused(e *env, assistant string, asked askedAction, code string) {
	p.e.t.Helper()
	status, out := p.bruno.approve(asked.ID, map[string]any{})
	if status != http.StatusOK || !strings.Contains(out, `"result_status":409`) || !strings.Contains(out, code) {
		p.e.t.Fatalf("approving: %d %s", status, out)
	}
	if _, out := e.bearer("GET", "/api/v1/pending-actions/"+asked.ID+"/result", assistant, ""); !strings.Contains(out, code) {
		p.e.t.Fatalf("the assistant does not hear why: %s", out)
	}
	p.wantState(proposalID(1), "open")
}

func TestWordsThatChangedSinceTheRequestAreNotDecided(t *testing.T) {
	t.Run("typed together", func(t *testing.T) {
		i, service := newTogether(t)
		service.typed(i.page, proposingWords(proposalID(1), i.anna.id, "Before."), 1, i.anna.id)
		assistant, asked := i.asksToAccept(i.with)
		service.typed(i.page, proposingWords(proposalID(1), i.anna.id, "After."), 1, i.anna.id)
		i.wantRunRefused(i.with, assistant, asked, "proposals_changed")
	})
	t.Run("shared by turns", func(t *testing.T) {
		p := newTurns(t)
		p.share(p.anna, sharing(1, 0, proposingWords(proposalID(1), p.anna.id, "Before.")))
		assistant, asked := p.asksToAccept(p.e)
		p.share(p.anna, sharing(1, 1, proposingWords(proposalID(1), p.anna.id, "After.")))
		p.wantRunRefused(p.e, assistant, asked, "proposals_changed")
	})
}

func TestWordsThatChangeWhileTheApprovedRequestRunsAreNotDecided(t *testing.T) {
	i, service := newTogether(t)
	service.typed(i.page, proposingWords(proposalID(1), i.anna.id, "Before."), 1, i.anna.id)
	assistant, asked := i.asksToAccept(i.with)
	service.afterRead = func() {
		service.typed(i.page, proposingWords(proposalID(1), i.anna.id, "After."), 1, i.anna.id)
	}
	i.wantRunRefused(i.with, assistant, asked, "proposals_changed")
}

// The same words in another sentence are not what the person saw.
func TestAProposalThatMovedToAnotherSentenceIsNotDecided(t *testing.T) {
	i, service := newTogether(t)
	proposed := func(before string) map[string]any {
		doc := proposingWords(proposalID(1), i.anna.id, "not ")
		doc["content"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"] = before
		return doc
	}
	service.typed(i.page, withBlock(proposed("We do "), para("We pay ")), 1, i.anna.id)
	assistant, asked := i.asksToAccept(i.with)
	service.typed(i.page, withBlock(para("We do "), proposed("We pay ")), 1, i.anna.id)
	i.wantRunRefused(i.with, assistant, asked, "proposals_changed")
}

// The proposed words can be all that a cell of a table holds. The row says what they are about.
func TestAProposalThatMovedToAnotherRowIsNotDecided(t *testing.T) {
	i, service := newTogether(t)
	table := func(cells ...map[string]any) map[string]any {
		rows := []any{}
		for n, one := range cells {
			row := []any{}
			for _, doc := range []map[string]any{para([]string{"Plan A", "Plan B"}[n]), one} {
				row = append(row, map[string]any{"type": "tableCell", "content": doc["content"]})
			}
			rows = append(rows, map[string]any{"type": "tableRow", "content": row})
		}
		return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "table", "content": rows}}}
	}
	approved := proposingWords(proposalID(1), i.anna.id, "approved")
	block := approved["content"].([]any)[0].(map[string]any)
	block["content"] = block["content"].([]any)[1:]
	empty := map[string]any{"content": []any{map[string]any{"type": "paragraph"}}}
	service.typed(i.page, table(approved, empty), 1, i.anna.id)
	assistant, asked := i.asksToAccept(i.with)
	service.typed(i.page, table(empty, approved), 1, i.anna.id)
	i.wantRunRefused(i.with, assistant, asked, "proposals_changed")
}

func TestOtherWordsOfThePageMayChangeWhileARequestWaits(t *testing.T) {
	i, service := typedTwo(t)
	other := proposing(added(proposalID(3), i.anna.id))
	page := func(last map[string]any) map[string]any {
		return withBlock(proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id)), last)
	}
	service.typed(i.page, page(para("Another block.")), 1, i.anna.id)
	_, asked := i.asksToAccept(i.with)
	service.typed(i.page, withBlock(page(other), para("Typed on.")), 1, i.anna.id)
	status, out := i.bruno.approve(asked.ID, map[string]any{})
	if status != http.StatusOK || !strings.Contains(out, `"result_status":200`) {
		t.Fatalf("approving: %d %s", status, out)
	}
	i.wantState(proposalID(1), "accepted")
}

// A request that keeps no words, as one that a node of another release wrote, says nothing of what the
// person saw.
func TestARequestThatKeepsNoWordsIsNotDecided(t *testing.T) {
	p := sharedTwo(t)
	assistant, asked := p.asksToAccept(p.e)
	p.e.sql("UPDATE pending_actions SET words = NULL WHERE id = $1", asked.ID)
	p.wantRunRefused(p.e, assistant, asked, "proposals_changed")
}

// What a request learns before a person approves it does not say whether a page or a proposal exists.
func TestAskingToDecideTellsNothingOfThePage(t *testing.T) {
	p := sharedTwo(t)
	stranger := assistantToken(p.e.user("stranger@example.com", identity.PermUseProduct), []string{"content:read", "content:write"}, "")
	reader := assistantToken(p.reader, []string{"content:read", "content:write"}, "")
	for name, token := range map[string]string{"a stranger": stranger, "a reader": reader} {
		for _, page := range []string{p.page, uuid.NewString()} {
			for _, id := range []string{proposalID(1), proposalID(99)} {
				t.Log(name, page == p.page, id)
				p.e.ask(token, "POST", decisionsPath(page), `{"accept":["`+id+`"]}`)
			}
		}
	}
}

func TestAllIsWhatTheTextHeldWhenItWasAsked(t *testing.T) {
	i, service := typedTwo(t)
	service.afterRead = func() {
		service.typed(i.page, proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id), added(proposalID(3), i.anna.id)), 1, i.anna.id)
	}
	wantCounted(t, i.bruno.ok("POST", decisionsPath(i.page), map[string]any{"reject": "all"}), "rejected", 2)
	i.wantState(proposalID(3), "open")
}

// Someone without the right hears nothing of who is editing, and the service does no work for them.
func TestTheRightToDecideIsCheckedBeforeTheServiceIsAsked(t *testing.T) {
	i, service := typedTwo(t)
	service.editing = true
	i.reader.want(http.StatusForbidden, "POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
	i.e.user("stranger@example.com", identity.PermUseProduct).at(i.with).
		want(http.StatusNotFound, "POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
}

// The router looks at the switch and the service before the request takes its locks. Both can change
// while it waits for them.
func TestADecisionInTheSharedTextNeedsPeopleToTakeTurns(t *testing.T) {
	i, _ := newTogether(t)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	decide := func(e *env, code string) {
		t.Helper()
		request := proposals.Request{Decisions: proposals.Decisions{Accept: []uuid.UUID{uuid.MustParse(proposalID(1))}}}
		_, err := e.app.Pages().DecideProposals(t.Context(), identity.Caller{UserID: uuid.MustParse(i.bruno.id)}, uuid.MustParse(i.page), request)
		if refusal, ok := apperr.As(err); !ok || refusal.Code != code {
			t.Fatalf("got %v, want %s", err, code)
		}
	}
	decide(i.with, "edited_together")
	setSuggestMode(admin(i.without), false)
	decide(i.without, "suggest_mode_off")
	i.wantState(proposalID(1), "open")
}

func TestADecisionInTheSharedDraftLocksTheSharedTextBeforeTheProposals(t *testing.T) {
	i, service := newTogether(t)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	service.typed(i.page, proposing(added(proposalID(2), i.bruno.id)), 1, i.bruno.id)
	tx, pid := i.e.holder()
	if _, err := tx.Exec(t.Context(), "SELECT 1 FROM page_proposal_texts WHERE page_id = $1 FOR UPDATE", i.page); err != nil {
		t.Fatal(err)
	}
	body := mustJSON(t, asking([]string{proposalID(2)}, nil, nil))
	decided := inBackground(func() int { return i.with.statusOf(i.bruno, "POST", decisionsPath(i.page), body) })
	i.e.blockedBy(pid)
	if free := i.e.unlockedProposals(); !slices.Equal(free, []string{proposalID(1), proposalID(2)}) {
		t.Fatalf("while it waits for the shared text, the decision leaves %v unlocked, want both", free)
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, decided, "the decision", http.StatusOK)
}

func TestADecisionEndsWithTheCredentialThatAskedForIt(t *testing.T) {
	i, service := typedTwo(t)
	script := i.bruno.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"read", "write"}})["secret"].(string)
	service.beforeStore = func(map[string]any) {
		if _, err := i.e.app.Pool().Exec(t.Context(), "UPDATE api_tokens SET revoked_at = now() WHERE name = 'script'"); err != nil {
			t.Error(err)
		}
	}
	status, out := i.with.bearer("POST", decisionsPath(i.page), script, `{"accept":["`+proposalID(1)+`"]}`)
	wantRefusal(t, status, out, http.StatusForbidden, "forbidden")
	i.wantState(proposalID(1), "open")
}

// The credential can be the connection of an app, which has no token of its own here.
func TestADecisionEndsWithTheConnectionThatAskedForIt(t *testing.T) {
	i, _ := typedTwo(t)
	grant := uuid.NewString()
	i.e.sql(`INSERT INTO assistant_grants (id, user_id, client_id, client_name, scopes, resource, ends_at)
		VALUES ($1, $2, 'c', 'c', ARRAY['content:write'], 'r', now() + interval '1 hour')`, grant, i.bruno.id)
	accept := func(number int) error {
		c := identity.Caller{UserID: uuid.MustParse(i.bruno.id), Meta: identity.RequestMeta{Via: &audit.Via{Kind: audit.ViaGrant, GrantID: grant}}}
		request := proposals.Request{Decisions: proposals.Decisions{Accept: []uuid.UUID{uuid.MustParse(proposalID(number))}}}
		_, err := i.with.app.CollabForTest().DecideProposals(t.Context(), c, uuid.MustParse(i.page), request)
		return err
	}
	if err := accept(1); err != nil {
		t.Fatal(err)
	}
	i.wantState(proposalID(1), "accepted")
	i.e.sql("UPDATE assistant_grants SET ended_at = now() WHERE id = $1", grant)
	if refusal, ok := apperr.As(accept(2)); !ok || refusal.Kind != apperr.KindForbidden {
		t.Fatalf("a connection that ended decided: %v", refusal)
	}
	i.wantState(proposalID(2), "open")
}

// A person whose twenty requests all wait is refused before the text of the page is read, which can be long.
func TestTheLimitOfWaitingRequestsComesBeforeTheTextOfThePage(t *testing.T) {
	p := sharedTwo(t)
	assistant, _ := p.asksToAccept(p.e)
	for range 19 {
		p.e.ask(assistant, "POST", decisionsPath(p.page), `{"accept":["`+proposalID(1)+`"]}`)
	}
	p.e.sql(`UPDATE page_proposal_texts SET document = '"no text"' WHERE page_id = $1`, p.page) // reading it fails
	status, out := p.e.bearer("POST", decisionsPath(p.page), assistant, `{"accept":["`+proposalID(1)+`"]}`)
	wantRefusal(t, status, out, http.StatusTooManyRequests, "too_many_pending_actions")
}
