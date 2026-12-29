// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"fmt"
	"net/http"

	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/nextcloud"
)

// The connection to an existing Nextcloud, the accounts people link to it, and the return from
// its sign-in (spec 127, NC1). Kenwerk never runs Nextcloud.

// nextcloudCookie is the flow cookie of a round trip through Nextcloud's sign-in.
const nextcloudCookie = "kenwerk_nextcloud_flow"

func (s *Server) registerNextcloudRoutes() {
	r := s.router
	on := func(next http.HandlerFunc) http.HandlerFunc {
		return s.experimental(features.ExperimentalNextcloud, next)
	}
	r.HandleFunc("GET /api/v1/admin/tool-connections", Permission(identity.PermSystemAdministrator), on(s.handleToolConnections))
	// The client secret lets Kenwerk act for every linked person, and the address decides where
	// their tokens go, so a change is a system administrator's, with a fresh login and, in the
	// handler, a second factor, as for the other connections (spec 101, D3).
	system := Sensitive(Permission(identity.PermSystemAdministrator))
	r.HandleFunc("POST /api/v1/admin/tool-connections", system, on(s.handleToolConnectionAdd))
	r.HandleFunc("PUT /api/v1/admin/tool-connections/{id}", system, on(s.handleToolConnectionChange))
	r.HandleFunc("DELETE /api/v1/admin/tool-connections/{id}", system, on(s.handleToolConnectionRemove))
	// A check signs in with the administrator's own Nextcloud account in this browser, so it
	// needs the session, never a credential.
	r.HandleFunc("POST /api/v1/admin/tool-connections/{id}/check",
		SessionOnly(Permission(identity.PermSystemAdministrator)), on(s.handleToolConnectionCheck))

	// Linking is done by the person in their own browser, never with a credential (scope:none).
	signedIn := SessionOnly(Authenticated())
	r.HandleFunc("GET /api/v1/me/tools", signedIn, on(s.handleMyTools))
	r.HandleFunc("POST /api/v1/me/tools/nextcloud/link", signedIn, on(s.handleNextcloudLink))
	r.HandleFunc("DELETE /api/v1/me/tools/nextcloud", signedIn, on(s.handleNextcloudUnlink))
	// The account a return left waiting is stored only from the session, by the person who
	// started the link, in the browser that came back with it.
	r.HandleFunc("POST /api/v1/me/tools/nextcloud/confirm", signedIn, on(s.handleNextcloudConfirm))
	// Public: the browser comes back from Nextcloud without the session cookie, which is
	// SameSite Strict. The callback trusts only an unused state together with the binding of
	// the flow cookie, and stores no account: the person confirms it from their session.
	r.HandleFunc("GET "+nextcloud.CallbackPath, Public, on(s.handleNextcloudCallback))
}

// toolConnections is the administration's view: the connection, if any, and the redirect address
// to enter in Nextcloud.
type toolConnections struct {
	Connections     []nextcloud.Connection `json:"connections"`
	RedirectAddress string                 `json:"redirect_address"`
}

func (s *Server) handleToolConnections(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Nextcloud.List(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toolConnections{Connections: list, RedirectAddress: s.deps.Nextcloud.RedirectAddress()})
}

// confirmedToolChange reads a change with its second factor, and checks the code.
func (s *Server) confirmedToolChange(w http.ResponseWriter, r *http.Request) (nextcloud.Change, bool) {
	var in confirmed[nextcloud.Change]
	if err := decodeConfirmed(w, r, &in); err != nil {
		badBody(w, err)
		return nextcloud.Change{}, false
	}
	if !s.confirmSecondFactor(w, r, in.Code) {
		return nextcloud.Change{}, false
	}
	return in.Change, true
}

func (s *Server) handleToolConnectionAdd(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.confirmedToolChange(w, r)
	if !ok {
		return
	}
	c, err := s.deps.Nextcloud.Add(r.Context(), s.caller(r), ch)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) handleToolConnectionChange(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ch, ok := s.confirmedToolChange(w, r)
	if !ok {
		return
	}
	c, err := s.deps.Nextcloud.Change(r.Context(), s.caller(r), id, ch)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleToolConnectionRemove(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if !body(w, r, &in) {
		return
	}
	if !s.confirmSecondFactor(w, r, in.Code) {
		return
	}
	if err := s.deps.Nextcloud.Remove(r.Context(), s.caller(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// checkStarted is the connection after reading its status, and where the browser goes for the
// sign-in; no address when Nextcloud did not answer.
type checkStarted struct {
	Connection nextcloud.Connection `json:"connection"`
	Redirect   string               `json:"redirect,omitempty"`
}

func (s *Server) handleToolConnectionCheck(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	c, err := s.deps.Nextcloud.Check(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !c.Answers() {
		writeJSON(w, http.StatusOK, checkStarted{Connection: c})
		return
	}
	started, err := s.deps.Nextcloud.StartCheck(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setNextcloudFlow(w, started.Binding)
	writeJSON(w, http.StatusOK, checkStarted{Connection: c, Redirect: started.Redirect})
}

func (s *Server) handleMyTools(w http.ResponseWriter, r *http.Request) {
	tools, err := s.deps.Nextcloud.Mine(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": tools})
}

func (s *Server) handleNextcloudLink(w http.ResponseWriter, r *http.Request) {
	started, err := s.deps.Nextcloud.StartLink(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setNextcloudFlow(w, started.Binding)
	writeJSON(w, http.StatusOK, started)
}

func (s *Server) handleNextcloudUnlink(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Nextcloud.Unlink(r.Context(), s.caller(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleNextcloudCallback finishes the return from Nextcloud and sends the browser to a fixed path
// of this installation. The code and the state are never logged. The flow cookie is spent: it then
// holds the offer of a link to confirm, or nothing.
func (s *Server) handleNextcloudCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	landing, err := s.deps.Nextcloud.Callback(r.Context(), nextcloud.Return{
		State: q.Get("state"), Code: q.Get("code"), ProviderError: q.Get("error"), Binding: s.nextcloudFlow(r), Meta: metaFrom(r),
	})
	if err != nil {
		// The error can carry what came back from Nextcloud, so it is made safe for a line of the
		// log (CodeQL go/log-injection).
		s.deps.Log.Error("a return from Nextcloud failed", "error", logText(fmt.Sprint(err)), "request_id", RequestIDFrom(r.Context()))
	}
	s.setNextcloudFlow(w, landing.Offer)
	redirectToLanding(w, r, landing.Kind)
}

// redirectToLanding sends the browser to the fixed path of a landing. The path is only ever one of
// four constants, chosen by the kind, so nothing of the request or of the return reaches the
// Location header; a kind it does not know ends at a failed link.
func redirectToLanding(w http.ResponseWriter, r *http.Request, kind nextcloud.LandingKind) {
	path := nextcloud.PathLinkFailed
	switch kind {
	case nextcloud.LandingLinkConfirm:
		path = nextcloud.PathLinkConfirm
	case nextcloud.LandingCheckWorked:
		path = nextcloud.PathCheckWorked
	case nextcloud.LandingCheckFailed:
		path = nextcloud.PathCheckFailed
	}
	http.Redirect(w, r, path, http.StatusFound)
}

// handleNextcloudConfirm stores the account a return left waiting, from the person's own session.
func (s *Server) handleNextcloudConfirm(w http.ResponseWriter, r *http.Request) {
	offer := s.nextcloudFlow(r)
	s.setNextcloudFlow(w, "")
	if err := s.deps.Nextcloud.Confirm(r.Context(), s.caller(r), offer); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// nextcloudFlow is the value of the flow cookie, or empty when none came.
func (s *Server) nextcloudFlow(r *http.Request) string {
	if c, err := r.Cookie(s.nextcloudCookie); err == nil {
		return c.Value
	}
	return ""
}

// setNextcloudFlow sets the flow cookie, or clears it when value is empty. It lives at the root with
// the __Host- prefix on https, so no neighbouring site can set it (spec 127, D54).
func (s *Server) setNextcloudFlow(w http.ResponseWriter, value string) {
	maxAge := 600
	if value == "" {
		maxAge = -1
	}
	// Lax on purpose: this cookie must come back on the redirect from Nextcloud. Secure follows
	// the public address: on for https, off only on plain http.
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure
	http.SetCookie(w, &http.Cookie{Name: s.nextcloudCookie, Value: value, Path: nextcloud.FlowCookiePath, HttpOnly: true, //nolint:gosec // G124: Lax so it comes back from Nextcloud; Secure follows the public address
		Secure: s.deps.Config.SecureCookies(), SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}
