// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/blocks"
	"github.com/kenwerk/kenwerk/internal/document"
)

func (s *Server) registerBlockRoutes() {
	r := s.router
	// A list: the answer only holds what the caller may see, which the module decides.
	r.HandleFunc("POST /api/v1/blocks/{kind}", Authenticated(), s.handleBlock)
	r.HandleFunc("GET /api/v1/pages/{id}/block-answers", Object("page.view"), s.handleBlockAnswers)
	r.HandleFunc("GET /api/v1/pages/{id}/used-by", Object("page.view"), s.handleUsedBy)
}

func (s *Server) handleBlock(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PageID   *uuid.UUID     `json:"page_id"`
		Settings map[string]any `json:"settings"`
	}
	if !body(w, r, &in) {
		return
	}
	request := blocks.Request{Kind: r.PathValue("kind"), Settings: in.Settings}
	if in.PageID != nil {
		request.PageID = *in.PageID
	}
	answer, err := s.deps.Blocks.Answer(r.Context(), s.caller(r), request)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

// handleBlockAnswers gives what the live blocks of a page show now to whoever asks. It reads only,
// and a block that needs a scope of its own says so instead of answering (spec 129, D82).
func (s *Server) handleBlockAnswers(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	page, err := s.deps.Pages.Get(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	doc := document.Node{}
	if len(page.Document) > 0 {
		if doc, err = document.Parse(page.Document); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	p := PrincipalFrom(r.Context())
	holds := func(scope string) bool { return !p.ViaToken || p.Holds(scope) }
	answers, err := s.deps.Blocks.OfPage(r.Context(), s.caller(r), id, doc, holds)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"blocks": answers})
}

func (s *Server) handleUsedBy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	list, err := s.deps.Pages.UsedBy(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": list})
}
