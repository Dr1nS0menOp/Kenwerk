// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"

	"github.com/kenwerk/kenwerk/internal/exchange"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// registerSiteImportRoutes registers the import of a space from a Confluence Cloud site (spec 125).
// Every route is Administration and the module checks the administrator again. The token is in the
// body of the two routes that give one and nowhere else: no route reads it back, and a request that
// carries one cannot wait for approval, as a field named token never can (spec 096, D47).
func (s *Server) registerSiteImportRoutes() {
	r := s.router
	admin := Permission(identity.PermAdministrator)
	r.HandleFunc("GET /api/v1/admin/confluence-scopes", admin, s.handleSiteScopes)
	r.HandleFunc("GET /api/v1/admin/confluence-imports", admin, s.handleSiteImports)
	r.HandleFunc("POST /api/v1/admin/confluence-connections", admin, s.handleSiteConnect)
	r.HandleFunc("PUT /api/v1/admin/confluence-connections/{id}", admin, s.handleSiteTokenAgain)
	r.HandleFunc("DELETE /api/v1/admin/confluence-connections/{id}", admin, s.handleSiteDisconnect)
	r.HandleFunc("GET /api/v1/admin/confluence-connections/{id}/spaces", admin, s.handleSiteSpaces)
	r.HandleFunc("POST /api/v1/admin/confluence-connections/{id}/imports", admin, s.handleSiteImportStart)
}

func (s *Server) handleSiteScopes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"scopes": exchange.SiteScopes(), "optional_scopes": exchange.SiteOptionalScopes()})
}

// handleSiteImports lists the unfinished reads of a site of the person who asks.
func (s *Server) handleSiteImports(w http.ResponseWriter, r *http.Request) {
	runs, err := s.deps.Exchange.SiteImports(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imports": runs})
}

func (s *Server) handleSiteConnect(w http.ResponseWriter, r *http.Request) {
	var in exchange.SiteRequest
	if !readJSON(w, r, maxExchangeBody, &in) {
		return
	}
	// The list of hosts is set in a browser only, as the route of the list says (it is session-only). A
	// token that could put a host on it by this route would hold what the scope of the list withholds.
	if p := PrincipalFrom(r.Context()); in.AllowHosts && p != nil && p.ViaToken {
		s.refuse(w, r, "token", "session_only", "Putting a host on the list of hosts needs a login in the browser, not a token. An administrator adds the host under Outgoing calls first.")
		return
	}
	out, err := s.deps.Exchange.ConnectSite(r.Context(), s.caller(r), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// handleSiteTokenAgain takes the token for the write of a space that was read (spec 125, D50).
func (s *Server) handleSiteTokenAgain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in exchange.SiteTokenRequest
	if err := decodeJSON(w, r, maxExchangeBody, &in); err != nil {
		badBody(w, err)
		return
	}
	out, err := s.deps.Exchange.SetSiteToken(r.Context(), s.caller(r), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSiteDisconnect(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.deps.Exchange.RemoveSiteConnection(r.Context(), s.caller(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSiteSpaces(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	spaces, err := s.deps.Exchange.SiteSpaces(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"spaces": spaces})
}

func (s *Server) handleSiteImportStart(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		SpaceID string `json:"space_id"`
	}
	if !readJSON(w, r, maxExchangeBody, &in) {
		return
	}
	run, err := s.deps.Exchange.StartSiteImport(r.Context(), s.caller(r), id, in.SpaceID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, runFor(r, run))
}
