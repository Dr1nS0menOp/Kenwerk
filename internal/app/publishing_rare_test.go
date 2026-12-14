// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"net/http"
	"testing"
)

// The rare shapes of a set-based run (spec 122, M5), each held equal to the form that writes one
// page at a time as the grid is: shapes the grid's rounds do not reach.

// sameRounds runs rounds on two fresh grid worlds, page by page and set by set, in one
// transaction and in batches, and fails the test where they differ or a run does not end as
// wanted.
func sameRounds(t *testing.T, key string, rounds []round, want []string) {
	t.Helper()
	for _, batched := range []bool{false, true} {
		t.Run(fmt.Sprint("batched=", batched), func(t *testing.T) {
			e := newEnv(t)
			old, set := newGridWorld(e, key+"A"), newGridWorld(e, key+"B")
			for i, r := range rounds {
				since := dbNow(e)
				oldRun := old.release(r, releaseLimits(true, batched), fmt.Sprint("Round ", i))
				mid := dbNow(e)
				setRun := set.release(r, releaseLimits(false, batched), fmt.Sprint("Round ", i))
				if oldRun["status"] != want[i] || setRun["status"] != want[i] {
					t.Fatalf("round %d: page by page %v, set by set %v", i, oldRun["status"], setRun["status"])
				}
				sameState(t, fmt.Sprint("round ", i), old.state(since), set.state(mid))
			}
		})
	}
}

// rareRounds are a first release, then a controlled page that approval releases with the file
// version it pinned, its withdrawal beside pages that only move, and a label change that an
// exempt label refuses.
func rareRounds() []round {
	return []round{gridRounds()[0], {before: approveRuled}, {before: withdrawRuledAndMove}, {before: dropExemptLabel}}
}

// approveRuled has approval release a new controlled page with the file version it pinned, which
// a run of the system writes as the twin owner it names.
func approveRuled(g *gridWorld) {
	wf := g.admin.ok("POST", "/api/v1/spaces/"+g.draft+"/workflows", map[string]any{"name": "Review", "definition": markedFlow(true)})["id"].(string)
	aw := approvalWorld{pubWorld: g.pubWorld, workflow: wf}
	ruled := aw.controlled("Ruled", "x")
	g.pages["Ruled"] = ruled
	file := g.writer.file(ruled, "rule.txt", "approved rule")
	g.writer.ok("POST", "/api/v1/pages/"+ruled+"/publish", map[string]any{"title": "Ruled",
		"document":     docOf(paraOf(textOf("the rule")), map[string]any{"type": "file", "attrs": map[string]any{"attachment_id": file, "filename": "rule.txt"}}),
		"base_version": aw.head(ruled)})
	aw.step(ruled, "submit")
	aw.step(ruled, "approve")
	if status, out := g.writer.newVersion(file, "rule.txt", "unapproved rule"); status != http.StatusCreated {
		g.e.t.Fatalf("a new version of the rule: %d %s", status, out)
	}
	aw.settle()
	twin := g.twin(ruled)
	if owner := g.e.scalar("SELECT COALESCE(owner_id::text, '') FROM pages WHERE id = $1", twin); owner != g.admin.id {
		g.e.t.Fatalf("the twin approval made is owned by %q, not by the maker of the pair", owner)
	}
	if copied := g.e.scalar("SELECT copied_version FROM file_pairs WHERE twin_page_id = $1", twin); copied != "1" {
		g.e.t.Fatalf("approval copied version %s of the file, not the one it pinned", copied)
	}
	g.edit(g.writer, g.pages["Plain 2"], "Plain 2", para("plain words, beside the approval"))
}

// withdrawRuledAndMove approves the controlled page again and withdraws it, which runs of the
// system release and take off, and moves pages and changes a look only.
func withdrawRuledAndMove(g *gridWorld) {
	aw := approvalWorld{pubWorld: g.pubWorld}
	aw.approve(g.pages["Ruled"]) // the new version of its file made it a draft again
	twin := g.twin(g.pages["Ruled"])
	aw.step(g.pages["Ruled"], "withdraw")
	aw.settle()
	if status := g.e.scalar("SELECT status FROM pages WHERE id = $1", twin); status != "trashed" {
		g.e.t.Fatalf("the withdrawal left the twin %s", status)
	}
	for _, title := range []string{"Plain 0", "Plain 1"} {
		g.writer.ok("POST", "/api/v1/pages/"+g.pages[title]+"/move", map[string]any{"parent_id": g.pages["Annex"]})
	}
	g.writer.ok("PATCH", "/api/v1/pages/"+g.pages["Annex"]+"/look", map[string]any{"emoji": "📙", "title_align": "start", "header_position": 50})
}

// dropExemptLabel removes a label that the workflow of the published space holds exempt, which
// stops the run.
func dropExemptLabel(g *gridWorld) {
	flow := g.admin.ok("POST", "/api/v1/spaces/"+g.other+"/workflows", map[string]any{"name": "Exempt", "definition": reviewFlow()})["id"].(string)
	g.e.sql("UPDATE workflows SET space_id = $1 WHERE id = $2", g.published, flow)
	g.e.sql(`INSERT INTO space_workflows (space_id, workflow_id, kinds, set_by, exempt_labels) VALUES ($1, $2, '{page}', $3, '{hr}')`,
		g.published, flow, g.admin.id)
	g.writer.ok("DELETE", "/api/v1/pages/"+g.pages["Annex"]+"/labels/hr", nil)
	g.edit(g.writer, g.pages["Plain 3"], "Plain 3", para("plain words, beside the exempt label"))
}

// TestTheRareShapesOfARunWriteWhatAPageByPageRunWrote: a run of the system that approval starts,
// with the twin owner it names and the file version the approval pinned, one that a withdrawal
// starts, a run of pages that only move or change their look, and a run that a change of an exempt label stops, each leave
// what the form of one page at a time leaves.
func TestTheRareShapesOfARunWriteWhatAPageByPageRunWrote(t *testing.T) {
	sameRounds(t, "RARE", rareRounds(), []string{"done", "done", "done", "stopped"})
}

// TestAPageThatMakesItsTwinAloneIsSeenByThePagesAfterItInItsBatch: a page whose pair went after
// the preview makes a new twin, by itself, and a page below it later in the same batch goes below
// that twin, as it does page by page, though its plan was read before the twin was made.
func TestAPageThatMakesItsTwinAloneIsSeenByThePagesAfterItInItsBatch(t *testing.T) {
	sameRounds(t, "RAREMK", []round{gridRounds()[0], {before: func(g *gridWorld) {
		g.edit(g.writer, g.pages["Guide"], "Guide", para("the guide, second edition"))
		g.edit(g.writer, g.pages["Chapter"], "Chapter", para("the chapter, second edition"))
	}, afterPreview: func(g *gridWorld) {
		g.e.sql("DELETE FROM page_pairs WHERE draft_page_id = $1", g.pages["Guide"])
	}}}, []string{"done", "done"})
}
