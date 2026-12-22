// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"net/http"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// The preview gateway (spec 127, EDT-067). No route takes an address to preview: a reader names a
// page they may see, and the page names the address, so the routes cannot be used to try addresses.
func (s *Server) registerPreviewRoutes() {
	r := s.router
	r.HandleFunc("GET /api/v1/pages/{id}/preview", Object("page.view"), s.handlePagePreview)
	r.HandleFunc("GET /api/v1/pages/{id}/preview/picture", Object("page.view"), s.handlePagePreviewPicture)

	system := Permission("system_administrator")
	r.HandleFunc("GET /api/v1/admin/link-preview-domains", system, s.handlePreviewDomains)
	r.HandleFunc("PUT /api/v1/admin/link-preview-domains", SessionOnly(system), s.handlePreviewDomainsSet)
}

// cardAddress is the address of the smart link in the path, for a person who may view it. ok is false
// when it answered already.
func (s *Server) cardAddress(w http.ResponseWriter, r *http.Request) (address string, ok bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return "", false
	}
	address, err := s.deps.Pages.CardAddress(r.Context(), s.caller(r), id)
	if err != nil {
		s.failPage(w, r, id, err)
		return "", false
	}
	return address, true
}

// handlePagePreview answers with the preview of a smart link, or with null: whatever the reason, so
// the answer tells nobody whether a domain is allowed, or what is at an address.
func (s *Server) handlePagePreview(w http.ResponseWriter, r *http.Request) {
	address, ok := s.cardAddress(w, r)
	if !ok {
		return
	}
	preview, err := s.deps.LinkPreviews.Of(r.Context(), address)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preview": preview})
}

// handlePagePreviewPicture serves a picture that this server drew, with the same care as an attachment.
func (s *Server) handlePagePreviewPicture(w http.ResponseWriter, r *http.Request) {
	address, ok := s.cardAddress(w, r)
	if !ok {
		return
	}
	picture, hash, err := s.deps.LinkPreviews.Picture(r.Context(), address)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+hash+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(picture))
}

func (s *Server) handlePreviewDomains(w http.ResponseWriter, r *http.Request) {
	domains, err := s.deps.LinkPreviews.Domains(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"domains": domains})
}

func (s *Server) handlePreviewDomainsSet(w http.ResponseWriter, r *http.Request) {
	// A pointer tells a body without the list from an empty list, which takes every domain off.
	var in struct {
		Domains *[]string `json:"domains"`
	}
	if !body(w, r, &in) {
		return
	}
	if in.Domains == nil {
		s.fail(w, r, apperr.Invalid("Send the list of domains, empty for none."))
		return
	}
	domains, err := s.deps.LinkPreviews.SetDomains(r.Context(), s.caller(r), *in.Domains)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"domains": domains})
}
