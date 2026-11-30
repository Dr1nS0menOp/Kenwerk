// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// Spec 104: the routes of Administration for the example space are for administrators, and a
// token only reads them (ADR-052): what it asks to change waits for the person (spec 096, MC5).

func TestOnlyAnAdministratorReadsTheStateOfTheExampleSpace(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	member := e.user("member@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	member.want(http.StatusForbidden, "GET", "/api/v1/admin/example-space", nil)
	state := admin.ok("GET", "/api/v1/admin/example-space", nil)
	if state["space"] != nil || state["people"].(float64) != 0 || state["decided"] != false {
		t.Fatalf("a new installation has no example space: %v", state)
	}
}

func TestTheSettingOfTheExampleSpaceAnswersWithTheStateItStored(t *testing.T) {
	e := newEnvWith(t, withExample)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	member := e.user("member@example.com", identity.PermUseProduct)
	member.want(http.StatusForbidden, "PUT", "/api/v1/admin/example-space/settings", map[string]any{"automatic": false})
	for _, wrong := range []any{map[string]any{}, map[string]any{"automatic": "yes"}, nil} {
		admin.want(http.StatusBadRequest, "PUT", "/api/v1/admin/example-space/settings", wrong)
	}
	state := admin.ok("PUT", "/api/v1/admin/example-space/settings", map[string]any{"automatic": false})
	if state["automatic"] != false || state["decided"] != false {
		t.Fatalf("the choice is stored and nothing is decided yet: %v", state)
	}
	e.tick()
	if e.spaceCount() != 0 {
		t.Fatal("an administrator who turned it off starts the installation empty")
	}
	if got := admin.ok("GET", "/api/v1/admin/example-space", nil); got["decided"] != true || got["automatic"] != false {
		t.Fatalf("the decision is made, and it says off: %v", got)
	}
}

func TestATokenReadsTheStateOfTheExampleSpaceAndChangesNothing(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	token := e.tokenWith(admin, []string{"admin:read", "admin:write"}, "")
	if status, out := e.bearer("GET", "/api/v1/admin/example-space", token, ""); status != http.StatusOK {
		t.Fatalf("a token with admin:read reads the state: %d %s", status, out)
	}
	for _, route := range []struct{ method, path string }{
		{"POST", "/api/v1/admin/example-space"},
		{"DELETE", "/api/v1/admin/example-space"},
		{"PUT", "/api/v1/admin/example-space/settings"},
	} {
		if status, out := e.bearer(route.method, route.path, token, `{"automatic":true}`); status != http.StatusForbidden || !strings.Contains(out, "approval_required") {
			t.Fatalf("%s %s with a token: %d %s", route.method, route.path, status, out)
		}
	}
	if e.spaceCount() != 0 {
		t.Fatal("a token made a space")
	}
	readOnly := e.tokenWith(admin, []string{"content:read"}, "")
	if status, out := e.bearer("GET", "/api/v1/admin/example-space", readOnly, ""); status != http.StatusForbidden || !strings.Contains(out, "token_scope") {
		t.Fatalf("a token without admin:read: %d %s", status, out)
	}
}
