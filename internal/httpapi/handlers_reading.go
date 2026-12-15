// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/search"
	"github.com/kenwerk/kenwerk/internal/spaces"
	"github.com/kenwerk/kenwerk/internal/trash"
)

// quickGroupSize is how many rows each group of quick search shows.
const quickGroupSize = 5

func (s *Server) registerReadingRoutes() {
	r := s.router
	me := Authenticated()

	r.HandleFunc("GET /api/v1/me/preferences", me, s.handlePreferences)
	r.HandleFunc("PUT /api/v1/me/preferences", me, s.handlePreferencesSet)
	r.HandleFunc("PUT /api/v1/me/favourites/order", me, s.handleFavouritesOrder)
	r.HandleFunc("GET /api/v1/me/spaces", me, s.handleMySpaces)
	// Lists: both only hold what the caller may see, which the module decides.
	r.HandleFunc("GET /api/v1/space-directory", me, s.handleSpaceDirectory)
	r.HandleFunc("GET /api/v1/search/quick", me, s.handleQuickSearch)
	r.HandleFunc("GET /api/v1/space-key-check", Permission(identity.PermCreateSpace), s.handleKeyCheck)

	r.HandleFunc("PUT /api/v1/spaces/{id}/favourite", Object("space.view"), s.handleSpaceFavouriteOn)
	r.HandleFunc("DELETE /api/v1/spaces/{id}/favourite", Object("space.view"), s.handleSpaceFavouriteOff)
	r.HandleFunc("GET /api/v1/spaces/{id}/overview", Object("space.view"), s.handleSpaceOverview)
	r.HandleFunc("GET /api/v1/spaces/{id}/shortcuts", Object("space.view"), s.handleShortcuts)
	r.HandleFunc("PUT /api/v1/spaces/{id}/shortcuts", Object("space.look"), s.handleShortcutsSet)

	r.HandleFunc("PATCH /api/v1/pages/{id}/look", Object("page.edit"), s.handlePageLook)
	r.HandleFunc("GET /api/v1/pages/{id}/details", Object("page.view"), s.handlePageDetails)
	r.HandleFunc("GET /api/v1/pages/{id}/summary", Object("page.view"), s.handlePageSummary)
	r.HandleFunc("GET /api/v1/pages/{id}/impact", Object("page.delete"), s.handlePageImpact)
	r.HandleFunc("GET /api/v1/admin/example-space", Permission(identity.PermAdministrator), s.handleExampleSpaceState)
	r.HandleFunc("POST /api/v1/admin/example-space", Permission(identity.PermAdministrator), s.handleExampleSpace)
	r.HandleFunc("DELETE /api/v1/admin/example-space", Permission(identity.PermAdministrator), s.handleExampleSpaceRemove)
	r.HandleFunc("PUT /api/v1/admin/example-space/settings", Permission(identity.PermAdministrator), s.handleExampleSpaceSettings)
	// Personal: only the person who deleted the page can use this, for a short time.
	r.HandleFunc("POST /api/v1/pages/{id}/undo-delete", me, s.handleUndoDelete)
}

func (s *Server) handleExampleSpace(w http.ResponseWriter, r *http.Request) {
	sp, err := s.deps.Example.Create(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"key": sp.Key})
}

func (s *Server) handleExampleSpaceState(w http.ResponseWriter, r *http.Request) {
	st, err := s.deps.Example.State(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleExampleSpaceRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Example.Remove(r.Context(), s.caller(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	s.handleExampleSpaceState(w, r)
}

func (s *Server) handleExampleSpaceSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Automatic *bool `json:"automatic"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil || in.Automatic == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Send JSON with automatic, true or false.")
		return
	}
	if err := s.deps.Example.SetAutomatic(r.Context(), s.caller(r), *in.Automatic); err != nil {
		s.fail(w, r, err)
		return
	}
	s.handleExampleSpaceState(w, r)
}

func (s *Server) handlePreferences(w http.ResponseWriter, r *http.Request) {
	p, err := s.deps.Identity.Preferences(r.Context(), s.caller(r).UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handlePreferencesSet(w http.ResponseWriter, r *http.Request) {
	in := identity.DefaultPreferences()
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	if err := s.deps.Identity.SetPreferences(r.Context(), s.caller(r).UserID, in); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) handleFavouritesOrder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PageIDs []uuid.UUID `json:"page_ids"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	if err := s.deps.Pages.OrderFavourites(r.Context(), s.caller(r), in.PageIDs); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMySpaces(w http.ResponseWriter, r *http.Request) {
	mine, err := s.deps.Spaces.Mine(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mine)
}

func (s *Server) handleSpaceDirectory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	category, err := optionalID(q.Get("category"))
	if err != nil {
		badBody(w)
		return
	}
	list, total, err := s.deps.Spaces.Directory(r.Context(), s.caller(r), spaces.DirectoryQuery{
		Text: q.Get("q"), Kind: q.Get("kind"), Sort: q.Get("sort"), Category: category,
		Limit: queryInt(r, "limit"), Offset: queryInt(r, "offset"),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"spaces": list, "total": total})
}

func (s *Server) handleKeyCheck(w http.ResponseWriter, r *http.Request) {
	free, err := s.deps.Spaces.KeyFree(r.Context(), r.URL.Query().Get("key"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"free": free})
}

func (s *Server) setSpaceFavourite(w http.ResponseWriter, r *http.Request, on bool) {
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error { return s.deps.Spaces.SetFavourite(r.Context(), c, id, on) })
}

func (s *Server) handleSpaceFavouriteOn(w http.ResponseWriter, r *http.Request) {
	s.setSpaceFavourite(w, r, true)
}

func (s *Server) handleSpaceFavouriteOff(w http.ResponseWriter, r *http.Request) {
	s.setSpaceFavourite(w, r, false)
}

func (s *Server) handleSpaceOverview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	o, err := s.deps.Spaces.Overview(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) handleShortcuts(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	list, err := s.deps.Spaces.Shortcuts(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shortcuts": list})
}

func (s *Server) handleShortcutsSet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Shortcuts []spaces.ShortcutInput `json:"shortcuts"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	if err := s.deps.Spaces.SetShortcuts(r.Context(), s.caller(r), id, in.Shortcuts); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePageLook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in pages.Look
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	p, err := s.deps.Pages.SetLook(r.Context(), s.caller(r), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handlePageDetails(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	d, err := s.deps.Pages.PageDetails(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handlePageSummary(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	summary, err := s.deps.Pages.PageSummary(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handlePageImpact(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	impact, err := s.deps.Pages.DeleteImpact(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, impact)
}

func (s *Server) handleUndoDelete(w http.ResponseWriter, r *http.Request) {
	s.spaceAction(w, r, func(c identity.Caller, id uuid.UUID) error {
		return s.deps.Trash.UndoDelete(r.Context(), c, trash.TypePage, id)
	})
}

// quickPerson leaves the e-mail address out: quick search only needs a name.
type quickPerson struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type quickResults struct {
	Pages  []search.Result     `json:"pages"`
	Posts  []search.Result     `json:"posts"`
	Spaces []spaces.Space      `json:"spaces"`
	Files  []attachments.Found `json:"files"`
	People []quickPerson       `json:"people"`
}

// quickPeople finds people for quick search. Without "view profiles" the group stays
// empty: the server does not send it at all, whatever the client asks for.
func (s *Server) quickPeople(ctx context.Context, tx pgx.Tx, c identity.Caller, text string) ([]quickPerson, error) {
	out := []quickPerson{}
	entries, err := s.deps.Identity.PeopleByNameFor(ctx, tx, c.UserID, text, quickGroupSize)
	if err != nil {
		return out, err
	}
	for _, e := range entries {
		out = append(out, quickPerson{ID: e.ID, Name: e.Name})
	}
	return out, nil
}

// quickGroups fills the groups of quick search from the transaction of the box: one connection
// for all of it (spec 122, PF2f). The search of pages runs last, because one that runs out of time
// leaves the transaction unusable.
func (s *Server) quickGroups(ctx context.Context, tx pgx.Tx, c identity.Caller, text string, spaceID uuid.UUID, out *quickResults) error {
	var err error
	if spaceID == uuid.Nil {
		if out.Spaces, err = s.deps.Spaces.Find(ctx, tx, c, text, quickGroupSize); err != nil {
			return err
		}
		if out.People, err = s.quickPeople(ctx, tx, c, text); err != nil {
			return err
		}
	}
	if out.Files, err = s.deps.Attachments.Find(ctx, tx, c, text, spaceID, quickGroupSize); err != nil {
		return err
	}
	found, err := s.deps.Search.Quick(ctx, tx, c.UserID, search.Query{Text: text, SpaceID: spaceID, Limit: 2 * quickGroupSize})
	if err != nil {
		return err
	}
	for _, result := range found.Results {
		if result.Kind == pages.KindPost {
			out.Posts = append(out.Posts, result)
		} else if len(out.Pages) < quickGroupSize {
			out.Pages = append(out.Pages, result)
		}
	}
	return nil
}

func (s *Server) handleQuickSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	spaceID, err := optionalID(q.Get("space_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "A search filter is not valid.")
		return
	}
	text, c := q.Get("q"), s.caller(r)
	out := quickResults{Pages: []search.Result{}, Posts: []search.Result{}, Spaces: []spaces.Space{}, Files: []attachments.Found{}, People: []quickPerson{}}
	if text == "" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	err = s.deps.Search.Within(r.Context(), func(tx pgx.Tx) error {
		return s.quickGroups(r.Context(), tx, c, text, spaceID, &out)
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
