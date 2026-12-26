// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The authorization server for the apps of assistants (spec 096, wave MC4b): an app connects
// through the consent screen of a signed-in person, with PKCE, and its access tokens work at
// /mcp within what the person approved, until the connection ends.

const (
	appRedirect = "http://127.0.0.1:43210/callback"
	mcpResource = "http://localhost/mcp"
)

// oauthApp is an app an administrator added, with one PKCE pair for its next request.
type oauthApp struct {
	e                   *env
	clientID            string
	verifier, challenge string
}

// registerApp adds an app as an administrator and returns it.
func (e *env) registerApp(admin *user, redirects ...string) *oauthApp {
	e.t.Helper()
	if len(redirects) == 0 {
		redirects = []string{appRedirect}
	}
	admin.ok("POST", "/api/v1/auth/reauth", map[string]any{"password": adminPassword})
	out := admin.ok("POST", "/api/v1/admin/assistants/clients", map[string]any{"name": "Test assistant", "redirect_uris": redirects})
	a := &oauthApp{e: e, clientID: out["client_id"].(string)}
	a.newPKCE()
	return a
}

// newPKCE gives the app a fresh verifier and its S256 challenge.
func (a *oauthApp) newPKCE() {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	a.verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(a.verifier))
	a.challenge = base64.RawURLEncoding.EncodeToString(sum[:])
}

// query is the app's authorization request, with the parameters of change in place of the
// defaults; an empty value leaves a parameter out.
func (a *oauthApp) query(change map[string]string) string {
	v := map[string]string{"response_type": "code", "client_id": a.clientID, "redirect_uri": appRedirect,
		"code_challenge": a.challenge, "code_challenge_method": "S256", "state": "state-of-the-app-123",
		"resource": mcpResource, "scope": "content:read"}
	for key, value := range change {
		v[key] = value
	}
	q := url.Values{}
	for key, value := range v {
		if value != "" {
			q.Set(key, value)
		}
	}
	return q.Encode()
}

// consentOf opens the consent screen of query as u.
func consentOf(u *user, query string) (int, map[string]any) {
	u.e.t.Helper()
	status, out := u.do("GET", "/api/v1/oauth/consent?"+query, nil)
	m := map[string]any{}
	_ = json.Unmarshal([]byte(out), &m)
	return status, m
}

// decide answers the consent screen of query as u and returns where the browser goes.
func decide(u *user, query string, approve bool, scopes []string, spaces []string) string {
	u.e.t.Helper()
	status, screen := consentOf(u, query)
	consent, ok := screen["consent"].(map[string]any)
	if status != http.StatusOK || !ok {
		u.e.t.Fatalf("the consent screen: %d %v", status, screen)
	}
	body := map[string]any{"query": query, "ticket": consent["ticket"], "approve": approve, "scopes": scopes, "days": 30}
	if len(spaces) > 0 {
		body["spaces"] = spaces
	}
	return u.ok("POST", "/api/v1/oauth/consent", body)["redirect"].(string)
}

// answer reads the app's redirect address the browser was sent to.
func answer(t *testing.T, redirect string) url.Values {
	t.Helper()
	u, err := url.Parse(redirect)
	if err != nil || !strings.HasPrefix(redirect, appRedirect) {
		t.Fatalf("not the app's redirect address: %q", redirect)
	}
	return u.Query()
}

// exchange posts form to the token endpoint, as an app does.
func (e *env) exchange(form url.Values) (int, map[string]any) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+"/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	m := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&m)
	return res.StatusCode, m
}

// codeForm is the token request for code.
func (a *oauthApp) codeForm(code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {appRedirect},
		"client_id": {a.clientID}, "code_verifier": {a.verifier}, "resource": {mcpResource}}
}

// connection is what an app holds after connecting.
type connection struct {
	access, refresh, code string
}

// connect runs the whole flow for u with scopes and spaces, and returns the app's tokens.
func (a *oauthApp) connect(u *user, scopes, spaces []string) connection {
	a.e.t.Helper()
	a.newPKCE()
	code := answer(a.e.t, decide(u, a.query(nil), true, scopes, spaces)).Get("code")
	status, tokens := a.e.exchange(a.codeForm(code))
	if status != http.StatusOK {
		a.e.t.Fatalf("the exchange of a code: %d %v", status, tokens)
	}
	return connection{access: tokens["access_token"].(string), refresh: tokens["refresh_token"].(string), code: code}
}

// mcpStatus sends tools/list to /mcp with an access token and returns the status.
func (e *env) mcpStatus(access string) (int, string) {
	e.t.Helper()
	resp, out := e.postMCP(e.client(), toolsListBody, "Authorization", "Bearer "+access)
	return resp.StatusCode, out
}

func (e *env) rowsIn(table string) int {
	e.t.Helper()
	var n int
	// The table names are fixed in the tests, never input.
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// TestAnAppMustUsePKCEWithS256: a request without a challenge, or with plain, gets no consent
// screen, and a code is exchanged only with its verifier.
func TestAnAppMustUsePKCEWithS256(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	for name, change := range map[string]map[string]string{
		"no challenge": {"code_challenge": "", "code_challenge_method": ""},
		"plain":        {"code_challenge_method": "plain", "code_challenge": strings.Repeat("a", 43)},
	} {
		status, out := consentOf(root, app.query(change))
		redirect, _ := out["redirect"].(string)
		if status != http.StatusOK || out["consent"] != nil || answer(t, redirect).Get("error") != "invalid_request" {
			t.Errorf("%s: %d %v", name, status, out)
		}
	}
	code := answer(t, decide(root, app.query(nil), true, []string{"content:read"}, nil)).Get("code")
	form := app.codeForm(code)
	form.Set("code_verifier", strings.Repeat("b", 43))
	if status, out := e.exchange(form); status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("a wrong verifier: %d %v", status, out)
	}
	form.Del("code_verifier")
	if status, out := e.exchange(form); status == http.StatusOK || out["access_token"] != nil {
		t.Fatalf("no verifier: %d %v", status, out)
	}
}

// TestACodeWorksOnceAndItsSecondUseEndsWhatTheFirstGave (AC-7): the second exchange of a code
// is refused, and the tokens of the first stop working.
func TestACodeWorksOnceAndItsSecondUseEndsWhatTheFirstGave(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	conn := app.connect(root, []string{"content:read"}, nil)
	if status, out := e.mcpStatus(conn.access); status != http.StatusOK {
		t.Fatalf("/mcp with the access token: %d %s", status, out)
	}
	if status, out := e.exchange(app.codeForm(conn.code)); status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("a code used twice: %d %v", status, out)
	}
	if status, _ := e.mcpStatus(conn.access); status != http.StatusUnauthorized {
		t.Fatalf("the access token of the first use still works: %d", status)
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {conn.refresh}, "client_id": {app.clientID}}
	if status, out := e.exchange(refresh); status == http.StatusOK {
		t.Fatalf("the refresh token of the first use still works: %v", out)
	}
	if e.auditActions("assistant.code_reused") != 1 || e.auditActions("assistant.grant_ended") != 1 {
		t.Fatalf("the reuse is not in the audit log")
	}
}

// TestARefreshTokenRotatesAndItsReuseEndsTheConnection (AC-7): each refresh gives a new pair,
// and an old refresh token that comes back ends the whole connection.
func TestARefreshTokenRotatesAndItsReuseEndsTheConnection(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	conn := app.connect(root, []string{"content:read"}, nil)
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {conn.refresh}, "client_id": {app.clientID}}
	status, fresh := e.exchange(form)
	if status != http.StatusOK || fresh["refresh_token"] == conn.refresh {
		t.Fatalf("a refresh: %d %v", status, fresh)
	}
	if status, _ := e.mcpStatus(conn.access); status != http.StatusUnauthorized {
		t.Fatalf("the access token before the refresh still works: %d", status)
	}
	if status, out := e.mcpStatus(fresh["access_token"].(string)); status != http.StatusOK {
		t.Fatalf("the new access token: %d %s", status, out)
	}
	if status, _ := e.exchange(form); status == http.StatusOK {
		t.Fatal("an old refresh token worked again")
	}
	if status, _ := e.mcpStatus(fresh["access_token"].(string)); status != http.StatusUnauthorized {
		t.Fatalf("the connection goes on after its refresh token came back: %d", status)
	}
	if e.auditActions("assistant.refresh_reused") != 1 {
		t.Fatal("the reuse of the refresh token is not in the audit log")
	}
}

// TestTheRedirectAddressMustMatchExactly (AC-7): another port, path, query or a trailing slash
// is refused, and the browser is not sent there.
func TestTheRedirectAddressMustMatchExactly(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	for _, redirect := range []string{"http://127.0.0.1:43211/callback", "http://127.0.0.1:43210/callback/",
		"http://127.0.0.1:43210/callback/more", "http://127.0.0.1:43210/callback?x=1", "http://localhost:43210/callback",
		"https://evil.example/callback"} {
		status, out := consentOf(root, app.query(map[string]string{"redirect_uri": redirect}))
		if status != http.StatusBadRequest || out["redirect"] != nil || out["consent"] != nil {
			t.Errorf("%s: %d %v", redirect, status, out)
		}
	}
	code := answer(t, decide(root, app.query(nil), true, []string{"content:read"}, nil)).Get("code")
	form := app.codeForm(code)
	form.Set("redirect_uri", "http://127.0.0.1:43211/callback")
	if status, out := e.exchange(form); status != http.StatusBadRequest || out["access_token"] != nil {
		t.Fatalf("an exchange with another redirect address: %d %v", status, out)
	}
}

// TestAWrongResourceIsRefused (RFC 8707): a token is only for this instance's /mcp.
func TestAWrongResourceIsRefused(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	status, out := consentOf(root, app.query(map[string]string{"resource": "https://elsewhere.example/mcp"}))
	redirect, _ := out["redirect"].(string)
	if status != http.StatusOK || out["consent"] != nil || answer(t, redirect).Get("error") != "invalid_target" {
		t.Fatalf("another resource at the consent screen: %d %v", status, out)
	}
	code := answer(t, decide(root, app.query(nil), true, []string{"content:read"}, nil)).Get("code")
	form := app.codeForm(code)
	form.Set("resource", "https://elsewhere.example/mcp")
	if status, out := e.exchange(form); status != http.StatusBadRequest || out["access_token"] != nil {
		t.Fatalf("another resource at the exchange: %d %v", status, out)
	}
	// /mcp checks the resource itself as well: a token kept for another resource is refused.
	conn := app.connect(root, []string{"content:read"}, nil)
	if _, err := e.app.Pool().Exec(context.Background(), `UPDATE assistant_tokens
		SET request = jsonb_set(request, '{granted_resource}', '["https://elsewhere.example/mcp"]') WHERE kind = 'access'`); err != nil {
		t.Fatal(err)
	}
	if status, _ := e.mcpStatus(conn.access); status != http.StatusUnauthorized {
		t.Fatalf("/mcp took a token of another resource: %d", status)
	}
}

// TestAnAccessTokenWorksOnlyAtMCP (D3): the API below /api/v1 refuses an access token of a
// connection.
func TestAnAccessTokenWorksOnlyAtMCP(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	conn := e.registerApp(root).connect(root, []string{"content:read"}, nil)
	if status, out := e.bearer("GET", "/api/v1/spaces", conn.access, ""); status != http.StatusUnauthorized {
		t.Fatalf("the API with an access token: %d %s", status, out)
	}
	if status, out := e.bearer("GET", "/api/v1/spaces", conn.refresh, ""); status != http.StatusUnauthorized {
		t.Fatalf("the API with a refresh token: %d %s", status, out)
	}
	if status, out := e.mcpStatus(conn.refresh); status != http.StatusUnauthorized {
		t.Fatalf("/mcp with a refresh token: %d %s", status, out)
	}
}

// TestAnEndedOrExpiredConnectionIsRefusedAtMCP (AC-11): ended by the person, by an
// administrator, at its end, by ending the other sessions, or with the person disabled.
func TestAnEndedOrExpiredConnectionIsRefusedAtMCP(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	person := e.user("person@example.com", identity.PermUseProduct)
	app := e.registerApp(root)
	endings := map[string]func(grant string){
		"by the person": func(grant string) {
			person.want(http.StatusNoContent, "DELETE", "/api/v1/me/connected-apps/"+grant, nil)
		},
		"by an administrator": func(grant string) {
			root.want(http.StatusNoContent, "DELETE", "/api/v1/admin/assistants/grants/"+grant, nil)
		},
		"at its end": func(grant string) {
			if _, err := e.app.Pool().Exec(context.Background(), `UPDATE assistant_grants SET ends_at = now() - interval '1 second' WHERE id = $1`, grant); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, end := range endings {
		conn := app.connect(person, []string{"content:read"}, nil)
		if status, out := e.mcpStatus(conn.access); status != http.StatusOK {
			t.Fatalf("%s, before: %d %s", name, status, out)
		}
		grants := person.ok("GET", "/api/v1/me/connected-apps", nil)["grants"].([]any)
		end(grants[0].(map[string]any)["id"].(string))
		if status, _ := e.mcpStatus(conn.access); status != http.StatusUnauthorized {
			t.Errorf("%s: the access token still works: %d", name, status)
		}
		refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {conn.refresh}, "client_id": {app.clientID}}
		if status, _ := e.exchange(refresh); status == http.StatusOK {
			t.Errorf("%s: the refresh token still works", name)
		}
	}
	conn := app.connect(person, []string{"content:read"}, nil)
	root.ok("POST", "/api/v1/admin/users/"+person.id+"/disable", map[string]any{})
	if status, _ := e.mcpStatus(conn.access); status != http.StatusUnauthorized {
		t.Fatalf("a disabled person's connection still works: %d", status)
	}
}

// TestReadingAdministrationIsOfferedOnlyToATrustedApp (D9): an app nobody trusted for it never
// gets admin:read, whatever the person answers.
func TestReadingAdministrationIsOfferedOnlyToATrustedApp(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	status, out := root.do("POST", "/api/v1/oauth/consent", map[string]any{"query": app.query(nil), "approve": true,
		"scopes": []string{"admin:read"}, "days": 30, "ticket": ticketOf(root, app.query(nil))})
	if status != http.StatusBadRequest || e.rowsIn("assistant_grants") != 0 {
		t.Fatalf("admin:read for an app nobody trusted: %d %s", status, out)
	}
}

// TestAConnectionReachesNoMoreThanItsScopesAndSpaces (AC-1, AC-3): through /mcp a read-only
// connection of one space reads that space, nothing of another, and changes nothing.
func TestAConnectionReachesNoMoreThanItsScopesAndSpaces(t *testing.T) {
	e := newEnv(t)
	w := e.twoSpaces()
	conn := e.registerApp(admin(e)).connect(w.owner, []string{"content:read"}, []string{w.inside})
	c := e.httpMCPClient(conn.access)
	if text, failed := c.call("get_page", map[string]any{"page_id": w.pageIn}); failed || !strings.Contains(text, "findme") {
		t.Fatalf("get_page inside the space: %v %s", failed, text)
	}
	if text, failed := c.call("get_page", map[string]any{"page_id": w.pageOut}); !failed || strings.Contains(text, "findme") {
		t.Fatalf("get_page outside the space: %v %s", failed, text)
	}
	if text, failed := c.call("call_api", map[string]any{"method": "PATCH", "path": "/api/v1/pages/" + w.pageIn,
		"body": map[string]any{"title": "Changed"}}); !failed {
		t.Fatalf("a read-only connection changed a page: %s", text)
	}
	if text, failed := c.call("call_api", map[string]any{"method": "GET", "path": "/api/v1/me/credential"}); failed ||
		!strings.Contains(text, "content:read") || strings.Contains(text, "content:write") {
		t.Fatalf("the credential of the connection: %v %s", failed, text)
	}
	c.offersOnlyReading()
}

// TestAConnectionThatChangesSomethingStillNeedsTheScopeOfTheRoute: a connection granted a scope
// that changes is offered the full call_api, and the router's check of the route's scope against
// what the grant holds is all that keeps it from editing a page (spec 129, section 5.1).
func TestAConnectionThatChangesSomethingStillNeedsTheScopeOfTheRoute(t *testing.T) {
	e := newEnv(t)
	w := e.twoSpaces()
	conn := e.registerApp(admin(e)).connect(w.owner, []string{"content:read", "account:write"}, nil)
	c := e.httpMCPClient(conn.access)
	text, failed := c.call("call_api", map[string]any{"method": "PATCH", "path": "/api/v1/pages/" + w.pageIn,
		"body": map[string]any{"title": "Changed"}})
	if !failed || !strings.Contains(text, "page:write") {
		t.Fatalf("a connection without content:write edited a page: %v %s", failed, text)
	}
}

// offersOnlyReading checks that a read-only connection lists the tools that read only (AC-13).
func (c *mcpClient) offersOnlyReading() {
	c.e.t.Helper()
	tools, err := c.cs.ListTools(context.Background(), nil)
	if err != nil || slices.Contains(toolNames(tools.Tools), "rename_page") || !slices.Contains(toolNames(tools.Tools), "get_page") {
		c.e.t.Fatalf("the tools of a read-only connection: %v %v", err, tools)
	}
}

// ticketOf is the ticket of the consent screen of query for u.
func ticketOf(u *user, query string) any {
	u.e.t.Helper()
	_, screen := consentOf(u, query)
	consent, _ := screen["consent"].(map[string]any)
	return consent["ticket"]
}

// TestRefusingConsentIssuesNothing: Cancel sends the browser back with access_denied and the
// app's state, and stores no connection, code or token.
func TestRefusingConsentIssuesNothing(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	back := answer(t, decide(root, app.query(nil), false, nil, nil))
	if back.Get("error") != "access_denied" || back.Get("code") != "" || back.Get("state") != "state-of-the-app-123" ||
		back.Get("iss") != "http://localhost" {
		t.Fatalf("the answer of Cancel: %v", back)
	}
	for _, table := range []string{"assistant_grants", "assistant_codes", "assistant_tokens"} {
		if n := e.rowsIn(table); n != 0 {
			t.Errorf("%s holds %d rows after Cancel", table, n)
		}
	}
}

// TestTheConsentFormIsBoundToItsSessionAndRequest (CSRF): another session's ticket, a ticket of
// another request, no ticket and a post from another site are refused; the app's state comes
// back unchanged.
func TestTheConsentFormIsBoundToItsSessionAndRequest(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	other := e.user("other@example.com", identity.PermUseProduct)
	app := e.registerApp(root)
	query := app.query(nil)
	post := func(u *user, q string, ticket any) int {
		status, _ := u.do("POST", "/api/v1/oauth/consent", map[string]any{"query": q, "ticket": ticket, "approve": true,
			"scopes": []string{"content:read"}, "days": 30})
		return status
	}
	if status := post(other, query, ticketOf(root, query)); status != http.StatusForbidden {
		t.Errorf("another session's ticket: %d", status)
	}
	changed := app.query(map[string]string{"state": "another-state-of-the-app"})
	if status := post(root, changed, ticketOf(root, query)); status != http.StatusForbidden {
		t.Errorf("a ticket of another request: %d", status)
	}
	if status := post(root, query, ""); status != http.StatusForbidden {
		t.Errorf("no ticket: %d", status)
	}
	body, _ := json.Marshal(map[string]any{"query": query, "ticket": ticketOf(root, query), "approve": true,
		"scopes": []string{"content:read"}, "days": 30})
	resp, out := e.do(root.c, "POST", "/api/v1/oauth/consent", string(body), "Origin", "https://evil.example",
		"Sec-Fetch-Site", "cross-site")
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a post from another site: %d %s", resp.StatusCode, out)
	}
	if n := e.rowsIn("assistant_grants"); n != 0 {
		t.Fatalf("a refused answer stored %d connections", n)
	}
	if got := answer(t, decide(root, query, true, []string{"content:read"}, nil)).Get("state"); got != "state-of-the-app-123" {
		t.Fatalf("the state that came back: %q", got)
	}
}

// TestAnAppCannotSkipConsent: prompt=none is refused, the consent routes need a signed-in
// browser, and a credential never approves a connection.
func TestAnAppCannotSkipConsent(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	status, out := consentOf(root, app.query(map[string]string{"prompt": "none"}))
	redirect, _ := out["redirect"].(string)
	if status != http.StatusOK || answer(t, redirect).Get("error") != "consent_required" {
		t.Fatalf("prompt=none: %d %v", status, out)
	}
	if resp, _ := e.do(e.client(), "GET", "/api/v1/oauth/consent?"+app.query(nil), ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the consent screen without a session: %d", resp.StatusCode)
	}
	token := assistantToken(root, everyChoosableScope, "")
	if status, out := e.bearer("POST", "/api/v1/oauth/consent", token, `{"query":"","ticket":"","approve":true}`); status != http.StatusForbidden ||
		!strings.Contains(out, "session_only") {
		t.Fatalf("a token approving a connection: %d %s", status, out)
	}
	if n := e.rowsIn("assistant_grants"); n != 0 {
		t.Fatalf("%d connections without consent", n)
	}
}

// TestNoSecretOfAConnectionReachesLogsAuditOrAnswers: codes, verifiers and tokens appear only in
// the token endpoint's answer, and the database keeps none of them.
func TestNoSecretOfAConnectionReachesLogsAuditOrAnswers(t *testing.T) {
	logs := &lockedBuffer{}
	e := newEnvLogging(t, func(*config.Config) {}, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	root := admin(e)
	app := e.registerApp(root)
	conn := app.connect(root, []string{"content:read"}, nil)
	if status, _ := e.mcpStatus(conn.access); status != http.StatusOK {
		t.Fatal("the connection does not work")
	}
	_, fresh := e.exchange(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {conn.refresh}, "client_id": {app.clientID}})
	_, mine := root.do("GET", "/api/v1/me/connected-apps", nil)
	_, all := root.do("GET", "/api/v1/admin/assistants/grants", nil)
	_, clients := root.do("GET", "/api/v1/admin/assistants/clients", nil)
	var stored strings.Builder
	rows, err := e.app.Pool().Query(context.Background(), `SELECT request::text FROM assistant_tokens
		UNION ALL SELECT COALESCE(request::text, '') || COALESCE(pkce::text, '') FROM assistant_codes
		UNION ALL SELECT payload::text FROM audit_events UNION ALL SELECT payload::text FROM audit_pending`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		stored.WriteString(s)
	}
	secrets := []string{conn.access, conn.refresh, conn.code, app.verifier, fresh["access_token"].(string), fresh["refresh_token"].(string)}
	for what, text := range map[string]string{"the log": logs.String(), "the database and audit": stored.String(),
		"Connected apps": mine, "the administration's grants": all, "the apps": clients} {
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds a secret of the connection", what)
			}
		}
	}
}

// TestOnlyAnAdministratorAddsAnAppWithExactAddresses: a person cannot add an app, and an
// administrator only one with https redirect addresses, or http on localhost, without fragments.
func TestOnlyAnAdministratorAddsAnAppWithExactAddresses(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	person := e.user("person@example.com", identity.PermUseProduct)
	person.want(http.StatusForbidden, "POST", "/api/v1/admin/assistants/clients", map[string]any{"name": "Mine", "redirect_uris": []string{appRedirect}})
	for _, bad := range []string{"http://example.com/callback", "ftp://127.0.0.1/x", "https://example.com/cb#frag", "not an address"} {
		root.ok("POST", "/api/v1/auth/reauth", map[string]any{"password": adminPassword})
		root.want(http.StatusBadRequest, "POST", "/api/v1/admin/assistants/clients", map[string]any{"name": "Bad", "redirect_uris": []string{bad}})
	}
	if e.rowsIn("assistant_clients") != 0 {
		t.Fatal("a refused app was stored")
	}
}

// TestAppsAndConnectionsInTheAdministration: an administrator lists every connection but ends
// only through the administration, removing an app ends its connections, and each step is
// audited and sent to the outbox.
func TestAppsAndConnectionsInTheAdministration(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	person := e.user("person@example.com", identity.PermUseProduct)
	app := e.registerApp(root)
	conn := app.connect(person, []string{"content:read"}, nil)
	listed := root.ok("GET", "/api/v1/admin/assistants/grants", nil)["grants"].([]any)
	if len(listed) != 1 || listed[0].(map[string]any)["person"].(map[string]any)["id"] != person.id {
		t.Fatalf("the administration's list: %v", listed)
	}
	// Your account ends only one's own connections, also for an administrator.
	root.want(http.StatusNotFound, "DELETE", "/api/v1/me/connected-apps/"+listed[0].(map[string]any)["id"].(string), nil)
	if status, _ := e.mcpStatus(conn.access); status != http.StatusOK {
		t.Fatalf("another person ended the connection: %d", status)
	}
	apps := root.ok("GET", "/api/v1/admin/assistants/clients", nil)["clients"].([]any)
	root.want(http.StatusNoContent, "DELETE", "/api/v1/admin/assistants/clients/"+apps[0].(map[string]any)["id"].(string), nil)
	if status, _ := e.mcpStatus(conn.access); status != http.StatusUnauthorized {
		t.Fatalf("a connection of a removed app still works: %d", status)
	}
	if status, _ := consentOf(person, app.query(nil)); status != http.StatusBadRequest {
		t.Fatalf("a removed app still gets a consent screen: %d", status)
	}
	e.auditedAndSent()
}

// auditedAndSent checks the audit and outbox events of adding an app, connecting it, and
// removing it.
func (e *env) auditedAndSent() {
	e.t.Helper()
	for _, action := range []string{"assistant.client_added", "assistant.client_removed", "assistant.grant_created", "assistant.grant_ended"} {
		if e.auditActions(action) == 0 {
			e.t.Errorf("no %s in the audit log", action)
		}
	}
	if e.outboxCount("assistant.grant_created") != 1 || e.outboxCount("assistant.grant_ended") != 1 {
		e.t.Fatal("the outbox lacks the events of the connection")
	}
}

// TestTheAuthorizationServerDescribesItself (RFC 8414): S256 only, iss, published client
// documents, and no registration endpoint (D8).
func TestTheAuthorizationServerDescribesItself(t *testing.T) {
	e := newEnv(t)
	_, out := e.do(e.client(), "GET", "/.well-known/oauth-authorization-server", "")
	var as struct {
		Issuer       string   `json:"issuer"`
		Token        string   `json:"token_endpoint"`
		Iss          bool     `json:"authorization_response_iss_parameter_supported"`
		Documents    bool     `json:"client_id_metadata_document_supported"`
		Registration *string  `json:"registration_endpoint"`
		PKCE         []string `json:"code_challenge_methods_supported"`
	}
	_ = json.Unmarshal([]byte(out), &as)
	if as.Issuer != "http://localhost" || as.Token != "http://localhost/oauth/token" || !as.Iss || !as.Documents ||
		as.Registration != nil || !slices.Equal(as.PKCE, []string{"S256"}) {
		t.Fatalf("the authorization server metadata: %s", out)
	}
}

// TestMCPPointsToTheDocumentOfItsResource (RFC 9728): /mcp names its document in the challenge,
// and the document names the authorization server.
func TestMCPPointsToTheDocumentOfItsResource(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		_, out := e.do(e.client(), "GET", path, "")
		if !strings.Contains(out, `"resource":"http://localhost/mcp"`) || !strings.Contains(out, `"authorization_servers":["http://localhost"]`) {
			t.Fatalf("%s: %s", path, out)
		}
	}
	resp, _ := e.postMCP(e.client(), toolsListBody)
	if got := resp.Header.Get("WWW-Authenticate"); !strings.Contains(got, `resource_metadata="http://localhost/.well-known/oauth-protected-resource/mcp"`) {
		t.Fatalf("the challenge of /mcp: %q", got)
	}
}

// TestOnlyChosenAppsConnectByTheirPublishedDetails (AC-9): with only added apps allowed, or the
// app's domain blocked, or its document on a local address, an app known by an address gets no
// consent screen and nothing is fetched or stored.
func TestOnlyChosenAppsConnectByTheirPublishedDetails(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	query := func(clientID string) string {
		q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {appRedirect},
			"code_challenge": {strings.Repeat("c", 43)}, "code_challenge_method": {"S256"}, "resource": {mcpResource}}
		return q.Encode()
	}
	if status, out := consentOf(root, query("https://127.0.0.1/app.json")); status != http.StatusBadRequest {
		t.Errorf("a document on a local address: %d %v", status, out)
	}
	root.ok("PUT", "/api/v1/admin/settings/assistants", map[string]any{"mode": "on", "blocked_domains": []string{"apps.example"}})
	if status, out := consentOf(root, query("https://tools.apps.example/client.json")); status != http.StatusBadRequest {
		t.Errorf("a blocked domain: %d %v", status, out)
	}
	root.ok("PUT", "/api/v1/admin/settings/assistants", map[string]any{"mode": "on", "clients": "registered"})
	if status, out := consentOf(root, query("https://client.example.org/client.json")); status != http.StatusBadRequest {
		t.Errorf("only added apps: %d %v", status, out)
	}
	if n := e.rowsIn("assistant_clients"); n != 0 {
		t.Fatalf("%d apps stored", n)
	}
}

// TestEndingTheOtherSessionsEndsTheConnections (AC-11): a person who ends their other sessions,
// as after losing a device, ends the connections of their apps too.
func TestEndingTheOtherSessionsEndsTheConnections(t *testing.T) {
	e := newEnv(t)
	person := e.user("person@example.com", identity.PermUseProduct)
	app := e.registerApp(admin(e))
	conn := app.connect(person, []string{"content:read"}, nil)
	person.want(http.StatusNoContent, "POST", "/api/v1/me/sessions/end-others", nil)
	if status, _ := e.mcpStatus(conn.access); status != http.StatusUnauthorized {
		t.Fatalf("the access token still works: %d", status)
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {conn.refresh}, "client_id": {app.clientID}}
	if status, _ := e.exchange(refresh); status == http.StatusOK {
		t.Fatal("the refresh token still works")
	}
}

// approveTimes answers the consent screen of query as u with one approval, sent times times: all but
// the last at once, and the last after them. It returns the codes and the errors the app was given.
func approveTimes(u *user, query string, times int) (codes, refused []string) {
	u.e.t.Helper()
	_, screen := consentOf(u, query)
	body := map[string]any{"query": query, "ticket": screen["consent"].(map[string]any)["ticket"], "approve": true,
		"scopes": []string{"content:read"}, "days": 30}
	answers := make(chan string, times)
	send := func() {
		_, out := u.do("POST", "/api/v1/oauth/consent", body)
		answers <- out
	}
	for range times - 1 {
		go send()
	}
	for i := range times {
		if i == times-1 {
			send()
		}
		var m struct {
			Redirect string `json:"redirect"`
		}
		_ = json.Unmarshal([]byte(<-answers), &m)
		if back := answer(u.e.t, m.Redirect); back.Has("code") {
			codes = append(codes, back.Get("code"))
		} else {
			refused = append(refused, back.Get("error"))
		}
	}
	return codes, refused
}

// TestAnApprovalSentAgainMakesNoSecondConnection: whoever sends the same approval again, or twice at
// once, has one connection, which goes on working, and the log and the mail tell of that one.
func TestAnApprovalSentAgainMakesNoSecondConnection(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	codes, refused := approveTimes(root, app.query(nil), 4)
	if len(codes) != 1 || len(refused) != 3 || slices.Contains(refused, "") {
		t.Fatalf("the codes %q and the errors %q, want one code and three errors", codes, refused)
	}
	got := map[string]int{
		"connections":               e.rowsIn("assistant_grants"),
		"connections made, audited": e.auditActions("assistant.grant_created"),
		"events of connections":     e.count("SELECT count(*) FROM outbox_events WHERE type LIKE 'assistant.grant_%'"),
	}
	for what, n := range got {
		if n != 1 {
			t.Errorf("%s: %d, want 1", what, n)
		}
	}
	if n := e.auditActions("assistant.grant_ended"); n != 0 {
		t.Errorf("%d connections ended in the audit log, want none", n)
	}
	status, tokens := e.exchange(app.codeForm(codes[0]))
	if status != http.StatusOK {
		t.Fatalf("the exchange of the one code: %d %v", status, tokens)
	}
	if status, out := e.mcpStatus(tokens["access_token"].(string)); status != http.StatusOK {
		t.Fatalf("the one connection: %d %s", status, out)
	}
}
