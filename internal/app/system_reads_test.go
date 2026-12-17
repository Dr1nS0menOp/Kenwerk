// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// The reads of what runs the installation are open to a token with admin:system (spec 118, D23,
// the product owner's decision of 2026-12-06): health, upgrades, backups, workers, the tasks of
// the worker, jobs and events. A scope never adds a right, so the person must still be an
// administrator, and a token with any other scope still reads none of them.

// systemReadRoutes are every read the scope admin:system opens.
var systemReadRoutes = []string{
	"/api/v1/admin/system", "/api/v1/admin/health", "/api/v1/admin/upgrades", "/api/v1/admin/events",
	"/api/v1/admin/log-level", "/api/v1/admin/workers", "/api/v1/admin/worker-tasks", "/api/v1/admin/monitoring",
	"/api/v1/admin/monitoring/rules", "/api/v1/admin/configuration", "/api/v1/admin/jobs", "/api/v1/admin/event-failures",
	"/api/v1/admin/backups",
}

func tokenHolding(u *user, scopes ...string) string {
	u.e.t.Helper()
	return u.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": scopes})["secret"].(string)
}

func TestATokenWithAdminSystemReadsWhatRunsTheInstallation(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	token := tokenHolding(root, "admin:system")
	for _, path := range systemReadRoutes {
		if status, out := e.bearer("GET", path, token, ""); status != http.StatusOK {
			t.Errorf("GET %s with admin:system: %d %s", path, status, out)
		}
	}
}

// The words and scopes that are not admin:system read none of them, however much they read.
func TestATokenWithAnotherScopeReadsNoneOfWhatRunsTheInstallation(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	for name, scopes := range map[string][]string{
		"admin:read":     {"admin:read"},
		"the word admin": {"admin"},
		"admin:write":    {"admin:write"},
		"content:read":   {"content:read", "people:read", "account:read"},
		"every other":    {"content:read", "content:write", "content:delete", "content:share", "content:export", "spaces:manage", "people:read", "account:read", "account:write", "admin:read", "admin:write"},
	} {
		token := tokenHolding(root, scopes...)
		for _, path := range systemReadRoutes {
			if status, out := e.bearer("GET", path, token, ""); status != http.StatusForbidden || !strings.Contains(out, "token_scope") {
				t.Errorf("GET %s with %s: %d %s, want token_scope", path, name, status, out)
			}
		}
	}
}

// A scope never adds a right: a member's token with admin:system reads nothing.
func TestAMembersTokenWithAdminSystemReadsNothingOfWhatRunsTheInstallation(t *testing.T) {
	e := newEnv(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	token := tokenHolding(member, "admin:system")
	for _, path := range systemReadRoutes {
		if status, out := e.bearer("GET", path, token, ""); status != http.StatusForbidden || strings.Contains(out, `"checks"`) {
			t.Errorf("GET %s with a member's token: %d %s", path, status, out)
		}
	}
}

// admin:system reads and changes nothing: the changes below Administration stay admin:write, which
// asks a person, and a token limited to some spaces cannot hold it at all (spec 096, D9).
func TestAdminSystemChangesNothingAndNeedsNoSpacesLimit(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	token := tokenHolding(root, "admin:system")
	for _, c := range []struct{ method, path, body string }{
		{"PUT", "/api/v1/admin/log-level", `{"level":"debug","hours":1}`},
		{"DELETE", "/api/v1/admin/log-level", ``},
		{"POST", "/api/v1/admin/backups/request", `{}`},
		{"POST", "/api/v1/admin/worker-tasks", `{"kind":"probe","params":{}}`},
		{"POST", "/api/v1/admin/jobs/00000000-0000-0000-0000-000000000000/retry", `{}`},
	} {
		if status, out := e.bearer(c.method, c.path, token, c.body); status != http.StatusForbidden {
			t.Errorf("%s %s with admin:system: %d %s", c.method, c.path, status, out)
		}
	}
	space, _ := root.space("SYS")
	root.want(http.StatusBadRequest, "POST", "/api/v1/me/tokens", map[string]any{"name": "limited", "scopes": []string{"admin:system"}, "spaces": []string{space}})
}

// What the reads return holds no payload: the payload of a job and of an event that failed stay
// out, and so do the code and the seal of a task (CSL-1015).
func TestTheReadsOfWhatRunsTheInstallationHoldNoPayloadAndNoSecret(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by) VALUES (gen_random_uuid(), 'test.nothing', 'queued', '{"note":"payload-marker-1"}', $1)`, root.id)
	e.sql(`INSERT INTO event_failures (id, consumer, payload, error) VALUES (gen_random_uuid(), 'notifications', '{"note":"payload-marker-2"}', 'boom')`)
	e.sql(`INSERT INTO ops.tasks (id, kind, tier, state, code_shown_at, code_entered, seal)
		VALUES (gen_random_uuid(), 'retire', 3, 'awaiting_code', now(), '1234567890', decode(repeat('ab', 32), 'hex'))`)
	token := tokenHolding(root, "admin:system")
	for _, path := range []string{"/api/v1/admin/jobs", "/api/v1/admin/event-failures", "/api/v1/admin/worker-tasks"} {
		status, out := e.bearer("GET", path, token, "")
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, out)
		}
		for _, leak := range []string{"payload-marker", "1234567890", "abababab", "code_entered", `"seal"`} {
			if strings.Contains(out, leak) {
				t.Errorf("GET %s holds %q: %s", path, leak, out)
			}
		}
	}
}

// Assistants are offered the scope too, to a person who is an administrator, for an app an
// administrator trusted for administration (D23, spec 096, D9).
func TestAdminSystemIsAScopeATokenMayChoose(t *testing.T) {
	for _, scope := range identity.ChoosableScopes {
		if scope == identity.ScopeAdminSystem {
			return
		}
	}
	t.Fatal("admin:system is not a scope a token may choose")
}
