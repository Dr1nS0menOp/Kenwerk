// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Spec 105, wave SG5: suggest mode where the editing service is not installed. People share their
// proposals on the page and take turns; nobody's proposal or word goes without them being told.

// turns is a page three people may edit and one may only read, on an installation without the
// editing service.
type turns struct {
	e                          *env
	owner, anna, bruno, reader *user
	space, page                string
}

func newTurns(t *testing.T) turns {
	t.Helper()
	return turnsOn(newEnv(t))
}

func turnsOn(e *env) turns {
	e.t.Helper()
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, _ := owner.space("TRN")
	member := func(email, template string) *user {
		u := e.user(email, identity.PermUseProduct)
		owner.grant(space, "user", u.id, template)
		return u
	}
	return turns{e: e, owner: owner, space: space, page: owner.page(space, nil, "Page", "Start. "),
		anna: member("anna@example.com", permissions.TemplateEditor), bruno: member("bruno@example.com", permissions.TemplateEditor),
		reader: member("reader@example.com", permissions.TemplateViewer)}
}

// sharing is the body of a publish from an editor that knows shared proposals.
func sharing(base, generation int, doc map[string]any, more ...any) map[string]any {
	body := map[string]any{"title": "Page", "document": doc, "base_version": base, "proposal_generation": generation}
	for i := 0; i+1 < len(more); i += 2 {
		body[more[i].(string)] = more[i+1]
	}
	return body
}

func sharedPath(page string) string { return proposalsPath(page) + "/shared?level=2" }

// share publishes as u and must succeed.
func (p turns) share(u *user, body map[string]any) map[string]any {
	p.e.t.Helper()
	return u.ok("POST", "/api/v1/pages/"+p.page+"/publish", body)
}

// refusedConflict is what a refused publish says: its code, and the parameters of every field.
type refusedConflict struct {
	Code   string
	Fields []struct {
		Field, Problem string
		Params         map[string]string
	}
}

func (p turns) refused(u *user, body map[string]any, code string) refusedConflict {
	p.e.t.Helper()
	out := u.want(http.StatusConflict, "POST", "/api/v1/pages/"+p.page+"/publish", body)
	return conflictIn(p.e.t, out, code)
}

func conflictIn(t *testing.T, out, code string) refusedConflict {
	t.Helper()
	var answer struct{ Error refusedConflict }
	if err := json.Unmarshal([]byte(out), &answer); err != nil || answer.Error.Code != code {
		t.Fatalf("want %s: %s (%v)", code, out, err)
	}
	return answer.Error
}

// param reads one parameter of the first field of a kind.
func (c refusedConflict) param(field, name string) string {
	for _, f := range c.Fields {
		if f.Field == field {
			return f.Params[name]
		}
	}
	return "missing"
}

func (p turns) wantState(id, state string) {
	p.e.t.Helper()
	p.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE id = $1 AND state = $2", id, state)
}

func (p turns) wantVersions(n int) {
	p.e.t.Helper()
	p.e.wantRows(n, "SELECT count(*) FROM page_versions WHERE page_id = $1", p.page)
}

// sharedText is the shared text of the page as u reads it.
func (p turns) sharedText(u *user) (generation int, document string) {
	p.e.t.Helper()
	got := u.ok("GET", sharedPath(p.page), nil)
	return int(got["generation"].(float64)), mustJSON(p.e.t, got["document"])
}

func deciding(accept, reject []string) map[string]any {
	return map[string]any{"accept": accept, "reject": reject}
}

func TestSharingProposalsPublishesNothing(t *testing.T) {
	p := newTurns(t)
	doc := proposing(added(proposalID(1), p.anna.id))
	p.anna.ok("PUT", "/api/v1/pages/"+p.page+"/draft", map[string]any{"title": "Page", "document": doc, "base_version": 1, "level": 2, "proposal_generation": 0})
	got := p.share(p.anna, sharing(1, 0, doc))
	if got["published"] != false || got["current_version"] != float64(1) {
		t.Fatalf("answer: %v", got)
	}
	p.wantVersions(1)
	p.wantState(proposalID(1), "open")
	p.e.wantRows(0, "SELECT count(*) FROM drafts WHERE page_id = $1", p.page)
	p.e.wantRows(1, "SELECT count(*) FROM audit_entries WHERE action = 'proposal.made' AND actor_id = $1", p.anna.id)
	generation, text := p.sharedText(p.bruno)
	if generation != 1 || !strings.Contains(text, "word01") {
		t.Fatalf("generation %d, %s", generation, text)
	}
	// Sharing again, from the shared text, is still no version.
	p.share(p.bruno, sharing(1, 1, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.bruno.id))))
	p.wantVersions(1)
	if generation, _ := p.sharedText(p.anna); generation != 2 {
		t.Fatalf("generation %d", generation)
	}
}

func TestTheNextPersonDecidesTheSharedProposals(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	got := p.share(p.bruno, sharing(1, 1, para("Start. word01 "),
		"proposal_decisions", deciding([]string{proposalID(1)}, []string{proposalID(2)})))
	if got["published"] != true || got["current_version"] != float64(2) {
		t.Fatalf("answer: %v", got)
	}
	p.wantState(proposalID(1), "accepted")
	p.wantState(proposalID(2), "rejected")
	p.e.wantRows(2, "SELECT count(*) FROM page_proposals WHERE decided_by = $1", p.bruno.id)
	if generation, text := p.sharedText(p.anna); generation != 2 || text != "null" {
		t.Fatalf("generation %d, %s", generation, text)
	}
	// The version names whose words it took, as it does with the editing service (section 2.8).
	p.e.wantRows(1, "SELECT count(*) FROM page_version_authors WHERE page_id = $1 AND number = 2 AND user_id = $2", p.page, p.anna.id)
}

func TestRejectingEverySharedProposalMakesNoVersion(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	got := p.share(p.bruno, sharing(1, 1, para("Start. "), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	if got["published"] != false {
		t.Fatalf("answer: %v", got)
	}
	p.wantVersions(1)
	p.wantState(proposalID(1), "rejected")
	if _, text := p.sharedText(p.anna); text != "null" {
		t.Fatalf("left over: %s", text)
	}
}

func TestDirectEditsArePublishedAndProposalsSharedInOneStep(t *testing.T) {
	p := newTurns(t)
	doc := proposing(added(proposalID(1), p.anna.id))
	doc["content"] = append(doc["content"].([]any), para("Direct words.")["content"].([]any)...)
	if got := p.share(p.anna, sharing(1, 0, doc)); got["published"] != true {
		t.Fatalf("answer: %v", got)
	}
	version, text := headOf(p.reader, p.page)
	if version != 2 || !strings.Contains(text, "Direct words.") || strings.Contains(text, "word01") {
		t.Fatalf("version %d: %s", version, text)
	}
	got := p.bruno.ok("GET", sharedPath(p.page), nil)
	if got["base_version"] != float64(2) || !strings.Contains(mustJSON(t, got["document"]), "word01") {
		t.Fatalf("shared: %v", got)
	}
}

// The editor said "The published page does not change", so the server keeps that promise.
func TestSharingOnlyProposalsNeverPublishesATextThatDiffers(t *testing.T) {
	p := newTurns(t)
	p.refused(p.anna, sharing(1, 0, para("Other words."), "only_proposals", true), "not_only_proposals")
	p.wantVersions(1)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id)), "only_proposals", true))
	p.wantVersions(1)
}

func TestOnlySomeoneWhoMayEditReadsOrChangesSharedProposals(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	stranger := p.e.user("stranger@example.com", identity.PermUseProduct)
	over := sharing(1, 0, para("Start. "), "over_generation", 1, "overwrite", true)
	for u, status := range map[*user]int{p.reader: http.StatusForbidden, stranger: http.StatusNotFound} {
		u.want(status, "GET", sharedPath(p.page), nil)
		out := u.want(status, "POST", "/api/v1/pages/"+p.page+"/publish", over)
		if strings.Contains(out, "anna") || strings.Contains(out, "generation") {
			t.Fatalf("a refusal tells of proposals: %s", out)
		}
	}
	if _, out := p.reader.do("GET", "/api/v1/pages/"+p.page, nil); strings.Contains(out, "word01") || strings.Contains(out, "generation") {
		t.Fatalf("a reader learns of a proposal: %s", out)
	}
	p.wantState(proposalID(1), "open")
}

func TestABrowserThatDoesNotKnowProposalsDoesNotGetTheSharedText(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	conflictIn(t, p.bruno.want(http.StatusConflict, "GET", proposalsPath(p.page)+"/shared", nil), "reload_needed")
}

func TestAPersonOnAnOlderGenerationIsToldWhoseProposalsWouldGo(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	own := proposing(added(proposalID(3), p.bruno.id))
	told := p.refused(p.bruno, sharing(1, 0, own), "proposals_conflict")
	if told.param("author", "name") != "Test anna@example.com" || told.param("author", "count") != "2" ||
		told.param("proposals", "generation") != "1" || told.param("proposals", "version_changed") != "false" {
		t.Fatalf("told: %+v", told)
	}
	// "Publish anyway" on the version alone says nothing of the proposals.
	p.refused(p.bruno, sharing(1, 0, own, "overwrite", true), "proposals_conflict")
	p.wantState(proposalID(1), "open")
	// Somebody shares once more while the dialog stands open: what it said is no longer true.
	p.share(p.anna, sharing(1, 1, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id), added(proposalID(4), p.anna.id))))
	again := p.refused(p.bruno, sharing(1, 0, own, "over_generation", 1), "proposals_conflict")
	if again.param("author", "count") != "3" {
		t.Fatalf("told again: %+v", again)
	}
	p.share(p.bruno, sharing(1, 0, own, "over_generation", 2))
	for _, id := range []string{proposalID(1), proposalID(2), proposalID(4)} {
		p.wantState(id, "dropped")
	}
	p.wantState(proposalID(3), "open")
	p.wantDropped(3, p.bruno, p.anna)
}

// wantDropped checks that the record says who dropped how many proposals of whom, and that the page
// still lists them.
func (p turns) wantDropped(n int, by, author *user) {
	p.e.t.Helper()
	details := p.e.auditDetails("proposal.dropped")
	if len(details) != 1 || details[0]["count"] != float64(n) || mustJSON(p.e.t, details[0]["authors"]) != `["`+author.id+`"]` {
		p.e.t.Fatalf("audit: %v", details)
	}
	p.e.wantRows(1, "SELECT count(*) FROM audit_entries WHERE action = 'proposal.dropped' AND actor_id = $1", by.id)
	listed := author.ok("GET", proposalsPath(p.page)+"?state=decided", nil)
	if listed["total"] != float64(n) {
		p.e.t.Fatalf("the list forgets dropped proposals: %v", listed)
	}
}

func TestTheAuthorsOfDroppedProposalsAreTold(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.share(p.bruno, sharing(1, 1, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.bruno.id))))
	p.share(p.owner, sharing(1, 0, proposing(added(proposalID(3), p.owner.id)), "over_generation", 2))
	deliver(t, p.e)
	for u, n := range map[*user]int{p.anna: 1, p.bruno: 1, p.owner: 0, p.reader: 0} {
		if got := notificationCount(p.e, u, "proposals_dropped"); got != n {
			t.Errorf("%s heard %d times, want %d", u.email, got, n)
		}
	}
}

// Proposals are working text: someone who may only read the page hears nothing of them, not even
// that their own from before went.
func TestAnAuthorWhoMayOnlyReadIsNotToldOfProposals(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.owner.restrict(p.page, "edit", p.owner.id, p.bruno.id)
	p.share(p.bruno, sharing(1, 0, proposing(added(proposalID(2), p.bruno.id)), "over_generation", 1))
	p.wantState(proposalID(1), "dropped")
	deliver(t, p.e)
	if got := notificationCount(p.e, p.anna, "proposals_dropped"); got != 0 {
		t.Fatalf("a reader heard %d times of working text", got)
	}
}

func TestOneAnswerNamesBothTheNewVersionAndTheNewProposals(t *testing.T) {
	p := newTurns(t)
	doc := proposing(added(proposalID(1), p.anna.id))
	doc["content"] = append(doc["content"].([]any), para("Direct words.")["content"].([]any)...)
	p.share(p.anna, sharing(1, 0, doc))
	told := p.refused(p.bruno, sharing(1, 0, para("Mine.")), "proposals_conflict")
	if told.param("proposals", "version_changed") != "true" || told.param("author", "count") != "1" {
		t.Fatalf("told: %+v", told)
	}
	// Naming the generation answers for the proposals and not for the version.
	p.refused(p.bruno, sharing(1, 0, para("Mine."), "over_generation", 1), "version_conflict")
	p.wantVersions(2)
	p.wantState(proposalID(1), "open")
	p.share(p.bruno, sharing(1, 0, para("Mine."), "over_generation", 1, "overwrite", true))
	p.wantState(proposalID(1), "dropped")
}

// together runs two publishes at the same moment and gives how many were taken, with the code of
// the refusal.
func (p turns) together(a, b func() (int, string)) (taken int, refusal string) {
	p.e.t.Helper()
	var wg sync.WaitGroup
	answers := make([]struct {
		status int
		out    string
	}, 2)
	for i, send := range []func() (int, string){a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i].status, answers[i].out = send()
		}()
	}
	wg.Wait()
	for _, answer := range answers {
		if answer.status == http.StatusOK {
			taken++
			continue
		}
		refusal += answer.out
	}
	return taken, refusal
}

func (p turns) publishing(u *user, body map[string]any) func() (int, string) {
	return func() (int, string) { return u.do("POST", "/api/v1/pages/"+p.page+"/publish", body) }
}

func TestOfTwoPeopleWhoShareAtTheSameMomentOneIsTold(t *testing.T) {
	p := newTurns(t)
	for round := range 5 {
		generation, _ := p.sharedText(p.anna)
		one, two := proposalID(10+round), proposalID(30+round)
		p.e.sql("UPDATE page_proposals SET state = 'closed' WHERE page_id = $1", p.page)
		p.e.sql("UPDATE page_proposal_texts SET document = NULL WHERE page_id = $1", p.page)
		taken, refusal := p.together(p.publishing(p.anna, sharing(1, generation, proposing(added(one, p.anna.id)))),
			p.publishing(p.bruno, sharing(1, generation, proposing(added(two, p.bruno.id)))))
		if taken != 1 || !strings.Contains(refusal, "proposals_conflict") {
			t.Fatalf("round %d: %d taken; %s", round, taken, refusal)
		}
		p.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE page_id = $1 AND state = 'open'", p.page)
		if now, _ := p.sharedText(p.anna); now != generation+1 {
			t.Fatalf("generation %d after %d", now, generation)
		}
	}
}

func TestAPublishThatRacesAShareLosesNeitherInSilence(t *testing.T) {
	p := newTurns(t)
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/draft", map[string]any{"title": "Page", "document": para("Mine."), "base_version": 1, "level": 2})
	taken, refusal := p.together(p.publishing(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id)))),
		p.publishing(p.bruno, sharing(1, 0, para("Mine."))))
	if taken != 1 || !strings.Contains(refusal, "_conflict") {
		t.Fatalf("%d taken; %s", taken, refusal)
	}
	if strings.Contains(refusal, "proposals_conflict") {
		p.wantState(proposalID(1), "open")
		p.e.wantRows(1, "SELECT count(*) FROM drafts WHERE page_id = $1 AND user_id = $2", p.page, p.bruno.id)
	} else {
		p.wantVersions(2)
	}
}

// What someone decided since is not brought back by a draft that still holds it.
func TestPublishingAnywayKeepsWhatWasDecidedSince(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	p.share(p.owner, sharing(1, 1, proposing(added(proposalID(2), p.anna.id)), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	mine := proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id), added(proposalID(3), p.bruno.id))
	told := p.refused(p.bruno, sharing(1, 1, mine), "proposals_conflict")
	if told.param("proposals", "settled") != "1" || told.param("author", "count") != "missing" {
		t.Fatalf("told: %+v", told)
	}
	p.share(p.bruno, sharing(1, 1, mine, "over_generation", 2))
	p.wantState(proposalID(1), "rejected")
	_, text := p.sharedText(p.anna)
	if strings.Contains(text, "word01") || !strings.Contains(text, "word02") || !strings.Contains(text, "word03") {
		t.Fatalf("shared: %s", text)
	}
}

// Two people decide one proposal differently: the second is told, before their words are published.
func TestADecisionAgainstOneMadeSinceIsTold(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.share(p.owner, sharing(1, 1, para("Start. "), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	told := p.refused(p.bruno, sharing(1, 1, para("Start. word01 "), "proposal_decisions", deciding([]string{proposalID(1)}, nil)), "proposals_conflict")
	if told.param("proposals", "settled") != "1" {
		t.Fatalf("told: %+v", told)
	}
	p.wantVersions(1)
}

func TestNobodyIsNamedAsTheAuthorOfProposalsTheyDidNotMake(t *testing.T) {
	p := newTurns(t)
	forged := proposing(added(proposalID(1), p.anna.id))
	p.bruno.want(http.StatusBadRequest, "POST", "/api/v1/pages/"+p.page+"/publish", sharing(1, 0, forged))
	p.bruno.want(http.StatusBadRequest, "PUT", "/api/v1/pages/"+p.page+"/draft", map[string]any{"title": "Page", "document": forged, "base_version": 1, "level": 2})
	p.e.wantRows(0, "SELECT count(*) FROM page_proposals")
	p.share(p.anna, sharing(1, 0, forged))
	// The author of a shared proposal cannot be changed either, in a draft or in a share.
	p.bruno.want(http.StatusBadRequest, "PUT", "/api/v1/pages/"+p.page+"/draft",
		map[string]any{"title": "Page", "document": proposing(added(proposalID(1), p.owner.id)), "base_version": 1, "level": 2})
	p.bruno.want(http.StatusBadRequest, "POST", "/api/v1/pages/"+p.page+"/publish", sharing(1, 1, proposing(added(proposalID(1), p.bruno.id))))
	p.wantState(proposalID(1), "open")
}

// The draft a publish leaves behind is held to the same rule as one the person saved.
func TestADraftKeptAfterAPublishHoldsNoProposalInAnothersName(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	doc := proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id), added(proposalID(3), p.bruno.id))
	doc["content"] = append(doc["content"].([]any), para("Direct words.")["content"].([]any)...)
	p.bruno.publish(p.page, "Page", 1, doc)
	text := mustJSON(t, p.bruno.ok("GET", "/api/v1/pages/"+p.page+"/draft?level=2", nil)["document"])
	if !strings.Contains(text, "word01") || strings.Contains(text, "word02") || !strings.Contains(text, "word03") {
		t.Fatalf("draft: %s", text)
	}
}

func TestAPublishThatSaysNothingOfProposalsLeavesTheSharedOnes(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.bruno.publish(p.page, "Page", 1, para("Another way."))
	p.wantVersions(2)
	p.wantState(proposalID(1), "open")
	if generation, text := p.sharedText(p.anna); generation != 1 || !strings.Contains(text, "word01") {
		t.Fatalf("generation %d: %s", generation, text)
	}
	// Whoever starts from it is told that the page changed (D25).
	p.refused(p.anna, sharing(1, 1, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))), "version_conflict")
}

func TestACredentialNeverSharesOrDecidesProposals(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	secret := p.bruno.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"read", "write"}})["secret"].(string)
	plain := map[string]any{"title": "Page", "document": para("By a script."), "base_version": 1}
	for field, value := range map[string]any{"proposal_generation": 1, "over_generation": 1, "only_proposals": true,
		"proposal_decisions": deciding(nil, []string{proposalID(1)})} {
		body := map[string]any{field: value}
		for k, v := range plain {
			body[k] = v
		}
		status, out := p.e.bearer("POST", "/api/v1/pages/"+p.page+"/publish", secret, mustJSON(t, body))
		wantRefusal(t, status, out, http.StatusBadRequest, "proposals_from_a_browser_only")
	}
	p.wantVersions(1)
	if status, out := p.e.bearer("POST", "/api/v1/pages/"+p.page+"/publish", secret, mustJSON(t, plain)); status != http.StatusOK {
		t.Fatalf("a token cannot publish: %d %s", status, out)
	}
	p.wantState(proposalID(1), "open")
}

// Without the service a decision changes nothing anyone sees until it is shared, so it is never
// recorded ahead of the text.
func TestADecisionIsRecordedOnlyWithTheTextItChanged(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	status, out := p.bruno.do("POST", decisionsPath(p.page), reported([]string{proposalID(1)}, nil, nil))
	wantRefusal(t, status, out, http.StatusConflict, "decisions_come_with_the_text")
	// A decision named for a proposal that is still in the text is no decision.
	p.share(p.bruno, sharing(1, 1, proposing(added(proposalID(1), p.anna.id)), "proposal_decisions", deciding([]string{proposalID(1)}, nil)))
	p.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE id = $1 AND state = 'open' AND decision IS NULL", proposalID(1))
}

func TestADraftStartedFromSharedProposalsKeepsThemAndItsDecisions(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id))))
	draft := map[string]any{"title": "Page", "document": proposing(added(proposalID(2), p.anna.id)), "base_version": 1, "level": 2,
		"proposal_generation": 1, "proposal_decisions": deciding(nil, []string{proposalID(1)})}
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/draft", draft)
	// A node of the previous release, or an older tab, saves without the two and keeps them.
	delete(draft, "proposal_generation")
	delete(draft, "proposal_decisions")
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/draft", draft)
	got := p.bruno.ok("GET", "/api/v1/pages/"+p.page+"/draft?level=2", nil)
	if got["proposal_generation"] != float64(1) || !strings.Contains(mustJSON(t, got["proposal_decisions"]), proposalID(1)) {
		t.Fatalf("draft: %v", got)
	}
	// Until it is shared, the decision is nobody else's to see.
	p.e.wantRows(2, "SELECT count(*) FROM page_proposals WHERE state = 'open' AND decision IS NULL")
	if _, text := p.sharedText(p.anna); !strings.Contains(text, "word01") {
		t.Fatalf("a draft changed the shared text: %s", text)
	}
}

func TestSomeoneWhoMayNoLongerEditReadsNoOneElsesProposalInTheirDraft(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/draft", map[string]any{"title": "Page", "base_version": 1, "level": 2, "proposal_generation": 1,
		"document": proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.bruno.id))})
	p.owner.restrict(p.page, "edit", p.owner.id, p.anna.id)
	text := mustJSON(t, p.bruno.ok("GET", "/api/v1/pages/"+p.page+"/draft?level=2", nil)["document"])
	if strings.Contains(text, "word01") || !strings.Contains(text, "word02") {
		t.Fatalf("draft: %s", text)
	}
}

func TestTurningThePartOffKeepsEveryProposal(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/draft", map[string]any{"title": "Page", "base_version": 1, "level": 2, "proposal_generation": 1,
		"document": proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.bruno.id))})
	root := admin(p.e)
	setSuggestMode(root, false)
	status, out := p.bruno.do("GET", sharedPath(p.page), nil)
	wantRefusal(t, status, out, http.StatusNotFound, "experimental_off")
	mine := proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.bruno.id))
	p.refused(p.bruno, sharing(1, 1, mine), "suggest_mode_off")
	// The editor of an installation with the part off publishes as it always did. What it could not
	// share stays in the person's draft, on the version just made.
	mine["content"] = append(mine["content"].([]any), para("Direct words.")["content"].([]any)...)
	p.bruno.publish(p.page, "Page", 1, mine)
	draft := p.bruno.ok("GET", "/api/v1/pages/"+p.page+"/draft?level=2", nil)
	if draft["base_version"] != float64(2) || !strings.Contains(mustJSON(t, draft["document"]), "word02") {
		t.Fatalf("draft: %v", draft)
	}
	setSuggestMode(root, true)
	if generation, text := p.sharedText(p.anna); generation != 1 || !strings.Contains(text, "word01") {
		t.Fatalf("generation %d: %s", generation, text)
	}
}

func TestAPageHoldsAtMostFiveHundredSharedProposals(t *testing.T) {
	p := newTurns(t)
	marks := make([]proposalMark, 501)
	for i := range marks {
		marks[i] = added(proposalID(1000+i), p.anna.id)
	}
	p.refused(p.anna, sharing(1, 0, proposing(marks...)), "too_many_proposals")
	p.e.wantRows(0, "SELECT count(*) FROM page_proposals")
	p.share(p.anna, sharing(1, 0, proposing(marks[:500]...)))
	p.e.wantRows(500, "SELECT count(*) FROM page_proposals WHERE state = 'open'")
}

func TestAScheduledPublishSharesTheProposalsOfTheDraft(t *testing.T) {
	p := newTurns(t)
	due := func(u *user, body map[string]any) {
		t.Helper()
		body["level"] = 2
		u.ok("PUT", "/api/v1/pages/"+p.page+"/draft", body)
		u.ok("PUT", "/api/v1/pages/"+p.page+"/schedule", map[string]any{"at": "2099-01-01T00:00:00Z"})
		p.e.makeDue(p.page)
		runDue(p.e)
	}
	due(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.wantVersions(1)
	p.wantState(proposalID(1), "open")
	p.e.wantRows(0, "SELECT count(*) FROM scheduled_publications")
}

// The due moment checks again: someone shared after the schedule was made.
func TestAScheduledPublishIsNotMadeOverProposalsSharedSince(t *testing.T) {
	p := newTurns(t)
	body := sharing(1, 0, para("Mine."))
	body["level"] = 2
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/draft", body)
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/schedule", map[string]any{"at": "2099-01-01T00:00:00Z"})
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	p.e.makeDue(p.page)
	runDue(p.e)
	p.wantVersions(1)
	p.wantState(proposalID(1), "open")
	p.e.wantRows(1, "SELECT count(*) FROM drafts WHERE user_id = $1", p.bruno.id)
	if n := notificationCount(p.e, p.bruno, "schedule_failed"); n != 1 {
		t.Fatalf("told %d times", n)
	}
}

// Whoever schedules a text that leaves out the proposals of others hears it at once, and no
// schedule is made.
func TestSchedulingATextThatLeavesOutProposalsIsRefusedAtOnce(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	body := sharing(1, 0, para("Mine."))
	body["level"] = 2
	p.bruno.ok("PUT", "/api/v1/pages/"+p.page+"/draft", body)
	out := p.bruno.want(http.StatusConflict, "PUT", "/api/v1/pages/"+p.page+"/schedule", map[string]any{"at": "2099-01-01T00:00:00Z"})
	if !strings.Contains(out, "proposals_conflict") || !strings.Contains(out, "cannot be scheduled") {
		t.Fatalf("the refusal does not say why: %s", out)
	}
	p.e.wantRows(0, "SELECT count(*) FROM scheduled_publications")
	p.e.wantRows(1, "SELECT count(*) FROM drafts WHERE user_id = $1", p.bruno.id)
}

// clearableFile uploads a file that no text of the page holds, and gives its id with a function that
// says whether it is offered for clearing up.
func (p turns) clearableFile() (id string, clearable func() bool) {
	t := p.e.t
	t.Helper()
	status, out := p.anna.upload(p.page, "kept.txt", "words")
	if status != http.StatusCreated {
		t.Fatalf("upload: %d %s", status, out)
	}
	var file struct{ ID string }
	if err := json.Unmarshal([]byte(out), &file); err != nil {
		t.Fatal(err)
	}
	p.e.sql("UPDATE attachments SET created_at = now() - interval '2 days'")
	clearable = func() bool {
		rows := p.anna.ok("GET", "/api/v1/pages/"+p.page+"/attachments", nil)
		return strings.Contains(mustJSON(t, rows), `"clearable":true`)
	}
	if !clearable() {
		t.Fatal("a file nothing holds is not offered, so this test shows nothing")
	}
	return file.ID, clearable
}

func TestAFileOfASharedProposalIsNotOfferedForClearing(t *testing.T) {
	p := newTurns(t)
	file, clearable := p.clearableFile()
	doc := proposing(added(proposalID(1), p.anna.id))
	doc["content"] = append(doc["content"].([]any), map[string]any{"type": "image", "attrs": map[string]any{"attachment_id": file,
		"proposal": map[string]any{"change": "insert", "id": proposalID(2), "by": p.anna.id}}})
	p.share(p.anna, sharing(1, 0, doc))
	if clearable() {
		t.Fatal("a file in a shared proposal is offered for clearing")
	}
}
