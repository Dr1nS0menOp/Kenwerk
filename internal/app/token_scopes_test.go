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
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
)

// Scopes for tokens in two styles, classic and granular (spec 129, wave TK2).

// scopeRefusal is what a call refused for scope answers.
type scopeRefusal struct {
	status    int
	challenge string
	Error     struct {
		Code         string `json:"code"`
		Message      string `json:"message"`
		Scope        string `json:"scope"`
		ClassicScope string `json:"classic_scope"`
	} `json:"error"`
}

func (e *env) refusalOf(method, path, token, body string) scopeRefusal {
	e.t.Helper()
	resp, out := e.do(e.client(), method, path, body, "Authorization", "Bearer "+token, "Content-Type", "application/json")
	r := scopeRefusal{status: resp.StatusCode, challenge: resp.Header.Get("WWW-Authenticate")}
	_ = json.Unmarshal([]byte(out), &r)
	return r
}

// madeToken makes a token of u through the API with these scopes, and answers its secret and
// what the API said about it.
func madeToken(u *user, body map[string]any) (string, map[string]any) {
	u.e.t.Helper()
	body["name"] = "scopes"
	made := u.ok("POST", "/api/v1/me/tokens", body)
	return made["secret"].(string), made["token"].(map[string]any)
}

// scopeWorld is a person with a page, and the person's tokens in both styles.
type scopeWorld struct {
	owner       *user
	space, page string
}

func (e *env) scopeWorld() scopeWorld {
	e.t.Helper()
	w := scopeWorld{owner: e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)}
	w.space, _ = w.owner.space("SCO")
	w.page = w.owner.page(w.space, nil, "Scoped", "x")
	return w
}

func TestARefusalForAMissingScopeNamesTheGranularScopeAndTheClassicOne(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token, _ := madeToken(w.owner, map[string]any{"scopes": []string{"page:read", "comment:write"}})
	got := e.refusalOf("PATCH", "/api/v1/pages/"+w.page, token, `{"title":"x"}`)
	if got.status != 403 || got.Error.Code != "token_scope" || got.Error.Scope != "page:write" || got.Error.ClassicScope != "content:write" {
		t.Fatalf("the refusal: %+v", got)
	}
	if got.challenge != `Bearer error="insufficient_scope", scope="page:write"` {
		t.Errorf("the challenge names %q, want the granular scope", got.challenge)
	}
	if got.Error.Message != "This token lacks the scope page:write (part of content:write)." {
		t.Errorf("the message: %q", got.Error.Message)
	}
}

func TestATokenThatChangesNothingIsToldItCanOnlyReadAndWhichScopeItLacks(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token, _ := madeToken(w.owner, map[string]any{"scopes": []string{"page:read", "comment:read"}})
	got := e.refusalOf("POST", "/api/v1/pages/"+w.page+"/comments", token, `{"body":{"type":"doc","content":[]}}`)
	if got.Error.Code != "token_read_only" || got.Error.Scope != "comment:write" || got.Error.ClassicScope != "content:write" ||
		!strings.Contains(got.Error.Message, "can only read") || !strings.Contains(got.Error.Message, "comment:write") {
		t.Fatalf("the refusal of a token that only reads: %+v", got)
	}
}

// TestRefusalsThatAreNotForScopeNameNoScope: the person's own refusals, a missing object and the
// space limit never name a scope (spec 129, section 8).
func TestRefusalsThatAreNotForScopeNameNoScope(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	every, _ := madeToken(w.owner, map[string]any{"scopes": []string{"page:read", "admin.settings:read"}})
	limited, _ := madeToken(w.owner, map[string]any{"scopes": []string{"space:manage"}, "spaces": []string{w.space}})
	for why, got := range map[string]scopeRefusal{
		"a person who is no administrator": e.refusalOf("GET", "/api/v1/admin/features", every, ""),
		"a page that does not exist":       e.refusalOf("GET", "/api/v1/pages/"+ids.New().String(), every, ""),
		"a token limited to a space":       e.refusalOf("POST", "/api/v1/spaces", limited, `{"key":"NEW","name":"New"}`),
	} {
		if got.status/100 != 4 || got.Error.Scope != "" || got.Error.ClassicScope != "" || strings.Contains(got.challenge, "insufficient_scope") {
			t.Errorf("%s: %+v", why, got)
		}
	}
}

func TestAGranularTokenAddsACommentButMayNotEditThePage(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token, made := madeToken(w.owner, map[string]any{"scopes": []string{"comment:write", "page:read"}})
	if made["style"] != "granular" || !slices.Equal(anyStrings(made["scopes"]), []string{"page:read", "comment:write"}) {
		t.Fatalf("the token as made: %v", made)
	}
	if status, out := e.bearer("GET", "/api/v1/pages/"+w.page, token, ""); status != 200 {
		t.Fatalf("a granular token with page:read reads the page: %d %s", status, out)
	}
	body, _ := json.Marshal(map[string]any{"body": commentBody("by a granular token")})
	if status, out := e.bearer("POST", "/api/v1/pages/"+w.page+"/comments", token, string(body)); status/100 != 2 {
		t.Fatalf("a granular token with comment:write comments: %d %s", status, out)
	}
	if got := e.refusalOf("PATCH", "/api/v1/pages/"+w.page, token, `{"title":"x"}`); got.Error.Scope != "page:write" {
		t.Fatalf("a granular token edits the page: %+v", got)
	}
	if got := e.refusalOf("GET", "/api/v1/spaces/"+w.space+"/tree", token, ""); got.Error.Scope != "space:read" {
		t.Fatalf("page:read reaches the tree of a space: %+v", got)
	}
}

func TestATokenMayHoldBothStyles(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token, made := madeToken(w.owner, map[string]any{"scopes": []string{"comment:write", "content:read"}})
	if made["style"] != "mixed" {
		t.Fatalf("a token of both styles is %v", made["style"])
	}
	if status, _ := e.bearer("GET", "/api/v1/spaces/"+w.space+"/tree", token, ""); status != 200 {
		t.Fatal("content:read does not reach the tree")
	}
	body, _ := json.Marshal(map[string]any{"body": commentBody("mixed")})
	if status, out := e.bearer("POST", "/api/v1/pages/"+w.page+"/comments", token, string(body)); status/100 != 2 {
		t.Fatalf("comment:write does not comment: %d %s", status, out)
	}
	if got := e.refusalOf("DELETE", "/api/v1/pages/"+w.page, token, ""); got.Error.Scope != "page:delete" || got.Error.ClassicScope != "content:delete" {
		t.Fatalf("a mixed token deletes: %+v", got)
	}
}

func anyStrings(v any) []string {
	var out []string
	for _, s := range v.([]any) {
		out = append(out, s.(string))
	}
	return out
}

func TestMakingATokenRefusesAScopeItMayNotHold(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	admin := e.user("admin@example.com", identity.PermUseProduct, identity.PermAdministrator)
	for why, c := range map[string]struct {
		u    *user
		body map[string]any
	}{
		"a name typed wrong":                   {w.owner, map[string]any{"scopes": []string{"comment:writ"}}},
		"a classic name in capitals":           {w.owner, map[string]any{"scopes": []string{"Content:Read"}}},
		"the audit log":                        {admin, map[string]any{"scopes": []string{"admin.audit:read"}}},
		"Administration limited to a space":    {w.owner, map[string]any{"scopes": []string{"admin.users:read"}, "spaces": []string{w.space}}},
		"the mark of routes no token reaches":  {w.owner, map[string]any{"scopes": []string{"none"}}},
		"the mark of routes every token knows": {w.owner, map[string]any{"scopes": []string{"any"}}},
	} {
		c.body["name"] = "x"
		if status, out := c.u.do("POST", "/api/v1/me/tokens", c.body); status != 400 {
			t.Errorf("%s: %d %s", why, status, out)
		}
	}
	_, out := w.owner.do("POST", "/api/v1/me/tokens", map[string]any{"name": "x", "scopes": []string{"comment:writ"}})
	if !strings.Contains(out, "comment:write") || !strings.Contains(out, "spaces:manage") {
		t.Errorf("the refusal does not list what may be chosen: %s", out)
	}
}

func TestAStoredNameTheServerDoesNotKnowHoldsNothing(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token := e.tokenWith(w.owner, []string{"page:reed", "admin.everything:write", "content"}, "")
	for _, path := range []string{"/api/v1/pages/" + w.page, "/api/v1/spaces", "/api/v1/me"} {
		if got := e.refusalOf("GET", path, token, ""); got.status != 403 || got.Error.Scope == "" {
			t.Errorf("%s with unknown names: %+v", path, got)
		}
	}
	if _, out := e.bearer("GET", "/api/v1/me/credential", token, ""); !strings.Contains(out, `"granular":[]`) {
		t.Errorf("unknown names hold something: %s", out)
	}
}

func TestACredentialShowsItsGranularScopesAndStyle(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	old := e.tokenWith(w.owner, []string{"read"}, "")
	var view struct {
		Scopes, Granular []string
		Style            string
	}
	_, out := e.bearer("GET", "/api/v1/me/credential", old, "")
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		t.Fatal(err)
	}
	if view.Style != "classic" || len(view.Granular) != 22 || !slices.Equal(view.Scopes, []string{"content:read", "people:read", "account:read"}) {
		t.Fatalf("a token of the older word read: %s", out)
	}
	granular, _ := madeToken(w.owner, map[string]any{"scopes": []string{"comment:write"}})
	_, out = e.bearer("GET", "/api/v1/me/credential", granular, "")
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		t.Fatal(err)
	}
	if view.Style != "granular" || !slices.Equal(view.Granular, []string{"comment:write"}) {
		t.Fatalf("a granular token: %s", out)
	}
	_, out = w.owner.do("GET", "/api/v1/me/tokens", nil)
	if !strings.Contains(out, `"style":"granular"`) || !strings.Contains(out, `"style":"classic"`) {
		t.Fatalf("the list of tokens names no style: %s", out)
	}
}

func TestTheCatalogueOfScopesIsListed(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	var catalogue struct {
		Scopes []struct {
			Name, Style  string
			ClassicScope string `json:"classic_scope"`
		}
		Resources []struct{ Name string }
	}
	raw := w.owner.ok("GET", "/api/v1/scopes", nil)
	encoded, _ := json.Marshal(raw)
	if err := json.Unmarshal(encoded, &catalogue); err != nil {
		t.Fatal(err)
	}
	if len(catalogue.Scopes) != 87 || len(catalogue.Resources) != 33 {
		t.Fatalf("%d scopes and %d resources", len(catalogue.Scopes), len(catalogue.Resources))
	}
	reader, _ := madeToken(w.owner, map[string]any{"scopes": []string{"installation:read"}})
	if status, out := e.bearer("GET", "/api/v1/scopes", reader, ""); status != 200 {
		t.Fatalf("installation:read does not list the scopes: %d %s", status, out)
	}
	pages, _ := madeToken(w.owner, map[string]any{"scopes": []string{"page:read"}})
	if got := e.refusalOf("GET", "/api/v1/scopes", pages, ""); got.Error.Scope != "installation:read" {
		t.Fatalf("page:read lists the scopes: %+v", got)
	}
}

func TestARefusalAndANewTokenAreAuditedWithTheirStyleAndBothScopes(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token, _ := madeToken(w.owner, map[string]any{"scopes": []string{"page:read"}})
	e.refusalOf("DELETE", "/api/v1/pages/"+w.page, token, "")
	events, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: "token.refused", Limit: 10})
	if err != nil || len(events) != 1 {
		t.Fatalf("token.refused: %v %d", err, len(events))
	}
	if d := events[0].Details; d["scope"] != "page:delete" || d["classic_scope"] != "content:delete" {
		t.Errorf("token.refused records %v", d)
	}
	made, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: "token.created", Limit: 10})
	if err != nil || len(made) == 0 || made[0].Details["style"] != "granular" {
		t.Fatalf("token.created records no style: %v %+v", err, made)
	}
}

func TestAGranularAssistantDeletesAtMost20TimesAMinute(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token := assistantToken(w.owner, []string{"comment:delete"}, "")
	missing := "/api/v1/comments/" + ids.New().String()
	for range 20 {
		if resp, _ := e.do(e.client(), "DELETE", missing, "", "Authorization", "Bearer "+token); resp.StatusCode == 429 {
			t.Fatal("refused before the limit")
		}
	}
	if resp, out := e.do(e.client(), "DELETE", missing, "", "Authorization", "Bearer "+token); resp.StatusCode != 429 {
		t.Fatalf("the 21st delete of a granular assistant: %d %s", resp.StatusCode, out)
	}
}

func TestAReadOnlyInstanceTreatsAGranularAssistantAsItsClassicEqual(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	token := assistantToken(w.owner, []string{"page:read", "page:write", "page:export"}, "")
	root.ok("PUT", "/api/v1/admin/settings/assistants", map[string]any{"mode": "read_only"})
	if status, out := e.bearer("PATCH", "/api/v1/pages/"+w.page, token, `{"title":"x"}`); status != 403 || !strings.Contains(out, "assistants_read_only") {
		t.Fatalf("a granular assistant writes on a read-only instance: %d %s", status, out)
	}
	_, out := e.bearer("GET", "/api/v1/me/credential", token, "")
	if !strings.Contains(out, `"granular":["page:read"]`) {
		t.Fatalf("a read-only instance leaves a granular assistant %s", out)
	}
}

// TestAReadOnlyInstanceRefusesAnAssistantEveryExport: the switch leaves an assistant what neither
// changes nor exports (spec 129, D22), so an export is refused though it is a GET, for both styles.
func TestAReadOnlyInstanceRefusesAnAssistantEveryExport(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	granular := assistantToken(w.owner, []string{"page:read", "page:export", "space:export", "template:export", "space-audit:export"}, "")
	classic := assistantToken(w.owner, []string{"content:read", "content:export"}, "")
	root.ok("PUT", "/api/v1/admin/settings/assistants", map[string]any{"mode": "read_only"})
	some := ids.New().String()
	for _, path := range []string{"/api/v1/pages/" + w.page + "/export.zip", "/api/v1/pages/" + w.page + "/export.md",
		"/api/v1/spaces/" + w.space + "/export.zip", "/api/v1/exports/" + some + "/file", "/api/v1/templates/" + some + "/export",
		"/api/v1/spaces/" + w.space + "/auditor-export"} {
		for style, token := range map[string]string{"granular": granular, "classic": classic} {
			if status, out := e.bearer("GET", path, token, ""); status != 403 || !strings.Contains(out, "assistants_read_only") {
				t.Errorf("a %s assistant exports %s on a read-only instance: %d %.120s", style, path, status, out)
			}
		}
	}
	if status, out := e.bearer("GET", "/api/v1/pages/"+w.page, granular, ""); status != 200 {
		t.Fatalf("a read is refused on a read-only instance: %d %.120s", status, out)
	}
}

func TestAStoredGranularScopeOfAdministrationNeverPassesASpaceLimit(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin@example.com", identity.PermUseProduct, identity.PermCreateSpace, identity.PermAdministrator)
	space, _ := admin.space("ADM")
	token := e.tokenWith(admin, []string{"admin.settings:read"}, space)
	if got := e.refusalOf("GET", "/api/v1/admin/features", token, ""); got.Error.Code != "token_spaces" {
		t.Fatalf("a limited token with a granular scope of Administration: %+v", got)
	}
}

func TestTheAdministrationListFiltersTokensByStyle(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	madeToken(w.owner, map[string]any{"scopes": []string{"read"}})
	madeToken(w.owner, map[string]any{"scopes": []string{"page:read"}})
	madeToken(w.owner, map[string]any{"scopes": []string{"content:read", "comment:write"}})
	for style, want := range map[string]int{"classic": 1, "granular": 1, "mixed": 1, "": 3} {
		_, out := root.do("GET", "/api/v1/admin/tokens?owner_id="+w.owner.id+"&style="+style, nil)
		var list struct {
			Tokens []struct{ Style string }
			Total  int
		}
		if err := json.Unmarshal([]byte(out), &list); err != nil {
			t.Fatal(err)
		}
		if list.Total != want {
			t.Errorf("style %q: %d tokens, want %d (%s)", style, list.Total, want, out)
		}
		for _, tok := range list.Tokens {
			if style != "" && tok.Style != style {
				t.Errorf("style %q lists a token of style %q", style, tok.Style)
			}
		}
	}
	if status, _ := root.do("GET", "/api/v1/admin/tokens?style=fine", nil); status != http.StatusBadRequest {
		t.Errorf("an unknown style: %d", status)
	}
}

// TestAGranularAssistantDoesNoMoreThroughMCPThanThroughTheAPI: a tool or call_api is an inner
// request under the router's own check, so a granular token reaches through /mcp exactly what it
// reaches through the API.
func TestAGranularAssistantDoesNoMoreThroughMCPThanThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	token := assistantToken(w.owner, []string{"page:read", "comment:write", "installation:read"}, "")
	c := e.httpMCPClient(token)
	if text, failed := c.call("call_api", map[string]any{"method": "GET", "path": "/api/v1/pages/" + w.page}); failed {
		t.Fatalf("call_api reads a page with page:read: %s", text)
	}
	text, failed := c.call("call_api", map[string]any{"method": "PATCH", "path": "/api/v1/pages/" + w.page, "body": map[string]any{"title": "x"}})
	if !failed || !strings.Contains(text, "page:write") {
		t.Fatalf("call_api edits a page without page:write: %v %s", failed, text)
	}
	api := e.refusalOf("PATCH", "/api/v1/pages/"+w.page, token, `{"title":"x"}`)
	if !strings.Contains(text, api.Error.Code) {
		t.Fatalf("/mcp answers %s, the API %s", text, api.Error.Code)
	}
}

// TestDescribeAPIListsTheRoutesEitherStyleOfATokenReaches: a token of both styles lists what
// either style reaches.
func TestDescribeAPIListsTheRoutesEitherStyleOfATokenReaches(t *testing.T) {
	e := newEnv(t)
	w := e.scopeWorld()
	mixed := e.httpMCPClient(assistantToken(w.owner, []string{"content:read", "comment:write"}, ""))
	listed, failed := mixed.call("describe_api", map[string]any{"tag": "pages"})
	if failed {
		t.Fatalf("describe_api: %s", listed)
	}
	if !strings.Contains(listed, `"comment:write"`) || !strings.Contains(listed, `"content:write"`) ||
		!strings.Contains(listed, `"page:read"`) || strings.Contains(listed, `"page:write"`) || strings.Contains(listed, `"page:delete"`) {
		t.Fatalf("describe_api lists what the token cannot reach, or not what it can: %s", listed)
	}
}

// TestATokenIsMadeWithAtLeastOneScope: an empty list is refused on both routes that make a token, and
// a request without the field makes the token that reads.
func TestATokenIsMadeWithAtLeastOneScope(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	account := root.ok("POST", "/api/v1/admin/service-accounts", map[string]any{"name": "Robot"})["id"].(string)
	for _, path := range []string{"/api/v1/me/tokens", "/api/v1/admin/service-accounts/" + account + "/tokens"} {
		for name, body := range map[string]map[string]any{
			"empty":               {"name": "none", "scopes": []string{}},
			"empty and can_write": {"name": "none", "scopes": []string{}, "can_write": true},
		} {
			if status, out := root.do("POST", path, body); status != 400 || !strings.Contains(out, `"invalid_input"`) {
				t.Errorf("%s, %s: %d %s", path, name, status, out)
			}
		}
		if n := e.count("SELECT count(*) FROM api_tokens WHERE name = 'none'"); n != 0 {
			t.Errorf("%s: %d tokens were made", path, n)
		}
		status, out := root.do("POST", path, map[string]any{"name": "default"})
		if status != 201 || !strings.Contains(out, `"content:read"`) || strings.Contains(out, `"content:write"`) {
			t.Errorf("%s without scopes: %d %s", path, status, out)
		}
	}
}
