// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// registerLeavingRoutes are what is left when someone leaves (spec 114): the pages nobody can
// open, for the people who run their space, and the hand-over of what a person owned.
func (s *Server) registerLeavingRoutes() {
	r := s.router
	r.HandleFunc("GET /api/v1/spaces/{id}/orphaned-pages", Object("space.administer"), s.handleOrphanedPages)
	// A new way into restricted content, so a fresh login, as recovering by an administrator.
	r.HandleFunc("POST /api/v1/spaces/{id}/orphaned-pages/{page}/recover", Sensitive(Object("space.administer")), s.handleRecoverOrphaned)
	r.HandleFunc("POST /api/v1/admin/users/{id}/handover", SessionOnly(Permission(identity.PermAdministrator)), s.handleHandOver)
}

func (s *Server) handleOrphanedPages(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	list, err := s.deps.Permissions.OrphanedPagesOf(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": list})
}

func (s *Server) handleRecoverOrphaned(w http.ResponseWriter, r *http.Request) {
	page, ok := pathID(w, r, "page")
	if !ok {
		return
	}
	s.recover(w, r, func(c identity.Caller, space uuid.UUID, reason string) error {
		return s.deps.Permissions.RecoverOrphanedPage(r.Context(), c, space, page, reason)
	})
}

func (s *Server) handleHandOver(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		To uuid.UUID `json:"to"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	done, err := s.deps.Pages.HandOverPages(r.Context(), s.caller(r), id, in.To)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, done)
}
