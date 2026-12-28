// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/assistants"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// An app that publishes its details, from its document to the end of its connection (spec 096, D38).

const publishedRedirect = "http://localhost:51234/callback"

// publishedApp serves the document of an app on a person's computer, as Claude Code publishes its own, and has the
// server fetch it. Only the client that fetches is the test's: it trusts the certificate of the test.
func (e *env) publishedApp() *oauthApp {
	e.t.Helper()
	var clientID string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"client_id": clientID, "client_name": "Claude Code", "client_uri": "https://claude.ai",
			"redirect_uris": []string{"http://localhost/callback", "http://127.0.0.1/callback"},
			"grant_types":   []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
			"application_type": "native", "token_endpoint_auth_method": "none"})
	}))
	e.t.Cleanup(srv.Close)
	clientID = srv.URL + "/client.json"
	if err := e.app.FetchAppDetailsWithForTest(srv.Client()); err != nil {
		e.t.Fatal(err)
	}
	return &oauthApp{e: e, clientID: clientID}
}

// publishedCode has u approve scopes for the app, which asks for everything the discovery document names, and returns
// the code the app gets at the address of its request.
func (a *oauthApp) publishedCode(u *user, scopes ...string) string {
	a.e.t.Helper()
	a.newPKCE()
	query := a.query(map[string]string{"redirect_uri": publishedRedirect, "scope": strings.Join(assistants.OfferedScopes, " ")})
	redirect := decide(u, query, true, scopes, nil)
	sentTo, err := url.Parse(redirect)
	if err != nil || !strings.HasPrefix(redirect, publishedRedirect+"?") || sentTo.Query().Get("code") == "" ||
		sentTo.Query().Get("state") != "state-of-the-app-123" {
		a.e.t.Fatalf("the code goes to %q", redirect)
	}
	return sentTo.Query().Get("code")
}

func (a *oauthApp) publishedCodeForm(code, redirect string) url.Values {
	form := a.codeForm(code)
	form.Set("redirect_uri", redirect)
	return form
}

// tokensThatRead exchanges form for tokens that hold content:read alone.
func (e *env) tokensThatRead(why string, form url.Values) (access, refresh string) {
	e.t.Helper()
	status, tokens := e.exchange(form)
	if status != http.StatusOK || tokens["scope"] != "content:read" {
		e.t.Fatalf("%s: %d %v", why, status, tokens)
	}
	return tokens["access_token"].(string), tokens["refresh_token"].(string)
}

// callsAsAReader calls /mcp with a token that only reads: it sees the tools that read, get_page gives the text of page,
// and a tool that writes is refused.
func (e *env) callsAsAReader(why, access, page, text string) {
	e.t.Helper()
	read, answer := e.mcpMessage(access, "tools/call", "get_page",
		map[string]any{"name": "get_page", "arguments": map[string]any{"page_id": page}})
	if read.status != http.StatusOK || strings.Contains(answer, `"isError":true`) || !strings.Contains(answer, text) {
		e.t.Fatalf("a tool that reads, %s: %d %s", why, read.status, answer)
	}
	if status, out := e.mcpStatus(access); status != http.StatusOK || !strings.Contains(out, "get_page") || strings.Contains(out, "delete_page") {
		e.t.Fatalf("/mcp %s: %d %s", why, status, out)
	}
	if refused := e.toolCall(access, "update_page"); refused.status != http.StatusForbidden {
		e.t.Fatalf("a tool that writes, whose switch is off, %s: %+v", why, refused)
	}
}

func TestAPublishedAppConnectsCallsRefreshesAndEnds(t *testing.T) {
	e := newEnv(t)
	person := e.user("person@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	const text = "The coffee machine is on the second floor."
	space, _ := person.space("DESK")
	page := person.page(space, nil, "Coffee", text)
	app := e.publishedApp()

	code := app.publishedCode(person, "content:read")
	access, refresh := e.tokensThatRead("the exchange of the code", app.publishedCodeForm(code, publishedRedirect))
	e.callsAsAReader("after the exchange", access, page, text)

	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {app.clientID}}
	access, fresh := e.tokensThatRead("a refresh", form)
	if fresh == refresh {
		t.Fatal("a refresh gives the same refresh token again")
	}
	e.callsAsAReader("after the refresh", access, page, text)

	grants := person.ok("GET", "/api/v1/me/connected-apps", nil)["grants"].([]any)
	if len(grants) != 1 || grants[0].(map[string]any)["client_name"] != "Claude Code" {
		t.Fatalf("the connected apps: %v", grants)
	}
	person.want(http.StatusNoContent, "DELETE", "/api/v1/me/connected-apps/"+grants[0].(map[string]any)["id"].(string), nil)
	if status, _ := e.mcpStatus(access); status != http.StatusUnauthorized {
		t.Fatalf("/mcp after the end of the connection: %d", status)
	}
	form.Set("refresh_token", fresh)
	if status, out := e.exchange(form); status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("a refresh after the end of the connection: %d %v", status, out)
	}
}

// TestTheCodeOfAPublishedAppIsExchangedOnlyWithTheAddressOfItsRequest: any port may ask, but the code belongs to the
// one that did.
func TestTheCodeOfAPublishedAppIsExchangedOnlyWithTheAddressOfItsRequest(t *testing.T) {
	e := newEnv(t)
	person := e.user("person@example.com", identity.PermUseProduct)
	app := e.publishedApp()
	for name, redirect := range map[string]string{
		"another port":          "http://localhost:51235/callback",
		"the address as listed": "http://localhost/callback",
		"the other listed host": "http://127.0.0.1:51234/callback",
	} {
		form := app.publishedCodeForm(app.publishedCode(person, "content:read"), redirect)
		if status, out := e.exchange(form); status != http.StatusBadRequest || out["access_token"] != nil {
			t.Errorf("%s: %d %v", name, status, out)
		}
	}
}
