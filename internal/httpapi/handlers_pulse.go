// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// pulsePath is the one small answer an open tab asks for every half minute (spec 124, BW2).
const pulsePath = "/api/v1/me/pulse"

func (s *Server) registerPulseRoute() {
	// Authenticated is enough: it holds the person's own bell and two revisions of what every
	// reader sees. The part about the header and footer is left out for whoever may not read them.
	s.router.HandleFunc("GET "+pulsePath, Authenticated(), s.handlePulse)
}

// pulse replaces the three timers of an open tab: the bell, the appearance and the header and
// footer. A revision is not the content: a tab compares it with the revision of what it holds, and
// asks for the content only when they differ.
type pulse struct {
	// Unread is what the bell shows.
	Unread int `json:"unread"`
	// Appearance is the revision of the public appearance, which holds maintenance mode, the
	// banner and the id of the frontend, so a new release shows up as a change of it.
	Appearance string `json:"appearance"`
	// HeaderFooter is the version of the header and footer, empty while the part is off and for
	// someone who may not read it.
	HeaderFooter string `json:"header_footer"`
}

// isQuietRoute says whether a request is for a route that never counts as a person's activity,
// whether or not it says it is a background one: a pulse that kept a session alive would keep
// every open tab logged in for ever (spec 013, D8).
func isQuietRoute(r *http.Request) bool {
	return r.Method == http.MethodGet && r.URL.Path == pulsePath
}

func (s *Server) handlePulse(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller := s.caller(r)
	unread, err := s.deps.Notify.Count(ctx, caller)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, appearance, err := s.appearanceDocument(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	band, err := s.headerFooterRevisionFor(r, caller)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pulse{Unread: unread, Appearance: appearance, HeaderFooter: band})
}

// headerFooterRevisionFor is the version of the header and footer for someone who may read them,
// as GET /header-footer holds it (PermUseProduct, and its scope installation:read for a token), and empty for anyone
// else. The version comes first because it needs no statement and is empty while the part is off:
// the permission, which costs one, is only asked for when there is something to name.
func (s *Server) headerFooterRevisionFor(r *http.Request, caller identity.Caller) (string, error) {
	// A token with account:read alone gets the pulse but may not read the band, so it learns nothing of it.
	if p := PrincipalFrom(r.Context()); p != nil && p.ViaToken && !p.Holds(routeScopes["GET /api/v1/header-footer"]) {
		return "", nil
	}
	revision, err := s.deps.HeaderFooter.Revision(r.Context())
	if err != nil || revision == "" {
		return "", err
	}
	may, err := s.deps.Identity.HasGlobalPermission(r.Context(), caller.UserID, identity.PermUseProduct)
	if err != nil || !may {
		return "", err
	}
	return revision, nil
}
