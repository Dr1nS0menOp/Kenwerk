// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Spec 105, section 2.12: an installation that turns the editing service on or off later keeps
// every shared proposal. The tests run the same database with and without the service.

// installation is one database that runs with or without the editing service.
type installation struct {
	turns
	with, without *env
}

func newInstallation(t *testing.T) installation {
	t.Helper()
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) }))
	t.Cleanup(service.Close)
	tdb, dir := testutil.Database(t), t.TempDir()
	without := newEnvOn(t, tdb, func(c *config.Config) { c.DataDir = dir }, slog.New(slog.DiscardHandler))
	with := newEnvOn(t, tdb, func(c *config.Config) {
		c.DataDir, c.CollabURL, c.CollabToken = dir, service.URL, collabToken
	}, slog.New(slog.DiscardHandler))
	return installation{turns: turnsOn(without), with: with, without: without}
}

// at is a person at the installation with or without the service, in the same session.
func (u *user) at(e *env) *user {
	there := *u
	there.e = e
	return &there
}

// stored is the service storing the shared draft, which agrees with version base.
func (i installation) stored(doc map[string]any, base int, authors ...string) (int, string) {
	i.e.t.Helper()
	body := mustJSON(i.e.t, map[string]any{"state": "AQID", "title": "Page", "document": doc, "authors": authors, "base": base})
	resp, out := i.with.do(i.with.client(), "PUT", "/collab/documents/"+i.page, body, "Authorization", "Bearer "+collabToken, "Content-Type", "application/json")
	return resp.StatusCode, out
}

func (i installation) mustStore(doc map[string]any, base int, authors ...string) {
	i.e.t.Helper()
	if status, out := i.stored(doc, base, authors...); status != http.StatusNoContent {
		i.e.t.Fatalf("store: %d %s", status, out)
	}
}

// loads says whether the service gets a shared document for the page, or asks a browser to fill one.
func (i installation) loads() bool {
	i.e.t.Helper()
	resp, out := i.with.do(i.with.client(), "GET", "/collab/documents/"+i.page, "", "Authorization", "Bearer "+collabToken)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		i.e.t.Fatalf("load: %d %s", resp.StatusCode, out)
	}
	return resp.StatusCode == http.StatusOK
}

func TestSharedProposalsMoveIntoTheSharedDraftWhenTheServiceIsInstalled(t *testing.T) {
	i := newInstallation(t)
	one := proposing(added(proposalID(1), i.anna.id))
	i.share(i.anna, sharing(1, 0, one))
	bruno := i.bruno.at(i.with)
	if i.loads() {
		t.Fatal("there is no shared document yet")
	}
	if _, text := i.sharedText(bruno); !strings.Contains(text, "word01") {
		t.Fatalf("the first person has nothing to fill the shared draft from: %s", text)
	}
	// The browser of bruno fills the shared draft from them and types a proposal of his own.
	i.mustStore(proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.bruno.id)), 1, i.bruno.id)
	i.wantState(proposalID(1), "open")
	i.wantState(proposalID(2), "open")
	if generation, text := i.sharedText(bruno); generation != 2 || text != "null" {
		t.Fatalf("there are two texts: generation %d, %s", generation, text)
	}
	// From here the shared draft is the text: what leaves it is closed.
	i.mustStore(proposing(added(proposalID(2), i.bruno.id)), 1, i.bruno.id)
	i.wantState(proposalID(1), "closed")
}

// A tab of before the installation, or a shared draft of an earlier time, does not hold the shared
// proposals. That is not somebody taking them away.
func TestAStoreWithoutTheSharedProposalsDoesNotCloseThem(t *testing.T) {
	i := newInstallation(t)
	i.share(i.anna, sharing(1, 0, proposing(added(proposalID(1), i.anna.id), added(proposalID(3), i.anna.id))))
	i.mustStore(para("Other words."), 1, i.bruno.id)
	i.mustStore(proposing(added(proposalID(2), i.bruno.id)), 1, i.bruno.id)
	i.wantState(proposalID(1), "open")
	// Part of them is not all of them.
	i.mustStore(proposing(added(proposalID(1), i.anna.id)), 1, i.bruno.id)
	i.wantState(proposalID(2), "closed")
	i.wantState(proposalID(3), "open")
	if _, text := i.sharedText(i.bruno.at(i.with)); !strings.Contains(text, "word03") {
		t.Fatalf("shared: %s", text)
	}
	// Deciding the rest ends the shared text as bringing it in does.
	i.bruno.at(i.with).ok("POST", decisionsPath(i.page), reported(nil, []string{proposalID(3)}, nil))
	i.mustStore(proposing(added(proposalID(1), i.anna.id)), 1, i.bruno.id)
	i.wantState(proposalID(3), "rejected")
	if _, text := i.sharedText(i.bruno.at(i.with)); text != "null" {
		t.Fatalf("shared: %s", text)
	}
}

func TestASharedDocumentThatOnlyRepeatsAVersionMakesWayForSharedProposals(t *testing.T) {
	i := newInstallation(t)
	i.mustStore(para("Start. "), 1, i.bruno.id)
	if !i.loads() {
		t.Fatal("without shared proposals the shared document is loaded")
	}
	i.share(i.anna, sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	if i.loads() {
		t.Fatal("the shared proposals are not offered to fill the shared draft")
	}
	root := admin(i.without)
	setSuggestMode(root, false)
	if !i.loads() {
		t.Fatal("with the part off nobody fills the shared draft from proposals")
	}
	setSuggestMode(root, true)
	// Words of its own are never put aside.
	i.mustStore(para("Start. And typed together."), 1, i.bruno.id)
	if !i.loads() {
		t.Fatal("words typed together were put aside")
	}
	i.wantState(proposalID(1), "open")
}

func TestADraftWithSharedProposalsIsNotPublishedPastTheSharedDraft(t *testing.T) {
	i := newInstallation(t)
	i.share(i.anna, sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	out := i.bruno.at(i.with).want(http.StatusConflict, "POST", "/api/v1/pages/"+i.page+"/publish",
		sharing(1, 1, para("Start. "), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	conflictIn(t, out, "edited_together")
	i.wantState(proposalID(1), "open")
}

// A draft can be brought into the shared draft, which refuses a closed proposal of someone else
// and would end everyone's connection. So the draft comes back without it.
func TestADraftOpenedWithTheServiceHoldsNoProposalThatWasDecidedSince(t *testing.T) {
	i := newInstallation(t)
	i.share(i.anna, sharing(1, 0, proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id))))
	i.bruno.ok("PUT", "/api/v1/pages/"+i.page+"/draft", map[string]any{"title": "Page", "base_version": 1, "level": 2, "proposal_generation": 1,
		"document": proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id), added(proposalID(3), i.bruno.id))})
	i.share(i.owner, sharing(1, 1, proposing(added(proposalID(2), i.anna.id)), "proposal_decisions", deciding(nil, []string{proposalID(1)})))
	text := mustJSON(t, i.bruno.at(i.with).ok("GET", "/api/v1/pages/"+i.page+"/draft?level=2", nil)["document"])
	if strings.Contains(text, "word01") || !strings.Contains(text, "word02") || !strings.Contains(text, "word03") {
		t.Fatalf("draft: %s", text)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	i.mustStore(doc, 1, i.bruno.id)
}

func TestProposalsOfTheSharedDraftGoOnWhenTheServiceIsTakenAway(t *testing.T) {
	i := newInstallation(t)
	typed := proposing(added(proposalID(1), i.anna.id))
	typed["content"] = append(typed["content"].([]any), para("Typed together.")["content"].([]any)...)
	i.mustStore(typed, 1, i.anna.id)
	generation, text := i.sharedText(i.bruno)
	if generation == 0 || !strings.Contains(text, "word01") || !strings.Contains(text, "Typed together.") {
		t.Fatalf("generation %d: %s", generation, text)
	}
	if _, with := i.sharedText(i.bruno.at(i.with)); with != "null" {
		t.Fatalf("with the service the shared draft is the text, not a copy of it: %s", with)
	}
	// Someone who had not seen it is told, also that it holds words typed together.
	told := i.refused(i.owner, sharing(1, 0, para("Mine.")), "proposals_conflict")
	if told.param("proposals", "typed_together") != "true" || told.param("author", "count") != "1" {
		t.Fatalf("told: %+v", told)
	}
	i.share(i.bruno, sharing(1, generation, typed))
	i.wantVersions(2)
	i.wantState(proposalID(1), "open")
	if now, text := i.sharedText(i.anna); now != generation+1 || !strings.Contains(text, "word01") {
		t.Fatalf("generation %d: %s", now, text)
	}
	// The service comes back to one text: the shared one, not the one from before.
	if i.loads() {
		t.Fatal("the text from before came back beside the shared one")
	}
	i.share(i.owner, sharing(2, generation+1, para("Start. "), "proposal_decisions", deciding(nil, []string{proposalID(1)}), "overwrite", true))
	i.wantState(proposalID(1), "rejected")
}

func TestAFileOfTheSharedDraftIsNotOfferedForClearing(t *testing.T) {
	i := newInstallation(t)
	file, clearable := i.clearableFile()
	doc := para("Start. ")
	doc["content"] = append(doc["content"].([]any), map[string]any{"type": "image", "attrs": map[string]any{"attachment_id": file}})
	i.mustStore(doc, 1, i.anna.id)
	if clearable() {
		t.Fatal("a file that people put in the shared draft is offered for clearing")
	}
}

// Both texts hold proposals: what one lacks, the other has.
func TestSharingDoesNotCloseProposalsThatOnlyTheSharedDraftHolds(t *testing.T) {
	i := newInstallation(t)
	i.share(i.anna, sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	i.mustStore(proposing(added(proposalID(2), i.bruno.id)), 1, i.bruno.id)
	i.share(i.owner, sharing(1, 1, para("Start. "), "proposal_decisions", deciding(nil, []string{proposalID(1), proposalID(2)})))
	i.wantState(proposalID(1), "rejected")
	i.wantState(proposalID(2), "open")
	i.e.wantRows(1, "SELECT count(*) FROM page_proposals WHERE id = $1 AND decision IS NULL", proposalID(2))
	// With the first text empty, the other is what the next person starts from.
	if _, text := i.sharedText(i.anna); !strings.Contains(text, "word02") {
		t.Fatalf("shared: %s", text)
	}
}
