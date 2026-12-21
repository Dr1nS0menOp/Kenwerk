// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"strconv"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// registerTokenRoutes is Administration, Tokens (spec 102): the list of every token is a read of
// Administration, so a token with admin:read reaches it (ADR-052); revoking someone's token is a
// change, session-only by the router's rule, with a fresh login and a second factor.
func (s *Server) registerTokenRoutes() {
	admin := Permission(identity.PermAdministrator)
	s.router.HandleFunc("GET /api/v1/admin/tokens", admin, s.handleAllTokens)
	s.router.HandleFunc("POST /api/v1/admin/tokens/{id}/revoke", Sensitive(admin), s.handleTokenRevokeOf)
}

// tokenFilterOf reads the parameters of the list of every token. A value that is not one the
// list knows is refused, never ignored.
func tokenFilterOf(r *http.Request) (identity.TokenFilter, error) {
	q := r.URL.Query()
	owner, err := optionalID(q.Get("owner_id"))
	if err != nil {
		return identity.TokenFilter{}, err
	}
	order, err := parseListSort(q.Get("sort"), identity.TokenSorts...)
	if err != nil {
		return identity.TokenFilter{}, err
	}
	unused, err := parseCount(q.Get("unused_days"), "unused_days")
	if err != nil {
		return identity.TokenFilter{}, err
	}
	f := identity.TokenFilter{Text: q.Get("q"), State: q.Get("state"), Reach: q.Get("reach"), Style: q.Get("style"), OwnerID: owner,
		OwnerType: q.Get("owner_type"), UnusedDays: unused, Sort: order.Column, Reverse: order.Reverse,
		Limit: queryInt(r, "limit"), Offset: queryInt(r, "offset")}
	if raw := q.Get("assistant"); raw != "" {
		assistant, err := strconv.ParseBool(raw)
		if err != nil {
			return f, err
		}
		f.Assistant = &assistant
	}
	return f, nil
}

func (s *Server) handleAllTokens(w http.ResponseWriter, r *http.Request) {
	f, err := tokenFilterOf(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "A parameter of the list of tokens has a value it does not know.")
		return
	}
	list, total, err := s.deps.Identity.AllTokens(r.Context(), s.caller(r), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": list, "total": total})
}

// handleTokenRevokeOf ends someone's token. The reason is checked before the second factor, so a
// typing error costs no code.
func (s *Server) handleTokenRevokeOf(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
		Code   string `json:"code"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	if err := identity.CheckRevokeReason(in.Reason); err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.confirmSecondFactor(w, r, in.Code) {
		return
	}
	if err := s.deps.Identity.RevokeTokenOf(r.Context(), s.caller(r), id, in.Reason); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
