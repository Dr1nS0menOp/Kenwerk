// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/httpapi"
	"github.com/kenwerk/kenwerk/internal/mcp"
)

// The pass over everything of automation through the API and MCP (spec 121, wave AU10, PLT-184):
// whatever a person does with rules on the screen, a token does through a route of its own with one
// scope, and an assistant reaches it through call_api, waiting for the person's approval where only
// a session may act. This walks the route table, so a route added later has to meet the same rule.

// automationRoute picks the routes of rules, their runs and their incoming and outgoing webhooks.
var automationRoute = regexp.MustCompile(`(/rules(/|$)|/hooks/|/webhooks|/rule-values|/rule-templates|/automation|/runs)`)

// readOnlyByDesign are the routes of automation that no token reaches although they change nothing:
// they sit below /api/v1/admin/, where every route that is not a read is session-only (spec 085, D1),
// and they do not ask, because asking a person to approve a check helps nobody (spec 085, D64). What
// they say is in the rule that create and change answer with: its list of problems.
var readOnlyByDesign = map[string]bool{
	"POST /api/v1/admin/rules/check": true,
}

func TestEveryRouteOfAutomationIsReachableByATokenOrAskedOfAPerson(t *testing.T) {
	e := newEnv(t)
	routes := e.app.Routes()
	seen := 0
	for _, r := range routes {
		if _, path, _ := strings.Cut(r.Pattern, " "); automationRoute.MatchString(path) {
			seen++
			checkRouteOfAutomation(t, r)
		}
	}
	if seen < 30 {
		t.Fatalf("only %d routes of automation found: the pattern that finds them is wrong", seen)
	}
	for pattern := range readOnlyByDesign {
		if !slices.ContainsFunc(routes, func(r httpapi.Route) bool { return r.Pattern == pattern }) {
			t.Errorf("%s is listed as read-only by design but is not a route", pattern)
		}
	}
}

// checkRouteOfAutomation fails for a route that neither a token nor an assistant could reach, and
// that does not ask a person instead.
func checkRouteOfAutomation(t *testing.T, r httpapi.Route) {
	t.Helper()
	method, path, _ := strings.Cut(r.Pattern, " ")
	if r.Access.IsPublic() {
		// The incoming webhook: an outside system has no session, and its address is its permission.
		if !strings.HasPrefix(path, "/hooks/") {
			t.Errorf("%s is public: only the incoming webhook may be", r.Pattern)
		}
		return
	}
	if r.Access.Scope() == "" || r.Access.Scope() == "none" {
		t.Errorf("%s has no scope, so no token could be given it", r.Pattern)
	}
	rule := r.Access.String()
	sessionOnly := strings.HasPrefix(rule, "session-only") || strings.HasPrefix(rule, "sensitive")
	if sessionOnly && !r.Access.Asks() && !readOnlyByDesign[r.Pattern] {
		t.Errorf("%s is session-only and does not ask, so neither a token nor an assistant reaches it: %s", r.Pattern, rule)
	}
	if got := mcp.Classify(method, path).Class; got != mcp.ClassCallAPI {
		t.Errorf("%s is %q for call_api: an assistant would never reach it", r.Pattern, got)
	}
}

// The two secrets of automation are shown once, to a person: no token makes them, and an assistant
// that asks gets them through the approval page and learns only that it was done (spec 096, D52).
func TestTheSecretsOfAutomationAreSessionOnlyAndGoThroughApproval(t *testing.T) {
	e := newEnv(t)
	secrets := map[string]bool{
		"POST /api/v1/rules/{id}/hook":   false,
		"POST /api/v1/rules/{id}/secret": false,
	}
	for _, r := range e.app.Routes() {
		if _, ok := secrets[r.Pattern]; !ok {
			continue
		}
		secrets[r.Pattern] = true
		if !strings.HasPrefix(r.Access.String(), "session-only") || !r.Access.Asks() {
			t.Errorf("%s must be session-only and ask: %s", r.Pattern, r.Access)
		}
	}
	for pattern, found := range secrets {
		if !found {
			t.Errorf("%s is no route", pattern)
		}
	}
}
