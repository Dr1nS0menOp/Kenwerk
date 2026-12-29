// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/blocks"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

func liveBlock(kind string, settings map[string]any) any {
	return map[string]any{"type": "dynamic", "attrs": map[string]any{"kind": kind, "settings": settings}}
}

func (u *user) pageOfBlocks(space string, parent any, title string, content ...any) string {
	u.e.t.Helper()
	id := u.page(space, parent, title, "x")
	u.publish(id, title, 1, map[string]any{"type": "doc", "content": content})
	return id
}

func blockAnswers(t *testing.T, raw string) []blocks.OnPage {
	t.Helper()
	var out struct {
		Blocks []blocks.OnPage `json:"blocks"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out.Blocks
}

// The answers of the live blocks of a page are a list like any other: whoever reads them sees what
// the page itself would show them, and nothing of a page that is hidden from them.
func TestTheBlockAnswersOfAPageAreThoseOfItsReader(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	reader := e.user("reader@example.com", identity.PermUseProduct)
	stranger := e.user("stranger@example.com", identity.PermUseProduct)
	space, home := owner.space("ENG")
	owner.grant(space, "user", reader.id, permissions.TemplateViewer)
	owner.page(space, home, "Open page", "open words")
	secret := owner.page(space, home, "Secret page", "secret words")
	owner.restrict(secret, "view", owner.id)
	page := owner.pageOfBlocks(space, home, "Report", liveBlock("child_pages", map[string]any{"page": home}),
		liveBlock("embedded_page", map[string]any{"page": secret}), liveBlock("toc", nil))
	path := "/api/v1/pages/" + page + "/block-answers"

	got := reader.want(200, "GET", path, nil)
	if strings.Contains(got, "Secret page") || strings.Contains(got, "secret words") || !strings.Contains(got, "Open page") {
		t.Errorf("a reader got %s", got)
	}
	if list := blockAnswers(t, got); len(list) != 3 || list[0].Kind != "child_pages" || list[1].Answer.Document != nil || list[2].NoAnswer != blocks.NoAnswerBrowser {
		t.Errorf("the blocks are not in the order of the text: %s", got)
	}
	if got := owner.want(200, "GET", path, nil); !strings.Contains(got, "Secret page") || !strings.Contains(got, "secret words") {
		t.Errorf("the owner misses their own page: %s", got)
	}
	stranger.want(404, "GET", path, nil)
}

// A draft is its writer's own work: the answers follow the text that is published.
func TestBlockAnswersLeaveADraftOut(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := owner.space("ENG")
	page := owner.pageOfBlocks(space, home, "Report", liveBlock("breadcrumbs", nil))
	draft := map[string]any{"type": "doc", "content": []any{liveBlock("recent_changes", nil), liveBlock("breadcrumbs", nil)}}
	owner.ok("PUT", "/api/v1/pages/"+page+"/draft", map[string]any{"title": "Report", "document": draft, "base_version": 2})
	got := owner.want(200, "GET", "/api/v1/pages/"+page+"/block-answers", nil)
	if list := blockAnswers(t, got); len(list) != 1 || list[0].Kind != "breadcrumbs" {
		t.Errorf("the draft is answered: %s", got)
	}
}

// A credential reads what its scopes and its spaces allow, also inside a block.
func TestBlockAnswersStayInsideTheCredential(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := owner.space("ENG")
	other, _ := owner.space("OPS")
	elsewhere := owner.page(other, nil, "Elsewhere", "words of elsewhere")
	page := owner.pageOfBlocks(space, home, "Report", liveBlock("recent_changes", nil), liveBlock("embedded_page", map[string]any{"page": elsewhere}),
		liveBlock("my_tasks", nil), liveBlock("people_list", map[string]any{"people": []any{"owner@example.com"}}),
		liveBlock("contributors", map[string]any{"kinds": []any{"versions", "watchers"}}))
	path := "/api/v1/pages/" + page + "/block-answers"

	limited := e.tokenWith(owner, []string{"page:read", "task:read", "person:read", "watch:read"}, space)
	status, got := e.bearer("GET", path, limited, "")
	if status != http.StatusOK || strings.Contains(strings.ToLower(got), "elsewhere") || !strings.Contains(got, "Report") {
		t.Errorf("a token for one space got %d %s", status, got)
	}

	status, got = e.bearer("GET", path, e.tokenWith(owner, []string{"page:read"}, ""), "")
	list := blockAnswers(t, got)
	if status != http.StatusOK || len(list) != 5 || list[0].Answer == nil || list[1].Answer == nil {
		t.Fatalf("a token that reads pages got %d %s", status, got)
	}
	wantScopeMissing(t, list, map[int]string{2: "task:read", 3: "person:read", 4: "watch:read"})
	if status, got := e.bearer("GET", path, e.tokenWith(owner, []string{"space:read"}, ""), ""); status != http.StatusForbidden {
		t.Errorf("without page:read: %d %s", status, got)
	}
}

// wantScopeMissing checks that each block at a key has no answer, and names the scope it needs.
func wantScopeMissing(t *testing.T, list []blocks.OnPage, scopes map[int]string) {
	t.Helper()
	for i, scope := range scopes {
		if list[i].Answer != nil || list[i].NoAnswer != blocks.NoAnswerScope || list[i].Scope != scope {
			t.Errorf("%s without %s: %+v", list[i].Kind, scope, list[i])
		}
	}
}

// One request for a page full of blocks costs a bounded number of queries and bytes.
func TestBlockAnswersAreBounded(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := owner.space("ENG")
	for range 22 {
		owner.page(space, home, "Child", "x")
	}
	content := []any{liveBlock("page_tree", map[string]any{"page": home})}
	for range 60 {
		content = append(content, liveBlock("breadcrumbs", nil))
	}
	page := owner.pageOfBlocks(space, home, "Many", content...)
	list := blockAnswers(t, owner.want(200, "GET", "/api/v1/pages/"+page+"/block-answers", nil))
	if len(list) != 61 || len(list[0].Answer.Rows) != 20 || !list[0].More {
		t.Fatalf("%d blocks, the first %+v", len(list), list[0])
	}
	if list[39].Answer == nil || list[40].NoAnswer != blocks.NoAnswerLimit || list[60].NoAnswer != blocks.NoAnswerLimit {
		t.Errorf("the limit is not at 40 blocks: %+v %+v", list[39], list[40])
	}

	owner.wantPagesInPagesBounded(space, home, page)
}

// Pages that show pages count each time one is read.
func (u *user) wantPagesInPagesBounded(space, home, page string) {
	u.e.t.Helper()
	inner := make([]any, 45)
	for i := range inner {
		inner[i] = liveBlock("embedded_page", map[string]any{"page": page})
	}
	wide := u.pageOfBlocks(space, home, "Wide", inner...)
	nest := u.pageOfBlocks(space, home, "Nest", liveBlock("embedded_page", map[string]any{"page": wide}), liveBlock("breadcrumbs", nil))
	got := u.want(200, "GET", "/api/v1/pages/"+nest+"/block-answers", nil)
	if list := blockAnswers(u.e.t, got); !strings.Contains(got, "More pages are shown here than one answer holds") || len(list) != 2 || list[1].NoAnswer != blocks.NoAnswerLimit {
		u.e.t.Errorf("an answer of many pages is not bounded: %.600s", got)
	}
}

// largeText is a paragraph for each 100,000 bytes, behind a part with a name and the words "kept words".
func largeText(paragraphs int) []any {
	words := map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "kept words"}}}
	content := []any{map[string]any{"type": "excerpt", "attrs": map[string]any{"name": "intro"}, "content": []any{words}}}
	for range paragraphs {
		content = append(content, map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": strings.Repeat("x", 100_000)}}})
	}
	return content
}

// One request reads the texts of included pages up to a total, also where it shows little of them, and
// what is too much says nothing about a page its reader may not see.
func TestTheTextsOfIncludedPagesAreBoundedTogether(t *testing.T) {
	const tooMuch = "hold more text than one answer reads"
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	reader := e.user("reader@example.com", identity.PermUseProduct)
	space, home := owner.space("ENG")
	owner.grant(space, "user", reader.id, permissions.TemplateViewer)
	large, hidden := owner.pageOfBlocks(space, home, "Large", largeText(8)...), owner.pageOfBlocks(space, home, "Hidden", largeText(8)...)
	owner.restrict(hidden, "view", owner.id)
	part := func(page string) any { return liveBlock("show_excerpt", map[string]any{"page": page, "name": "intro"}) }

	holder := owner.pageOfBlocks(space, home, "Holder", part(large), part(large), part(large), part(large), part(hidden))
	page := owner.pageOfBlocks(space, home, "Report", liveBlock("embedded_page", map[string]any{"page": holder}), part(hidden))
	got := reader.want(200, "GET", "/api/v1/pages/"+page+"/block-answers", nil)
	if strings.Count(got, "kept words") != 2 || strings.Count(got, tooMuch) != 2 {
		t.Errorf("not two texts and two messages: %.900s", got)
	}
	if list := blockAnswers(t, got); len(list) != 2 || list[1].Answer == nil || list[1].Answer.Document != nil {
		t.Errorf("a hidden page is told apart: %.900s", got)
	}

	// An answer that is refused for its size was read all the same.
	whole := liveBlock("embedded_page", map[string]any{"page": large})
	page = owner.pageOfBlocks(space, home, "Whole", whole, whole, part(large))
	got = owner.want(200, "GET", "/api/v1/pages/"+page+"/block-answers", nil)
	if list := blockAnswers(t, got); len(list) != 3 || list[0].NoAnswer != blocks.NoAnswerLimit || strings.Contains(got, "kept words") || !strings.Contains(got, tooMuch) {
		t.Errorf("texts that were refused are not counted: %.900s", got)
	}
}

// The browser asks for one block at a time, and that block has the same limit on the pages in it.
func TestABlockThatShowsTooMuchOfOtherPagesIsRefused(t *testing.T) {
	const notShown = "This block could not be shown."
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := owner.space("ENG")
	large, small := owner.pageOfBlocks(space, home, "Large", largeText(8)...), owner.pageOfBlocks(space, home, "Small", largeText(0)...)
	holding := func(title, page string, times int) map[string]any {
		var content []any
		for range times {
			content = append(content, liveBlock("show_excerpt", map[string]any{"page": page, "name": "intro"}))
		}
		return map[string]any{"page_id": home, "settings": map[string]any{"page": owner.pageOfBlocks(space, home, title, content...)}}
	}
	const path = "/api/v1/blocks/embedded_page"
	if got := owner.want(200, "POST", path, holding("Two", large, 2)); strings.Count(got, "kept words") != 2 {
		t.Errorf("two large pages: %.300s", got)
	}
	if got := owner.want(413, "POST", path, holding("Three", large, 3)); !strings.Contains(got, notShown) {
		t.Errorf("three large pages: %.300s", got)
	}
	if got := owner.want(200, "POST", path, holding("Many", small, 199)); strings.Count(got, "kept words") != 199 {
		t.Errorf("199 small pages: %.300s", got)
	}
	if got := owner.want(413, "POST", path, holding("Too many", small, 200)); !strings.Contains(got, notShown) {
		t.Errorf("200 small pages and the one around them: %.300s", got)
	}
}

// A page can hold more blocks than an answer names, and more people than it looks up.
func TestBlockAnswersNameTheFirstBlocksAndPeople(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := owner.space("ENG")
	var many []any
	for range 230 {
		many = append(many, liveBlock("toc", nil))
	}
	page := owner.pageOfBlocks(space, home, "Many", many...)
	got := owner.want(200, "GET", "/api/v1/pages/"+page+"/block-answers", nil)
	if list := blockAnswers(t, got); len(list) != 200 || !strings.Contains(got, `"left_out":30`) {
		t.Errorf("%d blocks: %.300s", len(list), got)
	}

	var people []any
	for range 45 {
		people = append(people, "owner@example.com")
	}
	page = owner.pageOfBlocks(space, home, "Team", liveBlock("people_list", map[string]any{"people": people}), liveBlock("breadcrumbs", nil))
	got = owner.want(200, "GET", "/api/v1/pages/"+page+"/block-answers", nil)
	list := blockAnswers(t, got)
	if len(list) != 2 || list[0].Answer == nil || len(list[0].Answer.People) != 20 || !list[0].More || list[1].Answer == nil {
		t.Errorf("a long list of people: %.600s", got)
	}
}
