// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"strings"
	"testing"
)

// Document control, wave DC6 of spec 116: the permission matrix of DOC-300. Every kind of
// person meets a page in every kind of state, on every read route a person has, and the
// expected answer is written out by hand: never computed through the rule it checks.

// What a person gets of a page on a route.
const (
	seesNothing  = "nothing"  // the page does not exist for them
	seesApproved = "approved" // the approved version
	seesWorking  = "working"  // the working version, which waits for review
)

// matrixPage is a controlled page in one kind of state. Its approved version holds
// "alpha<key>", its working version "beta<key>".
type matrixPage struct {
	id, key string
}

// matrixWorld holds a page in each kind of state, with a reviewer asked in the open round
// and a reviewer taken off it.
type matrixWorld struct {
	reviewWorld
	pages map[string]matrixPage
}

func newMatrixWorld(e *env) matrixWorld {
	e.t.Helper()
	w := matrixWorld{reviewWorld: newReviewWorld(e, "DMX"), pages: map[string]matrixPage{}}
	flow := w.workflowOf("Two reviewers", reviewedDef(review("all", 0, entry("user", w.r1.id), entry("user", w.r2.id))))
	page := func(kind string) matrixPage {
		p := matrixPage{key: kind}
		p.id = w.author.page(w.space, w.home, "Alpha "+kind, "alpha"+kind+" words")
		w.author.ok("PUT", "/api/v1/pages/"+p.id+"/workflow", map[string]any{"workflow_id": flow})
		w.pages[kind] = p
		return p
	}
	passReview := func(p matrixPage) {
		w.step(p.id, "submit")
		for _, r := range []*user{w.r1, w.r2} {
			if code, out := w.answer(r, p.id, "approve"); code != 200 {
				e.t.Fatalf("approving %s: %d %s", p.key, code, out)
			}
		}
	}
	working := func(p matrixPage) {
		w.publishAs(w.author, p.id, "Beta "+p.key, "beta"+p.key+" words", false)
	}

	// Never approved, in its start state: only the working version exists.
	never := page("never")
	working(never)

	draft := page("draft")
	passReview(draft)
	working(draft)

	inReview := page("review")
	passReview(inReview)
	working(inReview)
	w.step(inReview.id, "submit")
	w.admin.ok("POST", "/api/v1/pages/"+inReview.id+"/reviewers/"+w.r2.id+"/remove", map[string]any{"reason": "away for months"})

	// Approved twice, so the version approved first is obsolete.
	approved := page("approved")
	passReview(approved)
	w.publishAs(w.author, approved.id, "Gamma approved", "gammaapproved words", false)
	passReview(approved)

	rejected := page("rejected")
	passReview(rejected)
	working(rejected)
	w.step(rejected.id, "submit")
	if code, out := w.answer(w.r1, rejected.id, "changes"); code != 200 {
		e.t.Fatalf("asking for changes: %d %s", code, out)
	}

	withdrawn := page("withdrawn")
	passReview(withdrawn)
	w.step(withdrawn.id, "withdraw")
	return w
}

// views is what a person gets of a page on each read route.
func (w matrixWorld) views(u *user, p matrixPage) map[string]string {
	w.e.t.Helper()
	// The page approved twice holds "gamma" in the version approved second.
	of := func(text string) string {
		switch {
		case strings.Contains(text, "beta"+p.key):
			return seesWorking
		case strings.Contains(text, "gamma"+p.key), strings.Contains(text, "alpha"+p.key):
			return seesApproved
		}
		return seesNothing
	}
	got := map[string]string{}
	code, body := u.do("GET", "/api/v1/pages/"+p.id, nil)
	if code != 200 {
		body = ""
	}
	got["page"] = of(body)
	code, body = u.do("GET", "/api/v1/pages/"+p.id+"/export.md", nil)
	if code != 200 {
		body = ""
	}
	got["export"] = of(body)
	// The newest version a person reaches in the history.
	got["history"] = seesNothing
	if code, body := u.do("GET", "/api/v1/pages/"+p.id+"/versions", nil); code == 200 {
		got["history"] = seesApproved
		newest := 0
		for _, v := range decode(w.e.t, body)["versions"].([]any) {
			newest = max(newest, int(v.(map[string]any)["number"].(float64)))
		}
		if code, text := u.do("GET", fmt.Sprintf("/api/v1/pages/%s/versions/%d", p.id, newest), nil); code == 200 {
			got["history"] = of(text)
		}
	}
	got["tree"] = seesNothing
	for _, row := range u.ok("GET", "/api/v1/spaces/"+w.space+"/tree", nil)["pages"].([]any) {
		if r := row.(map[string]any); r["id"] == p.id {
			got["tree"] = of(strings.ToLower(strings.ReplaceAll(fmt.Sprint(r["title"]), " ", "")))
		}
	}
	// Search may find a page by a similar word, so what counts is the row it shows.
	got["search"] = seesNothing
	for _, word := range []string{"alpha" + p.key, "beta" + p.key, "gamma" + p.key} {
		if found, row := searchFinds(u, p.id, word); found && got["search"] != seesWorking {
			got["search"] = of(strings.ToLower(strings.ReplaceAll(fmt.Sprint(row["title"]), " ", "")) + " " + fmt.Sprint(row["excerpt"]))
		}
	}
	return got
}

// The band a reader sees tells nothing of the head: not its state, not its due date, not
// that a review runs (D6).
func bandHidesTheHead(t *testing.T, who string, band map[string]any) {
	t.Helper()
	if band["shows_working"] != false || band["in_review"] != false || band["due_at"] != nil || band["reviewing"] != false {
		t.Errorf("%s: the band tells of the head: %v", who, band)
	}
	if kind := band["state_kind"]; kind != "approved" {
		t.Errorf("%s: the band names a state of kind %v, not the approved one", who, kind)
	}
}

// TestWhoSeesWhichVersionOnEveryRoute is the matrix of DOC-300: reader, guest, author,
// administrator, reviewer and former reviewer, against every kind of state, on the page,
// its export, its history, the tree and search.
func TestWhoSeesWhichVersionOnEveryRoute(t *testing.T) {
	e := newEnv(t)
	w := newMatrixWorld(e)
	people := map[string]*user{"reader": w.reader, "guest": w.guest, "author": w.author, "administrator": w.admin,
		"reviewer": w.r1, "former reviewer": w.r2}
	// What each person gets, written out by hand. The withdrawn page shows its authors what
	// it held; the page approved twice shows everyone its second approved version.
	want := map[string]map[string]string{
		"reader":          {"never": seesNothing, "draft": seesApproved, "review": seesApproved, "approved": seesApproved, "rejected": seesApproved, "withdrawn": seesNothing},
		"guest":           {"never": seesNothing, "draft": seesApproved, "review": seesApproved, "approved": seesApproved, "rejected": seesApproved, "withdrawn": seesNothing},
		"former reviewer": {"never": seesNothing, "draft": seesApproved, "review": seesApproved, "approved": seesApproved, "rejected": seesApproved, "withdrawn": seesNothing},
		"reviewer":        {"never": seesNothing, "draft": seesApproved, "review": seesWorking, "approved": seesApproved, "rejected": seesApproved, "withdrawn": seesNothing},
		"author":          {"never": seesWorking, "draft": seesWorking, "review": seesWorking, "approved": seesApproved, "rejected": seesWorking, "withdrawn": seesApproved},
		"administrator":   {"never": seesWorking, "draft": seesWorking, "review": seesWorking, "approved": seesApproved, "rejected": seesWorking, "withdrawn": seesApproved},
	}
	// Routes where a reviewer keeps the ordinary rule: being asked opens the page and its
	// export, not the tree, search or history (DC2-11, DC3-9); the review panel shows them the
	// change.
	ordinaryForReviewers := map[string]bool{"tree": true, "search": true, "history": true}
	for who, u := range people {
		for kind, p := range w.pages {
			for route, got := range w.views(u, p) {
				expected := want[who][kind]
				if who == "reviewer" && ordinaryForReviewers[route] {
					expected = want["reader"][kind]
				}
				// The tree names a page by the title readers see, for its authors too: it is
				// one list for everyone, and the page itself shows authors the working title.
				if route == "tree" && expected == seesWorking && kind != "never" {
					expected = seesApproved
				}
				if got != expected {
					t.Errorf("%s, page %s, %s: sees %s, want %s", who, kind, route, got, expected)
				}
			}
		}
	}
	for _, who := range []string{"reader", "guest", "former reviewer"} {
		for _, kind := range []string{"draft", "review", "rejected"} {
			bandHidesTheHead(t, who+" on "+kind, w.control(people[who], w.pages[kind].id))
		}
	}
	// The version approved first is obsolete: only those who see history reach it.
	for who, u := range people {
		code, _ := u.do("GET", "/api/v1/pages/"+w.pages["approved"].id+"/versions/1", nil)
		if wantCode := map[bool]int{true: 200, false: 404}[who == "author" || who == "administrator"]; code != wantCode {
			t.Errorf("%s reaches the obsolete version with %d, want %d", who, code, wantCode)
		}
	}
}

// TestATokenAndMCPGetTheVersionOfTheirPerson is DOC-300 and DOC-550 for a token used
// through MCP: the reader's assistant gets the approved version, the author's the working one.
func TestATokenAndMCPGetTheVersionOfTheirPerson(t *testing.T) {
	e := newEnv(t)
	w := newMatrixWorld(e)
	p := w.pages["review"]
	for who, u := range map[string]*user{"reader": w.reader, "author": w.author} {
		client := e.mcpClient(assistantToken(u, []string{"content:read"}, ""), []string{"content:read"})
		text, failed := client.call("get_page", map[string]any{"page_id": p.id})
		hasWorking := strings.Contains(text, "beta"+p.key)
		if failed || hasWorking != (who == "author") || !strings.Contains(text, "lpha") && who == "reader" {
			t.Errorf("%s through MCP: failed %v, working %v: %.300s", who, failed, hasWorking, text)
		}
		never, _ := client.call("get_page", map[string]any{"page_id": w.pages["never"].id})
		if who == "reader" && strings.Contains(never, "betanever") {
			t.Errorf("a reader's assistant reads a page never approved: %.300s", never)
		}
	}
}
