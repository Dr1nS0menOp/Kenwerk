// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/assistants"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Consent for granular scopes (spec 129, wave TK3, D15 and D61): an app that asks for granular
// scopes gets at most what it asked, as far as the person may give it.

// screenOf is what the consent screen of query answers u: the scopes it starts with and offers.
func screenOf(u *user, query string) (requested, offered []string, ticket any) {
	u.e.t.Helper()
	status, screen := consentOf(u, query)
	consent, ok := screen["consent"].(map[string]any)
	if status != http.StatusOK || !ok {
		u.e.t.Fatalf("the consent screen: %d %v", status, screen)
	}
	return anyStrings(consent["requested"]), anyStrings(consent["offered"]), consent["ticket"]
}

// connectAsking opens the consent screen of an app that asks for these scopes.
func connectAsking(u *user, app *oauthApp, scopes string) (query string, requested, offered []string, ticket any) {
	u.e.t.Helper()
	app.newPKCE()
	query = app.query(map[string]string{"scope": scopes})
	requested, offered, ticket = screenOf(u, query)
	return query, requested, offered, ticket
}

// decisionRefused posts a decision and expects 400 and nothing stored.
func decisionRefused(u *user, query string, ticket any, why string, scopes ...string) {
	u.e.t.Helper()
	status, out := u.do("POST", "/api/v1/oauth/consent", map[string]any{"query": query, "ticket": ticket, "approve": true,
		"scopes": scopes, "days": 30})
	if status != http.StatusBadRequest {
		u.e.t.Errorf("%s (%v): %d %s", why, scopes, status, out)
	}
	nothingIssued(u.e)
}

func nothingIssued(e *env) {
	e.t.Helper()
	for _, table := range []string{"assistant_grants", "assistant_codes", "assistant_tokens"} {
		if n := e.rowsIn(table); n != 0 {
			e.t.Fatalf("%s holds %d rows after a refusal", table, n)
		}
	}
}

func sameNames(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func TestAnAppAskingGranularScopesGetsNothingItDidNotAskFor(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	query, requested, offered, ticket := connectAsking(root, app, "page:read comment:read")
	want := []string{"page:read", "comment:read"}
	if !sameNames(requested, want) || !sameNames(offered, want) {
		t.Fatalf("requested %v, offered %v, want %v", requested, offered, want)
	}
	for _, scope := range []string{"page:write", "attachment:read", "content:read", "content:write", "account:read"} {
		decisionRefused(root, query, ticket, "a scope the app never asked for", "page:read", scope)
	}
}

func TestAMixedRequestIsNarrowedAndNeverWidened(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	query, requested, offered, ticket := connectAsking(root, app, "content:read comment:write")
	want := []string{"content:read", "comment:write"}
	if !sameNames(requested, want) || !sameNames(offered, want) {
		t.Fatalf("requested %v, offered %v, want %v", requested, offered, want)
	}
	for _, scope := range []string{"content:write", "page:write", "page:read"} {
		decisionRefused(root, query, ticket, "wider than asked", "comment:write", scope)
	}
	code := answer(t, decide(root, query, true, []string{"comment:write"}, nil)).Get("code")
	if status, tokens := e.exchange(app.codeForm(code)); status != http.StatusOK || tokens["scope"] != "comment:write" {
		t.Fatalf("the narrowed connection: %d %v", status, tokens)
	}
	var stored []string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT scopes FROM assistant_grants").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(stored, []string{"comment:write"}) {
		t.Fatalf("the grant holds %v", stored)
	}
}

// TestAnAppThatAsksForEverythingGetsOneStyleAndStartsWithReading (D80, D81): the screen holds the classic scopes alone,
// starts with those that read, and the server refuses the granular ones it does not show. What stays off, the app
// cannot do.
func TestAnAppThatAsksForEverythingGetsOneStyleAndStartsWithReading(t *testing.T) {
	e := newEnv(t)
	person := e.user("person@example.com", identity.PermUseProduct)
	app := e.registerApp(admin(e))
	query, requested, offered, ticket := connectAsking(person, app, strings.Join(assistants.OfferedScopes, " "))
	classic := []string{"content:read", "content:write", "content:delete", "content:share", "content:export", "spaces:manage",
		"people:read", "account:read", "account:write"}
	if !sameNames(offered, classic) || !sameNames(requested, []string{"content:read", "people:read", "account:read"}) {
		t.Fatalf("requested %v, offered %v", requested, offered)
	}
	for _, scope := range []string{"page:read", "page:write", "page:delete", "admin:read"} {
		decisionRefused(person, query, ticket, "a scope the screen does not show", "content:read", scope)
	}
	code := answer(t, decide(person, query, true, []string{"content:read"}, nil)).Get("code")
	status, tokens := e.exchange(app.codeForm(code))
	if status != http.StatusOK || tokens["scope"] != "content:read" {
		t.Fatalf("a connection that reads content: %d %v", status, tokens)
	}
	if got := e.toolCall(tokens["access_token"].(string), "update_page"); got.status != http.StatusForbidden {
		t.Errorf("the app writes a page while its switch is off: %+v", got)
	}
}

// TestATrustedAppThatAsksForEverythingStartsWithoutAdministration (D81): Administration is on the screen of an
// administrator, and off until they switch it on.
func TestATrustedAppThatAsksForEverythingStartsWithoutAdministration(t *testing.T) {
	w := newPendingWorld(t)
	_, requested, offered, _ := connectAsking(w.owner, w.trustedApp(), strings.Join(assistants.OfferedScopes, " "))
	if !sameNames(offered, identity.ChoosableScopes) || !sameNames(requested, []string{"content:read", "people:read", "account:read"}) {
		t.Fatalf("requested %v, offered %v", requested, offered)
	}
}

// TestAClassicRequestKeepsItsScreenAndOffersNoGranularScope: what spec 096 offers for classic
// scopes stays (D61); a granular scope such a request never named is refused.
func TestAClassicRequestKeepsItsScreenAndOffersNoGranularScope(t *testing.T) {
	e := newEnv(t)
	person := e.user("person@example.com", identity.PermUseProduct)
	app := e.registerApp(admin(e))
	query, requested, offered, ticket := connectAsking(person, app, "content:read")
	classic := []string{"content:read", "content:write", "content:delete", "content:share", "content:export", "spaces:manage",
		"people:read", "account:read", "account:write"}
	if !sameNames(requested, []string{"content:read"}) || !sameNames(offered, classic) {
		t.Fatalf("requested %v, offered %v", requested, offered)
	}
	decisionRefused(person, query, ticket, "a granular scope on a classic request", "content:read", "comment:write")
}

func TestAPersonIsOfferedOnlyWhatTheyMayGiveOfWhatWasAsked(t *testing.T) {
	e := newEnv(t)
	person := e.user("person@example.com", identity.PermUseProduct)
	app := e.registerApp(admin(e))
	query, requested, offered, ticket := connectAsking(person, app, "page:read admin.settings:read")
	if !sameNames(requested, []string{"page:read"}) || !sameNames(offered, []string{"page:read"}) {
		t.Fatalf("requested %v, offered %v", requested, offered)
	}
	decisionRefused(person, query, ticket, "a scope the person may not give", "page:read", "admin.settings:read")
	// Nothing of what was asked may be given: the screen offers nothing, not the read-only proposal.
	query, requested, offered, ticket = connectAsking(person, app, "admin.users:write")
	if requested == nil && offered == nil {
		requested, offered = []string{}, []string{}
	}
	if len(requested) != 0 || len(offered) != 0 {
		t.Fatalf("requested %v, offered %v for a request of nothing the person may give", requested, offered)
	}
	decisionRefused(person, query, ticket, "the proposal in place of an ungivable request", "content:read")
	decisionRefused(person, query, ticket, "nothing chosen")
}

// adminWrites are every granular scope inside admin:write.
var adminWrites = []string{"admin.users:write", "admin.groups:write", "admin.permissions:write", "admin.settings:write",
	"admin.content:write", "admin.automation:write", "admin.tokens:write", "admin.system:write"}

func TestGranularScopesOfAdministrationKeepTheRulesOfTheirClassicScope(t *testing.T) {
	w := newPendingWorld(t)
	app := w.trustedApp()
	asked := strings.Join(append([]string{"page:read", "admin.settings:read"}, adminWrites...), " ")
	_, _, offered, _ := connectAsking(w.owner, app, asked)
	if !sameNames(offered, append([]string{"page:read", "admin.settings:read"}, adminWrites...)) {
		t.Fatalf("a trusted app is offered %v while administration through assistants is on", offered)
	}
	w.owner.ok("PUT", "/api/v1/admin/settings/assistants", map[string]any{"mode": "on", "administration": false})
	query, _, offered, ticket := connectAsking(w.owner, app, asked)
	if !sameNames(offered, []string{"page:read", "admin.settings:read"}) {
		t.Fatalf("offered while administration through assistants is off: %v", offered)
	}
	for _, scope := range adminWrites {
		decisionRefused(w.owner, query, ticket, "a change of Administration while it is off", "page:read", scope)
	}
	// Reading Administration holds to 30 days and every space, whichever style names it.
	for why, body := range map[string]map[string]any{
		"90 days":       {"days": 90},
		"chosen spaces": {"days": 30, "spaces": []string{w.space}},
	} {
		body["query"], body["ticket"], body["approve"], body["scopes"] = query, ticket, true, []string{"admin.settings:read"}
		if status, out := w.owner.do("POST", "/api/v1/oauth/consent", body); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", why, status, out)
		}
	}
	nothingIssued(w.e)
}

func TestAnUntrustedAppIsOfferedNoGranularScopeOfAdministration(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	query, _, offered, ticket := connectAsking(root, app, "page:read admin.users:read admin.system:read")
	if !sameNames(offered, []string{"page:read"}) {
		t.Fatalf("offered %v", offered)
	}
	decisionRefused(root, query, ticket, "Administration for an app nobody trusted", "admin.users:read")
}

func TestAReadOnlyInstanceOffersOnlyGranularScopesThatRead(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	root.ok("PUT", "/api/v1/admin/settings/assistants", map[string]any{"mode": "read_only"})
	query, _, offered, ticket := connectAsking(root, app, "page:read page:write page:export comment:delete")
	if !sameNames(offered, []string{"page:read"}) {
		t.Fatalf("offered %v", offered)
	}
	for _, scope := range []string{"page:write", "page:export", "comment:delete"} {
		decisionRefused(root, query, ticket, "a change on a read-only instance", scope)
	}
}

func TestAnUnknownScopeIsRefusedInTheRequestAndInTheDecision(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	for _, scope := range []string{"page:reed", "admin.audit:read", "admin:audit", "any", "none", "write", "read", "Page:Read"} {
		app.newPKCE()
		status, out := consentOf(root, app.query(map[string]string{"scope": "page:read " + scope}))
		redirect, _ := out["redirect"].(string)
		if status != http.StatusOK || out["consent"] != nil || answer(t, redirect).Get("error") != "invalid_scope" {
			t.Errorf("%s: %d %v", scope, status, out)
		}
		// Each screen counts against the person's screens of the hour.
		if scope == "none" {
			root = e.user("second@example.com", identity.AllGlobalPermissions...)
		}
	}
	query, _, _, ticket := connectAsking(root, app, "page:read")
	for _, scope := range []string{"write", "any", "none", "offline_access", "admin.audit:read", "page:reed", ""} {
		decisionRefused(root, query, ticket, "an unknown name", "page:read", scope)
	}
}

func TestADecisionAlteredOnTheWayBackIsRefused(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	query, _, _, ticket := connectAsking(root, app, "page:read")
	widened := app.query(map[string]string{"scope": "page:read page:write"})
	status, out := root.do("POST", "/api/v1/oauth/consent", map[string]any{"query": widened, "ticket": ticket, "approve": true,
		"scopes": []string{"page:write"}, "days": 30})
	if status != http.StatusForbidden || !strings.Contains(out, "consent_expired") {
		t.Errorf("a request altered after the screen: %d %s", status, out)
	}
	// The same parameters twice: the request the server reads is the one the ticket signed.
	doubled := query + "&scope=page%3Awrite"
	status, out = root.do("POST", "/api/v1/oauth/consent", map[string]any{"query": doubled, "ticket": ticket, "approve": true,
		"scopes": []string{"page:write"}, "days": 30})
	if status != http.StatusForbidden {
		t.Errorf("a second scope parameter: %d %s", status, out)
	}
	decisionRefused(root, query, ticket, "a body with more than was asked", "page:read", "page:write")
	nothingIssued(e)
}

func TestAnAppReadsBothStylesInTheDiscoveryDocuments(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource/mcp"} {
		_, out := e.do(e.client(), "GET", path, "")
		for _, scope := range []string{`"content:read"`, `"admin:write"`, `"page:read"`, `"admin.system:write"`} {
			if !strings.Contains(out, scope) {
				t.Errorf("%s does not list %s", path, scope)
			}
		}
		for _, scope := range []string{`"admin.audit:read"`, `"admin:audit"`} {
			if strings.Contains(out, scope) {
				t.Errorf("%s lists %s, which nobody can choose", path, scope)
			}
		}
	}
}

func TestATrustedAppGivesNoAdministrationToSomeoneWhoIsNotAnAdministrator(t *testing.T) {
	w := newPendingWorld(t)
	app := w.trustedApp()
	person := w.e.user("person@example.com", identity.PermUseProduct)
	query, _, offered, ticket := connectAsking(person, app, "page:read admin.users:read admin.settings:write")
	if !sameNames(offered, []string{"page:read"}) {
		t.Fatalf("offered %v", offered)
	}
	for _, scope := range []string{"admin.users:read", "admin.settings:write"} {
		decisionRefused(person, query, ticket, "Administration to someone who is no administrator", "page:read", scope)
	}
}

func TestAGranularReadOfAdministrationNeedsAFreshLogin(t *testing.T) {
	w := newPendingWorld(t)
	app := w.trustedApp()
	query, _, _, ticket := connectAsking(w.owner, app, "admin.settings:read")
	w.e.sql("UPDATE sessions SET created_at = now() - interval '11 minutes', reauth_at = NULL WHERE user_id = $1", w.owner.id)
	status, out := w.owner.do("POST", "/api/v1/oauth/consent", map[string]any{"query": query, "ticket": ticket, "approve": true,
		"scopes": []string{"admin.settings:read"}, "days": 30})
	if status != http.StatusForbidden || !strings.Contains(out, "reauth_required") {
		t.Fatalf("a login of eleven minutes ago: %d %s", status, out)
	}
	nothingIssued(w.e)
}

// TestAConsentDecisionSentTwiceMakesNoSecondConnection: the app's code challenge is accepted once.
func TestAConsentDecisionSentTwiceMakesNoSecondConnection(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	app := e.registerApp(root)
	query, _, _, ticket := connectAsking(root, app, "page:read")
	body := map[string]any{"query": query, "ticket": ticket, "approve": true, "scopes": []string{"page:read"}, "days": 30}
	status, first := root.do("POST", "/api/v1/oauth/consent", body)
	if status != http.StatusOK || !strings.Contains(first, "code=") {
		t.Fatalf("the decision: %d %s", status, first)
	}
	if _, second := root.do("POST", "/api/v1/oauth/consent", body); strings.Contains(second, "code=") {
		t.Fatalf("the decision sent again: %s", second)
	}
	if n := e.count("SELECT count(*) FROM assistant_grants WHERE ended_at IS NULL"); n != 1 {
		t.Errorf("%d live connections after a replay", n)
	}
	// The second attempt's connection is ended at once, and with it whatever was stored for it.
	if n := e.count(`SELECT count(*) FROM assistant_codes c JOIN assistant_grants g ON g.id = c.grant_id WHERE g.ended_at IS NULL`); n != 1 {
		t.Errorf("%d codes of a live connection after a replay", n)
	}
}

// TestEveryScopeAnAppCanBeGivenHasAText: the consent screen and the list of connected apps show a
// classic scope by its translation and a granular one by the words of GET /scopes.
func TestEveryScopeAnAppCanBeGivenHasAText(t *testing.T) {
	e := newEnv(t)
	raw, err := os.ReadFile("../../web/src/locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var texts struct {
		ScopeWords map[string]string `json:"scopeWords"`
	}
	if err := json.Unmarshal(raw, &texts); err != nil {
		t.Fatal(err)
	}
	// GET /scopes keeps words of its own for every granular scope, for scripts.
	served := servedScopeWords(t, e)
	for _, scope := range assistants.OfferedScopes {
		if identity.IsGranularScope(scope) && served[scope] == "" {
			t.Errorf("%s has no words", scope)
		}
		if texts.ScopeWords[strings.NewReplacer(":", "_", ".", "_").Replace(scope)] == "" {
			t.Errorf("%s has no translation", scope)
		}
	}
}

// servedScopeWords are the words GET /scopes answers, by scope.
func servedScopeWords(t *testing.T, e *env) map[string]string {
	t.Helper()
	var catalogue struct {
		Scopes []identity.ScopeInfo `json:"scopes"`
	}
	if err := json.Unmarshal([]byte(admin(e).want(http.StatusOK, "GET", "/api/v1/scopes", nil)), &catalogue); err != nil {
		t.Fatal(err)
	}
	words := map[string]string{}
	for _, s := range catalogue.Scopes {
		words[s.Name] = s.Words
	}
	return words
}
