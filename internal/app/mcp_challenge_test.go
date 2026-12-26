// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/ids"
)

// The challenge of /mcp (spec 129, section 8 and D63): a tool call or a resource read that lacks
// scopes is refused with every granular scope it needs in one challenge, and the body names those
// that are lacking.

// mcpMessage sends one message of revision 2026-07-28 to /mcp as token. name is the tool or the
// address the message names, which the protocol repeats in a header.
func (e *env) mcpMessage(token, method, name string, params map[string]any) (scopeRefusal, string) {
	e.t.Helper()
	meta := map[string]any{}
	if err := json.Unmarshal([]byte(requestMeta), &meta); err != nil {
		e.t.Fatal(err)
	}
	params["_meta"] = meta
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": method, "params": params})
	if err != nil {
		e.t.Fatal(err)
	}
	resp, out := e.do(e.client(), "POST", "/mcp", string(body), "Authorization", "Bearer "+token,
		"Accept", "application/json, text/event-stream", "Mcp-Protocol-Version", "2026-07-28", "Mcp-Method", method, "Mcp-Name", name)
	r := scopeRefusal{status: resp.StatusCode, challenge: resp.Header.Get("WWW-Authenticate")}
	_ = json.Unmarshal([]byte(out), &r)
	return r, out
}

func (e *env) toolCall(token, tool string) scopeRefusal {
	e.t.Helper()
	r, _ := e.mcpMessage(token, "tools/call", tool, map[string]any{"name": tool,
		"arguments": map[string]any{"page_id": ids.New().String()}})
	return r
}

const challengeStart = `Bearer error="insufficient_scope", scope="`

func (r scopeRefusal) isChallengeFor(scopes string) bool {
	return r.status == http.StatusForbidden && strings.HasPrefix(r.challenge, challengeStart+scopes+`"`) &&
		strings.Contains(r.challenge, `resource_metadata="http://localhost/.well-known/oauth-protected-resource/mcp"`)
}

func TestAToolOfSeveralRoutesIsRefusedWithEveryScopeItLacksInOneChallenge(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token := assistantToken(w.owner, []string{"comment:read"}, "")
	got := e.toolCall(token, "update_page")
	if !got.isChallengeFor("page:read page:write") || got.Error.Code != "token_read_only" ||
		got.Error.Scope != "page:read page:write" || got.Error.ClassicScope != "content:read content:write" {
		t.Fatalf("update_page without either: %+v", got)
	}
	refused, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: "token.refused", Limit: 10})
	if err != nil || len(refused) != 1 {
		t.Fatalf("%d refusals in the audit log (%v), want one for the call", len(refused), err)
	}
	if d := refused[0].Details; d["scope"] != "page:read page:write" || d["classic_scope"] != "content:read content:write" {
		t.Errorf("the refusal in the audit log does not name every scope that is lacking: %v", d)
	}
}

// TestTheChallengeNamesAllAToolNeedsAndTheBodyWhatIsLacking (D63).
func TestTheChallengeNamesAllAToolNeedsAndTheBodyWhatIsLacking(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token := assistantToken(w.owner, []string{"page:read", "comment:write"}, "")
	got := e.toolCall(token, "update_page")
	if !got.isChallengeFor("page:read page:write") || got.Error.Scope != "page:write" || got.Error.Code != "token_scope" || got.Error.ClassicScope != "content:write" ||
		got.Error.Message != "This token lacks the scope page:write (part of content:write)." {
		t.Fatalf("update_page with page:read: %+v", got)
	}
	if n := e.auditActions("token.refused"); n != 1 {
		t.Errorf("%d refusals in the audit log, want one for the call", n)
	}
}

func TestAConnectionOfAnAppIsChallengedAsAToken(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	conn := e.registerApp(root).connect(root, []string{"content:read"}, nil)
	if got := e.toolCall(conn.access, "rename_page"); !got.isChallengeFor("page:write") {
		t.Fatalf("a connection that reads calls rename_page: %+v", got)
	}
}

func TestAResourceWithoutItsScopeIsChallenged(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token := assistantToken(w.owner, []string{"page:read"}, "")
	for uri, scope := range map[string]string{"kenwerk://spaces/" + w.space + "/tree": "space:read"} {
		got, out := e.mcpMessage(token, "resources/read", uri, map[string]any{"uri": uri})
		if !got.isChallengeFor(scope) {
			t.Errorf("%s: %+v %s", uri, got, out)
		}
	}
	uri := "kenwerk://pages/" + w.page
	if got, out := e.mcpMessage(token, "resources/read", uri, map[string]any{"uri": uri}); got.status != http.StatusOK ||
		!strings.Contains(out, "Scoped") {
		t.Errorf("the page resource with page:read: %d %s", got.status, out)
	}
}

func TestOnlyAMissingScopeIsChallenged(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token := assistantToken(w.owner, []string{"page:read"}, "")
	for _, tool := range []string{"get_page", "call_api", "get_pending_action", "no_such_tool", "page:write"} {
		if got := e.toolCall(token, tool); got.status == http.StatusForbidden || got.challenge != "" {
			t.Errorf("%s: %+v", tool, got)
		}
	}
	// On a read-only instance a scope that changes would not help, so no client is told to ask for it.
	root := admin(e)
	root.ok("PUT", "/api/v1/admin/settings/assistants", map[string]any{"mode": "read_only"})
	if got := e.toolCall(token, "rename_page"); got.status == http.StatusForbidden || got.challenge != "" {
		t.Errorf("rename_page on a read-only instance: %+v", got)
	}
	if got := e.toolCall(token, "list_comments"); !got.isChallengeFor("comment:read") {
		t.Errorf("list_comments on a read-only instance: %+v", got)
	}
}

// TestAnAppThatAsksForWhatTheChallengeNamesCanThenCallTheTool: a client of revision 2025-11-25
// may ask for exactly the scopes of the challenge, and must not lose by it what the call needs.
func TestAnAppThatAsksForWhatTheChallengeNamesCanThenCallTheTool(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	first := app.connect(root, []string{"content:read"}, nil)
	refused := e.toolCall(first.access, "update_page")
	asked, _, found := strings.Cut(strings.TrimPrefix(refused.challenge, challengeStart), `"`)
	if refused.status != http.StatusForbidden || !found {
		t.Fatalf("update_page with content:read: %+v", refused)
	}
	query, _, offered, _ := connectAsking(root, app, asked)
	code := answer(t, decide(root, query, true, offered, nil)).Get("code")
	status, tokens := e.exchange(app.codeForm(code))
	if status != http.StatusOK {
		t.Fatalf("the exchange of a code: %d %v", status, tokens)
	}
	access, _ := tokens["access_token"].(string)
	if got := e.toolCall(access, "update_page"); got.status != http.StatusOK || got.challenge != "" {
		t.Fatalf("update_page after asking for %q: %+v", asked, got)
	}
}

// TestARefusedReadIsNotCountedAsAChange: the refusal counts as the request the tool would have
// made, so refused reads leave the changes of the minute alone.
func TestARefusedReadIsNotCountedAsAChange(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token := assistantToken(w.owner, []string{"page:read", "page:write"}, "")
	for range 120 {
		if got := e.toolCall(token, "list_comments"); got.status != http.StatusForbidden {
			t.Fatalf("list_comments: %+v", got)
		}
	}
	got, out := e.mcpMessage(token, "tools/call", "rename_page",
		map[string]any{"name": "rename_page", "arguments": map[string]any{"page_id": w.page, "title": "Renamed"}})
	if got.status != http.StatusOK || strings.Contains(out, `"isError":true`) {
		t.Fatalf("a change after 120 refused reads: %d %s", got.status, out)
	}
}

// TestAChallengedCallCountsAgainstTheLimitsOfTheToken: a refusal at /mcp stands for the request
// the tool would have made, so an assistant cannot repeat it without end.
func TestAChallengedCallCountsAgainstTheLimitsOfTheToken(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token := assistantToken(w.owner, []string{"page:read"}, "")
	for range 20 {
		if got := e.toolCall(token, "delete_page"); !got.isChallengeFor("page:delete") {
			t.Fatalf("before the limit: %+v", got)
		}
	}
	if got := e.toolCall(token, "delete_page"); got.status != http.StatusTooManyRequests {
		t.Fatalf("the 21st refused delete: %+v", got)
	}
}

// TestAMessageOverTheLimitIsRefusedAsBefore: looking for missing scopes leaves the limit of a
// message to the server of the protocol.
func TestAMessageOverTheLimitIsRefusedAsBefore(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token := assistantToken(w.owner, []string{"page:read"}, "")
	got, out := e.mcpMessage(token, "tools/call", "rename_page",
		map[string]any{"name": "rename_page", "arguments": map[string]any{"title": strings.Repeat("a", 8<<20)}})
	if got.status/100 != 4 || got.status == http.StatusForbidden || got.challenge != "" {
		t.Fatalf("a message of more than 8 MB: %d %.200s", got.status, out)
	}
}

func TestAGranularReadOnlyAssistantIsOfferedOnlyReadToolsItCanUse(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	c := e.httpMCPClient(assistantToken(w.owner, []string{"page:read", "comment:read", "installation:read"}, ""))
	names := toolNames(c.tools())
	want := []string{"search", "get_page", "list_comments", "describe_api", "call_api", "get_pending_action"}
	for _, name := range want {
		if !slices.Contains(names, name) {
			t.Errorf("%s is missing: %v", name, names)
		}
	}
	for _, name := range []string{"update_page", "add_comment", "list_spaces", "list_labels", "rename_page"} {
		if slices.Contains(names, name) {
			t.Errorf("%s is offered without its scope", name)
		}
	}
	for _, tool := range c.tools() {
		if !tool.Annotations.ReadOnlyHint {
			t.Errorf("a granular read-only token is offered %s", tool.Name)
		}
	}
	listed, failed := c.call("describe_api", map[string]any{"tag": "pages"})
	if failed || !strings.Contains(listed, `"page:read"`) || strings.Contains(listed, `"page:write"`) {
		t.Errorf("describe_api: %s", listed)
	}
}

// TestDescribeAPILeavesOutTheRoutesOfAConnectedTool: linking a Nextcloud account and checking the
// connection happen in the person's own browser (spec 129, D32), whatever an assistant holds.
func TestDescribeAPILeavesOutTheRoutesOfAConnectedTool(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	c := e.httpMCPClient(assistantToken(w.owner, []string{"content:read", "content:write", "account:read", "account:write",
		"admin:read", "admin:write"}, ""))
	for _, tag := range []string{"me", "admin"} {
		listed, failed := c.call("describe_api", map[string]any{"tag": tag})
		if failed || !strings.Contains(listed, "/api/v1/"+tag+"/") {
			t.Fatalf("describe_api of %s: %s", tag, listed)
		}
		for _, path := range []string{"/api/v1/me/tools", "tool-connections/{id}/check"} {
			if strings.Contains(listed, path) {
				t.Errorf("describe_api of %s lists %s", tag, path)
			}
		}
	}
}

// TestTheRefusalsOfAConnectionAreRecordedOnceAMinute: a connection of an app counts as a token does.
func TestTheRefusalsOfAConnectionAreRecordedOnceAMinute(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	first, second := app.connect(root, []string{"content:read"}, nil), app.connect(root, []string{"content:read"}, nil)
	for _, access := range []string{first.access, first.access, second.access, first.access} {
		if got := e.toolCall(access, "rename_page"); !got.isChallengeFor("page:write") {
			t.Fatalf("rename_page: %+v", got)
		}
	}
	if n := e.auditActions("token.refused"); n != 2 {
		t.Errorf("%d refusals in the audit log, want one per connection", n)
	}
}
