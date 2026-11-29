// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/assistants"
	"github.com/kenwerk/kenwerk/internal/identity"
)

const (
	// consentScreensPerHour holds back an app that opens the consent screen of one person
	// again and again (spec 096, "Rate limits").
	consentScreensPerHour = 10
	maxConsentBody        = 64 << 10
	maxClientBody         = 16 << 10
)

// registerOAuthRoutes is the authorization server for the apps of assistants (spec 096, MC4b).
// The consent screen itself is a screen of the web app at /oauth/authorize, which reads and
// answers through the session-only routes below; approving or ending a connection, and adding
// or removing an app, is never done with a credential (scope:none).
func (s *Server) registerOAuthRoutes() {
	r := s.router
	// Public: an app reads where to authorize before it holds anything (RFC 8414, RFC 9728).
	r.HandleFunc("GET /.well-known/oauth-authorization-server", Public, s.handleAuthorizationServerMetadata)
	r.HandleFunc("GET "+assistants.ProtectedResourceMetadataPath, Public, s.handleProtectedResourceMetadata)
	r.HandleFunc("GET /.well-known/oauth-protected-resource", Public, s.handleProtectedResourceMetadata)
	// Public: an app proves itself with its code and PKCE verifier, or a refresh token; there is
	// no session and no cookie is read for it.
	r.HandleFunc("POST "+assistants.TokenPath, Public, s.deps.Assistants.ServeToken)
	// Public: an app ends its own token, which it holds (RFC 7009).
	r.HandleFunc("POST "+assistants.RevokePath, Public, s.deps.Assistants.ServeRevoke)

	signedIn := SessionOnly(Authenticated())
	r.HandleFunc("GET /api/v1/oauth/consent", signedIn, s.handleConsent)
	r.HandleFunc("POST /api/v1/oauth/consent", signedIn, s.handleConsentDecision)
	r.HandleFunc("GET /api/v1/me/connected-apps", signedIn, s.handleConnectedApps)
	r.HandleFunc("DELETE /api/v1/me/connected-apps/{id}", signedIn, s.handleEndConnectedApp)

	admin := SessionOnly(Permission(identity.PermAdministrator))
	r.HandleFunc("GET /api/v1/admin/assistants/clients", admin, s.handleAssistantClients)
	// Sensitive: an app added here may be trusted to read Administration.
	r.HandleFunc("POST /api/v1/admin/assistants/clients", Sensitive(Permission(identity.PermAdministrator)), s.handleAddAssistantClient)
	r.HandleFunc("DELETE /api/v1/admin/assistants/clients/{id}", admin, s.handleRemoveAssistantClient)
	r.HandleFunc("GET /api/v1/admin/assistants/grants", admin, s.handleAllGrants)
	r.HandleFunc("DELETE /api/v1/admin/assistants/grants/{id}", admin, s.handleEndAnyGrant)
}

func (s *Server) handleAuthorizationServerMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Assistants.AuthorizationServerMetadata())
}

func (s *Server) handleProtectedResourceMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Assistants.ProtectedResourceMetadata())
}

// consentPerson is the signed-in person at the consent screen.
func (s *Server) consentPerson(r *http.Request) (assistants.Person, error) {
	p := PrincipalFrom(r.Context())
	admin, err := s.deps.Identity.HasGlobalPermission(r.Context(), p.User.ID, identity.PermAdministrator)
	return assistants.Person{UserID: p.User.ID, SessionID: p.SessionID, ConfirmedAt: p.ConfirmedAt, Administrator: admin}, err
}

// consentAnswer is either the consent screen or where the browser goes next.
type consentAnswer struct {
	Consent  *assistants.Consent `json:"consent,omitempty"`
	Redirect string              `json:"redirect,omitempty"`
}

// handleConsent checks the app's request, whose query is this request's own, and returns what
// the consent screen shows, or the app's address with an error.
func (s *Server) handleConsent(w http.ResponseWriter, r *http.Request) {
	who, err := s.consentPerson(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.consentScreens.allow(who.UserID.String()) {
		w.Header().Set("Retry-After", "3600")
		writeError(w, http.StatusTooManyRequests, "too_many_requests", "Too many apps asked to connect within an hour. Try again later.")
		return
	}
	consent, redirect, err := s.deps.Assistants.Prepare(r.Context(), who, r.URL.RawQuery)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if redirect != "" {
		writeJSON(w, http.StatusOK, consentAnswer{Redirect: redirect})
		return
	}
	writeJSON(w, http.StatusOK, consentAnswer{Consent: &consent})
}

type consentDecisionBody struct {
	Query   string      `json:"query"`
	Ticket  string      `json:"ticket"`
	Approve bool        `json:"approve"`
	Scopes  []string    `json:"scopes"`
	Spaces  []uuid.UUID `json:"spaces"`
	Days    int         `json:"days"`
}

// handleConsentDecision carries out Connect or Cancel and answers where the browser goes.
func (s *Server) handleConsentDecision(w http.ResponseWriter, r *http.Request) {
	var in consentDecisionBody
	if err := decodeJSON(w, r, maxConsentBody, &in); err != nil {
		badBody(w)
		return
	}
	who, err := s.consentPerson(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	redirect, err := s.deps.Assistants.Decide(r.Context(), s.caller(r), who, assistants.Decision{Query: in.Query,
		Ticket: in.Ticket, Approve: in.Approve, Scopes: in.Scopes, Spaces: in.Spaces, Days: in.Days})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, consentAnswer{Redirect: redirect})
}

func (s *Server) handleConnectedApps(w http.ResponseWriter, r *http.Request) {
	grants, err := s.deps.Assistants.Grants(r.Context(), PrincipalFrom(r.Context()).User.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": grants})
}

func (s *Server) handleEndConnectedApp(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.deps.Assistants.EndGrant(r.Context(), s.caller(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAssistantClients(w http.ResponseWriter, r *http.Request) {
	clients, err := s.deps.Assistants.Clients(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": clients})
}

type assistantClientBody struct {
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirect_uris"`
	TrustedAdmin bool     `json:"trusted_admin"`
}

func (s *Server) handleAddAssistantClient(w http.ResponseWriter, r *http.Request) {
	var in assistantClientBody
	if err := decodeJSON(w, r, maxClientBody, &in); err != nil {
		badBody(w)
		return
	}
	c, err := s.deps.Assistants.RegisterClient(r.Context(), s.caller(r),
		assistants.NewRegisteredClient{Name: in.Name, RedirectURIs: in.RedirectURIs, TrustedAdmin: in.TrustedAdmin})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) handleRemoveAssistantClient(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.deps.Assistants.RemoveClient(r.Context(), s.caller(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAllGrants(w http.ResponseWriter, r *http.Request) {
	grants, err := s.deps.Assistants.AllGrants(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": grants})
}

func (s *Server) handleEndAnyGrant(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.deps.Assistants.EndAnyGrant(r.Context(), s.caller(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// endGrantsWithSessions ends every connection of the person when they end their other sessions:
// the connections are sessions of their apps (spec 096).
func (s *Server) endGrantsWithSessions(r *http.Request) error {
	if s.deps.Assistants == nil {
		return nil
	}
	return s.deps.Assistants.EndGrantsOf(r.Context(), s.caller(r), PrincipalFrom(r.Context()).User.ID)
}

// grantPrincipal authenticates an access token of a connection. It works only at /mcp: the API
// below /api/v1 refuses it, as the spec asks (D3), because no other path asks for it here.
func (s *Server) grantPrincipal(r *http.Request, secret string) (identity.Principal, error) {
	if s.deps.Assistants == nil || r.URL.Path != mcpPath {
		return identity.Principal{}, identity.ErrNoSession
	}
	return s.deps.Assistants.Authenticate(r.Context(), secret)
}
