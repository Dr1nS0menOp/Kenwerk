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
	for i, scope := range map[int]string{2: "task:read", 3: "person:read", 4: "watch:read"} {
		if list[i].Answer != nil || list[i].NoAnswer != blocks.NoAnswerScope || list[i].Scope != scope {
			t.Errorf("%s without %s: %+v", list[i].Kind, scope, list[i])
		}
	}
	if status, got := e.bearer("GET", path, e.tokenWith(owner, []string{"space:read"}, ""), ""); status != http.StatusForbidden {
		t.Errorf("without page:read: %d %s", status, got)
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

	// Pages that show pages count each time one is read.
	inner := make([]any, 45)
	for i := range inner {
		inner[i] = liveBlock("embedded_page", map[string]any{"page": page})
	}
	wide := owner.pageOfBlocks(space, home, "Wide", inner...)
	nest := owner.pageOfBlocks(space, home, "Nest", liveBlock("embedded_page", map[string]any{"page": wide}), liveBlock("breadcrumbs", nil))
	got := owner.want(200, "GET", "/api/v1/pages/"+nest+"/block-answers", nil)
	if list := blockAnswers(t, got); !strings.Contains(got, "More pages are shown here than one answer holds") || len(list) != 2 || list[1].NoAnswer != blocks.NoAnswerLimit {
		t.Errorf("an answer of many pages is not bounded: %.600s", got)
	}
}
