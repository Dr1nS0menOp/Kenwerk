// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/officedocs"
	"github.com/kenwerk/kenwerk/internal/officefile"
)

// The routes of office documents (spec 126, section 11). Each answers 404 while the part is off.
func (s *Server) registerOfficeItemRoutes() {
	r := s.router
	const item = "/api/v1/office/items/{id}"
	r.HandleFunc("POST /api/v1/spaces/{id}/office-items", Object("page.create"), s.handleOfficeItemCreate)
	r.HandleFunc("GET "+item, Object("page.view"), s.handleOfficeItem)
	r.HandleFunc("GET "+item+"/file", Object("page.view"), s.handleOfficeItemFile)
	r.HandleFunc("PUT "+item+"/file", Object("page.edit"), s.handleOfficeItemUpload)
	r.HandleFunc("GET "+item+"/text", Object("page.view"), s.handleOfficeItemText)
	r.HandleFunc("GET "+item+"/versions", Object("page.view"), s.handleOfficeItemVersions)
	r.HandleFunc("POST "+item+"/versions/{number}/restore", Object("page.edit"), s.handleOfficeItemRestore)
	r.HandleFunc("POST "+item+"/session", SessionOnly(Object("page.view")), s.handleOfficeItemOpen)
	r.HandleFunc("DELETE "+item+"/session", SessionOnly(Object("page.view")), s.handleOfficeItemClose)
}

// handleOfficeItemCreate makes an item. With filename, the body is the file it starts with;
// otherwise format says which blank document it is.
func (s *Server) handleOfficeItemCreate(w http.ResponseWriter, r *http.Request) {
	space, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q := r.URL.Query()
	parent, err := optionalID(q.Get("parent_id"))
	if err != nil {
		badBody(w)
		return
	}
	in := officedocs.NewItem{SpaceID: space, Title: q.Get("title"), Format: officefile.Format(q.Get("format")),
		Filename: q.Get("filename"), Body: r.Body}
	if parent != uuid.Nil {
		in.ParentID = &parent
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadDeadline))
	made, err := s.deps.Office.Create(r.Context(), s.caller(r), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, made)
}

func (s *Server) handleOfficeItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	item, err := s.deps.Office.Get(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleOfficeItemFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	asked, ok := askedVersion(w, r)
	if !ok {
		return
	}
	number := 0
	if asked != nil {
		number = *asked
	}
	a, f, err := s.deps.Office.OpenFile(r.Context(), s.caller(r), id, number)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer func() { _ = f.Close() }() // only read from
	serveFile(w, r, a, f, true)
}

func (s *Server) handleOfficeItemUpload(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadDeadline))
	item, err := s.deps.Office.Upload(r.Context(), s.caller(r), id, r.URL.Query().Get("filename"), r.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleOfficeItemText(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	title, words, err := s.deps.Office.Text(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Title string `json:"title"`
		Text  string `json:"text"`
	}{title, words})
}

func (s *Server) handleOfficeItemVersions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	list, err := s.deps.Office.Versions(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Versions []officedocs.ItemVersion `json:"versions"`
	}{list})
}

func (s *Server) handleOfficeItemRestore(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	item, err := s.deps.Office.Restore(r.Context(), s.caller(r), id, number)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// officeSession is what the browser needs to show the engine's page. Fields hold the token of the
// tab, which is told here and nowhere else.
type officeSession struct {
	FramePage string            `json:"frame_page"`
	Fields    map[string]string `json:"fields"`
	Mode      officedocs.Mode   `json:"mode"`
	ExpiresAt time.Time         `json:"expires_at"`
	Version   int               `json:"version"`
	// Rejected says that the virus scanner rejected the newest version, RejectedVersion, and that an
	// older one opened in its place (D54).
	Rejected        bool `json:"rejected"`
	RejectedVersion int  `json:"rejected_version,omitempty"`
}

func (s *Server) handleOfficeItemOpen(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Tab     uuid.UUID `json:"tab"`
		Version int       `json:"version"`
	}
	if err := decodeJSON(w, r, maxSmallBody, &in); err != nil {
		badOrLargeBody(w, err)
		return
	}
	opened, err := s.deps.Office.OpenItem(r.Context(), *PrincipalFrom(r.Context()), metaFrom(r), id,
		officedocs.OpenRequest{Tab: in.Tab, Version: in.Version})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store") // it holds a token
	writeJSON(w, http.StatusOK, officeSession{FramePage: opened.FramePage, Fields: opened.Fields, Mode: opened.Mode, ExpiresAt: opened.ExpiresAt,
		Version: opened.Version, Rejected: opened.RejectedVersion != 0, RejectedVersion: opened.RejectedVersion})
}

// handleOfficeItemClose lets a tab's token go. It answers the same for a token nobody has.
func (s *Server) handleOfficeItemClose(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(w, r, maxSmallBody, &in); err != nil {
		badOrLargeBody(w, err)
		return
	}
	if err := s.deps.Office.CloseItem(r.Context(), *PrincipalFrom(r.Context()), metaFrom(r), id, in.Token); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
