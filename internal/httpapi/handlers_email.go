// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// emailChangesPerAccount is how many changes of address one account may ask for in the window of
// the login limits: enough to correct a typing error twice (spec 108, D6).
const emailChangesPerAccount = 3

// registerEmailRoutes serves changing one's own address (spec 108). Asking for a change and
// accepting a proposal need a fresh login and, through a token, the person's approval; following
// the link needs the session of the account that asked (D2, D5, D10).
func (s *Server) registerEmailRoutes() {
	r := s.router
	me := Authenticated()
	r.HandleFunc("GET /api/v1/me/email", me, s.handleAddressState)
	r.HandleFunc("POST /api/v1/me/email", Sensitive(SessionOnly(me)), s.handleAddressChange)
	r.HandleFunc("DELETE /api/v1/me/email/pending", me, s.handleAddressChangeCancel)
	r.HandleFunc("POST /api/v1/me/email/confirm", SessionOnly(me), s.handleAddressConfirm)
	r.HandleFunc("POST /api/v1/me/email/proposal/accept", Sensitive(SessionOnly(me)), s.handleAddressProposalAccept)
	r.HandleFunc("DELETE /api/v1/me/email/proposal", me, s.handleAddressProposalDecline)
	r.HandleFunc("POST /api/v1/admin/users/{id}/email-proposal", Sensitive(SessionOnly(Permission(identity.PermAdministrator))), s.handleAddressPropose)
}

func (s *Server) handleAddressState(w http.ResponseWriter, r *http.Request) {
	state, err := s.deps.Identity.AddressState(r.Context(), PrincipalFrom(r.Context()).User.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

type addressBody struct {
	Email string `json:"email"`
}

func (s *Server) handleAddressChange(w http.ResponseWriter, r *http.Request) {
	var in addressBody
	if decodeJSON(w, r, 4<<10, &in) != nil {
		badBody(w)
		return
	}
	c := s.caller(r)
	account, recipient := "email:"+c.UserID.String(), "mail:"+identityKey(strings.TrimSpace(in.Email))
	if !s.allowAddressChange(account, recipient) {
		s.fail(w, r, apperr.TooMany("rate_limited", "Too many changes of address were asked. Try again later."))
		return
	}
	pending, err := s.deps.Identity.RequestEmailChange(r.Context(), c, in.Email)
	if err != nil {
		// A request that was refused sent nothing, so it counts against neither limit.
		s.emailChanges.giveBack(account)
		s.mailsTo.giveBack(recipient)
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"pending": pending})
}

// allowAddressChange counts one request against the limit of the account, then against the
// account mail of the new address (SEC-190), giving the account's attempt back when the second
// refuses. The notice to the old address counts against neither, so nobody can silence it (D6).
func (s *Server) allowAddressChange(account, recipient string) bool {
	if !s.emailChanges.allow(account) {
		return false
	}
	if !s.mailsTo.allow(recipient) {
		s.emailChanges.giveBack(account)
		return false
	}
	return true
}

func (s *Server) handleAddressChangeCancel(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Identity.CancelEmailChange(r.Context(), s.caller(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddressConfirm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if decodeJSON(w, r, 4<<10, &in) != nil {
		badBody(w)
		return
	}
	if !s.limitAccountLinks(w, r) {
		return
	}
	if err := s.deps.Identity.ConfirmEmailChange(r.Context(), s.caller(r), in.Token); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddressProposalAccept(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Identity.AcceptEmailProposal(r.Context(), s.caller(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddressProposalDecline(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Identity.DeclineEmailProposal(r.Context(), s.caller(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddressPropose(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in addressBody
	if decodeJSON(w, r, 4<<10, &in) != nil {
		badBody(w)
		return
	}
	if err := s.deps.Identity.ProposeEmail(r.Context(), s.caller(r), id, in.Email); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
