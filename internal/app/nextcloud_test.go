// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/nextcloud"
)

// The Nextcloud connection through the API (spec 127, NC1): who reaches which route, the flow
// cookie on the return, what leaving takes away, and the new master key over its sealed columns.
// The Nextcloud here is a stub on this machine; no test reaches a real one.

const (
	toolConnectionsRoute = "/api/v1/admin/tool-connections"
	myToolsRoute         = "/api/v1/me/tools"
	linkRoute            = "/api/v1/me/tools/nextcloud/link"
	confirmRoute         = "/api/v1/me/tools/nextcloud/confirm"
)

// randomValue is a value made while the test runs, so nothing in the source looks like a key.
func randomValue(t *testing.T, prefix string) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return prefix + hex.EncodeToString(b)
}

// stubCloud answers as a Nextcloud does for what NC1 asks: status.php, the token route and the
// user of a token. It hands out tokens made at run time and records the codes it gave.
type stubCloud struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	codes  map[string]bool
	tokens []string
}

func newStubCloud(t *testing.T) *stubCloud {
	t.Helper()
	s := &stubCloud{t: t, codes: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status.php", func(w http.ResponseWriter, _ *http.Request) {
		writeStub(w, map[string]any{"installed": true, "versionstring": "31.0.2"})
	})
	mux.HandleFunc("POST /index.php/apps/oauth2/api/v1/token", s.token)
	mux.HandleFunc("GET /ocs/v2.php/cloud/user", func(w http.ResponseWriter, _ *http.Request) {
		writeStub(w, map[string]any{"ocs": map[string]any{"data": map[string]any{"id": "ann.cloud"}}})
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func writeStub(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// code is what Nextcloud would put on the return after a person agreed.
func (s *stubCloud) code() string {
	c := randomValue(s.t, "code")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.codes[c] = true
	return c
}

func (s *stubCloud) token(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.codes[r.PostForm.Get("code")] {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		return
	}
	delete(s.codes, r.PostForm.Get("code"))
	access, refresh := randomValue(s.t, "access"), randomValue(s.t, "refresh")
	s.tokens = append(s.tokens, access, refresh)
	writeStub(w, map[string]any{"access_token": access, "refresh_token": refresh, "token_type": "Bearer", "expires_in": 3600})
}

func (s *stubCloud) issued() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.tokens...)
}

// cloudWorld is an instance whose outgoing calls may reach the stub on this machine, with a
// system administrator who has a second factor, and the connection added on the internal network,
// the only way plain http is taken.
type cloudWorld struct {
	e        *env
	cfg      config.Config
	cloud    *stubCloud
	root     *user
	recovery []string
	conn     string
}

func newCloudWorld(t *testing.T) *cloudWorld {
	t.Helper()
	w := &cloudWorld{cloud: newStubCloud(t)}
	w.e = newEnvWith(t, func(c *config.Config) {
		c.OutwardAllowPrivate, c.OutwardAllowLoopbackInTests = true, true
		w.cfg = *c
	})
	w.root = admin(w.e)
	_, w.recovery = w.root.enrolTOTP()
	change := connectionChange(t, w.cloud.srv.URL, w.recovery[0])
	change["internal_network"] = true
	added := w.root.ok("POST", toolConnectionsRoute, change)
	w.conn = added["id"].(string)
	return w
}

func connectionChange(t *testing.T, address, code string) map[string]any {
	return map[string]any{"name": "Company cloud", "address": address, "client_id": "kenwerk",
		"client_secret": secretSet(randomValue(t, "secret")), "internal_network": false, "link_who": nextcloud.LinkEveryoneButGuests,
		"link_groups": nil, "spaces_where": nextcloud.SpacesEvery, "spaces": nil, "allow_copy": true, "share_links": false,
		"share_max_days": 30, "share_password_required": false, "code": code}
}

// noFollow is the person's browser with its cookies, which shows a redirect instead of following it.
func noFollow(u *user) *http.Client {
	c := *u.c
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// startLink starts a link as u and answers the state Nextcloud would carry back.
func startLink(t *testing.T, u *user) string {
	t.Helper()
	redirect, err := url.Parse(u.ok("POST", linkRoute, nil)["redirect"].(string))
	if err != nil {
		t.Fatal(err)
	}
	state := redirect.Query().Get("state")
	if state == "" || redirect.Query().Get("redirect_uri") == "" {
		t.Fatalf("the redirect to Nextcloud lacks its state or return address: %s", redirect)
	}
	return state
}

// returnFrom is the browser c coming back from Nextcloud; it answers where it was sent.
func (w *cloudWorld) returnFrom(c *http.Client, state, code string) string {
	w.e.t.Helper()
	resp, _ := w.e.do(c, "GET", nextcloud.CallbackPath+"?"+url.Values{"state": {state}, "code": {code}}.Encode(), "")
	if resp.StatusCode != http.StatusFound {
		w.e.t.Fatalf("the return answered %d, want a redirect", resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

func TestOnlyASystemAdministratorReachesTheNextcloudConnection(t *testing.T) {
	w := newCloudWorld(t)
	clerk := w.e.user("clerk@example.com", identity.PermUseProduct, identity.PermAdministrator)
	member := w.e.user("member@example.com", identity.PermUseProduct)
	for _, u := range []*user{clerk, member} {
		u.want(http.StatusForbidden, "GET", toolConnectionsRoute, nil)
		u.want(http.StatusForbidden, "POST", toolConnectionsRoute+"/"+w.conn+"/check", nil)
		u.want(http.StatusForbidden, "DELETE", toolConnectionsRoute+"/"+w.conn, map[string]any{"code": "000000"})
	}
	// A token never links, unlinks or checks: those happen in the person's own browser.
	token := adminToken(w.root)
	for _, route := range []string{"GET " + myToolsRoute, "POST " + linkRoute, "POST " + toolConnectionsRoute + "/" + w.conn + "/check"} {
		method, path, _ := strings.Cut(route, " ")
		if status, out := w.e.bearer(method, path, token, ""); status != http.StatusForbidden || !strings.Contains(out, "session_only") {
			t.Fatalf("a token reached %s: %s", route, out)
		}
	}
	// Without a second factor nothing changes.
	mailRefusal(t, w.root, http.StatusForbidden, "DELETE", toolConnectionsRoute+"/"+w.conn, map[string]any{"code": ""}, "second_factor_required")
	list := w.root.ok("GET", toolConnectionsRoute, nil)
	if len(list["connections"].([]any)) != 1 || !strings.HasSuffix(list["redirect_address"].(string), nextcloud.CallbackPath) {
		t.Fatalf("the administration's view: %v", list)
	}
}

func TestNextcloudAnswersNotFoundWhileItsExperimentalPartIsOff(t *testing.T) {
	e := newInstalledEnv(t, func(*config.Config) {})
	member := e.user("member@example.com", identity.PermUseProduct)
	for _, path := range []string{myToolsRoute, nextcloud.CallbackPath} {
		if out := member.want(http.StatusNotFound, "GET", path, nil); !strings.Contains(out, "experimental_off") {
			t.Fatalf("%s while off: %s", path, out)
		}
	}
}

func TestTheNextcloudConnectionNeverReachesThisMachine(t *testing.T) {
	// The private networks are open, as on an installation inside a company, but the machine is not.
	e := newEnvWith(t, func(c *config.Config) { c.OutwardAllowPrivate = true })
	root := admin(e)
	_, recovery := root.enrolTOTP()
	cloud := newStubCloud(t)
	for i, address := range []string{cloud.srv.URL, "http://localhost:8080", "http://[::1]:8443"} {
		change := connectionChange(t, address, recovery[i])
		if status, out := root.do("POST", toolConnectionsRoute, change); status != http.StatusBadRequest || !strings.Contains(out, "this machine") {
			t.Fatalf("%s was accepted: %d %s", address, status, out)
		}
		change["internal_network"] = true
		change["code"] = recovery[i+3]
		if status, out := root.do("POST", toolConnectionsRoute, change); status != http.StatusBadRequest || !strings.Contains(out, "this machine") {
			t.Fatalf("%s on the internal network was accepted: %d %s", address, status, out)
		}
	}
}

// landingPaths are the only places a return from Nextcloud may send the browser.
var landingPaths = map[string]bool{nextcloud.PathLinkConfirm: true, nextcloud.PathLinkFailed: true,
	nextcloud.PathCheckWorked: true, nextcloud.PathCheckFailed: true}

func TestAHostileReturnFromNextcloudLandsOnlyOnAFixedPath(t *testing.T) {
	w := newCloudWorld(t)
	ann := w.e.user("ann@example.com", identity.PermUseProduct)
	const evil = "https://evil.example/"
	hostile := []url.Values{
		{"state": {"//evil.example/"}, "code": {"x"}},
		{"state": {evil}, "code": {evil}, "return": {evil}},
		{"state": {startLink(t, ann)}, "code": {evil + "\r\nLocation: //evil.example"}},
		{"state": {startLink(t, ann)}, "error": {evil}},
		// A return that links still lands on its fixed path, whatever else the query carries.
		{"state": {startLink(t, ann)}, "code": {w.cloud.code()}, "return": {evil}, "next": {"//evil.example"}, "redirect_uri": {evil}},
	}
	for i, query := range hostile {
		resp, _ := w.e.do(noFollow(ann), "GET", nextcloud.CallbackPath+"?"+query.Encode(), "")
		if got := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || !landingPaths[got] {
			t.Fatalf("hostile return %d answered %d and went to %q", i, resp.StatusCode, got)
		}
	}
}

func TestAReturnFromNextcloudLinksOnlyTheBrowserThatStartedIt(t *testing.T) {
	w := newCloudWorld(t)
	ann := w.e.user("ann@example.com", identity.PermUseProduct)
	state := startLink(t, ann)
	// Another browser, without the flow cookie, brings Ann's state back: refused, and the state is spent.
	stranger := w.e.user("stranger@example.com", identity.PermUseProduct)
	if got := w.returnFrom(noFollow(stranger), state, w.cloud.code()); got != nextcloud.PathLinkFailed {
		t.Fatalf("a return without the flow cookie went to %s", got)
	}
	if got := w.returnFrom(noFollow(ann), state, w.cloud.code()); got != nextcloud.PathLinkFailed {
		t.Fatalf("a spent state linked on its second return: %s", got)
	}
	if n := w.e.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Fatalf("a refused return stored %d account(s)", n)
	}

	state = startLink(t, ann)
	if got := w.returnFrom(noFollow(ann), state, w.cloud.code()); got != nextcloud.PathLinkConfirm {
		t.Fatalf("Ann's own return went to %s", got)
	}
	// The return stores nothing; only Ann's session, in the browser that came back, confirms it.
	if n := w.e.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Fatalf("the return itself stored %d account(s)", n)
	}
	mailRefusal(t, stranger, http.StatusConflict, "POST", confirmRoute, nil, "link_not_finished")
	ann.want(http.StatusNoContent, "POST", confirmRoute, nil)
	tools := ann.ok("GET", myToolsRoute, nil)["tools"].([]any)
	account := tools[0].(map[string]any)["account"].(map[string]any)
	if account["remote_user"] != "ann.cloud" {
		t.Fatalf("Ann's tools: %v", tools)
	}
	// The cookie was cleared on the return, so the same browser cannot use another state with it.
	resp, _ := w.e.do(noFollow(ann), "GET", nextcloud.CallbackPath+"?state=x&code=y", "")
	for _, c := range resp.Cookies() {
		if strings.Contains(c.Name, "nextcloud_flow") && c.MaxAge >= 0 {
			t.Fatalf("the return did not clear the flow cookie: %v", c)
		}
	}
	w.tokensShowNowhere(ann)
}

// tokensShowNowhere fails when a token the stub issued is in an answer, the audit or a stored column as it is.
func (w *cloudWorld) tokensShowNowhere(u *user) {
	w.e.t.Helper()
	audit := w.e.scalar("SELECT coalesce(string_agg(payload::text, ' '), '') FROM audit_entries")
	stored := w.e.scalar("SELECT coalesce(string_agg(encode(access_token_sealed, 'escape') || encode(refresh_token_sealed, 'escape'), ' '), '') FROM tool_accounts")
	_, mine := u.do("GET", myToolsRoute, nil)
	_, admin := w.root.do("GET", toolConnectionsRoute, nil)
	for _, token := range w.cloud.issued() {
		for where, text := range map[string]string{"audit": audit, "stored": stored, "tools": mine, "admin": admin} {
			if strings.Contains(text, token) {
				w.e.t.Fatalf("a token shows in %s", where)
			}
		}
	}
}

func TestLeavingDeletesTheTokensOfLinkedTools(t *testing.T) {
	w := newCloudWorld(t)
	ann := w.e.user("ann@example.com", identity.PermUseProduct)
	bob := w.e.user("bob@example.com", identity.PermUseProduct)
	for _, u := range []*user{ann, bob} {
		w.link(u)
	}
	w.root.ok("POST", "/api/v1/admin/users/"+ann.id+"/disable", nil)
	if n := w.e.count("SELECT count(*) FROM tool_accounts WHERE user_id = $1", ann.id); n != 0 {
		t.Fatal("a disabled person's tokens were kept")
	}
	w.e.sql("UPDATE users SET expires_at = now() - interval '1 minute' WHERE id = $1", bob.id)
	if err := w.e.app.Identity().EndExpiredAccounts(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := w.e.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Fatal("an expired account's tokens were kept")
	}
}

func TestANewMasterKeySealsTheNextcloudSecretsAgain(t *testing.T) {
	w := newCloudWorld(t)
	ann := w.e.user("ann@example.com", identity.PermUseProduct)
	w.link(ann)
	k := &keyEnv{env: w.e, cfg: w.cfg, owner: ann}
	before := k.check(false)
	if len(before.Failures) != 0 {
		t.Fatalf("the sealed Nextcloud values do not open with their own contexts: %+v", before.Failures)
	}
	k.newKey()
	if rep := k.resealAll(); rep.Values < 3 {
		t.Fatalf("the client secret and both tokens must be sealed again: %+v", rep)
	}
	if after := k.check(false); !after.AllCurrent() {
		t.Fatalf("after resealing: %+v", after)
	}
	// A token moved to another person's row does not open there: the context binds it.
	other := w.e.user("other@example.com", identity.PermUseProduct)
	w.e.sql(`INSERT INTO tool_accounts (user_id, connection_id, remote_user, access_token_sealed, refresh_token_sealed, access_expires_at)
		SELECT $1, connection_id, 'other', access_token_sealed, refresh_token_sealed, access_expires_at FROM tool_accounts WHERE user_id = $2`,
		uuid.MustParse(other.id), uuid.MustParse(ann.id))
	if moved := k.check(false); len(moved.Failures) != 2 {
		t.Fatalf("both moved tokens must fail to open: %+v", moved.Failures)
	}
}

// link links u's account through the whole round trip: the start, the return in u's browser and
// the confirmation from u's session.
func (w *cloudWorld) link(u *user) {
	w.e.t.Helper()
	if got := w.returnFrom(noFollow(u), startLink(w.e.t, u), w.cloud.code()); got != nextcloud.PathLinkConfirm {
		w.e.t.Fatalf("%s's return went to %s", u.email, got)
	}
	u.want(http.StatusNoContent, "POST", confirmRoute, nil)
}

// Logging out ends a round trip the person left open: a return that comes after finds no state,
// so whoever signs in next on that browser cannot finish it.
func TestLoggingOutEndsARoundTripThroughNextcloud(t *testing.T) {
	w := newCloudWorld(t)
	ann := w.e.user("ann@example.com", identity.PermUseProduct)
	state := startLink(t, ann)
	ann.ok("POST", "/api/v1/auth/logout", nil)
	if got := w.returnFrom(noFollow(ann), state, w.cloud.code()); got != nextcloud.PathLinkFailed {
		t.Fatalf("a return after logging out went to %s", got)
	}
	if n := w.e.count("SELECT count(*) FROM auth_challenges WHERE kind LIKE 'nextcloud%'"); n != 0 {
		t.Fatalf("%d round trip(s) outlived the session", n)
	}
}

// On https the flow cookie of a round trip through Nextcloud is a __Host- cookie: Secure, at the
// root and without a domain, so a neighbouring site cannot set it. On plain http the prefix
// cannot work, and the cookie still lives at the root.
func TestTheNextcloudFlowCookieIsAHostCookieOnHTTPS(t *testing.T) {
	c := nextcloudFlowCookie(t, "https://wiki.example.com")
	if c.Name != "__Host-kenwerk_nextcloud_flow" || !c.Secure || c.Path != "/" || c.Domain != "" || !c.HttpOnly {
		t.Fatalf("on https: %+v", c)
	}
	if c := nextcloudFlowCookie(t, "http://localhost"); c.Name != "kenwerk_nextcloud_flow" || c.Secure || c.Path != "/" {
		t.Fatalf("on http: %+v", c)
	}
}

// nextcloudFlowCookie gives the flow cookie that a return from Nextcloud sets on an installation at public.
func nextcloudFlowCookie(t *testing.T, public string) *http.Cookie {
	t.Helper()
	e := newEnvWith(t, func(c *config.Config) { c.PublicURL, _ = url.Parse(public) })
	resp, _ := e.do(noRedirect(), "GET", nextcloud.CallbackPath+"?state=x&code=y", "")
	for _, c := range resp.Cookies() {
		if strings.Contains(c.Name, "nextcloud_flow") {
			return c
		}
	}
	t.Fatalf("%s: the return set no flow cookie", public)
	return nil
}

// Adding, changing and removing the connection need a login of the last minutes as well as the
// second factor: an old session with a valid code is refused.
func TestChangingTheNextcloudConnectionNeedsAFreshLogin(t *testing.T) {
	w := newCloudWorld(t)
	w.e.sql("UPDATE sessions SET created_at = now() - interval '11 minutes', reauth_at = NULL WHERE user_id = $1", w.root.id)
	change := connectionChange(t, w.cloud.srv.URL, w.recovery[1])
	change["internal_network"] = true
	mailRefusal(t, w.root, http.StatusForbidden, "POST", toolConnectionsRoute, change, "reauth_required")
	mailRefusal(t, w.root, http.StatusForbidden, "PUT", toolConnectionsRoute+"/"+w.conn, change, "reauth_required")
	mailRefusal(t, w.root, http.StatusForbidden, "DELETE", toolConnectionsRoute+"/"+w.conn, map[string]any{"code": w.recovery[2]}, "reauth_required")
	if n := w.e.count("SELECT count(*) FROM tool_connections"); n != 1 {
		t.Fatalf("a stale login changed the connections: %d", n)
	}
}

// Anonymising a person deletes the tokens of the tools they linked, even when they were disabled
// in a way that left them behind, as a change by plain SQL of an older release does.
func TestAnonymisingDeletesTheTokensOfLinkedTools(t *testing.T) {
	w := newCloudWorld(t)
	ann := w.e.user("ann@example.com", identity.PermUseProduct)
	w.link(ann)
	w.e.sql("UPDATE users SET status = 'disabled' WHERE id = $1", ann.id)
	if n := w.e.count("SELECT count(*) FROM tool_accounts WHERE user_id = $1", ann.id); n != 1 {
		t.Fatalf("the test needs Ann's account still there: %d", n)
	}
	w.root.ok("POST", "/api/v1/admin/users/"+ann.id+"/anonymise", map[string]any{"reason": "left"})
	if n := w.e.count("SELECT count(*) FROM tool_accounts WHERE user_id = $1", ann.id); n != 0 {
		t.Fatal("anonymising kept the tokens of a linked tool")
	}
}
