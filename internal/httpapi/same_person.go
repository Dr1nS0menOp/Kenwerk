// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"slices"
)

// personHeader names the person a tab of the web app works for. A socket cannot send a header, so
// the socket of an editor says it in its address, as personParameter.
//
// It guards against a mistake: a tab that is still open for one person while another signed in on
// the same browser. It is no proof of anything, and no replacement for the protection against
// requests from other sites.
const (
	personHeader    = "X-Person"
	personParameter = "person"
)

// openToAnotherPerson are the only routes that answer a tab of another person: asking who is
// signed in, and what the login screens read and send. Every other route refuses, also a new one.
var openToAnotherPerson = []string{
	"GET /api/v1/me", "GET /api/v1/appearance", "GET /api/v1/auth/providers", "GET /api/v1/setup",
	"POST /api/v1/auth/login", "POST /api/v1/auth/login/totp",
	"POST /api/v1/auth/login/passkey/begin", "POST /api/v1/auth/login/passkey/finish",
	"POST /api/v1/auth/passkey/begin", "POST /api/v1/auth/passkey/finish",
	"POST /api/v1/auth/forgot", "POST /api/v1/auth/signup",
}

// statedPersons are the people a request says it is for: none for a client that does not say it.
func statedPersons(r *http.Request) []string {
	stated := r.Header.Values(personHeader)
	if r.URL.Path == collabSocketPath {
		stated = append(slices.Clone(stated), r.URL.Query()[personParameter]...)
	}
	return stated
}

// withSamePerson refuses a request of a tab whose person is no longer the one of the session
// cookie, before anything is read or stored: what one person typed is never kept under the name of
// the next. A request that names no person passes, such as a picture, a download, a client with a
// token and a tab from before this check.
func withSamePerson(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFrom(r.Context())
		if p == nil || !fromCookie(p) || slices.Contains(openToAnotherPerson, r.Method+" "+r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		for _, stated := range statedPersons(r) {
			if stated != p.User.ID.String() {
				writeError(w, http.StatusConflict, "person_changed", "Someone else signed in on this browser. Nothing was sent.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
