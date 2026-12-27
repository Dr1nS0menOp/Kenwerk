// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// Class says what call_api does with a route (spec 096, "Routes no token reaches today").
type Class string

const (
	// ClassCallAPI routes run as an inner request of the API, under its rules. A route of the
	// approval class is one of them: the server answers it with a pending action the person
	// approves in Kenwerk (spec 096, wave MC5), from the one list beside its scope table.
	ClassCallAPI Class = "call_api"
	// ClassNever routes no assistant ever reaches, whoever approves.
	ClassNever Class = "never"
	// ClassOutside routes are not part of the API below /api/v1/.
	ClassOutside Class = "outside"
)

// Reach is what call_api does with one route, and why.
type Reach struct {
	Class  Class
	Reason string
}

const apiPrefix = "/api/v1/"

// reasonOutside is the fixed reason call_api gives for a path outside the API.
const reasonOutside = "call_api reaches only the API below /api/v1/."

// neverGroup is a set of routes an assistant never reaches, with the one reason for all of them.
type neverGroup struct {
	reason   string
	patterns []string
}

// neverRoutes is the "never" list of spec 096, decided by the product owner on 2026-11-22. It is
// data. A test holds it against the route table: every route of scope:none is here.
var neverRoutes = []neverGroup{
	{"Your own sign-in and credentials are yours alone: a credential that could change them could outlive its own end.", []string{
		"DELETE /api/v1/me/passkeys/{id}", "DELETE /api/v1/me/sessions/{id}", "DELETE /api/v1/me/tokens/{id}",
		"GET /api/v1/me/logins", "GET /api/v1/me/passkeys", "GET /api/v1/me/security", "GET /api/v1/me/sessions", "GET /api/v1/me/tokens",
		"POST /api/v1/me/passkeys/begin", "POST /api/v1/me/passkeys/finish", "POST /api/v1/me/password",
		"POST /api/v1/me/sessions/end-others", "POST /api/v1/me/sign-in-prompt/later", "POST /api/v1/me/tokens",
		"POST /api/v1/me/tokens/revoke-all",
		"POST /api/v1/me/totp/begin", "POST /api/v1/me/totp/confirm", "POST /api/v1/me/totp/disable",
	}},
	{"Following the link to a new address proves that the person reads that inbox; an assistant cannot prove that for them.", []string{
		"POST /api/v1/me/email/confirm",
	}},
	{"Confirming who you are is something only you can do, in the browser.", []string{
		"POST /api/v1/auth/reauth", "POST /api/v1/auth/reauth/passkey/begin", "POST /api/v1/auth/reauth/passkey/finish",
	}},
	{"A signature says that this person signed; an assistant cannot say that for them.", []string{
		"POST /api/v1/pages/{id}/signing", "POST /api/v1/signing/confirm", "POST /api/v1/signing/passkey", "GET /api/v1/auth/oidc/sign",
	}},
	{"A read confirmation says that this person read the page; an assistant cannot say that for them.", []string{
		"POST /api/v1/pages/{id}/read-confirmation",
	}},
	{"Asking for one's own account to be removed is the person's own step.", []string{
		"POST /api/v1/me/removal-request",
	}},
	{"The code from the backup service's log, or the worker's, proves a person at the host.", []string{
		"POST /api/v1/admin/backups/restore/code", "POST /api/v1/admin/backups/schedule/code",
		"POST /api/v1/admin/worker-tasks/{id}/code",
	}},
	{"Signing in, signing up and setting up Kenwerk happen in the browser, without a credential.", []string{
		"GET /api/v1/auth/invitation", "GET /api/v1/auth/oidc/callback", "GET /api/v1/auth/oidc/start", "GET /api/v1/auth/providers",
		"GET /api/v1/setup", "POST /api/v1/setup", "POST /api/v1/auth/forgot", "POST /api/v1/auth/invitation", "POST /api/v1/auth/login",
		"POST /api/v1/auth/login/passkey/begin", "POST /api/v1/auth/login/passkey/finish", "POST /api/v1/auth/login/totp",
		"POST /api/v1/auth/passkey/begin", "POST /api/v1/auth/passkey/finish", "POST /api/v1/auth/reset", "POST /api/v1/auth/signup",
		"POST /api/v1/auth/signup/confirm", "POST /api/v1/mail/unsubscribe/{token}",
	}},
	{"Editing together runs in the browser; an assistant changes a page with update_page.", []string{
		"GET /api/v1/pages/{id}/collab",
	}},
	{"The office editor runs in the browser; an assistant changes an office document with upload_office_version.", []string{
		"POST /api/v1/office/items/{id}/session", "DELETE /api/v1/office/items/{id}/session",
	}},
	{"Connecting an app and ending a connection are the person's own steps, in the browser: a connection that could make or end connections could outlive its own end.", []string{
		"GET /api/v1/oauth/consent", "POST /api/v1/oauth/consent", "GET /api/v1/me/connected-apps",
		"DELETE /api/v1/me/connected-apps/{id}", "GET /api/v1/admin/assistants/clients", "POST /api/v1/admin/assistants/clients",
		"DELETE /api/v1/admin/assistants/clients/{id}", "GET /api/v1/admin/assistants/grants",
		"DELETE /api/v1/admin/assistants/grants/{id}",
	}},
	{"Linking a Nextcloud account and the sign-in of a check go through Nextcloud's sign-in in the person's own browser, and so does ending the link (spec 127).", []string{
		"GET /api/v1/me/tools", "POST /api/v1/me/tools/nextcloud/link", "POST /api/v1/me/tools/nextcloud/confirm", "DELETE /api/v1/me/tools/nextcloud",
		"POST /api/v1/admin/tool-connections/{id}/check",
	}},
	{"Agreeing that one's text goes to the AI of this installation is the person's own step, and the check of that connection the administrator's (spec 127).", []string{
		"PUT /api/v1/ai/acceptance", "POST /api/v1/admin/ai-connection/check",
	}},
	{"Approving or refusing what an assistant asked is the person's own step, in the browser, with a fresh login.", []string{
		"GET /api/v1/pending-actions", "GET /api/v1/pending-actions/{id}", "POST /api/v1/pending-actions/{id}/approve",
		"POST /api/v1/pending-actions/{id}/refuse",
	}},
}

// reachHandler carries the reach of a pattern in the matcher. It is never served.
type reachHandler struct{ reach Reach }

func (reachHandler) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNotFound)
}

// matcher finds the pattern of the never list a request falls under, with the same rules as the
// router. It is built once and only read: logically constant data.
var matcher = sync.OnceValue(func() *http.ServeMux {
	mux := http.NewServeMux()
	for _, group := range neverRoutes {
		for _, pattern := range group.patterns {
			mux.Handle(pattern, reachHandler{Reach{Class: ClassNever, Reason: group.reason}})
		}
	}
	return mux
})

// Classify says what call_api does with a request of method to path, a clean path without a
// query. A path that is no route is ClassCallAPI: the API itself then answers 404.
func Classify(method, path string) Reach {
	if !strings.HasPrefix(path, apiPrefix) {
		return Reach{Class: ClassOutside, Reason: reasonOutside}
	}
	h, pattern := matcher().Handler(&http.Request{Method: method, URL: &url.URL{Path: path}})
	if found, ok := h.(reachHandler); ok && pattern != "" {
		return found.reach
	}
	return Reach{Class: ClassCallAPI}
}

// NeverPatterns lists every route of the never list with its reason, for tests and describe_api.
func NeverPatterns() map[string]string {
	out := map[string]string{}
	for _, group := range neverRoutes {
		for _, pattern := range group.patterns {
			out[pattern] = group.reason
		}
	}
	return out
}
