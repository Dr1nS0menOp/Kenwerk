// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/exchange"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
)

const (
	maxExchangeBody = 1 << 20
	// maxMappingBody holds the choices of the people step at their largest (spec 119, D35):
	//   5,000 accounts  at 200 bytes of key, 36 of person and 20 of syntax: 1.3 MB
	//   5,000 names     at 200 bytes of key, 400 of name (100 characters) and 10 of syntax: 3.1 MB
	//   2,000 groups    at 1,000 bytes of key, 36 of group and 20 of syntax: 2.1 MB
	// which is 6.5 MB, and the sites of Jira and the people of a bundle are small beside that.
	maxMappingBody = 8 << 20
)

func (s *Server) registerExchangeRoutes() {
	r := s.router
	me := Authenticated()
	admin := Permission(identity.PermAdministrator)

	r.HandleFunc("GET /api/v1/export-formats", me, s.handleExportFormats)
	r.HandleFunc("POST /api/v1/exports", Object("space.export"), s.handleExportStart)
	// An export belongs to the person who made it, and the module decides that:
	// for anyone else it does not exist.
	r.HandleFunc("GET /api/v1/exports/{id}", me, s.handleExportGet)
	r.HandleFunc("GET /api/v1/exports/{id}/file", me, s.handleExportFile)
	r.HandleFunc("GET /api/v1/spaces/{id}/pdf-design", Object("space.administer"), s.handlePDFDesign)
	r.HandleFunc("PUT /api/v1/spaces/{id}/pdf-design", Object("space.administer"), s.handlePDFDesignSet)
	// An import belongs to the person who started it, and the module decides that too.
	r.HandleFunc("GET /api/v1/imports/{id}", me, s.handleImportGet)
	// The choices decide who may read what the import makes, so they need an administrator, an
	// administration scope, and for an assistant the person's approval (spec 119, D36). The
	// module checks the administrator again.
	r.HandleFunc("GET /api/v1/imports/{id}/mapping", admin, s.handleImportMappingGet)
	r.HandleFunc("PUT /api/v1/imports/{id}/mapping", admin, s.handleImportMapping)
	// Counting the report again reads the backup again, with the choices (spec 119, D45). It changes
	// nothing about who may read what, so it asks no approval; the module checks the administrator.
	r.HandleFunc("POST /api/v1/imports/{id}/recount", admin, s.handleImportRecount)
	// Every kind of import runs here, so the route keeps the scope of writing content; a backup
	// from Confluence and a bundle also need an administration scope (handleImportRun).
	r.HandleFunc("POST /api/v1/imports/{id}/run", me, s.handleImportRun)
	r.HandleFunc("POST /api/v1/imports/{id}/undo", me, s.handleImportUndo)
	r.HandleFunc("POST /api/v1/pages/{id}/import-word", Object("page.edit"), s.handleImportWord)
	// Bundles between instances are an experimental part (spec 069).
	r.HandleFunc("POST /api/v1/spaces/{id}/bundles", Object("space.bundle"), s.experimental(features.ExperimentalBundles, s.handleBundleStart))
	r.HandleFunc("POST /api/v1/admin/bundles", admin, s.experimental(features.ExperimentalBundles, s.handleBundleImport))
	r.HandleFunc("GET /api/v1/admin/bundles/key", admin, s.experimental(features.ExperimentalBundles, s.handleBundleKey))
	// A space backup from Confluence makes a new space; the module checks administration again
	// (spec 119, D2). It is no experimental part, so it stays while bundles are off.
	r.HandleFunc("POST /api/v1/admin/confluence-imports", admin, s.handleConfluenceImport)
	s.registerSiteImportRoutes()
	// What a page that chooses a file needs to say before it sends one (spec 119, behaviour 7).
	r.HandleFunc("GET /api/v1/import-limit", me, s.handleImportLimit)
	r.HandleFunc("GET /api/v1/admin/export-policy", admin, s.handleExportPolicy)
	r.HandleFunc("PUT /api/v1/admin/export-policy", admin, s.handleExportPolicySet)
}

func (s *Server) handleExportFormats(w http.ResponseWriter, r *http.Request) {
	formats, err := s.deps.Exchange.AllowedFormats(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"formats": formats})
}

func (s *Server) handleExportStart(w http.ResponseWriter, r *http.Request) {
	var in exchange.ExportRequest
	if decodeJSON(w, r, maxExchangeBody, &in) != nil {
		badBody(w)
		return
	}
	run, err := s.deps.Exchange.StartExport(r.Context(), s.caller(r), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *Server) handleExportGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	run, err := s.deps.Exchange.Export(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleExportFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	run, file, err := s.deps.Exchange.OpenExport(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer func() { _ = file.Close() }()
	// A large export takes longer to send than the server's write timeout, as a file does.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadDeadline))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", attachmentHeader(run.Filename))
	if _, err := io.Copy(w, file); err != nil {
		s.deps.Log.Error("export download interrupted", "error", err, "request_id", RequestIDFrom(r.Context()))
	}
}

func (s *Server) handlePDFDesign(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	design, err := s.deps.Exchange.PDFDesignOf(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, design)
}

func (s *Server) handlePDFDesignSet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in exchange.PDFDesign
	if decodeJSON(w, r, maxExchangeBody, &in) != nil {
		badBody(w)
		return
	}
	if err := s.deps.Exchange.SetPDFDesign(r.Context(), s.caller(r), id, in); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleExportPolicy(w http.ResponseWriter, r *http.Request) {
	policy, err := s.deps.Exchange.Policy(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (s *Server) handleExportPolicySet(w http.ResponseWriter, r *http.Request) {
	var in exchange.ExportPolicy
	if decodeJSON(w, r, maxExchangeBody, &in) != nil {
		badBody(w)
		return
	}
	if err := s.deps.Exchange.SetPolicy(r.Context(), s.caller(r), in); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleImportGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	run, err := s.deps.Exchange.Import(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, runFor(r, run))
}

func (s *Server) handleImportMappingGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	m, err := s.deps.Exchange.Mapping(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleImportMapping(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in exchange.ImportMapping
	if err := decodeJSON(w, r, maxMappingBody, &in); err != nil {
		badOrLargeBody(w, err)
		return
	}
	run, err := s.deps.Exchange.SetMapping(r.Context(), s.caller(r), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, runFor(r, run))
}

func (s *Server) handleImportRecount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	run, err := s.deps.Exchange.RecountReport(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, runFor(r, run))
}

func (s *Server) handleImportRun(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if !s.mayRunWithToken(w, r, id) {
		return
	}
	run, err := s.deps.Exchange.RunImport(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, runFor(r, run))
}

// runFor is a run as a credential may read it: a token that may not read the choices of the people
// step of an import (admin.content:read, as GET /imports/{id}/mapping) does not learn who the
// accounts and the groups of a backup are, whoever its person is (spec 119, D21; spec 129, D25).
func runFor(r *http.Request, run exchange.ImportRun) exchange.ImportRun {
	if p := PrincipalFrom(r.Context()); p.ViaToken && !p.Holds(scopeAdminContentRead) {
		return run.WithoutPeople()
	}
	return run
}

// mayRunWithToken lets a credential run an import. A backup from Confluence and a bundle make
// spaces and access, so a token that runs one also holds admin.content:write, which the route table
// cannot say because the same route runs every other kind of import. The module checks the
// administrator and cannot see a scope. It answers the request when it refuses.
func (s *Server) mayRunWithToken(w http.ResponseWriter, r *http.Request, id uuid.UUID) bool {
	p := PrincipalFrom(r.Context())
	if !p.ViaToken || p.Holds(scopeAdminContentWrite) {
		return true
	}
	run, err := s.deps.Exchange.Import(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return false
	}
	if run.Kind != exchange.KindConfluence && run.Kind != exchange.KindBundle {
		return true
	}
	return s.refuseScope(w, r, p, scopeAdminContentWrite)
}

func (s *Server) handleImportUndo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Rest bool `json:"rest"`
	}
	if decodeJSON(w, r, maxExchangeBody, &in) != nil {
		badBody(w)
		return
	}
	out, err := s.deps.Exchange.UndoImport(r.Context(), s.caller(r), id, in.Rest)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleImportWord(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadDeadline))
	out, err := s.deps.Exchange.WordIntoDraft(r.Context(), s.caller(r), id, r.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleBundleStart(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	run, err := s.deps.Exchange.StartBundle(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

// refuseOversizedImport answers an upload that announces more than the import limit before a
// byte of it is read, and reports whether it did (spec 119, behaviour 7).
func (s *Server) refuseOversizedImport(w http.ResponseWriter, r *http.Request) bool {
	if err := s.deps.Exchange.CheckImportSize(r.Context(), r.ContentLength); err != nil {
		s.fail(w, r, err)
		return true
	}
	return false
}

func (s *Server) handleImportLimit(w http.ResponseWriter, r *http.Request) {
	limits, err := s.deps.Exchange.Limits(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"max_import_mib": limits.MaxImportMiB})
}

func (s *Server) handleConfluenceImport(w http.ResponseWriter, r *http.Request) {
	if s.refuseOversizedImport(w, r) {
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadDeadline))
	run, err := s.deps.Exchange.StartConfluenceImport(r.Context(), s.caller(r), r.URL.Query().Get("filename"), r.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *Server) handleBundleImport(w http.ResponseWriter, r *http.Request) {
	if s.refuseOversizedImport(w, r) {
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadDeadline))
	run, err := s.deps.Exchange.StartBundleImport(r.Context(), s.caller(r), r.URL.Query().Get("filename"), r.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *Server) handleBundleKey(w http.ResponseWriter, r *http.Request) {
	key, err := s.deps.Exchange.OwnBundleKey()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, key)
}
