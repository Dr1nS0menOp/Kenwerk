// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// trustedApp adds an app an administrator trusted for Administration.
func (w pendingWorld) trustedApp() *oauthApp {
	w.e.t.Helper()
	w.owner.ok("POST", "/api/v1/auth/reauth", map[string]any{"password": adminPassword})
	out := w.owner.ok("POST", "/api/v1/admin/assistants/clients", map[string]any{"name": "Desk assistant",
		"redirect_uris": []string{appRedirect}, "trusted_admin": true})
	return &oauthApp{e: w.e, clientID: out["client_id"].(string)}
}

// offeredByConsent lists the scopes the consent screen offers the person for app.
func offeredByConsent(u *user, app *oauthApp) []any {
	u.e.t.Helper()
	app.newPKCE()
	status, screen := consentOf(u, app.query(map[string]string{"scope": "content:read admin:read admin:write"}))
	consent, _ := screen["consent"].(map[string]any)
	offered, _ := consent["offered"].([]any)
	if status != http.StatusOK {
		u.e.t.Fatalf("the consent screen: %d %v", status, screen)
	}
	return offered
}

// TestAConnectionOfAnAppAsksAndThePersonApproves ("After MC5", step 5): an app trusted for
// Administration, connected with admin:write while administration through assistants is
// allowed, asks over /mcp; the person approves; the run names the connection and its app. An
// ended connection's waiting request is never approved.
func TestAConnectionOfAnAppAsksAndThePersonApproves(t *testing.T) {
	w := newPendingWorld(t)
	app := w.trustedApp()
	conn := app.connect(w.owner, []string{"content:read", "admin:read", "admin:write"}, nil)
	cs, _ := w.approvingMCPClient(conn.access, "2026-07-28", true)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "call_api", Arguments: featuresOffCall})
	if err != nil || res.IsError || !w.blogOff() {
		t.Fatalf("an app's request after approval: %v %v %s", err, res.IsError, toolText(res))
	}
	if n := w.e.audited(`payload LIKE '%"kind":"grant"%' AND payload LIKE '%"client_name":"Desk assistant"%'
		AND payload LIKE '%"pending_action_id":"%'`); n == 0 {
		t.Fatal("the approved run does not name the connection and its app")
	}
	waiting, _ := w.approvingMCPClient(conn.access, "2026-07-28", false)
	if _, err := waiting.CallTool(context.Background(), &sdk.CallToolParams{Name: "call_api", Arguments: featuresOffCall}); err != nil {
		t.Fatal(err)
	}
	var id, grant string
	if err := w.e.app.Pool().QueryRow(t.Context(), "SELECT id FROM pending_actions WHERE status = 'pending'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := w.e.app.Pool().QueryRow(t.Context(), "SELECT id FROM assistant_grants").Scan(&grant); err != nil {
		t.Fatal(err)
	}
	w.owner.ok("DELETE", "/api/v1/me/connected-apps/"+grant, nil)
	if status, out := w.owner.approve(id, map[string]any{"code": w.code()}); status != http.StatusConflict || !strings.Contains(out, "pending_changed") {
		t.Fatalf("approving a request of an ended connection: %d %s", status, out)
	}
}

// TestAdminWriteIsOfferedOnlyWhileAdministrationThroughAssistantsIsAllowed (D59).
func TestAdminWriteIsOfferedOnlyWhileAdministrationThroughAssistantsIsAllowed(t *testing.T) {
	w := newPendingWorld(t)
	app := w.trustedApp()
	if offered := offeredByConsent(w.owner, app); !slices.Contains(offered, any("admin:write")) {
		t.Fatalf("a trusted app is not offered admin:write while it is allowed: %v", offered)
	}
	w.owner.ok("PUT", "/api/v1/admin/settings/assistants", map[string]any{"mode": "on", "administration": false})
	if offered := offeredByConsent(w.owner, app); slices.Contains(offered, any("admin:write")) || !slices.Contains(offered, any("admin:read")) {
		t.Fatalf("offered while administration through assistants is off: %v", offered)
	}
}
