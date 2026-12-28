// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"
)

// Spec 105, wave SG6, D118 and D121: words that the server accepted are in the shared text and in no
// version, until somebody publishes them. Nothing else on the page takes them away unasked.

// acceptedUnpublished is a page of version 2 with a task, on which the server accepted two proposals that
// nobody published. The shared text is of generation 2.
func acceptedUnpublished(p turns) (task string) {
	p.e.t.Helper()
	doc := withBlock(taskDoc(map[string]any{"checked": false}, "Book the room"), proposing(added(proposalID(1), p.anna.id), added(proposalID(2), p.anna.id)))
	p.share(p.anna, sharing(1, 0, doc))
	p.bruno.ok("POST", decisionsPath(p.page), asking([]string{proposalID(1), proposalID(2)}, nil, nil))
	return tasksOf(p.anna, "tab=created")[0]["id"].(string)
}

// waysToMakeAVersion are the acts of others that make a version and say nothing of proposals.
func waysToMakeAVersion(p turns, task string) map[string]func() {
	page := "/api/v1/pages/" + p.page
	return map[string]func(){
		"nothing":               func() {},
		"a new title":           func() { p.bruno.ok("PATCH", page, map[string]any{"title": "Renamed"}) },
		"a task that is ticked": func() { p.bruno.ok("POST", "/api/v1/tasks/"+task+"/done", map[string]any{"done": true}) },
		"a version put back":    func() { p.bruno.ok("POST", page+"/versions/1/restore", map[string]any{}) },
		"a script's publish":    func() { p.bruno.publish(p.page, "Page", 2, para("By a script.")) },
		"a schedule that is due": func() {
			p.bruno.ok("PUT", page+"/draft", map[string]any{"title": "Page", "document": para("On time."), "base_version": 2})
			p.bruno.ok("PUT", page+"/schedule", map[string]any{"at": "2099-01-01T00:00:00Z"})
			p.e.makeDue(p.page)
			runDue(p.e)
		},
	}
}

func TestAcceptedWordsOutliveEveryOtherVersionOfThePage(t *testing.T) {
	names := []string{"nothing", "a new title", "a task that is ticked", "a version put back", "a script's publish", "a schedule that is due"}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			p := newTurns(t)
			waysToMakeAVersion(p, acceptedUnpublished(p))[name]()
			versions := p.e.count("SELECT count(*) FROM page_versions WHERE page_id = $1", p.page)
			if want := map[bool]int{true: 2, false: 3}[name == "nothing"]; versions != want {
				t.Fatalf("%d versions, want %d", versions, want)
			}
			// Someone who chose to replace the newer version was not asked about the words.
			refused := p.refused(p.owner, sharing(1, 0, para("Start. Mine."), "overwrite", true), "proposals_conflict")
			if got := refused.param("proposals", "unpublished"); got != "true" {
				t.Errorf("unpublished: %s", got)
			}
			generation, text := p.sharedText(p.anna)
			if !strings.Contains(text, "word01") || !strings.Contains(text, "word02") {
				t.Fatalf("the accepted words are gone: %s", text)
			}
			p.wantVersions(versions)
			// Whoever goes on from the shared text publishes them.
			p.share(p.bruno, sharing(2, generation, para("Start. word01 word02 "), "overwrite", true))
			if _, text := p.sharedText(p.anna); text != "null" {
				t.Fatalf("published, and still shared: %s", text)
			}
		})
	}
}

// Proposals that wait are no words that would be lost: the warning about them names their authors.
func TestOpenProposalsAreNoUnpublishedWords(t *testing.T) {
	p := sharedTwo(t)
	refused := p.refused(p.owner, sharing(1, 0, para("Start. Mine.")), "proposals_conflict")
	if got := refused.param("proposals", "unpublished"); got != "false" {
		t.Fatalf("unpublished: %s", got)
	}
}

// acceptedBeforeTheService is a page whose shared draft has words of its own, beside a shared text with
// words that the server accepted before the service was there. The shared text is of generation 2.
func acceptedBeforeTheService(t *testing.T) (installation, *editingService) {
	t.Helper()
	i, service := newTogether(t)
	service.typed(i.page, para("Start. Own words."), 1, i.bruno.id)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	i.bruno.at(i.without).ok("POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
	return i, service
}

// took stores a text whose browser says which generation of the shared text it took in.
func (s *editingService) took(page string, doc map[string]any, generation any, author string) {
	s.t.Helper()
	body := heldState{Title: "Page", Base: 1, Document: []byte(mustJSON(s.t, doc))}.body()
	body["authors"], body["shared"] = []string{author}, generation
	if status, out := s.call("PUT", page, "", body); status != http.StatusNoContent {
		s.t.Fatalf("store: %d %s", status, out)
	}
}

func TestAcceptedWordsStayUntilTheSharedDraftTookThem(t *testing.T) {
	i, service := acceptedBeforeTheService(t)
	kept := func(when string) {
		t.Helper()
		got := i.anna.ok("GET", sharedPath(i.page), nil)
		if text := mustJSON(t, got["document"]); got["generation"] != float64(2) || !strings.Contains(text, "word01") || got["unpublished_words"] != true {
			t.Fatalf("%s: %v", when, got)
		}
	}
	service.typed(i.page, para("Start. Own words. More."), 1, i.bruno.id)
	kept("after a store without them")
	for name, generation := range map[string]any{"an older text": 1, "no number": "2", "nothing": nil} {
		service.took(i.page, para("Start. Own words. And more."), generation, i.bruno.id)
		kept("after a store that took " + name)
	}
	service.took(i.page, para("Start. word01 And typed on."), 2, i.bruno.id)
	if generation, text := i.sharedText(i.anna); generation != 3 || text != "null" {
		t.Fatalf("there are two texts: generation %d, %s", generation, text)
	}
}

// A proposal that waits beside the accepted words was brought in without them.
func TestAcceptedWordsStayWhenOnlyTheProposalBesideThemWasTaken(t *testing.T) {
	i, service := newTogether(t)
	service.typed(i.page, para("Start. Own words."), 1, i.bruno.id)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id))))
	i.bruno.at(i.without).ok("POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
	service.typed(i.page, proposing(added(proposalID(2), i.anna.id)), 1, i.anna.id)
	if _, text := i.sharedText(i.anna); !strings.Contains(text, "word01") {
		t.Fatalf("the accepted words are gone: %s", text)
	}
}

// A decision of the server that starts from the shared text brings its accepted words into the shared
// draft, so there is one text again.
func TestADecisionThatTookTheAcceptedWordsLeavesOneText(t *testing.T) {
	i, service := newTogether(t)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id))))
	i.bruno.at(i.without).ok("POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
	i.bruno.ok("POST", decisionsPath(i.page), asking([]string{proposalID(2)}, nil, nil))
	held, _, _ := service.load(i.page)
	if text := string(held.Document); !strings.Contains(text, "word01") || !strings.Contains(text, "word02") {
		t.Fatalf("the shared draft lacks accepted words: %s", text)
	}
	if generation, text := i.sharedText(i.anna); generation != 3 || text != "null" {
		t.Fatalf("there are two texts: generation %d, %s", generation, text)
	}
}

// Without the service again, the words are what the next person starts from.
func TestASharedTextWithoutAcceptedWordsSaysSo(t *testing.T) {
	i, _ := newTogether(t)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	if got := i.anna.ok("GET", sharedPath(i.page), nil); got["unpublished_words"] != false {
		t.Fatalf("shared: %v", got)
	}
}
