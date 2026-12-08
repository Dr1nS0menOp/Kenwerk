// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"strings"
	"testing"
)

// The five page steps of PLT-176: rename, bring back, set the review date, ask for approval,
// and close the comments. Each goes through the method a person uses, as the rule's account.

// manualRule is a rule that a person starts by hand on a page.
func manualRule(actions ...map[string]any) map[string]any {
	return map[string]any{"trigger": map[string]any{"kind": "manual"}, "actions": actions}
}

// runByHand starts a rule on a page, lets the worker finish it, and returns how each step of
// its latest run ended, in order: its state, and after a colon its note when it has one.
func (u *user) runByHand(id, page string) []string {
	u.e.t.Helper()
	u.want(202, "POST", "/api/v1/rules/"+id+"/run", map[string]any{"page_id": page})
	u.e.settle()
	runs := u.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"].([]any)
	if len(runs) == 0 {
		u.e.t.Fatal("the rule did not run")
	}
	var ended []string
	steps, _ := runs[0].(map[string]any)["steps"].([]any)
	for _, step := range steps {
		state, _ := step.(map[string]any)["state"].(string)
		if note, _ := step.(map[string]any)["note"].(string); note != "" {
			state += ":" + note
		}
		ended = append(ended, state)
	}
	return ended
}

func TestARuleRenamesAPageAndTheTitleMayHoldValues(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Rename", manualRule(map[string]any{"type": "rename", "title": "Done: {page.title}"}))
	owner.runByHand(id, page)
	if e.count("SELECT count(*) FROM pages WHERE id = $1 AND title = 'Done: Plan'", page) != 1 {
		t.Fatalf("the page was not renamed")
	}
	if e.auditActions("page.renamed") != 1 {
		t.Fatal("the rename is not in the audit log")
	}
}

func TestARuleSetsTheReviewDateDaysAheadAndClearsIt(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	set := owner.rule(space, "Review", manualRule(map[string]any{"type": "set_review", "mode": "set", "days": 30}))
	owner.runByHand(set, page)
	if e.count("SELECT count(*) FROM pages WHERE id = $1 AND review_on = (now() AT TIME ZONE 'UTC')::date + 30", page) != 1 {
		t.Fatal("the review date is not 30 days from today, in UTC")
	}
	clear := owner.rule(space, "No review", manualRule(map[string]any{"type": "set_review", "mode": "clear"}))
	owner.runByHand(clear, page)
	if e.count("SELECT count(*) FROM pages WHERE id = $1 AND review_on IS NULL", page) != 1 {
		t.Fatal("the review date was not cleared")
	}
}

func TestARuleClosesAndOpensTheCommentsOfAPage(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	closing := owner.rule(space, "Close", manualRule(map[string]any{"type": "comments_closed", "mode": "close"}))
	owner.runByHand(closing, page)
	if e.count("SELECT count(*) FROM pages WHERE id = $1 AND comments_closed", page) != 1 {
		t.Fatal("the comments were not closed")
	}
	opening := owner.rule(space, "Open", manualRule(map[string]any{"type": "comments_closed", "mode": "open"}))
	owner.runByHand(opening, page)
	if e.count("SELECT count(*) FROM pages WHERE id = $1 AND NOT comments_closed", page) != 1 {
		t.Fatal("the comments were not opened")
	}
}

func TestARuleBringsBackAnArchivedPageAndLeavesOneThatIsNotArchived(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Bring back", manualRule(map[string]any{"type": "unarchive"}))
	if ended := owner.runByHand(id, page); len(ended) != 1 || ended[0] != "skipped:not_archived" {
		t.Fatalf("a page that is not archived: the steps ended %v, want it skipped as not_archived", ended)
	}
	owner.ok("POST", "/api/v1/pages/"+page+"/archive", map[string]any{})
	owner.runByHand(id, page)
	if e.count("SELECT count(*) FROM pages WHERE id = $1 AND archived_at IS NULL", page) != 1 {
		t.Fatal("the page is still in the archive")
	}
}

func TestARuleLeavesAPageInTheArchiveWhileThePageAboveItIsThere(t *testing.T) {
	e := newEnv(t)
	owner, _, space, parent := ruleTeam(t, e)
	child := owner.page(space, parent, "Child", "x")
	owner.ok("POST", "/api/v1/pages/"+child+"/archive", map[string]any{})
	owner.ok("POST", "/api/v1/pages/"+parent+"/archive", map[string]any{})
	id := owner.rule(space, "Bring back", manualRule(map[string]any{"type": "unarchive"}))
	if ended := owner.runByHand(id, child); len(ended) != 1 || ended[0] != "skipped:parent_archived" {
		t.Fatalf("the steps ended %v, want it skipped as parent_archived", ended)
	}
	if e.count("SELECT count(*) FROM pages WHERE id = $1 AND archived_at IS NOT NULL", child) != 1 {
		t.Fatal("the page was brought back without the page above it")
	}
}

func TestARuleAsksTheFixedApproversOfTheSpaceAboutThePublishedTextNotADraft(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	approver := secondManager(t, e, space, owner)
	owner.ok("PUT", "/api/v1/spaces/"+space+"/approvals", map[string]any{"required": true, "approvers": []string{approver.id}})
	// The account of the rule has a draft of its own, which is not what a rule may show.
	owner.ok("PUT", "/api/v1/pages/"+page+"/draft", map[string]any{"title": "Plan", "document": para("an unpublished secret"), "base_version": 1})
	id := owner.rule(space, "Ask", manualRule(map[string]any{"type": "ask_approval", "text": "Please look at {page.title}"}))
	if ended := owner.runByHand(id, page); len(ended) != 1 || ended[0] != "done" {
		t.Fatalf("the steps ended %v", ended)
	}
	if got := e.count(`SELECT count(*) FROM approval_rounds r JOIN approval_answers a ON a.round_id = r.id
		WHERE r.page_id = $1 AND r.status = 'open' AND a.user_id = $2 AND r.message = 'Please look at Plan'`, page, approver.id); got != 1 {
		t.Fatalf("%d open rounds ask the approver", got)
	}
	if e.count("SELECT count(*) FROM approval_rounds WHERE page_id = $1 AND document::text LIKE '%unpublished secret%'", page) != 0 {
		t.Fatal("the round asks about a draft")
	}
}

func TestARuleThatAsksForApprovalInASpaceWithoutApproversSkipsTheStep(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Ask", manualRule(map[string]any{"type": "ask_approval"}))
	if ended := owner.runByHand(id, page); len(ended) != 1 || ended[0] != "skipped:no_approvers" {
		t.Fatalf("the steps ended %v, want it skipped as no_approvers", ended)
	}
	if e.count("SELECT count(*) FROM approval_rounds") != 0 {
		t.Fatal("a round was opened for nobody")
	}
}

func TestTheCheckSaysWhatEachNewStepStillNeeds(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	for _, c := range []struct {
		action map[string]any
		code   string
	}{
		{map[string]any{"type": "rename"}, "give_new_title"},
		{map[string]any{"type": "set_review"}, "choose_review"},
		{map[string]any{"type": "set_review", "mode": "set"}, "give_review_days"},
		{map[string]any{"type": "set_review", "mode": "set", "days": 3651}, "give_review_days"},
		{map[string]any{"type": "comments_closed"}, "choose_comments"},
		{map[string]any{"type": "comments_closed", "mode": "shut"}, "choose_comments"},
		{map[string]any{"type": "set_property"}, "not_an_action"},
	} {
		out := owner.want(200, "POST", "/api/v1/spaces/"+space+"/rules/check", checkBody(manualRule(c.action)))
		if !strings.Contains(out, `"code":"`+c.code+`"`) {
			t.Errorf("%v: the check says %s, want %s", c.action, out, c.code)
		}
	}
	complete := manualRule(map[string]any{"type": "rename", "title": "x"}, map[string]any{"type": "unarchive"},
		map[string]any{"type": "ask_approval"}, map[string]any{"type": "set_review", "mode": "clear"},
		map[string]any{"type": "comments_closed", "mode": "open"})
	if out := owner.want(200, "POST", "/api/v1/spaces/"+space+"/rules/check", checkBody(complete)); strings.Contains(out, `"code"`) {
		t.Fatalf("a complete rule of the new steps has problems: %s", out)
	}
}

func TestTheCheckNamesTheDangerousStepsByPlace(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	definition := manualRule(map[string]any{"type": "add_label", "label": "x"}, map[string]any{"type": "archive"}, map[string]any{"type": "rename", "title": "y"},
		map[string]any{"type": "delete"})
	got := owner.ok("POST", "/api/v1/spaces/"+space+"/rules/check", checkBody(definition))["dangerous"].([]any)
	if len(got) != 2 || got[0].(map[string]any)["step"] != float64(1) || got[0].(map[string]any)["type"] != "archive" ||
		got[1].(map[string]any)["step"] != float64(3) || got[1].(map[string]any)["type"] != "delete" {
		t.Fatalf("the dangerous steps: %v", got)
	}
	safe := owner.ok("POST", "/api/v1/spaces/"+space+"/rules/check", checkBody(manualRule(map[string]any{"type": "add_label", "label": "x"})))
	if list, ok := safe["dangerous"].([]any); !ok || len(list) != 0 {
		t.Fatalf("a safe rule must say dangerous is an empty list: %v", safe["dangerous"])
	}
}
