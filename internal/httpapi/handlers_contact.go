// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/contact"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The flood limit of messages to the administrators (spec 107, D7): three an hour is room to add
// what was forgotten, and thirty an hour for the whole instance keeps a flood from many accounts
// out of the administrators' mail. Like every limiter here, each node counts on its own.
const (
	contactPerPerson   = 3
	contactPerInstance = 30
	contactWindow      = time.Hour
	// contactInstanceKey is the one key every message counts under for the instance.
	contactInstanceKey = "contact:instance"
)

// The contact page (spec 107). No route is public: a signed-out person signs in first (D9).
func (s *Server) registerContactRoutes() {
	r := s.router
	people := Permission(identity.PermUseProduct)
	// Members and guests read the administrators' message, and send it through a token too (D11).
	r.HandleFunc("GET /api/v1/contact", people, s.handleContact)
	r.HandleFunc("POST /api/v1/contact", people, s.handleContactSend)
	admin := Permission(identity.PermAdministrator)
	// A token of an administrator may read the administration, never change it (spec 085).
	r.HandleFunc("GET /api/v1/admin/contact", admin, s.handleContactAdmin)
	// The message tells everyone who is stuck where to turn, so the login must be fresh, as for
	// the header and footer (D20).
	r.HandleFunc("PUT /api/v1/admin/contact", Sensitive(admin), s.handleContactSet)
}

func (s *Server) handleContact(w http.ResponseWriter, r *http.Request) {
	view, err := s.deps.Contact.ForPeople(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleContactAdmin(w http.ResponseWriter, r *http.Request) {
	view, err := s.deps.Contact.ForAdministration(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleContactSet(w http.ResponseWriter, r *http.Request) {
	var in contact.Input
	if !body(w, r, &in) {
		return
	}
	view, err := s.deps.Contact.Set(r.Context(), s.caller(r), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleContactSend(w http.ResponseWriter, r *http.Request) {
	var in contact.SendInput
	if !body(w, r, &in) {
		return
	}
	c := s.caller(r)
	if !s.allowContact(c.UserID.String()) {
		s.fail(w, r, apperr.TooMany("rate_limited", "Too many messages were sent. Try again in an hour."))
		return
	}
	sent, err := s.deps.Contact.Send(r.Context(), c, in)
	if err != nil {
		// A message that did not go is no flood: the person may correct it and send again.
		s.contactByPerson.giveBack(c.UserID.String())
		s.contactAll.giveBack(contactInstanceKey)
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sent)
}

// allowContact counts one message against the flood limit: the person first, so one person who
// floods is stopped before the instance's count moves, then the instance, which gives the person's
// attempt back when it refuses (D7).
func (s *Server) allowContact(person string) bool {
	if !s.contactByPerson.allow(person) {
		return false
	}
	if !s.contactAll.allow(contactInstanceKey) {
		s.contactByPerson.giveBack(person)
		return false
	}
	return true
}
