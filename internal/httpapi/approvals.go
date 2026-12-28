// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"strings"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// The approval class of spec 096: the routes a credential reaches only through a pending action
// the person approves in a signed-in session. It sits beside the scope table and is decided at
// registration, as the scope is: routes.txt and openapi.json print it as "ask", call_api and
// kenwerk mcp send such a route and the router answers with the pending action, so the server's
// own table is the one list (D44).

// approvalRoutes reach outside a space or cannot be undone, so for an assistant they need the
// person's approval (spec 096, the approval class, D7). The session-only ones among them ask
// for every credential, as every change of Administration does by its path (D45). A test holds
// every line to a route.
var approvalRoutes = map[string]bool{
	"POST /api/v1/pages/{id}/share":                     true,
	"POST /api/v1/spaces/{id}/guests":                   true,
	"PUT /api/v1/pages/{id}/public-link":                true,
	"DELETE /api/v1/pages/{id}/public-link":             true,
	"PUT /api/v1/pages/{id}/restrictions":               true,
	"POST /api/v1/access-requests/{id}/allow":           true,
	"PUT /api/v1/spaces/{id}/grants":                    true,
	"PUT /api/v1/spaces/{id}/role-assignments":          true,
	"PUT /api/v1/spaces/{id}/owners":                    true,
	"POST /api/v1/spaces/{id}/sites":                    true,
	"PATCH /api/v1/sites/{id}":                          true,
	"DELETE /api/v1/sites/{id}":                         true,
	"POST /api/v1/sites/{id}/publish":                   true,
	"POST /api/v1/sites/{id}/withdraw":                  true,
	"POST /api/v1/sites/{id}/rollback":                  true,
	"PUT /api/v1/sites/{id}/pages":                      true,
	"POST /api/v1/spaces/{id}/webhooks":                 true,
	"PATCH /api/v1/webhooks/{id}":                       true,
	"POST /api/v1/webhooks/{id}/rotate":                 true,
	"POST /api/v1/rules/{id}/hook":                      true,
	"POST /api/v1/rules/{id}/secret":                    true,
	"DELETE /api/v1/spaces/{id}":                        true,
	"DELETE /api/v1/trash/{id}":                         true,
	"POST /api/v1/spaces/{id}/trash/bulk":               true,
	"DELETE /api/v1/attachments/{id}/versions/{number}": true,
	"POST /api/v1/spaces/{id}/files/delete":             true,
	"POST /api/v1/exports":                              true,
	"GET /api/v1/spaces/{id}/export.zip":                true,
	"GET /api/v1/spaces/{id}/auditor-export":            true,
	"POST /api/v1/me/export":                            true,
	// The choices of an import of a Confluence backup decide who may read what it makes, and the
	// run makes the space (spec 119, D36).
	"PUT /api/v1/imports/{id}/mapping": true,
	"POST /api/v1/imports/{id}/run":    true,
	// The address is what the person logs in with (spec 108, D10).
	"POST /api/v1/me/email":                         true,
	"POST /api/v1/me/email/proposal/accept":         true,
	"POST /api/v1/invitation-requests/{id}/approve": true,
	"POST /api/v1/invitation-requests/{id}/refuse":  true,
	// A way into a restricted page that its people can no longer open (spec 114, D4).
	"POST /api/v1/spaces/{id}/orphaned-pages/{page}/recover": true,
	// Whether a proposal goes into the text is a choice of a person (spec 105, D104).
	"POST /api/v1/pages/{id}/proposals/decisions": true,
}

// checkBeforeAsking are the checks of a request that run before a person is asked to approve it, for
// a route whose handler would refuse some requests whatever the person says. A check answers the
// request and gives false when it refuses, and leaves the body to be read again. The handler checks
// the same when the approved request runs.
var checkBeforeAsking = map[string]func(*Server, http.ResponseWriter, *http.Request, *identity.Principal) bool{
	"POST /api/v1/pages/{id}/proposals/decisions": (*Server).decisionsMayBeAsked,
}

// wordsAskedAbout give the fingerprint a waiting request keeps, for a route whose request is about words
// that can change while it waits (spec 105, D122).
var wordsAskedAbout = map[string]func(*Server, *http.Request, *identity.Principal, []byte) ([]byte, error){
	"POST /api/v1/pages/{id}/proposals/decisions": (*Server).wordsToDecide,
}

// askWhen are the routes that ask for some of their requests only, with the words that say which.
// The handler reads the request and decides (the router cannot: it never reads a body), and an
// assistant's request that asks becomes a pending action as for a route in approvalRoutes. A
// script's token never asks here: the guard of the module already needs the holder's own dry
// run and confirmation of it. A test holds every line to a route and to its words (spec 121).
var askWhen = map[string]string{
	"PUT /api/v1/rules/{id}": "a rule with a dangerous step is switched on",
}

// approvalExempt are changes of Administration that change nothing, so asking a person to
// approve them helps nobody (D64). They stay session-only.
var approvalExempt = map[string]bool{
	"POST /api/v1/admin/roles/{id}/preview": true,
	"POST /api/v1/admin/publishing/check":   true,
}

// secretRoutes answer with a secret or an address that works as one. Approved for a credential,
// the whole answer goes to the approving browser once and the credential learns only that it
// was done; the answer is never stored (AC-6, D52). A test holds each to a route that asks.
var secretRoutes = map[string]bool{
	"POST /api/v1/admin/scim-tokens":                  true,
	"POST /api/v1/admin/scim-tokens/{id}/rotate":      true,
	"POST /api/v1/admin/service-accounts/{id}/tokens": true,
	"POST /api/v1/admin/webhooks":                     true,
	"POST /api/v1/spaces/{id}/webhooks":               true,
	"POST /api/v1/webhooks/{id}/rotate":               true,
	"POST /api/v1/rules/{id}/hook":                    true,
	"POST /api/v1/rules/{id}/secret":                  true,
	// An invitation or a reset link signs a person up or in, and a public link opens a page to
	// anyone who holds it.
	"POST /api/v1/admin/invitations":               true,
	"POST /api/v1/spaces/{id}/guests":              true,
	"POST /api/v1/admin/users/{id}/reset-password": true,
	"PUT /api/v1/pages/{id}/public-link":           true,
}

// asks says whether a route with this scope is in the approval class: one of approvalRoutes, or
// a change of Administration with admin:write that is not exempt. A pattern without a method
// matches every method, so below Administration it is a change.
func asks(pattern, scope string) bool {
	if approvalRoutes[pattern] {
		return true
	}
	method, path, found := strings.Cut(pattern, " ")
	if !found {
		method, path = "", pattern
	}
	isChange := method != http.MethodGet && method != http.MethodHead
	return strings.HasPrefix(path, adminPathPrefix) && isChange && scope == identity.ScopeAdminWrite && !approvalExempt[pattern]
}

// ApprovalPatterns lists the routes of approvalRoutes, for tests and documentation.
func ApprovalPatterns() []string {
	out := make([]string, 0, len(approvalRoutes))
	for pattern := range approvalRoutes {
		out = append(out, pattern)
	}
	return out
}

// SecretPatterns lists the routes that answer with a secret, for tests.
func SecretPatterns() []string {
	out := make([]string, 0, len(secretRoutes))
	for pattern := range secretRoutes {
		out = append(out, pattern)
	}
	return out
}

// mustAsk says whether this credential must ask for a route that asks: every credential for a
// session-only route, which no token reached before, and an assistant's for the others (D45).
func mustAsk(a Access, p *identity.Principal) bool {
	return p.ViaToken && a.ask && (a.sessionOnly || p.Assistant)
}
