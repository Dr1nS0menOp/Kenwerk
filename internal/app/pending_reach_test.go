// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/httpapi"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// What may ask, and what an approval hands back (spec 096, wave MC5).

func (e *env) pendingRows() int {
	e.t.Helper()
	return e.count("SELECT count(*) FROM pending_actions")
}

// TestASecretShowsOnlyOnTheApprovalPage (AC-6): the approving browser gets the new secret once;
// the credential that asked learns only that it was done, and the database never holds it.
func TestASecretShowsOnlyOnTheApprovalPage(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.e.ask(w.token, "POST", "/api/v1/admin/scim-tokens", `{"name":"Provisioning"}`)
	status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()})
	var answer struct {
		Approved []struct {
			ResultStatus int `json:"result_status"`
			Result       struct {
				Secret string `json:"secret"`
			} `json:"result"`
		} `json:"approved"`
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil || status != http.StatusOK || len(answer.Approved) != 1 {
		t.Fatalf("approving a new SCIM token: %d %s", status, out)
	}
	secret := answer.Approved[0].Result.Secret
	if len(secret) < 20 || answer.Approved[0].ResultStatus != http.StatusCreated {
		t.Fatalf("the approving browser did not get the secret: %s", out)
	}
	_, result := w.e.bearer("GET", "/api/v1/pending-actions/"+asked.ID+"/result", w.token, "")
	if strings.Contains(result, secret) || !strings.Contains(result, "secret_shown_in_browser") {
		t.Fatalf("the credential's result: %s", result)
	}
	if n := w.e.count("SELECT count(*) FROM pending_actions WHERE position($1 in convert_from(body, 'UTF8') || COALESCE(convert_from(result_body, 'UTF8'), '')) > 0",
		secret); n != 0 {
		t.Fatal("the secret is in the table of pending actions")
	}
	if n := w.e.audited("position($1 in payload) > 0", secret); n != 0 {
		t.Fatal("the secret is in the audit log")
	}
}

// TestEveryRouteThatAnswersWithASecretAsks: a secret route outside the approval class would hand
// the secret to the credential directly, so the list holds only routes that ask.
func TestEveryRouteThatAnswersWithASecretAsks(t *testing.T) {
	e := newEnv(t)
	routes := map[string]httpapi.Route{}
	for _, r := range e.app.Routes() {
		routes[r.Pattern] = r
	}
	for _, pattern := range httpapi.SecretPatterns() {
		if r, ok := routes[pattern]; !ok || !r.Access.Asks() {
			t.Errorf("%s answers with a secret, but is no route that asks", pattern)
		}
	}
	for _, pattern := range httpapi.ApprovalPatterns() {
		if _, ok := routes[pattern]; !ok {
			t.Errorf("the approval class names %s, which is no route", pattern)
		}
	}
}

func TestARequestThatCannotBeShownIsNotAsked(t *testing.T) {
	w := newPendingWorld(t)
	for _, c := range []struct{ name, body, code string }{
		{"a secret field", `{"settings":{"mail":{"password":"hunter2"}}}`, "approval_secret_field"},
		{"a code", `{"settings":{},"code":"123456"}`, "approval_secret_field"},
		{"a token in a list", `{"off":[{"token":"x"}]}`, "approval_secret_field"},
		{"no JSON", `name=x`, "approval_body_not_json"},
		{"too large", `{"off":["` + strings.Repeat("a", 70<<10) + `"]}`, "approval_body_too_large"},
	} {
		status, out := w.e.bearer("PUT", "/api/v1/admin/settings/general", w.token, c.body)
		if status == http.StatusForbidden || !strings.Contains(out, c.code) {
			t.Errorf("%s: %d %s", c.name, status, out)
		}
	}
	if n := w.e.pendingRows(); n != 0 {
		t.Fatalf("%d refused requests were kept", n)
	}
}

// TestAPersonWithoutTheRightIsRefusedNotAsked (AC-2): a credential with every scope, of a person
// who is no administrator, is refused as that person is, and nobody is asked.
func TestAPersonWithoutTheRightIsRefusedNotAsked(t *testing.T) {
	e := newEnv(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	confirmedChange(e, "assistants", map[string]any{"mode": "on", "administration": true})
	for _, token := range []string{assistantToken(member, everyScopeWithAdministration, ""), e.tokenWith(member, everyScopeWithAdministration, "")} {
		if status, out := e.bearer("PUT", "/api/v1/admin/features", token, `{"off":["blog"],"new_off":[]}`); status != http.StatusForbidden ||
			!strings.Contains(out, `"forbidden"`) {
			t.Errorf("a member's token: %d %s", status, out)
		}
	}
	if n := e.pendingRows(); n != 0 {
		t.Fatalf("%d actions wait that their person could not do", n)
	}
}

func TestACredentialWithoutTheScopeIsRefusedNotAsked(t *testing.T) {
	w := newPendingWorld(t)
	reader := assistantToken(w.owner, []string{"content:read", "admin:read"}, "")
	if status, out := w.e.bearer("PUT", "/api/v1/admin/features", reader, `{"off":["blog"],"new_off":[]}`); status != http.StatusForbidden ||
		strings.Contains(out, "approval_required") {
		t.Fatalf("a token without admin:write: %d %s", status, out)
	}
	if n := w.e.pendingRows(); n != 0 {
		t.Fatalf("%d actions wait without their scope", n)
	}
}

// TestAdministrationThroughAssistantsIsOffUntilAConfirmedChange (D10, D58): an assistant cannot
// ask for a change of Administration until a system administrator allowed it with a second factor;
// a script's token asks either way, and turning it off stops what waits.
func TestAdministrationThroughAssistantsIsOffUntilAConfirmedChange(t *testing.T) {
	e := newEnv(t)
	root := e.user("root@example.com", identity.PermUseProduct, identity.PermAdministrator, identity.PermSystemAdministrator)
	assistant := assistantToken(root, everyScopeWithAdministration, "")
	features := `{"off":["blog"],"new_off":[]}`
	if status, out := e.bearer("PUT", "/api/v1/admin/features", assistant, features); status != http.StatusForbidden ||
		!strings.Contains(out, "assistants_no_administration") {
		t.Fatalf("an assistant on a new instance: %d %s", status, out)
	}
	if status, out := root.do("PUT", "/api/v1/admin/settings/assistants", map[string]any{"mode": "on", "administration": true}); status != http.StatusForbidden ||
		!strings.Contains(out, "confirmation_required") {
		t.Fatalf("allowing it without a second factor: %d %s", status, out)
	}
	e.ask(e.tokenWith(root, everyScopeWithAdministration, ""), "PUT", "/api/v1/admin/features", features)
	codes := unusedCodes(root)
	root.ok("PUT", "/api/v1/admin/settings/assistants/confirmed", confirmed(map[string]any{"mode": "on", "administration": true},
		nextCode(t, codes), ""))
	asked := e.ask(assistant, "PUT", "/api/v1/admin/features", features)
	root.ok("PUT", "/api/v1/admin/settings/assistants", map[string]any{"mode": "on", "administration": false})
	if status, out := root.approve(asked.ID, map[string]any{"code": nextCode(t, codes)}); status != http.StatusConflict ||
		!strings.Contains(out, "pending_changed") {
		t.Fatalf("approving after it was turned off: %d %s", status, out)
	}
}

// TestAScriptAsksForAdministrationButNotForSharing (D45): a script's token reached no change of
// Administration before, so it asks now; what it reached before it still does directly.
func TestAScriptAsksForAdministrationButNotForSharing(t *testing.T) {
	w := newPendingWorld(t)
	script := w.e.tokenWith(w.owner, everyScopeWithAdministration, "")
	w.e.ask(script, "PUT", "/api/v1/admin/features", `{"off":["blog"],"new_off":[]}`)
	body := `{"kind":"edit","subjects":[{"type":"user","id":"` + w.owner.id + `"}]}`
	if status, out := w.e.bearer("PUT", "/api/v1/pages/"+w.page+"/restrictions", script, body); status != http.StatusNoContent {
		t.Fatalf("a script's page restriction: %d %s", status, out)
	}
	w.e.ask(w.token, "PUT", "/api/v1/pages/"+w.page+"/restrictions", body)
}

// TestAServiceAccountsActionGoesToAnotherAdministrator (D60): no session of its own, so an
// administrator approves, and not the one who gave it its token while another exists.
func TestAServiceAccountsActionGoesToAnotherAdministrator(t *testing.T) {
	w := newPendingWorld(t)
	other := w.e.user("other@example.com", identity.PermUseProduct, identity.PermAdministrator)
	otherCodes := unusedCodes(other)
	account := w.owner.ok("POST", "/api/v1/admin/service-accounts", map[string]any{"name": "Deploy"})["id"].(string)
	made, out := w.owner.do("POST", "/api/v1/admin/service-accounts/"+account+"/tokens",
		map[string]any{"name": "deploy", "scopes": []string{"admin:read", "admin:write"}})
	if made != http.StatusCreated {
		t.Fatalf("a token of the service account: %d %s", made, out)
	}
	// The account itself must hold the right it asks to use, as any person (AC-2).
	w.e.sql("SELECT rbac_add_permissions(NULL, 'user', $1::uuid, ARRAY['administrator'])", account)
	var token struct {
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal([]byte(out), &token); err != nil {
		t.Fatal(err)
	}
	w.e.ask(token.Secret, "PUT", "/api/v1/admin/features", `{"off":["blog"],"new_off":[]}`)
	var id string
	if err := w.e.app.Pool().QueryRow(t.Context(), "SELECT id FROM pending_actions WHERE service_account").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if status, _ := w.owner.do("GET", "/api/v1/pending-actions/"+id, nil); status != http.StatusNotFound {
		t.Fatalf("the maker of the token opened its action while another administrator exists: %d", status)
	}
	if listed := other.ok("GET", "/api/v1/pending-actions", nil)["pending_actions"].([]any); len(listed) != 1 {
		t.Fatalf("the other administrator sees %d actions", len(listed))
	}
	if status, out := other.approve(id, map[string]any{"code": nextCode(t, otherCodes)}); status != http.StatusOK || !w.blogOff() {
		t.Fatalf("the other administrator's approval: %d %s", status, out)
	}
}

func TestAtMostTwentyActionsOfAPersonWait(t *testing.T) {
	w := newPendingWorld(t)
	for range 20 {
		w.askFeaturesOff()
	}
	if status, out := w.e.bearer("PUT", "/api/v1/admin/features", w.token, `{"off":["blog"],"new_off":[]}`); status != http.StatusTooManyRequests ||
		!strings.Contains(out, "too_many_pending_actions") {
		t.Fatalf("the 21st: %d %s", status, out)
	}
}

// TestEveryRouteThatAsksMakesAPendingAction (AC-1): walking the real route table, an assistant's
// token with every scope is asked to wait on every route that asks, and a script's token only on
// the session-only ones. A new route is covered the moment it exists.
func TestEveryRouteThatAsksMakesAPendingAction(t *testing.T) {
	w := newPendingWorld(t)
	script := w.e.tokenWith(w.owner, everyScopeWithAdministration, "")
	assistant, walked := w.token, 0
	for _, r := range w.e.app.Routes() {
		if !r.Access.Asks() {
			continue
		}
		walked++
		if walked%15 == 0 {
			// The limit on deleting and sharing per assistant's token would refuse the rest; an
			// account holds at most 25 tokens that still work, so the old one ends first.
			w.e.sql("UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1 AND assistant AND revoked_at IS NULL", w.owner.id)
			assistant = assistantToken(w.owner, everyScopeWithAdministration, "")
		}
		method, path := samplePath(r.Pattern)
		body := ""
		if method != http.MethodGet {
			body = "{}"
		}
		w.e.ask(assistant, method, path, body)
		sessionOnly := strings.HasPrefix(r.Access.String(), "session-only") || strings.HasPrefix(r.Access.String(), "sensitive")
		if _, out := w.e.bearer(method, path, script, body); strings.Contains(out, "approval_required") != sessionOnly {
			t.Errorf("%s with a script's token: %s", r.Pattern, out)
		}
		// At most 20 wait at once per person; end them before the next round.
		w.e.sql("UPDATE pending_actions SET status = 'refused'")
	}
	if walked < 110 {
		t.Fatalf("only %d routes ask", walked)
	}
}

// TestEveryRouteThatAsksHasKenwerksWords (D54): the approval page says in Kenwerk's words what a
// request asks, from one line per route in en.json; a route that asks without one fails here.
func TestEveryRouteThatAsksHasKenwerksWords(t *testing.T) {
	e := newEnv(t)
	raw, err := os.ReadFile("../../web/src/locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var words struct {
		Routes map[string]string `json:"pendingRoutes"`
	}
	if err := json.Unmarshal(raw, &words); err != nil {
		t.Fatal(err)
	}
	asking := map[string]bool{}
	for _, r := range e.app.Routes() {
		if r.Access.Asks() {
			asking[r.Pattern] = true
			if strings.TrimSpace(words.Routes[r.Pattern]) == "" {
				t.Errorf("%s asks, and en.json has no words for it under pendingRoutes", r.Pattern)
			}
		}
	}
	for pattern := range words.Routes {
		if !asking[pattern] {
			t.Errorf("en.json has words for %s, which does not ask", pattern)
		}
	}
}

// TestAnApprovalStaysInsideTheSpacesOfTheCredential (D50): a credential limited to one space
// cannot reach another through a person who reaches both.
func TestAnApprovalStaysInsideTheSpacesOfTheCredential(t *testing.T) {
	w := newPendingWorld(t)
	other, _ := w.owner.space("OTH")
	outside := w.owner.page(other, nil, "Elsewhere", "text")
	limited := assistantToken(w.owner, []string{"content:read", "content:share"}, w.space)
	body := `{"kind":"edit","subjects":[{"type":"user","id":"` + w.owner.id + `"}]}`
	asked := w.e.ask(limited, "PUT", "/api/v1/pages/"+outside+"/restrictions", body)
	if status, out := w.owner.approve(asked.ID, map[string]any{}); status != http.StatusOK || !strings.Contains(out, `"result_status":404`) {
		t.Fatalf("approving a request outside the credential's space: %d %s", status, out)
	}
	if n := w.e.count("SELECT count(*) FROM page_restrictions WHERE page_id = $1", outside); n != 0 {
		t.Fatal("the request reached a page outside the credential's space")
	}
}

// TestAPendingActionCannotBecomeANeverRoute (AC-4): even a stored request changed to a route no
// credential reaches, with a digest to match, is checked against the router before it runs.
func TestAPendingActionCannotBecomeANeverRoute(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	w.e.sql(`UPDATE pending_actions SET method = 'POST', path = '/api/v1/me/password', route = 'POST /api/v1/me/password',
		body = convert_to('{}', 'UTF8'),
		digest = sha256(convert_to('POST', 'UTF8') || '\x00'::bytea || convert_to('/api/v1/me/password', 'UTF8') || '\x00'::bytea ||
			'\x00'::bytea || convert_to('{}', 'UTF8') || '\x00'::bytea) WHERE id = $1`, asked.ID)
	if status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusConflict ||
		!strings.Contains(out, "pending_changed") {
		t.Fatalf("a stored request of a never route: %d %s", status, out)
	}
}
