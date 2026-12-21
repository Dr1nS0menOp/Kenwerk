// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"strconv"

	"github.com/kenwerk/kenwerk/internal/document"
)

// The read routes of the whiteboard (spec 128, section 12). Each answers 404 while the part
// is off.
func (s *Server) registerWhiteboardRoutes() {
	r := s.router
	const boards = "/api/v1/whiteboards/{id}"
	r.HandleFunc("GET "+boards, Object("page.view"), s.handleWhiteboard)
	r.HandleFunc("GET "+boards+"/diagram", Object("page.view"), s.handleWhiteboardDiagram)
	r.HandleFunc("GET "+boards+"/text", Object("page.view"), s.handleWhiteboardText)
}

func (s *Server) handleWhiteboard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	board, err := s.deps.Pages.GetWhiteboard(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, board)
}

// askedVersion reads the optional version parameter; nil means the current one.
func askedVersion(w http.ResponseWriter, r *http.Request) (*int, bool) {
	raw := r.URL.Query().Get("version")
	if raw == "" {
		return nil, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
		return nil, false
	}
	return &n, true
}

func (s *Server) handleWhiteboardDiagram(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	number, ok := askedVersion(w, r)
	if !ok {
		return
	}
	board, err := s.deps.Pages.WhiteboardDrawing(r.Context(), s.caller(r), id, number)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// A download, never a page of this origin: a browser must not render the drawing here.
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Disposition", attachmentHeader(board.Title+".drawio"))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(board.Drawing))
}

func (s *Server) handleWhiteboardText(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	number, ok := askedVersion(w, r)
	if !ok {
		return
	}
	board, err := s.deps.Pages.WhiteboardDrawing(r.Context(), s.caller(r), id, number)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Version int                  `json:"version"`
		Pages   []document.BoardPage `json:"pages"`
	}{board.Number, document.BoardPages(board.Drawing)})
}
