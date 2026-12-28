// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/pages"
)

// maxElementsBody holds the elements of one call with their texts, far more than its limit of
// elements needs.
const maxElementsBody = 2 << 20

// The routes of the whiteboard (spec 128, section 12). Each answers 404 while the part is off. The
// token of a lock travels in the body, never in an address or a header that a log keeps (D77).
func (s *Server) registerWhiteboardRoutes() {
	r := s.router
	const boards = "/api/v1/whiteboards/{id}"
	r.HandleFunc("POST "+boards+"/lock", Object("page.edit"), s.handleWhiteboardLock)
	r.HandleFunc("PUT "+boards+"/lock", Object("page.edit"), s.handleWhiteboardRenew)
	r.HandleFunc("DELETE "+boards+"/lock", Object("page.edit"), s.handleWhiteboardRelease)
	r.HandleFunc("PUT "+boards+"/working", Object("page.edit"), s.handleWhiteboardSave)
	r.HandleFunc("PUT "+boards+"/diagram", Object("page.edit"), s.handleWhiteboardReplace)
	r.HandleFunc("POST "+boards+"/elements", Object("page.edit"), s.handleWhiteboardElements)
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

// whiteboardCall reads what every change of a board starts with: the id, and the body into in. Who
// may not change the board is refused first, so the body tells them nothing and costs nothing.
func (s *Server) whiteboardCall(w http.ResponseWriter, r *http.Request, most int64, in any) (uuid.UUID, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return id, false
	}
	if err := s.deps.Pages.MayChangeWhiteboard(r.Context(), s.caller(r), id); err != nil {
		s.fail(w, r, err)
		return id, false
	}
	if err := decodeJSON(w, r, most, in); err != nil {
		badOrLargeBody(w, err)
		return id, false
	}
	return id, true
}

// answer writes the result of a change, or why it was refused.
func (s *Server) answer(w http.ResponseWriter, r *http.Request, result any, err error) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleWhiteboardLock(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Takeover bool `json:"takeover"`
	}
	id, ok := s.whiteboardCall(w, r, maxSmallBody, &in)
	if !ok {
		return
	}
	take := s.deps.Pages.TakeWhiteboard
	if in.Takeover {
		take = s.deps.Pages.TakeOverWhiteboard
	}
	session, err := take(r.Context(), s.caller(r), id)
	s.answer(w, r, session, err)
}

// boardToken is the body of a call about a lock someone holds.
type boardToken struct {
	Token string `json:"token"`
}

func (s *Server) handleWhiteboardRenew(w http.ResponseWriter, r *http.Request) {
	var in boardToken
	id, ok := s.whiteboardCall(w, r, maxSmallBody, &in)
	if !ok {
		return
	}
	lease, err := s.deps.Pages.RenewWhiteboard(r.Context(), s.caller(r), id, in.Token)
	s.answer(w, r, lease, err)
}

func (s *Server) handleWhiteboardRelease(w http.ResponseWriter, r *http.Request) {
	var in boardToken
	id, ok := s.whiteboardCall(w, r, maxSmallBody, &in)
	if !ok {
		return
	}
	version, err := s.deps.Pages.ReleaseWhiteboard(r.Context(), s.caller(r), id, in.Token)
	s.answer(w, r, map[string]any{"version": version}, err)
}

func (s *Server) handleWhiteboardSave(w http.ResponseWriter, r *http.Request) {
	var in struct {
		boardToken
		// Number is that of the save within its session; see pages.HolderSave.
		Number  int64  `json:"number"`
		Diagram string `json:"diagram"`
	}
	id, ok := s.whiteboardCall(w, r, maxDocumentBody, &in)
	if !ok {
		return
	}
	saved, err := s.deps.Pages.SaveWhiteboard(r.Context(), s.caller(r), id, pages.HolderSave{Token: in.Token, Number: in.Number, Drawing: in.Diagram})
	s.answer(w, r, saved, err)
}

func (s *Server) handleWhiteboardReplace(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Diagram string `json:"diagram"`
	}
	id, ok := s.whiteboardCall(w, r, maxDocumentBody, &in)
	if !ok {
		return
	}
	saved, err := s.deps.Pages.ReplaceWhiteboard(r.Context(), s.caller(r), id, in.Diagram)
	s.answer(w, r, saved, err)
}

func (s *Server) handleWhiteboardElements(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Elements []document.BoardElement `json:"elements"`
	}
	id, ok := s.whiteboardCall(w, r, maxElementsBody, &in)
	if !ok {
		return
	}
	added, err := s.deps.Pages.AddToWhiteboard(r.Context(), s.caller(r), id, in.Elements)
	s.answer(w, r, added, err)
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
