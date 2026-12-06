// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// Spec 117: signing in only through the identity provider.

// ruleOn is the login section with the rule on and every way shown.
var ruleOn = map[string]any{"provider_only": true, "show_password": true, "show_passkeys": true, "show_provider": true}

// ruleOff is the login section as it starts.
var ruleOff = map[string]any{"provider_only": false, "show_password": true, "show_passkeys": true, "show_provider": true}

// providerAccount makes an account of the identity provider that also holds a password, as an
// account does that was moved to the provider after it had one. It is logged in by password.
func (e *env) providerAccount(p *idp, email string, perms ...string) *user {
	e.t.Helper()
	u := e.user(email, perms...)
	e.sql("UPDATE users SET source = 'oidc' WHERE id = $1", u.id)
	e.sql("INSERT INTO user_identities (provider, subject, user_id, last_login_at) VALUES ($1, $2, $3, now())",
		p.srv.URL, subjectOf(email), u.id)
	return u
}

func subjectOf(email string) string { return "sub-" + email }

// providerClaims are what the provider says of the account of email, with extra claims added.
func providerClaims(email string, extra map[string]any) map[string]any {
	out := map[string]any{"sub": subjectOf(email), "email": email, "name": "Test " + email, "email_verified": true}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// throughProvider logs the account in through the provider, in a browser of its own.
func (e *env) throughProvider(p *idp, u *user, extra map[string]any) *user {
	e.t.Helper()
	c := noRedirect()
	if to := e.oidcLogin(p, c, providerClaims(u.email, extra)); to != "/" {
		e.t.Fatalf("a login through the provider ended at %q", to)
	}
	return &user{e: e, c: c, email: u.email, id: u.id}
}

// signedIn says whether the browser of u still holds a session.
func (u *user) signedIn() bool {
	u.e.t.Helper()
	status, _ := u.do("GET", "/api/v1/me", nil)
	return status == http.StatusOK
}

func TestTheRuleAndAPageWithOnlyTheProviderNeedAProvider(t *testing.T) {
	e := newEnv(t)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	if out := root.want(http.StatusConflict, "PUT", "/api/v1/admin/settings/login", ruleOn); !strings.Contains(out, "no_identity_provider") {
		t.Fatalf("the rule without a provider: %s", out)
	}
	onlyProvider := map[string]any{"provider_only": false, "show_password": false, "show_passkeys": false, "show_provider": true}
	root.want(http.StatusConflict, "PUT", "/api/v1/admin/settings/login", onlyProvider)
	none := map[string]any{"provider_only": false, "show_password": false, "show_passkeys": false, "show_provider": false}
	root.want(http.StatusBadRequest, "PUT", "/api/v1/admin/settings/login", none)
	if e.auditActions("auth.provider_only_on") != 0 {
		t.Fatal("a refused rule was recorded as turned on")
	}
}

func TestTheRuleNeedsALocalSystemAdministratorWhoCanSignIn(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	admin := e.user("admin@example.com", identity.PermAdministrator)
	if out := admin.want(http.StatusConflict, "PUT", "/api/v1/admin/settings/login", ruleOn); !strings.Contains(out, "no_break_glass") {
		t.Fatalf("the rule without a break-glass account: %s", out)
	}
	// A system administrator from the provider is no way in while the provider is down.
	e.providerAccount(p, "remote@example.com", identity.AllGlobalPermissions...)
	admin.want(http.StatusConflict, "PUT", "/api/v1/admin/settings/login", ruleOn)
	// Nor is a local one whose account ends on a date.
	ending := e.user("ending@example.com", identity.AllGlobalPermissions...)
	e.sql("UPDATE users SET expires_at = now() + interval '30 days' WHERE id = $1", ending.id)
	admin.want(http.StatusConflict, "PUT", "/api/v1/admin/settings/login", ruleOn)

	e.createUser("root@example.com", identity.AllGlobalPermissions...)
	admin.ok("PUT", "/api/v1/admin/settings/login", ruleOn)
	if e.auditActions("auth.provider_only_on") != 1 {
		t.Fatal("turning the rule on was not recorded")
	}
}

func TestAPasswordNoLongerOpensAProviderAccountWhileTheRuleHolds(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	pat := e.providerAccount(p, "pat@example.com", identity.PermUseProduct)
	viaProvider := e.throughProvider(p, pat, nil)

	root.ok("PUT", "/api/v1/admin/settings/login", ruleOn)
	if pat.signedIn() {
		t.Fatal("the session a password opened outlived the rule")
	}
	if !viaProvider.signedIn() {
		t.Fatal("the session the provider opened was ended")
	}
	if got := e.login(e.client(), pat.email, adminPassword); got != http.StatusUnauthorized {
		t.Fatalf("a password opened an account of the provider: %d", got)
	}
	if got := e.count("SELECT count(*) FROM audit_pending WHERE action = 'auth.login' AND payload LIKE '%provider_only%'"); got != 1 {
		t.Fatalf("the refused password was not recorded as closed by the rule: %d", got)
	}
	if got := e.login(e.client(), root.email, adminPassword); got != http.StatusOK {
		t.Fatalf("a local account lost its password: %d", got)
	}
	again := e.throughProvider(p, pat, nil)
	if !again.signedIn() {
		t.Fatal("the provider no longer lets its people in")
	}
	if out := again.ok("GET", "/api/v1/me/security", nil); out["provider_only"] != true {
		t.Fatalf("the account does not say the provider is the only way in: %v", out)
	}
}

// A login whose password step came before the rule cannot finish its second step after it.
func TestASecondStepBegunBeforeTheRuleCannotFinishAfterIt(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	pat := e.providerAccount(p, "pat@example.com", identity.PermUseProduct)
	secret, _ := pat.enrolTOTP()
	c := e.client()
	_, step := passwordLogin(t, e, c, pat.email)
	if !step.MFARequired || step.MFAToken == "" {
		t.Fatalf("no second step was asked: %+v", step)
	}
	root.ok("PUT", "/api/v1/admin/settings/login", ruleOn)
	b, _ := json.Marshal(map[string]string{"mfa_token": step.MFAToken, "code": e.freshCode(pat, secret)})
	if resp, _ := e.do(c, "POST", "/api/v1/auth/login/totp", string(b)); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the second step opened an account the rule closes: %d", resp.StatusCode)
	}
}

func TestLettingProviderAccountsInAnotherWayAgainIsAConfirmedChange(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	pat := e.providerAccount(p, "pat@example.com", identity.PermUseProduct)
	root.ok("PUT", "/api/v1/admin/settings/login", ruleOn)

	if out := root.want(http.StatusForbidden, "PUT", "/api/v1/admin/settings/login", ruleOff); !strings.Contains(out, "confirmation_required") {
		t.Fatalf("turning the rule off without a confirmation: %s", out)
	}
	_, recovery := root.enrolTOTP()
	root.want(http.StatusForbidden, "PUT", "/api/v1/admin/settings/login/confirmed",
		map[string]any{"settings": ruleOff, "code": "000000"})
	root.ok("PUT", "/api/v1/admin/settings/login/confirmed", map[string]any{"settings": ruleOff, "code": recovery[0]})
	if e.auditActions("auth.provider_only_off") != 1 {
		t.Fatal("turning the rule off was not recorded")
	}
	if got := e.login(e.client(), pat.email, adminPassword); got != http.StatusOK {
		t.Fatalf("the password did not come back with the rule off: %d", got)
	}
}

func TestTheLastLocalSystemAdministratorStaysWhileTheRuleHolds(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	// Another system administrator, who is no break-glass account as theirs ends on a date.
	other := e.user("other@example.com", identity.AllGlobalPermissions...)
	e.sql("UPDATE users SET expires_at = now() + interval '30 days' WHERE id = $1", other.id)
	root.ok("PUT", "/api/v1/admin/settings/login", ruleOn)

	if out := other.want(http.StatusConflict, "POST", "/api/v1/admin/users/"+root.id+"/disable", nil); !strings.Contains(out, "last_break_glass") {
		t.Fatalf("the last break-glass account was disabled: %s", out)
	}
	ends := time.Now().Add(48 * time.Hour).Format(time.RFC3339)
	other.want(http.StatusConflict, "PUT", "/api/v1/admin/users/"+root.id+"/expiry", map[string]any{"expires_at": ends})
	if !root.signedIn() {
		t.Fatal("the break-glass account lost its session")
	}

	// With a second one, the first may go.
	e.createUser("spare@example.com", identity.AllGlobalPermissions...)
	other.ok("POST", "/api/v1/admin/users/"+root.id+"/disable", nil)
}

func TestATokenOfAProviderAccountRestsThirtyDaysAfterItsLastProviderLogin(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	pat := e.providerAccount(p, "pat@example.com", identity.PermUseProduct)
	secret := pat.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{identity.ScopeRead}})["secret"].(string)
	rootSecret := root.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{identity.ScopeRead}})["secret"].(string)
	e.sql("UPDATE user_identities SET last_login_at = now() - interval '31 days' WHERE user_id = $1", pat.id)

	if got, _ := e.bearer("GET", "/api/v1/me", secret, ""); got != http.StatusOK {
		t.Fatalf("without the rule a token rests: %d", got)
	}
	root.ok("PUT", "/api/v1/admin/settings/login", ruleOn)
	if got, _ := e.bearer("GET", "/api/v1/me", secret, ""); got != http.StatusUnauthorized {
		t.Fatalf("a token worked a month after its owner last came through the provider: %d", got)
	}
	if got, _ := e.bearer("GET", "/api/v1/me", rootSecret, ""); got != http.StatusOK {
		t.Fatalf("the token of a local account rests: %d", got)
	}
	e.throughProvider(p, pat, nil)
	if got, _ := e.bearer("GET", "/api/v1/me", secret, ""); got != http.StatusOK {
		t.Fatalf("a login through the provider did not wake the token: %d", got)
	}
}

func TestAnAppConnectionOfAProviderAccountRestsThirtyDaysAfterItsLastProviderLogin(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	pat := e.providerAccount(p, "pat@example.com", identity.PermUseProduct)
	conn := e.registerApp(root).connect(pat, []string{"content:read"}, nil)
	root.ok("PUT", "/api/v1/admin/settings/login", ruleOn)
	if status, out := e.mcpStatus(conn.access); status != http.StatusOK {
		t.Fatalf("a connection within 30 days of a login through the provider: %d %s", status, out)
	}
	e.sql("UPDATE user_identities SET last_login_at = now() - interval '31 days' WHERE user_id = $1", pat.id)
	if status, _ := e.mcpStatus(conn.access); status != http.StatusUnauthorized {
		t.Fatalf("a connection worked a month after its owner last came through the provider: %d", status)
	}
}

func TestPasskeysOfAProviderAccountRestWhileTheRuleHolds(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	pat := e.providerAccount(p, "pat@example.com", identity.PermUseProduct)
	e.addSoftPasskey(pat)
	pat.ok("POST", "/api/v1/auth/reauth/passkey/begin", map[string]any{})

	root.ok("PUT", "/api/v1/admin/settings/login", ruleOn)
	in := e.throughProvider(p, pat, nil)
	if status, out := in.do("POST", "/api/v1/auth/reauth/passkey/begin", map[string]any{}); status == http.StatusOK {
		t.Fatalf("a resting passkey was offered: %s", out)
	}
	if out := in.want(http.StatusConflict, "POST", "/api/v1/me/passkeys/begin", map[string]any{}); !strings.Contains(out, "provider_only") {
		t.Fatalf("a passkey could be added while the rule holds: %s", out)
	}
	if e.count("SELECT count(*) FROM webauthn_credentials WHERE user_id = $1", pat.id) != 1 {
		t.Fatal("the rule removed a passkey; it only rests")
	}
}

func TestAFreshProviderLoginIsTheSecondFactorOnlyWhileTheRuleHolds(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	pat := e.providerAccount(p, "pat@example.com", identity.AllGlobalPermissions...)
	fresh := func() *user {
		t.Helper()
		c := noRedirect()
		if to, _ := e.freshLoginIn(p, c, providerClaims(pat.email, map[string]any{"auth_time": time.Now().Unix()})); to != "/" {
			t.Fatalf("a fresh login through the provider ended at %q", to)
		}
		return &user{e: e, c: c, email: pat.email, id: pat.id}
	}

	// Without the rule the account may still have a password and a code: the provider is no
	// second factor then.
	before := fresh()
	before.want(http.StatusForbidden, "PUT", "/api/v1/admin/settings/login/confirmed", map[string]any{"settings": ruleOff})

	root.ok("PUT", "/api/v1/admin/settings/login", ruleOn)
	after := fresh()
	after.ok("PUT", "/api/v1/admin/settings/login/confirmed", map[string]any{"settings": ruleOff})
}

// logoutToken signs a logout token of the provider with the claims given over the usual ones.
func (p *idp) logoutToken(claims map[string]any) string {
	all := map[string]any{"iss": p.srv.URL, "aud": "client", "iat": time.Now().Unix(), "exp": time.Now().Add(2 * time.Minute).Unix(),
		"jti": uuid.NewString(), "events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}}}
	for k, v := range claims {
		if v == nil {
			delete(all, k)
			continue
		}
		all[k] = v
	}
	return p.sign(all)
}

// sendLogout posts a logout token as the provider does, server to server.
func (e *env) sendLogout(token string) (int, *http.Response) {
	e.t.Helper()
	resp, _ := e.do(&http.Client{}, "POST", "/api/v1/auth/oidc/backchannel-logout", url.Values{"logout_token": {token}}.Encode(),
		"Content-Type", "application/x-www-form-urlencoded")
	return resp.StatusCode, resp
}

func TestABackChannelLogoutRefusesATokenThatDoesNotHold(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	pat := e.providerAccount(p, "pat@example.com", identity.PermUseProduct)
	in := e.throughProvider(p, pat, map[string]any{"sid": "sid-1"})
	sub := subjectOf(pat.email)

	stranger := newIDP(t)
	bad := map[string]string{
		"empty":         "",
		"not a token":   "not.a.token",
		"other signer":  stranger.logoutToken(map[string]any{"iss": p.srv.URL, "sub": sub}),
		"other client":  p.logoutToken(map[string]any{"aud": "someone-else", "sub": sub}),
		"expired":       p.logoutToken(map[string]any{"exp": time.Now().Add(-time.Minute).Unix(), "sub": sub}),
		"no event":      p.logoutToken(map[string]any{"events": nil, "sub": sub}),
		"other event":   p.logoutToken(map[string]any{"events": map[string]any{"urn:other": map[string]any{}}, "sub": sub}),
		"with a nonce":  p.logoutToken(map[string]any{"nonce": "n", "sub": sub}),
		"no jti":        p.logoutToken(map[string]any{"jti": nil, "sub": sub}),
		"no iat":        p.logoutToken(map[string]any{"iat": nil, "sub": sub}),
		"iat ahead":     p.logoutToken(map[string]any{"iat": time.Now().Add(time.Hour).Unix(), "sub": sub}),
		"no sub or sid": p.logoutToken(nil),
	}
	for name, token := range bad {
		status, resp := e.sendLogout(token)
		if status != http.StatusBadRequest {
			t.Errorf("%s: %d", name, status)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: the answer may be cached", name)
		}
	}
	if !in.signedIn() {
		t.Fatal("a token that does not hold ended a session")
	}
	if e.count("SELECT count(*) FROM audit_pending WHERE action = 'auth.backchannel_logout'") < len(bad)-2 {
		t.Fatal("the refused tokens were not recorded")
	}
}

func TestABackChannelLogoutEndsTheSessionsItNames(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	pat := e.providerAccount(p, "pat@example.com", identity.PermUseProduct)
	sub := subjectOf(pat.email)
	first := e.throughProvider(p, pat, map[string]any{"sid": "sid-1"})
	second := e.throughProvider(p, pat, map[string]any{"sid": "sid-2"})

	if status, _ := e.sendLogout(p.logoutToken(map[string]any{"sid": "sid-1"})); status != http.StatusOK {
		t.Fatalf("a logout by sid: %d", status)
	}
	if first.signedIn() || !second.signedIn() {
		t.Fatal("a logout by sid did not end exactly the session it named")
	}

	// A token issued before a session opened does not end it, and ends the ones opened before.
	e.sql("UPDATE sessions SET created_at = now() - interval '1 hour' WHERE provider_sid = 'sid-2'")
	late := e.throughProvider(p, pat, nil)
	old := p.logoutToken(map[string]any{"sub": sub, "iat": time.Now().Add(-10 * time.Minute).Unix()})
	if status, _ := e.sendLogout(old); status != http.StatusOK || !late.signedIn() || second.signedIn() {
		t.Fatalf("a logout by sub: %d, late %v, second %v", status, late.signedIn(), second.signedIn())
	}

	// A subject nobody here has is answered as done, and ends nothing.
	if status, _ := e.sendLogout(p.logoutToken(map[string]any{"sub": "nobody"})); status != http.StatusOK || !late.signedIn() {
		t.Fatalf("a logout of an unknown subject: %d", status)
	}
}

func TestABackChannelLogoutBySidAndSubjectEndsOnlyThatPersonsSession(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	pat := e.providerAccount(p, "pat@example.com", identity.PermUseProduct)
	kim := e.providerAccount(p, "kim@example.com", identity.PermUseProduct)
	patSession := e.throughProvider(p, pat, map[string]any{"sid": "sid-shared"})
	kimSession := e.throughProvider(p, kim, map[string]any{"sid": "sid-shared"})

	token := p.logoutToken(map[string]any{"sid": "sid-shared", "sub": subjectOf(pat.email)})
	if status, _ := e.sendLogout(token); status != http.StatusOK {
		t.Fatalf("a logout by sid and subject: %d", status)
	}
	if patSession.signedIn() || !kimSession.signedIn() {
		t.Fatalf("a logout by sid and subject: pat %v, kim %v", patSession.signedIn(), kimSession.signedIn())
	}
}

func TestABackChannelLogoutWithoutAProviderIsNotFound(t *testing.T) {
	e := newEnv(t)
	if status, _ := e.sendLogout("x"); status != http.StatusNotFound {
		t.Fatalf("a logout without a provider: %d", status)
	}
}

func TestTheLoginPageShowsTheWaysTheAdministratorChose(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	root.ok("PUT", "/api/v1/admin/settings/login", map[string]any{"provider_only": false, "show_password": false, "show_passkeys": true, "show_provider": true})
	ways := root.ok("GET", "/api/v1/auth/providers", nil)
	if ways["password"] != false || ways["passkey"] != true || ways["oidc"].(map[string]any)["shown"] != true {
		t.Fatalf("the ways shown: %v", ways)
	}
	// Hidden is not closed: the password still works.
	if got := e.login(e.client(), root.email, adminPassword); got != http.StatusOK {
		t.Fatalf("a hidden way was closed: %d", got)
	}
}

func TestGroupsOfTheProviderThatHoldGlobalPermissionsAreMarked(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	if to := e.oidcLogin(p, noRedirect(), map[string]any{"sub": "g-1", "email": "g@example.com", "name": "G",
		"email_verified": true, "groups": []string{"Wiki admins"}}); to != "/" {
		t.Fatalf("login: %s", to)
	}
	e.sql(`INSERT INTO global_grants (permission, subject_type, subject_id)
		SELECT 'administrator', 'group', id FROM groups WHERE name = 'Wiki admins'`)
	out := root.want(http.StatusOK, "GET", "/api/v1/admin/global-permissions", nil)
	if !strings.Contains(out, `"name":"Wiki admins","source":"oidc"`) {
		t.Fatalf("the group of the provider is not marked: %s", out)
	}
	if e.count("SELECT count(*) FROM audit_pending WHERE action = 'group.member_added'") != 1 {
		t.Fatal("joining a group of the provider left no trace in the audit log")
	}
}

// SEC-106: a new password may not hold the name of the site or of the person.
func TestANewPasswordCannotHoldTheNameOfTheSite(t *testing.T) {
	e := newEnv(t)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	for _, bad := range []string{"Test horse battery staple", "correct example battery staple", "anna correct horse battery"} {
		status, out := anna.do("POST", "/api/v1/me/password", map[string]any{"current_password": adminPassword, "new_password": bad})
		if status != http.StatusBadRequest || !strings.Contains(out, "name of this site") {
			t.Errorf("%q: %d %s", bad, status, out)
		}
	}
}
