// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// scopesView is the catalogue of scopes as GET /api/v1/scopes answers it (spec 129, D18).
type scopesView struct {
	Scopes    []identity.ScopeInfo     `json:"scopes"`
	Resources []identity.ScopeResource `json:"resources"`
	Actions   []string                 `json:"actions"`
}

// handleScopes lists every scope with its style, resource, action, classic scope, classes and
// words, and the resources of the granular style, so scripts and the screens read one catalogue.
// It is data in the binary and reads nothing from the database.
func (s *Server) handleScopes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, scopesView{Scopes: identity.Catalogue(), Resources: identity.ScopeResources(),
		Actions: []string{identity.ActionRead, identity.ActionWrite, identity.ActionDelete, identity.ActionShare,
			identity.ActionExport, identity.ActionManage}})
}
