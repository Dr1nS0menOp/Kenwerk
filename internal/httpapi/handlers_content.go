// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
	"github.com/kenwerk/kenwerk/internal/search"
	"github.com/kenwerk/kenwerk/internal/spaces"
)

// Bodies are small, except documents, which are limited by the document format.
const (
	maxSmallBody    = 64 << 10
	maxDocumentBody = 6 << 20
	uploadDeadline  = 2 * time.Hour
)

func (s *Server) registerContentRoutes() {
	r := s.router
	spacesPath, pagesPath := "/api/v1/spaces", "/api/v1/pages"

	r.HandleFunc("GET "+spacesPath, Object("space.view"), s.handleSpaceList)
	r.HandleFunc("POST "+spacesPath, Permission(identity.PermCreateSpace), s.handleSpaceCreate)
	r.HandleFunc("GET "+spacesPath+"/{id}", Object("space.view"), s.handleSpaceGet)
	r.HandleFunc("GET /api/v1/space-keys/{key}", Object("space.view"), s.handleSpaceByKey)
	r.HandleFunc("PATCH "+spacesPath+"/{id}", Object("space.administer"), s.handleSpaceUpdate)
	r.HandleFunc("POST "+spacesPath+"/{id}/archive", Object("space.administer"), s.handleSpaceArchive)
	r.HandleFunc("POST "+spacesPath+"/{id}/unarchive", Object("space.administer"), s.handleSpaceUnarchive)
	r.HandleFunc("DELETE "+spacesPath+"/{id}", Object("space.administer"), s.handleSpaceDelete)
	r.HandleFunc("GET "+spacesPath+"/{id}/tree", Object("space.view"), s.handleTree)
	r.HandleFunc("GET "+spacesPath+"/{id}/tree/branches", Object("space.view"), s.handleTreeBranches)
	r.HandleFunc("GET "+spacesPath+"/{id}/tree/find", Object("space.view"), s.handleTreeFind)
	r.HandleFunc("GET "+spacesPath+"/{id}/grants", Object("space.manage_access"), s.handleGrants)
	r.HandleFunc("PUT "+spacesPath+"/{id}/grants", Object("space.manage_access"), s.handleGrantsSet)
	r.HandleFunc("POST "+spacesPath+"/{id}/preset", Object("space.administer"), s.handlePreset)
	r.HandleFunc("GET "+spacesPath+"/{id}/trash", Object("space.administer"), s.handleTrashList)
	r.HandleFunc("GET "+spacesPath+"/{id}/export.zip", Object("space.export"), s.handleSpaceExport)
	r.HandleFunc("POST "+spacesPath+"/{id}/imports", Object("page.create"), s.handleImport)
	r.HandleFunc("GET /api/v1/jobs/{id}", Object("job.owner"), s.handleJob)

	r.HandleFunc("POST /api/v1/trash/{id}/restore", Object("space.administer"), s.handleTrashRestore)
	r.HandleFunc("DELETE /api/v1/trash/{id}", Object("space.administer"), s.handleTrashPurge)

	r.HandleFunc("POST "+pagesPath, Object("page.create"), s.handlePageCreate)
	r.HandleFunc("GET "+pagesPath+"/{id}", Object("page.view"), s.handlePageGet)
	r.HandleFunc("PATCH "+pagesPath+"/{id}", Object("page.edit"), s.handlePageRename)
	r.HandleFunc("DELETE "+pagesPath+"/{id}", Object("page.delete"), s.handlePageDelete)
	r.HandleFunc("POST "+pagesPath+"/{id}/publish", Object("page.edit"), s.handlePublish)
	r.HandleFunc("POST "+pagesPath+"/{id}/move", Object("page.edit"), s.handleMove)
	r.HandleFunc("POST "+pagesPath+"/{id}/copy", Object("page.create"), s.handleCopy)
	r.HandleFunc("GET "+pagesPath+"/{id}/draft", Object("page.view"), s.handleDraftGet)
	r.HandleFunc("PUT "+pagesPath+"/{id}/draft", Object("page.edit"), s.handleDraftSave)
	r.HandleFunc("DELETE "+pagesPath+"/{id}/draft", Object("page.view"), s.handleDraftDiscard)
	r.HandleFunc("GET "+pagesPath+"/{id}/versions", Object("page.view"), s.handleVersions)
	r.HandleFunc("GET "+pagesPath+"/{id}/versions/{number}", Object("page.view"), s.handleVersion)
	r.HandleFunc("POST "+pagesPath+"/{id}/versions/{number}/restore", Object("page.edit"), s.handleVersionRestore)
	r.HandleFunc("GET "+pagesPath+"/{id}/compare", Object("page.view"), s.handleCompare)
	r.HandleFunc("GET "+pagesPath+"/{id}/restrictions", Object("page.view"), s.handleRestrictions)
	r.HandleFunc("PUT "+pagesPath+"/{id}/restrictions", Object("restriction.manage"), s.handleRestrictionsSet)
	r.HandleFunc("GET "+pagesPath+"/{id}/explain", Object("space.administer"), s.handleExplain)
	r.HandleFunc("GET "+pagesPath+"/{id}/export.md", Object("space.export"), s.handlePageExportMD)
	r.HandleFunc("GET "+pagesPath+"/{id}/export.zip", Object("space.export"), s.handlePageExportZip)
	r.HandleFunc("PUT "+pagesPath+"/{id}/favourite", Object("page.view"), s.handleFavouriteOn)
	r.HandleFunc("DELETE "+pagesPath+"/{id}/favourite", Object("page.view"), s.handleFavouriteOff)
	r.HandleFunc("GET "+pagesPath+"/{id}/attachments", Object("page.view"), s.handleAttachments)
	r.HandleFunc("POST "+pagesPath+"/{id}/attachments", Object("attachment.add"), s.handleAttachmentUpload)
	r.HandleFunc("GET /api/v1/attachments/{id}/content", Object("page.view"), s.handleAttachmentContent)
	r.HandleFunc("DELETE /api/v1/attachments/{id}", Object("attachment.delete"), s.handleAttachmentDelete)

	admin := SessionOnly(Permission(identity.PermAdministrator))
	r.HandleFunc("POST /api/v1/admin/spaces/{id}/recover", Sensitive(admin), s.handleRecoverSpace)
	r.HandleFunc("POST /api/v1/admin/pages/{id}/recover", Sensitive(admin), s.handleRecoverPage)
	r.HandleFunc("GET /api/v1/admin/spaces", admin, s.handleAdminSpaces)
	r.HandleFunc("GET /api/v1/admin/trash/spaces", admin, s.handleAdminTrashedSpaces)
	r.HandleFunc("GET /api/v1/admin/settings", admin, s.handleSettingsGet)
	r.HandleFunc("PUT /api/v1/admin/settings", admin, s.handleSettingsSet)

	r.HandleFunc("GET /api/v1/me/recent", Authenticated(), s.handleRecent)
	r.HandleFunc("GET /api/v1/me/favourites", Authenticated(), s.handleFavourites)
	r.HandleFunc("GET /api/v1/search", Object("page.view"), s.handleSearch)
}

func (s *Server) caller(r *http.Request) identity.Caller {
	return identity.CallerFor(*PrincipalFrom(r.Context()), metaFrom(r))
}

// fail answers with the right status for an expected error, and audits refusals.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	e, ok := apperr.As(err)
	if !ok && db.IsManagedSpace(err) {
		// A write path that forgot the rule met the trigger of a published space (PUB-224).
		e, ok = permissions.ManagedSpace(), true
	}
	if !ok {
		s.internalError(w, r, err)
		return
	}
	if e.Denied != nil {
		if p := PrincipalFrom(r.Context()); p != nil {
			if err := s.deps.Identity.RecordObjectDenied(r.Context(), *p, e.Denied.Action, e.Denied.ObjectType, e.Denied.ObjectID, e.Denied.SpaceID, metaFrom(r)); err != nil {
				s.internalError(w, r, err)
				return
			}
		}
	}
	if e.Kind == apperr.KindBusy {
		w.Header().Set("Retry-After", busyRetrySeconds)
	}
	writeExpected(w, statusOf(e.Kind), e)
}

// statusOf is the status an expected error answers with.
func statusOf(kind apperr.Kind) int {
	switch kind {
	case apperr.KindNotFound:
		return http.StatusNotFound
	case apperr.KindForbidden:
		return http.StatusForbidden
	case apperr.KindConflict:
		return http.StatusConflict
	case apperr.KindTooLarge:
		return http.StatusRequestEntityTooLarge
	case apperr.KindBusy, apperr.KindUnreachable:
		return http.StatusServiceUnavailable
	case apperr.KindRefusedText:
		return http.StatusUnprocessableEntity
	case apperr.KindNoRoom:
		return http.StatusInsufficientStorage
	case apperr.KindTooMany:
		return http.StatusTooManyRequests
	}
	return http.StatusBadRequest
}

// busyRetrySeconds is how soon a refused request can come back.
const busyRetrySeconds = "2"

// pathID reads a UUID from the path. A malformed id is simply "not found".
func pathID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
		return uuid.Nil, false
	}
	return id, true
}

// statedBase is the version a change says it was made on, and 0, which no version has, when it says none.
func statedBase(base *int) int {
	if base == nil {
		return 0
	}
	return *base
}

// failBased is fail for a change made on a version. A change that states none clashes with every
// version, and must not hear that someone else was there first.
func (s *Server) failBased(w http.ResponseWriter, r *http.Request, base *int, err error) {
	if e, ok := apperr.As(err); ok && base == nil && clashesWithVersion(e) {
		err = apperr.BaseVersionMissing()
	}
	s.fail(w, r, err)
}

// clashesWithVersion reports whether a refusal says that the change was made on another version. A
// publish that would leave out proposals says so beside that.
func clashesWithVersion(e *apperr.Error) bool {
	return e.Code == "version_conflict" || slices.ContainsFunc(e.Fields, func(f apperr.FieldProblem) bool {
		return f.Params["version_changed"] == "true"
	})
}

func optionalID(s string) (uuid.UUID, error) {
	if s == "" {
		return uuid.Nil, nil
	}
	return uuid.Parse(s)
}

type spaceBody struct {
	Key         string          `json:"key"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Icon        string          `json:"icon"`
	Document    json.RawMessage `json:"document"`
	// When creating: which space template, and which permission set.
	TemplateID *uuid.UUID `json:"template_id"`
	Preset     string     `json:"preset"`
}

func (b spaceBody) input() spaces.Input {
	return spaces.Input{Key: b.Key, Name: b.Name, Description: b.Description, Icon: b.Icon, Document: b.Document}
}

func (s *Server) handleSpaceList(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Spaces.List(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"spaces": list})
}

func (s *Server) handleSpaceCreate(w http.ResponseWriter, r *http.Request) {
	var in spaceBody
	if !readJSON(w, r, maxDocumentBody, &in) {
		return
	}
	var sp spaces.Space
	var err error
	if in.TemplateID != nil {
		sp, err = s.deps.Templates.StartSpace(r.Context(), s.caller(r), in.input(), *in.TemplateID)
	} else {
		sp, err = s.deps.Spaces.Create(r.Context(), s.caller(r), in.input())
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	preset, err := s.deps.Spaces.StartingPreset(r.Context(), in.Preset)
	if err == nil && preset != "" {
		err = s.deps.Permissions.ApplyPreset(r.Context(), s.caller(r), sp.ID, preset)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, sp)
}

func (s *Server) handleSpaceGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	sp, err := s.deps.Spaces.Get(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeSpace(w, r, sp)
}

func (s *Server) handleSpaceByKey(w http.ResponseWriter, r *http.Request) {
	sp, err := s.deps.Spaces.GetByKey(r.Context(), s.caller(r), r.PathValue("key"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeSpace(w, r, sp)
}

// canMakeLive names, in what a space says a person may do, whether a live document can be
// made there (spec 127, D79). It is not a permission: the menus read it beside page.create.
const canMakeLive = "page.live"

// canMakeWhiteboard is the same for a whiteboard, which a space under document control never
// holds (spec 128, 6.6).
const canMakeWhiteboard = "page.whiteboard"

// writeSpace answers with a space. Whether it takes live documents and whiteboards is added here,
// because the pages service holds the workflows of a space.
func (s *Server) writeSpace(w http.ResponseWriter, r *http.Request, sp spaces.Space) {
	if sp.Can[permissions.PageCreate] {
		offered, err := s.deps.Pages.LiveOffered(r.Context(), sp.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		sp.Can[canMakeLive] = offered
		if offered, err = s.deps.Pages.WhiteboardOffered(r.Context(), sp.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		sp.Can[canMakeWhiteboard] = offered
	}
	writeJSON(w, http.StatusOK, sp)
}

func (s *Server) handleSpaceUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in spaceBody
	if !body(w, r, &in) {
		return
	}
	sp, err := s.deps.Spaces.Update(r.Context(), s.caller(r), id, in.input())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sp)
}

func (s *Server) spaceAction(w http.ResponseWriter, r *http.Request, act func(identity.Caller, uuid.UUID) error) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := act(s.caller(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSpaceArchive(w http.ResponseWriter, r *http.Request) {
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error { return s.deps.Spaces.Archive(r.Context(), c, id) })
}

func (s *Server) handleSpaceUnarchive(w http.ResponseWriter, r *http.Request) {
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error { return s.deps.Spaces.Unarchive(r.Context(), c, id) })
}

func (s *Server) handleSpaceDelete(w http.ResponseWriter, r *http.Request) {
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error { return s.deps.Spaces.Delete(r.Context(), c, id) })
}

func (s *Server) handleTree(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	tree, err := s.deps.Pages.Tree(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": tree})
}

// handleTreeBranches gives the start of a tree, the way to one page, or the branches
// that were opened, by what the address asks.
func (s *Server) handleTreeBranches(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q, c := r.URL.Query(), s.caller(r)
	around, err := optionalID(q.Get("around"))
	parents := make([]uuid.UUID, 0, len(q["parent"]))
	for _, value := range q["parent"] {
		parent, bad := uuid.Parse(value)
		if bad != nil {
			err = bad
			break
		}
		parents = append(parents, parent)
	}
	offset := 0
	if v := q.Get("offset"); v != "" && err == nil {
		offset, err = strconv.Atoi(v)
	}
	if err != nil || offset < 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "A part of the tree was asked for in a way that is not valid.")
		return
	}
	var part pages.Branches
	switch {
	case around != uuid.Nil:
		part, err = s.deps.Pages.TreeAround(r.Context(), c, id, around)
	case len(parents) > 0 || offset > 0:
		part, err = s.deps.Pages.TreeBranches(r.Context(), c, id, parents, offset)
	default:
		part, err = s.deps.Pages.TreeStart(r.Context(), c, id)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, part)
}

// treeViewChanged is the view of a draft space's tree that lists the pages changed since their
// release (spec 073, PUB-1224).
const treeViewChanged = "changed"

func (s *Server) handleTreeFind(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q := r.URL.Query()
	var found pages.Found
	var err error
	if q.Get("view") == treeViewChanged {
		// The pages of a draft space changed since their release are the publishing module's
		// to pick; the tree shows them as any flat view (spec 073, PUB-1224).
		var list []uuid.UUID
		if list, err = s.deps.Publishing.ChangedSinceRelease(r.Context(), s.caller(r), id); err == nil {
			found, err = s.deps.Pages.TreeOf(r.Context(), s.caller(r), id, list)
		}
	} else {
		found, err = s.deps.Pages.TreeFind(r.Context(), s.caller(r), id, q.Get("q"), q.Get("view"))
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, found)
}

func (s *Server) handleGrants(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	list, err := s.deps.Permissions.Grants(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sets, err := s.deps.Permissions.PermissionSets(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": list, "all_permissions": permissions.AllSpacePermissions, "templates": permissions.Templates, "sets": sets})
}

func (s *Server) handleGrantsSet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Subject     permissions.Subject `json:"subject"`
		Permissions []string            `json:"permissions"`
	}
	if !body(w, r, &in) {
		return
	}
	if err := s.deps.Permissions.SetGrants(r.Context(), s.caller(r), id, in.Subject, in.Permissions); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePreset(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Preset string `json:"preset"`
	}
	if !body(w, r, &in) {
		return
	}
	if err := s.deps.Permissions.ApplyPreset(r.Context(), s.caller(r), id, in.Preset); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTrashList(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q := r.URL.Query()
	items, err := s.deps.Trash.ListSpace(r.Context(), s.caller(r), id, q.Get("q"), q.Get("sort"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleTrashRestore(w http.ResponseWriter, r *http.Request) {
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error { return s.deps.Trash.Restore(r.Context(), c, id) })
}

func (s *Server) handleTrashPurge(w http.ResponseWriter, r *http.Request) {
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error { return s.deps.Trash.Purge(r.Context(), c, id) })
}

// titlesOfAddressesPerMinute leaves at least 10 of the 30 fetches of a minute to others on a node:
// naming a smart link takes one for the page and one for its picture, so ten of them take 20.
const titlesOfAddressesPerMinute = 10

func (s *Server) handlePageCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SpaceID  uuid.UUID  `json:"space_id"`
		ParentID *uuid.UUID `json:"parent_id"`
		Title    string     `json:"title"`
		Untitled bool       `json:"untitled"`
		Kind     string     `json:"kind"`
		Link     string     `json:"link"`
		Display  string     `json:"display"`
		// Diagram is the drawing a new whiteboard starts with (spec 128, section 12).
		Diagram string `json:"diagram"`
	}
	// A diagram is as large as a document.
	if !readJSON(w, r, maxDocumentBody, &in) {
		return
	}
	c := s.caller(r)
	page := pages.NewPage{SpaceID: in.SpaceID, ParentID: in.ParentID, Title: in.Title, Untitled: in.Untitled, Kind: in.Kind, Link: in.Link, Display: in.Display, Drawing: in.Diagram}
	if page.TakesTitleOfAddress() && !s.titlesOfAddresses.allow(c.UserID.String()) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many smart links without a title. Give this one a title, or wait a minute.")
		return
	}
	p, err := s.deps.Pages.Create(r.Context(), c, page)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handlePageGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	d, err := s.deps.Pages.Get(r.Context(), s.caller(r), id)
	if err != nil {
		s.failPage(w, r, id, err)
		return
	}
	if err := s.noteReadOpened(r, &d); err != nil {
		s.internalError(w, r, err)
		return
	}
	if d.Kind == pages.KindWhiteboard {
		// The drawing has a route of its own, which gives the latest save; here it would be that of the
		// last version, and up to 5 MiB nobody asked for (spec 128, D104).
		d.Document = nil
	}
	writeJSON(w, http.StatusOK, d)
}

// failPage answers like fail, except that a page someone may not see gets the answer its space
// chose, which the sharing module decides: not found, no access, or no access with an offer to
// ask (spec 094).
func (s *Server) failPage(w http.ResponseWriter, r *http.Request, id uuid.UUID, err error) {
	if !apperr.IsNotFound(err) {
		s.fail(w, r, err)
		return
	}
	s.fail(w, r, s.deps.Sharing.Refusal(r.Context(), id, err))
}

func (s *Server) handlePageRename(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Title string `json:"title"`
	}
	if !body(w, r, &in) {
		return
	}
	p, err := s.deps.Pages.Rename(r.Context(), s.caller(r), id, in.Title)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handlePageDelete(w http.ResponseWriter, r *http.Request) {
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error { return s.deps.Pages.Delete(r.Context(), c, id) })
}

// draftClaim is what an editor says it knows of the private draft, so it takes the place of no text
// another window saved. It is in the address and not in the body: a node of the previous release
// refuses a body with a field it does not know, and then no draft would be saved during an upgrade.
func draftClaim(r *http.Request) (pages.DraftClaim, error) {
	query := r.URL.Query()
	claim := pages.DraftClaim{Leave: query.Get("keep_draft") == "true"}
	if query.Has("keep_draft") && !claim.Leave && query.Get("keep_draft") != "false" {
		// Read as false, a slip in the value would remove the draft it is there to keep.
		return claim, apperr.Invalid("keep_draft is true or false.")
	}
	if query.Has("revision") {
		revision, err := uuid.Parse(query.Get("revision"))
		if err != nil {
			return claim, apperr.Invalid("The revision of a draft is a UUID.")
		}
		claim.Revision = &revision
	}
	if !query.Has("replaces") {
		return claim, nil
	}
	claim.Replaces = []uuid.UUID{}
	for name := range strings.SplitSeq(query.Get("replaces"), ",") {
		if name == "" {
			continue // an empty list: the editor opened without a draft
		}
		revision, err := uuid.Parse(name)
		if err != nil {
			return claim, apperr.Invalid("The revisions a draft replaces are UUIDs, with commas between them.")
		}
		claim.Replaces = append(claim.Replaces, revision)
	}
	return claim, nil
}

// publishBody is what a publish sends.
type publishBody struct {
	Title       string          `json:"title"`
	Document    json.RawMessage `json:"document"`
	BaseVersion *int            `json:"base_version"`
	Summary     string          `json:"summary"`
	Overwrite   bool            `json:"overwrite"`
	Silent      bool            `json:"silent"`
	Stage       *pages.Stage    `json:"stage"`
	// SharedDraft says the editor publishes the shared draft (spec 106, D12).
	SharedDraft bool `json:"shared_draft"`
	// Snapshot is which changes that shared draft holds, as Yjs writes it (spec 106, D15).
	Snapshot []byte `json:"snapshot"`
	sharingBody
}

// input is the publish asked for by a principal, which decides whether it may share proposals.
func (in publishBody) input(p *identity.Principal) (pages.PublishInput, error) {
	out := pages.PublishInput{Title: in.Title, Document: in.Document,
		BaseVersion: statedBase(in.BaseVersion), Summary: in.Summary, Overwrite: in.Overwrite, Silent: in.Silent}
	if in.Stage != nil {
		out.SetStage, out.StageText, out.StageColor = true, in.Stage.Text, in.Stage.Color
	}
	// A token never joins a shared draft (spec 067), so what it publishes is never one.
	out.SharedDraft = in.SharedDraft && !p.ViaToken
	out.Snapshot = in.Snapshot
	var err error
	out.Proposals, err = in.share(p)
	return out, err
}

func (s *Server) handlePublish(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in publishBody
	if !readJSON(w, r, maxDocumentBody, &in) {
		return
	}
	publish, err := in.input(PrincipalFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if publish.Draft, err = draftClaim(r); err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.deps.Pages.Publish(r.Context(), s.caller(r), id, publish)
	if err != nil && in.Overwrite {
		// It replaces whatever version is there, so it needs none, and only the proposals clash.
		s.fail(w, r, err)
		return
	}
	if err != nil {
		s.failBased(w, r, in.BaseVersion, err)
		return
	}
	if publish.SharedDraft {
		if !s.publishedTogether(w, r, id, p.CurrentVersion) {
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		pages.Page
		// Published is false when only proposals were shared, so there is no new version.
		Published bool `json:"published"`
	}{p, !p.OnlyShared()})
}

func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		SpaceID  *uuid.UUID `json:"space_id"`
		ParentID *uuid.UUID `json:"parent_id"`
		BeforeID *uuid.UUID `json:"before_id"`
	}
	if !body(w, r, &in) {
		return
	}
	p, err := s.deps.Pages.Move(r.Context(), s.caller(r), id, pages.MoveInput{SpaceID: in.SpaceID, ParentID: in.ParentID, BeforeID: in.BeforeID})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleCopy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		SpaceID          *uuid.UUID `json:"space_id"`
		ParentID         *uuid.UUID `json:"parent_id"`
		IncludeChildren  bool       `json:"include_children"`
		KeepLabels       bool       `json:"keep_labels"`
		KeepRestrictions *bool      `json:"keep_restrictions"`
		Prefix           string     `json:"prefix"`
		Suffix           string     `json:"suffix"`
		Find             string     `json:"find"`
		Replace          string     `json:"replace"`
	}
	if !body(w, r, &in) {
		return
	}
	copyInput := pages.CopyInput{SpaceID: in.SpaceID, ParentID: in.ParentID, IncludeChildren: in.IncludeChildren,
		KeepLabels: in.KeepLabels, KeepRestrictions: in.KeepRestrictions,
		Titles: pages.TitleChange{Prefix: in.Prefix, Suffix: in.Suffix, Find: in.Find, Replace: in.Replace}}
	if in.IncludeChildren {
		size, err := s.deps.Pages.BranchSize(r.Context(), s.caller(r), id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if pages.IsLargeCopy(size) {
			job, err := s.deps.Pages.StartCopy(r.Context(), s.caller(r), id, copyInput)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"job_id": job})
			return
		}
	}
	p, err := s.deps.Pages.Copy(r.Context(), s.caller(r), id, copyInput)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleDraftGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	d, err := s.deps.Pages.GetDraft(r.Context(), s.caller(r), id, formatLevel(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleDraftSave(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Title       string          `json:"title"`
		Document    json.RawMessage `json:"document"`
		BaseVersion *int            `json:"base_version"`
		// Level is the format level the browser states (spec 105, section 4.8).
		Level int `json:"level"`
		// What the draft knows of the shared proposals of the page (section 2.12).
		ProposalGeneration *int                 `json:"proposal_generation"`
		ProposalDecisions  *proposals.Decisions `json:"proposal_decisions"`
	}
	if !readJSON(w, r, maxDocumentBody, &in) {
		return
	}
	if in.ProposalDecisions != nil {
		if err := in.ProposalDecisions.Check(); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	claim, err := draftClaim(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.deps.Pages.SaveDraft(r.Context(), s.caller(r), id, pages.DraftInput{Title: in.Title, Document: in.Document,
		BaseVersion: statedBase(in.BaseVersion), NoBase: in.BaseVersion == nil, Level: in.Level, ProposalGeneration: in.ProposalGeneration, ProposalDecisions: in.ProposalDecisions,
		DraftClaim: claim})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleDraftDiscard(w http.ResponseWriter, r *http.Request) {
	claim, err := draftClaim(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error {
		return s.deps.Pages.DiscardDraft(r.Context(), c, id, claim)
	})
}

func (s *Server) handleVersions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	list, err := s.deps.Pages.Versions(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": list})
}

func versionNumber(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
		return 0, false
	}
	return n, true
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	n, ok := versionNumber(w, r)
	if !ok {
		return
	}
	v, err := s.deps.Pages.GetVersion(r.Context(), s.caller(r), id, n)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleVersionRestore(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	n, ok := versionNumber(w, r)
	if !ok {
		return
	}
	p, err := s.deps.Pages.RestoreVersion(r.Context(), s.caller(r), id, n)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleCompare(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	from, err1 := strconv.Atoi(r.URL.Query().Get("from"))
	to, err2 := strconv.Atoi(r.URL.Query().Get("to"))
	if err1 != nil || err2 != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Give two version numbers: from and to.")
		return
	}
	c, err := s.deps.Pages.Compare(r.Context(), s.caller(r), id, from, to)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleRestrictions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	v, err := s.deps.Permissions.Restrictions(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleRestrictionsSet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Kind     string                `json:"kind"`
		Subjects []permissions.Subject `json:"subjects"`
	}
	if !body(w, r, &in) {
		return
	}
	if err := s.deps.Permissions.SetRestrictions(r.Context(), s.caller(r), id, in.Kind, in.Subjects); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleExplain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	user, err := uuid.Parse(r.URL.Query().Get("user_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Give a user_id.")
		return
	}
	c := s.caller(r)
	admin, err := s.deps.Identity.HasGlobalPermission(r.Context(), c.UserID, identity.PermAdministrator)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	e, err := s.deps.Permissions.Explain(r.Context(), c, id, user, r.URL.Query().Get("action"), admin)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func attachmentHeader(name string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}

func (s *Server) handlePageExportMD(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	name, body, err := s.deps.Exchange.PageMarkdown(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", attachmentHeader(name))
	_, _ = w.Write(body)
}

// zipResponse delays the headers until the first byte, so a refusal can still
// become a normal JSON error.
type zipResponse struct {
	http.ResponseWriter
	name    string
	started bool
}

func (z *zipResponse) Write(b []byte) (int, error) {
	if !z.started {
		z.started = true
		z.Header().Set("Content-Type", "application/zip")
		z.Header().Set("Content-Disposition", attachmentHeader(z.name))
	}
	return z.ResponseWriter.Write(b)
}

func (s *Server) exportZip(w http.ResponseWriter, r *http.Request, spaceID uuid.UUID, root *uuid.UUID, name string) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadDeadline))
	z := &zipResponse{ResponseWriter: w, name: name}
	if err := s.deps.Exchange.Archive(r.Context(), s.caller(r), spaceID, root, z); err != nil {
		if z.started {
			s.deps.Log.Error("export interrupted", "error", err, "request_id", RequestIDFrom(r.Context()))
			return
		}
		s.fail(w, r, err)
	}
}

func (s *Server) handleSpaceExport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	s.exportZip(w, r, id, nil, "kenwerk-space.zip")
}

func (s *Server) handlePageExportZip(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	spaceID, err := s.deps.Pages.SpaceOf(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.exportZip(w, r, spaceID, &id, "kenwerk-pages.zip")
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	parent, err := optionalID(r.URL.Query().Get("parent_id"))
	if err != nil {
		badQueryID(w, "parent_id")
		return
	}
	var parentID *uuid.UUID
	if parent != uuid.Nil {
		parentID = &parent
	}
	if s.refuseOversizedImport(w, r) {
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadDeadline))
	report := r.URL.Query().Get("report") == "1"
	run, err := s.deps.Exchange.StartImport(r.Context(), s.caller(r), id, parentID, r.URL.Query().Get("filename"), report, r.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job_id": run.JobID, "import_id": run.ID})
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	j, err := s.deps.Jobs.Get(r.Context(), s.caller(r).UserID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (s *Server) setFavourite(w http.ResponseWriter, r *http.Request, on bool) {
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error { return s.deps.Pages.SetFavourite(r.Context(), c, id, on) })
}

func (s *Server) handleFavouriteOn(w http.ResponseWriter, r *http.Request) {
	s.setFavourite(w, r, true)
}
func (s *Server) handleFavouriteOff(w http.ResponseWriter, r *http.Request) {
	s.setFavourite(w, r, false)
}

func (s *Server) handleAttachments(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	list, err := s.deps.Attachments.Rows(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"attachments": list})
}

func (s *Server) handleAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if r.URL.Query().Get("on_conflict") == "ask" {
		taken, err := s.deps.Attachments.NameTaken(r.Context(), s.caller(r), id, r.URL.Query().Get("filename"))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if taken {
			writeError(w, http.StatusConflict, "name_taken", "This page already has a file with that name.")
			return
		}
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadDeadline))
	a, err := s.deps.Attachments.Upload(r.Context(), s.caller(r), id, r.URL.Query().Get("filename"), r.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

// handleAttachmentContent serves a file with everything locked down. Only known
// image types are shown inline; all else is a download. The sandbox policy makes
// sure that even a file a browser decides to render can run nothing.
func (s *Server) handleAttachmentContent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	download := r.URL.Query().Get("download") == "1"
	a, f, err := s.deps.Attachments.Open(r.Context(), s.caller(r), id, download)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer func() { _ = f.Close() }()
	serveFile(w, r, a, f, download)
}

func serveFile(w http.ResponseWriter, r *http.Request, a attachments.Attachment, f io.ReadSeeker, download bool) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	// The browser may keep a copy, but asks each time, so the check before this
	// still runs on every view, and a 304 only saves the bytes (ARC-167).
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+a.SHA256+`"`)
	if !download && (attachments.IsInline(a.ContentType) || attachments.IsMedia(a.ContentType)) {
		h.Set("Content-Type", a.ContentType)
		h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": a.Filename}))
	} else {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", attachmentHeader(a.Filename))
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadDeadline))
	http.ServeContent(w, r, "", a.UpdatedAt, f)
}

func (s *Server) handleAttachmentDelete(w http.ResponseWriter, r *http.Request) {
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error { return s.deps.Attachments.Delete(r.Context(), c, id) })
}

func (s *Server) recover(w http.ResponseWriter, r *http.Request, act func(identity.Caller, uuid.UUID, string) error) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if !body(w, r, &in) {
		return
	}
	if err := act(s.caller(r), id, in.Reason); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRecoverSpace(w http.ResponseWriter, r *http.Request) {
	s.recover(w, r, func(c identity.Caller, id uuid.UUID, reason string) error {
		return s.deps.Permissions.RecoverSpace(r.Context(), c, id, reason)
	})
}

func (s *Server) handleRecoverPage(w http.ResponseWriter, r *http.Request) {
	s.recover(w, r, func(c identity.Caller, id uuid.UUID, reason string) error {
		return s.deps.Permissions.RecoverPage(r.Context(), c, id, reason)
	})
}

func (s *Server) handleAdminSpaces(w http.ResponseWriter, r *http.Request) {
	query, err := parseAdminSpaceQuery(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	list, err := s.deps.Spaces.ListAll(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	totals, err := s.deps.Console.SpaceTotals(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	kept, keptTotals := filterAdminSpaces(list, totals, query, time.Now())
	writeJSON(w, http.StatusOK, map[string]any{"spaces": kept, "totals": keptTotals, "total": len(list)})
}

func (s *Server) handleAdminTrashedSpaces(w http.ResponseWriter, r *http.Request) {
	items, err := s.deps.Trash.ListSpaces(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleSettingsGet(w http.ResponseWriter, r *http.Request) {
	v, err := s.deps.Settings.Get(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleSettingsSet(w http.ResponseWriter, r *http.Request) {
	// What the request leaves out stays as it is.
	in, err := s.deps.Settings.Get(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !body(w, r, &in) {
		return
	}
	if err := s.deps.Settings.Update(r.Context(), s.caller(r), in); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) handleRecent(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Pages.Recent(r.Context(), s.caller(r), r.URL.Query().Get("kind"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": list})
}

func (s *Server) handleFavourites(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Pages.Favourites(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": list})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	query, ok := searchQuery(w, r)
	if !ok {
		return
	}
	userID := s.caller(r).UserID
	var err error
	if query.MayNamePeople, err = s.deps.Identity.HasGlobalPermission(r.Context(), userID, identity.PermViewProfiles); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.templateFilter(r, &query); err != nil {
		s.fail(w, r, err)
		return
	}
	results, err := s.deps.Search.Search(r.Context(), userID, query)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.deps.Analytics.RecordSearch(query.Text, results.Total)
	writeJSON(w, http.StatusOK, results)
}

// templateFilter turns the names typed after template: into the templates the reader may
// see, while guided templates are on (spec 074, TPL-703). The templates module decides who
// sees which, so a name the reader may not see finds nothing.
func (s *Server) templateFilter(r *http.Request, query *search.Query) error {
	names := search.TemplateNames(query.Text)
	if len(names) == 0 {
		return nil
	}
	on, err := s.deps.Features.ExperimentalOn(r.Context(), s.deps.Pool, features.ExperimentalGuidedTemplates)
	if err != nil || !on {
		return err
	}
	query.FromTemplates = true
	query.Templates, err = s.deps.Templates.Named(r.Context(), s.caller(r), names)
	return err
}

// searchQuery reads the filters from the address, so a search can be shared.
func searchQuery(w http.ResponseWriter, r *http.Request) (search.Query, bool) {
	q := r.URL.Query()
	query := search.Query{Text: q.Get("q"), IncludeArchived: q.Get("archived") == "1", Kinds: q["kind"], Labels: q["label"],
		Stage: q.Get("stage"), TitlesOnly: q.Get("titles") == "1", ByDate: q.Get("sort") == "date"}
	var bad error
	if query.SpaceID, bad = optionalID(q.Get("space_id")); bad == nil {
		query.AuthorID, bad = optionalID(q.Get("author_id"))
	}
	if bad == nil {
		query.Below, bad = optionalID(q.Get("below"))
	}
	for _, value := range q["contributor"] {
		id, err := uuid.Parse(value)
		if err != nil {
			bad = err
			break
		}
		query.Contributors = append(query.Contributors, id)
	}
	parse := func(key string) time.Time {
		if v := q.Get(key); v != "" && bad == nil {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				bad = errors.New("bad time")
			}
			return t
		}
		return time.Time{}
	}
	query.Since, query.Until = parse("since"), parse("until")
	if v := q.Get("limit"); v != "" && bad == nil {
		query.Limit, bad = strconv.Atoi(v)
	}
	if v := q.Get("offset"); v != "" && bad == nil {
		query.Offset, bad = strconv.Atoi(v)
	}
	if bad != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "A search filter is not valid.")
		return query, false
	}
	return query, true
}
