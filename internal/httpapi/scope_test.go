// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bufio"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// frozenClassicScopes reads the classic scope every route had before wave TK2, a frozen copy
// that is never regenerated from the code (spec 129, D4).
func frozenClassicScopes(t *testing.T) map[string]string {
	t.Helper()
	f, err := os.Open("testdata/classic-route-scopes.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	out := map[string]string{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if line := lines.Text(); line != "" && !strings.HasPrefix(line, "#") {
			pattern, classic, _ := strings.Cut(line, "\t")
			out[pattern] = classic
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	if len(out) != 644 {
		t.Fatalf("the frozen copy holds %d routes, want 644", len(out))
	}
	return out
}

// TestEveryRouteScopeLiesInsideTheClassicScopeTheRouteHadBefore is the parent rule over the whole
// table: a classic token reaches exactly the routes it reached, because the parent of every
// route's granular scope is the classic scope the route needed before (spec 129, AC-1, AC-3).
func TestEveryRouteScopeLiesInsideTheClassicScopeTheRouteHadBefore(t *testing.T) {
	frozen := frozenClassicScopes(t)
	for pattern, before := range frozen {
		scope, ok := routeScopes[pattern]
		if !ok {
			continue // a route removed since; the router and the route test hold what exists
		}
		parent := identity.ClassicScopeOf(scope)
		if scope == identity.ScopeNone || scope == identity.ScopeAny {
			parent = scope
		}
		if parent != before {
			t.Errorf("%s: %s lies inside %q, but the route needed %s", pattern, scope, parent, before)
		}
	}
}

// routeInventory is the path of spec 129's table of every route and its granular scope.
const routeInventory = "../../docs/specs/129-api-token-scopes/01-route-inventory.md"

// inventoryScopes reads the granular scope the inventory names for each route, keyed as the
// route table keys it.
func inventoryScopes(t *testing.T) map[string]string {
	t.Helper()
	f, err := os.Open(routeInventory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	out := map[string]string{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		// A row of a resource: | `METHOD /path` | `resource:action` | ...
		cells := strings.Split(lines.Text(), "|")
		if len(cells) < 4 {
			continue
		}
		route, scope := strings.Trim(strings.TrimSpace(cells[1]), "`"), strings.Trim(strings.TrimSpace(cells[2]), "`")
		method, path, found := strings.Cut(route, " ")
		if !found || !identity.IsGranularScope(scope) {
			continue
		}
		out[method+" /api/v1"+path] = scope
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestEveryGranularScopeOfARouteIsTheOneTheInventoryNames freezes the granular table as the
// classic copy freezes the parents: a route moved to another scope inside the same parent, such
// as comment:delete to page:delete, changes the inventory of the spec too, or fails here.
func TestEveryGranularScopeOfARouteIsTheOneTheInventoryNames(t *testing.T) {
	listed := inventoryScopes(t)
	if len(listed) < 590 {
		t.Fatalf("the inventory names %d routes with a granular scope; is %s still a table?", len(listed), routeInventory)
	}
	for pattern, scope := range routeScopes {
		if !identity.IsGranularScope(scope) {
			continue
		}
		if listed[pattern] != scope {
			t.Errorf("%s has %s, the inventory names %q", pattern, scope, listed[pattern])
		}
	}
	for pattern, scope := range listed {
		if _, ok := routeScopes[pattern]; !ok {
			t.Errorf("the inventory names %s (%s), which the route table does not hold", pattern, scope)
		}
	}
}

// TestChangingAGlobalPermissionNeedsThePermissionsScope: who may be an administrator is a change
// of permissions, not of a user or a group (spec 129, D30).
func TestChangingAGlobalPermissionNeedsThePermissionsScope(t *testing.T) {
	for _, pattern := range []string{"PUT /api/v1/admin/users/{id}/permissions", "PUT /api/v1/admin/groups/{id}/permissions"} {
		if got := routeScopes[pattern]; got != "admin.permissions:write" {
			t.Errorf("%s needs %s, want admin.permissions:write", pattern, got)
		}
	}
}

// TestEveryRouteIsClassified: every line of the table names a granular scope of the catalogue,
// scope:none or scope:any, and never a classic scope or a name the catalogue does not know.
func TestEveryRouteIsClassified(t *testing.T) {
	for pattern, scope := range routeScopes {
		if scope != identity.ScopeNone && scope != identity.ScopeAny && !identity.IsGranularScope(scope) {
			t.Errorf("%s has scope %q, which is no granular scope", pattern, scope)
		}
	}
}

// TestEveryGranularScopeNamesARoute: the catalogue holds no scope that reaches nothing.
func TestEveryGranularScopeNamesARoute(t *testing.T) {
	named := map[string]bool{}
	for _, scope := range routeScopes {
		named[scope] = true
	}
	for _, s := range identity.Catalogue() {
		if s.Style == identity.StyleGranular && !named[s.Name] {
			t.Errorf("no route needs %s", s.Name)
		}
	}
}

func mustPanic(t *testing.T, why string) {
	t.Helper()
	if recover() == nil {
		t.Fatal(why)
	}
}

func TestARouteWithoutAScopeDoesNotStart(t *testing.T) {
	defer mustPanic(t, "a route a token can reach must name its scope, or the server must not start")
	newRouter(passThrough, map[string]string{}).Handle("GET /api/v1/new", Authenticated(), http.NotFoundHandler())
}

func TestARouteWithAScopeTheCatalogueLacksDoesNotStart(t *testing.T) {
	defer mustPanic(t, "a route with a scope the catalogue does not know must not start")
	newRouter(passThrough, map[string]string{"GET /api/v1/new": "page:reed"}).Handle("GET /api/v1/new", Authenticated(), http.NotFoundHandler())
}

func TestARouteWithAClassicScopeDoesNotStart(t *testing.T) {
	defer mustPanic(t, "a route names a granular scope, never a classic one")
	newRouter(passThrough, map[string]string{"GET /api/v1/new": identity.ScopeContentRead}).
		Handle("GET /api/v1/new", Authenticated(), http.NotFoundHandler())
}

func TestPublicAndSCIMRoutesNeedNoScope(t *testing.T) {
	r := newRouter(passThrough, map[string]string{})
	r.Handle("GET /api/v1/open", Public, http.NotFoundHandler())
	r.Handle("GET /scim/v2/Users", ScimToken(), http.NotFoundHandler())
	for _, route := range r.Routes() {
		if route.Access.Scope() != "" || route.Access.ClassicScope() != "" {
			t.Errorf("%s got scope %s", route.Pattern, route.Access.Scope())
		}
	}
}

func TestScopeNoneIsOnlyForRoutesNoTokenReaches(t *testing.T) {
	defer mustPanic(t, "scope:none on a route a token reaches must not start")
	newRouter(passThrough, map[string]string{"POST /api/v1/x": identity.ScopeNone}).
		Handle("POST /api/v1/x", Authenticated(), http.NotFoundHandler())
}

func TestScopeAnyIsOnlyForWhatACredentialLearnsAboutItself(t *testing.T) {
	defer mustPanic(t, "scope:any on a route that is not about the credential itself must not start")
	newRouter(passThrough, map[string]string{"GET /api/v1/me/tasks": identity.ScopeAny}).
		Handle("GET /api/v1/me/tasks", Authenticated(), http.NotFoundHandler())
}

func TestARouteKnowsTheClassicScopeOfItsGranularScope(t *testing.T) {
	r := newRouter(passThrough, map[string]string{"POST /api/v1/pages/{id}/comments": "comment:write"})
	r.Handle("POST /api/v1/pages/{id}/comments", Authenticated(), http.NotFoundHandler())
	if a := r.Routes()[0].Access; a.Scope() != "comment:write" || a.ClassicScope() != identity.ScopeContentWrite {
		t.Fatalf("scope %q classic %q", a.Scope(), a.ClassicScope())
	}
}

// TestAChangeOfAdministrationStillAsksWithAGranularScope: the approval class follows the classic
// scope of the route, so every granular scope inside admin:write asks as admin:write did.
func TestAChangeOfAdministrationStillAsksWithAGranularScope(t *testing.T) {
	for _, scope := range []string{"admin.settings:write", "admin.users:write", "admin.system:write"} {
		r := newRouter(passThrough, map[string]string{"PUT /api/v1/admin/features": scope})
		r.Handle("PUT /api/v1/admin/features", Permission("administrator"), http.NotFoundHandler())
		if !r.Routes()[0].Access.Asks() {
			t.Errorf("a change of Administration with %s does not ask", scope)
		}
	}
}

func limitsServer() *Server {
	return &Server{tokenCalls: newLimiter(tokenCallsPerMinute, 60e9), credentialLimits: newCredentialLimits(), personLimits: newPersonLimits(config.RequestLimits{})}
}

func tokenOf(person uuid.UUID, assistant bool) *identity.Principal {
	return &identity.Principal{User: identity.User{ID: person}, ViaToken: true, TokenID: ids.New(), Assistant: assistant}
}

func callsUntilRefused(s *Server, method string, a Access, p *identity.Principal, most int) (int, string) {
	r := requestTo(method, "/api/v1/pages/x")
	for n := 1; n <= most; n++ {
		if limit := s.overLimit(r, a, p); limit != "" {
			return n, limit
		}
	}
	return 0, ""
}

func TestEveryTokenOfAPersonCountsTowardsOneLimit(t *testing.T) {
	s, person := limitsServer(), ids.New()
	read := Access{scope: "page:read"}
	first, second := tokenOf(person, false), tokenOf(person, false)
	if n, _ := callsUntilRefused(s, http.MethodGet, read, first, tokenCallsPerMinute); n != 0 {
		t.Fatalf("the first token was refused at call %d", n)
	}
	if n, _ := callsUntilRefused(s, http.MethodGet, read, second, tokenCallsPerMinute); n != 0 {
		t.Fatalf("the second token was refused at call %d", n)
	}
	if limit := s.overLimit(requestTo(http.MethodGet, "/api/v1/pages/x"), read, tokenOf(person, false)); limit != limitPerson {
		t.Fatalf("call %d of one person: limit %q, want %q", personCallsPerMinute+1, limit, limitPerson)
	}
	if limit := s.overLimit(requestTo(http.MethodGet, "/api/v1/pages/x"), read, tokenOf(ids.New(), false)); limit != "" {
		t.Fatalf("another person was limited too: %q", limit)
	}
}

func TestOneTokenStopsAtItsOwnLimit(t *testing.T) {
	n, limit := callsUntilRefused(limitsServer(), http.MethodGet, Access{scope: "page:read"}, tokenOf(ids.New(), false), tokenCallsPerMinute+1)
	if n != tokenCallsPerMinute+1 || limit != limitCredential {
		t.Fatalf("refused at %d by %q, want %d by %q", n, limit, tokenCallsPerMinute+1, limitCredential)
	}
}

func TestAnAssistantChangesAtMost120TimesAMinute(t *testing.T) {
	n, limit := callsUntilRefused(limitsServer(), http.MethodPatch, Access{scope: "page:write"}, tokenOf(ids.New(), true), 200)
	if n != assistantChangesPerMinute+1 || limit != limitChanges {
		t.Fatalf("refused at %d by %q, want %d by %q", n, limit, assistantChangesPerMinute+1, limitChanges)
	}
}

// riskyRouteScopes are granular scopes of each kind the strictest limit of an assistant counts:
// a delete, a share, and a change to a space's access or its trash.
var riskyRouteScopes = []string{"page:delete", "comment:delete", "page:share", "member:share", "access:manage", "trash:manage"}

func TestAnAssistantDeletesOrSharesAtMost20TimesAMinute(t *testing.T) {
	for _, scope := range riskyRouteScopes {
		n, limit := callsUntilRefused(limitsServer(), http.MethodPost, Access{scope: scope}, tokenOf(ids.New(), true), 50)
		if n != assistantRiskyPerMinute+1 || limit != limitRisky {
			t.Errorf("%s: refused at %d by %q, want %d by %q", scope, n, limit, assistantRiskyPerMinute+1, limitRisky)
		}
	}
}

func TestTheLimitsOfAnAssistantLeaveScriptsAndReadsAlone(t *testing.T) {
	share := Access{scope: "page:share"}
	if n, limit := callsUntilRefused(limitsServer(), http.MethodPost, share, tokenOf(ids.New(), false), 200); n != 0 {
		t.Fatalf("an ordinary token was refused at %d by %q", n, limit)
	}
	if n, limit := callsUntilRefused(limitsServer(), http.MethodGet, Access{scope: "page:read"}, tokenOf(ids.New(), true), 200); n != 0 {
		t.Fatalf("an assistant's reads were refused at %d by %q", n, limit)
	}
}

func TestOnlyScopesThatDeleteShareOrChangeAccessCountAsRisky(t *testing.T) {
	for _, scope := range []string{"page:write", "comment:write", "profile:write", "page:read", "page:export", "admin.settings:write"} {
		n, limit := callsUntilRefused(limitsServer(), http.MethodPost, Access{scope: scope}, tokenOf(ids.New(), true), 50)
		if limit == limitRisky {
			t.Errorf("%s counts as deleting or sharing (refused at %d)", scope, n)
		}
	}
}

// TestAReadOnlyInstanceLeavesOnlyWhatNeitherChangesNorExports holds the guard of the switch for
// assistants on both styles, as it judged the classic scopes before (spec 129, D9 and D26).
func TestAReadOnlyInstanceLeavesOnlyWhatNeitherChangesNorExports(t *testing.T) {
	held := []string{"content:read", "content:write", "content:export", "admin:read", "admin:write",
		"page:read", "page:write", "page:delete", "page:share", "page:export", "trash:manage", "admin.users:read", "admin.users:write"}
	got := scopesInMode(held, settings.AssistantsReadOnly)
	want := []string{"content:read", "admin:read", "admin:write", "page:read", "admin.users:read", "admin.users:write"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("a read-only instance leaves %v, want %v", got, want)
	}
	if got := scopesInMode(held, settings.AssistantsOn); len(got) != len(held) {
		t.Fatalf("an instance with assistants on leaves %v", got)
	}
}
