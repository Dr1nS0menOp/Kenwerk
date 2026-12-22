// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/tracing"
)

type accessKind int

const (
	accessUnset accessKind = iota
	accessPublic
	accessAuthenticated
	accessPermission
	accessObject
	accessSCIM
	accessWOPI
)

// Access is the rule a route enforces before its handler runs. The zero value
// is invalid on purpose: forgetting to choose a rule makes registration panic.
type Access struct {
	kind       accessKind
	permission string
	// sessionOnly refuses personal access tokens: a leaked script token must not
	// reach passwords, tokens or the console.
	sessionOnly bool
	// sensitive also asks for proof of who you are, at most 10 minutes old.
	sensitive bool
	// scope is the granular scope a credential needs for the route (spec 096, spec 129). The
	// router sets it from its table when the route is registered; public, SCIM and engine routes have none.
	scope string
	// ask puts the route in the approval class: a credential that must ask gets a pending action
	// the person approves, not the route (spec 096, wave MC5).
	ask bool
	// askWhen names the request that makes a route ask, for a route that asks only for some of
	// its requests, such as switching on a rule with a dangerous step. The handler decides, once
	// it has read the request, and then makes the pending action. It is empty for every other
	// route (spec 121, PLT-184).
	askWhen string
}

// Public routes need no session. Every use must carry a comment explaining why.
var Public = Access{kind: accessPublic}

// Authenticated requires a valid session.
func Authenticated() Access { return Access{kind: accessAuthenticated} }

// Permission requires a valid session and a global permission.
func Permission(p string) Access {
	if p == "" {
		panic("httpapi: Permission needs a permission name")
	}
	return Access{kind: accessPermission, permission: p}
}

// Object requires a valid session and declares the permission the route needs on
// the object it touches. The module behind the route makes the actual decision
// (permissions.Require...), because only it knows the object; this declaration
// keeps every route's rule visible in one list and in the tests.
func Object(action string) Access {
	if action == "" {
		panic("httpapi: Object needs an action name")
	}
	return Access{kind: accessObject, permission: action}
}

// SessionOnly refuses tokens on top of a rule.
func SessionOnly(a Access) Access {
	a.sessionOnly = true
	return a
}

// Sensitive asks a person to prove who they are, on top of a rule. It implies
// SessionOnly: a token cannot prove anything.
func Sensitive(a Access) Access {
	a.sessionOnly, a.sensitive = true, true
	return a
}

// ScimToken requires a valid SCIM bearer token. There is no session: identity
// providers call these routes.
func ScimToken() Access { return Access{kind: accessSCIM} }

// WopiToken requires a call of the office engine in force, with a token Kenwerk made. There is no
// session: the module behind it checks the call (spec 126). Only the listener of the engine has such
// routes.
func WopiToken() Access { return Access{kind: accessWOPI} }

func (a Access) String() string {
	rule := a.base()
	switch {
	case a.sensitive:
		rule = "sensitive " + rule
	case a.sessionOnly:
		rule = "session-only " + rule
	}
	if a.scope != "" {
		rule += " scope:" + a.scope
	}
	if classic := a.ClassicScope(); classic != a.scope {
		rule += " classic:" + classic
	}
	if a.ask {
		rule += " ask"
	}
	if a.askWhen != "" {
		rule += " ask-when"
	}
	return rule
}

// Scope is the granular scope a credential needs for the route, scope:none or scope:any, or ""
// for a public or SCIM route.
func (a Access) Scope() string { return a.scope }

// ClassicScope is the classic scope the route's granular scope lies inside, which a classic token
// needs (spec 129, D4). It is the scope itself for scope:none, scope:any and no scope.
func (a Access) ClassicScope() string {
	if classic := identity.ClassicScopeOf(a.scope); classic != "" {
		return classic
	}
	return a.scope
}

// Asks says whether the route is in the approval class (spec 096, wave MC5).
func (a Access) Asks() bool { return a.ask }

// AsksWhen says in words which requests of a route make it ask, or "" when it never asks for some
// requests only. A pending action may be made for it, and approved, as for a route that asks.
func (a Access) AsksWhen() string { return a.askWhen }

// CanWait says whether a request to the route may become a pending action: the route always
// asks, or asks for some requests.
func (a Access) CanWait() bool { return a.ask || a.askWhen != "" }

func (a Access) base() string {
	switch a.kind {
	case accessPublic:
		return "public"
	case accessAuthenticated:
		return "authenticated"
	case accessPermission:
		return "permission:" + a.permission
	case accessObject:
		return "object:" + a.permission
	case accessSCIM:
		return "scim-token"
	case accessWOPI:
		return "wopi-token"
	default:
		return "unset"
	}
}

// IsPublic reports whether the rule lets anonymous requests through.
func (a Access) IsPublic() bool { return a.kind == accessPublic }

// Route describes one registered route, for tests and documentation.
type Route struct {
	Pattern string
	Access  Access
}

// Router wraps http.ServeMux and refuses routes without an access rule or a scope.
type Router struct {
	mux     *http.ServeMux
	routes  []Route
	enforce func(Access, http.Handler) http.Handler
	// scopes names the scope of every route that is not public or for SCIM (spec 096).
	scopes map[string]string
}

func newRouter(enforce func(Access, http.Handler) http.Handler, scopes map[string]string) *Router {
	return &Router{mux: http.NewServeMux(), enforce: enforce, scopes: scopes}
}

// adminPathPrefix starts every route of Administration.
const adminPathPrefix = "/api/v1/admin/"

// Handle registers pattern (e.g. "GET /api/v1/me") with an access rule.
func (r *Router) Handle(pattern string, a Access, h http.Handler) {
	if a.kind == accessUnset {
		panic(fmt.Sprintf("httpapi: route %q registered without an access rule", pattern))
	}
	a = withAdministrationRule(pattern, a)
	a = r.withScope(pattern, a)
	a.ask = asks(pattern, a.ClassicScope())
	a.askWhen = askWhen[pattern]
	r.routes = append(r.routes, Route{Pattern: pattern, Access: a})
	r.mux.Handle(pattern, namedSpan(pattern, r.enforce(a, h)))
}

// routeOf finds the route a request of method to path reaches now, as the router would, with
// its rule; false when it reaches none. A pending action is checked against it before it runs.
func (r *Router) routeOf(method, path string) (Route, bool) {
	_, pattern := r.mux.Handler(&http.Request{Method: method, URL: &url.URL{Path: path}})
	for _, route := range r.routes {
		if route.Pattern == pattern {
			return route, true
		}
	}
	return Route{}, false
}

// withAdministrationRule makes every route of Administration that is not a read
// session-only, whatever rule it was registered with (spec 085): a token may read
// Administration, never change it. Deciding it here, not per route, means a new route
// cannot forget it. A pattern without a method matches every method, so it is a change.
func withAdministrationRule(pattern string, a Access) Access {
	method, path, found := strings.Cut(pattern, " ")
	if !found {
		method, path = "", pattern
	}
	if !strings.HasPrefix(path, adminPathPrefix) || method == http.MethodGet || method == http.MethodHead {
		return a
	}
	return SessionOnly(a)
}

// selfRoutes are the only routes that may have scope:any, which every credential reaches: a
// read of what the credential itself holds (spec 096, wave MC3). A line in the scope table alone
// cannot open a route to every token.
// The result of a pending action is the outcome of the credential's own request (spec 096, D57).
var selfRoutes = []string{"GET /api/v1/me/credential", "GET /api/v1/pending-actions/{id}/result"}

// withScope gives a route the scope its table names. A route a credential can reach that is not
// in the table does not start, so no route can be added without deciding its scope; scope:none
// is only for a route no token reaches anyway (spec 096). Any other scope is one granular scope
// of the catalogue: a classic scope, or a name the catalogue does not know, does not start either
// (spec 129, D4).
func (r *Router) withScope(pattern string, a Access) Access {
	if a.kind == accessPublic || a.kind == accessSCIM || a.kind == accessWOPI {
		return a
	}
	scope, ok := r.scopes[pattern]
	if !ok {
		panic(fmt.Sprintf("httpapi: route %q registered without a scope in routeScopes", pattern))
	}
	if scope == identity.ScopeNone && !a.sessionOnly {
		panic(fmt.Sprintf("httpapi: route %q has scope:none but tokens may reach it", pattern))
	}
	if scope == identity.ScopeAny && !slices.Contains(selfRoutes, pattern) {
		panic(fmt.Sprintf("httpapi: route %q has scope:any but tells a credential more than itself", pattern))
	}
	if scope != identity.ScopeNone && scope != identity.ScopeAny && !identity.IsGranularScope(scope) {
		panic(fmt.Sprintf("httpapi: route %q has scope %q, which is no granular scope of the catalogue", pattern, scope))
	}
	a.scope = scope
	return a
}

// namedSpan names the span of a request after its route pattern, before any access rule
// can refuse it, so a refused request is traced by its route too (spec 060 D7). With tracing
// off it returns h itself.
func namedSpan(pattern string, h http.Handler) http.Handler {
	if !tracing.On() {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		tracing.NameRoute(req.Context(), pattern)
		h.ServeHTTP(w, req)
	})
}

// HandleFunc is Handle for plain functions.
func (r *Router) HandleFunc(pattern string, a Access, h http.HandlerFunc) { r.Handle(pattern, a, h) }

// Routes returns all registered routes, sorted by pattern.
func (r *Router) Routes() []Route {
	out := append([]Route(nil), r.routes...)
	sort.Slice(out, func(i, j int) bool { return out[i].Pattern < out[j].Pattern })
	return out
}

func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) { r.mux.ServeHTTP(w, req) }
