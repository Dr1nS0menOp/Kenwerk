// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
)

// maxDecisionsBody holds three lists of 500 ids with room to spare.
const maxDecisionsBody = 128 << 10

// Suggest mode (spec 105, wave SG3): the list of a page's proposals and the record of what a
// browser decided in the editor. The module decides who may; like every route of the part they
// answer 404 experimental_off while it is off.
func (s *Server) registerProposalRoutes() {
	r := s.router
	on := func(next http.HandlerFunc) http.HandlerFunc {
		return s.experimental(features.ExperimentalSuggestMode, next)
	}
	edit := Object(permissions.PageEdit)
	r.HandleFunc("GET /api/v1/pages/{id}/proposals", edit, on(s.handleProposals))
	r.HandleFunc("GET /api/v1/pages/{id}/proposals/shared", edit, on(s.handleSharedProposals))
	r.HandleFunc("POST /api/v1/pages/{id}/proposals/decisions", edit, on(s.handleProposalDecisions))
}

func (s *Server) handleProposals(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q := r.URL.Query()
	f := proposals.Filter{State: q.Get("state"), Limit: queryInt(r, "limit"), Offset: queryInt(r, "offset")}
	if raw := q.Get("author_id"); raw != "" {
		author, err := uuid.Parse(raw)
		if err != nil {
			s.fail(w, r, apperr.Invalid("author_id must be the id of a person."))
			return
		}
		f.AuthorID = author
	}
	listing, err := s.deps.Proposals.List(r.Context(), s.caller(r), id, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

// handleSharedProposals gives the text the next editor starts from where people take turns
// (spec 105, section 2.12).
func (s *Server) handleSharedProposals(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	shared, err := s.deps.Pages.SharedProposals(r.Context(), s.caller(r), id, formatLevel(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, shared)
}

// decisionsBody is a report of decisions. The lists stay raw until read, so "all", which the
// server takes only from wave SG6 on, is answered in words.
type decisionsBody struct {
	Accept   json.RawMessage `json:"accept"`
	Reject   json.RawMessage `json:"reject"`
	Withdraw json.RawMessage `json:"withdraw"`
	// Applied is set by a browser that applied the decisions in its editor; nil when not sent.
	Applied *bool `json:"applied"`
}

// appliedFromABrowserOnly refuses a report of applied decisions from anything but a signed-in
// browser's own request: a credential, or a run of a pending action that a person approved,
// could otherwise have a decision recorded that nobody applied (spec 105, section 5.2).
func appliedFromABrowserOnly() error {
	return &apperr.Error{Kind: apperr.KindInvalid, Code: "applied_from_a_browser_only",
		Message: "Only a signed-in browser reports decisions it applied in the editor. Leave out applied."}
}

// idList reads one list of a report: absent or null is empty, and "all" is refused.
func idList(raw json.RawMessage) ([]uuid.UUID, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var ids []uuid.UUID
	if err := json.Unmarshal(trimmed, &ids); err != nil {
		return nil, apperr.Invalid(`Name the proposals as a list of their ids; "all" is not taken here.`)
	}
	return ids, nil
}

// decisions reads the lists of a report and who applies them. Only a signed-in browser's own
// request may say it applied them.
func (in decisionsBody) decisions(p *identity.Principal) (proposals.Decisions, proposals.Applier, error) {
	var d proposals.Decisions
	if in.Applied != nil && (p.ViaToken || p.Approved != nil) {
		return d, "", appliedFromABrowserOnly()
	}
	by := proposals.AppliedByServer
	if in.Applied != nil && *in.Applied {
		by = proposals.AppliedInEditor
	}
	var err error
	if d.Accept, err = idList(in.Accept); err != nil {
		return d, "", err
	}
	if d.Reject, err = idList(in.Reject); err != nil {
		return d, "", err
	}
	d.Withdraw, err = idList(in.Withdraw)
	return d, by, err
}

func (s *Server) handleProposalDecisions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in decisionsBody
	if err := decodeJSON(w, r, maxDecisionsBody, &in); err != nil {
		badOrLargeBody(w, err)
		return
	}
	d, by, err := in.decisions(PrincipalFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if by == proposals.AppliedInEditor && !s.deps.Collab.Installed() {
		by = proposals.AppliedInDraft
	}
	counts, err := s.deps.Proposals.Decide(r.Context(), s.caller(r), id, d, by)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, counts)
}

// sharingBody is what the editor sends along with a publish where people take turns on the shared
// proposals of a page (spec 105, section 2.12).
type sharingBody struct {
	// ProposalGeneration is that of the shared text the editor started from.
	ProposalGeneration *int `json:"proposal_generation"`
	// OverGeneration is the generation the person was shown when they chose to publish anyway.
	OverGeneration *int `json:"over_generation"`
	// OnlyProposals says the person was told that the published page does not change.
	OnlyProposals     bool                 `json:"only_proposals"`
	ProposalDecisions *proposals.Decisions `json:"proposal_decisions"`
}

// share reads what a publish shares; nil for one that says nothing of proposals. Only a signed-in
// browser's own request shares or decides: a credential, or a run of a pending action, would do so
// in a person's name on a text that person never saw (section 5.2).
func (in sharingBody) share(p *identity.Principal) (*pages.ShareInput, error) {
	if in == (sharingBody{}) {
		return nil, nil
	}
	if p.ViaToken || p.Approved != nil {
		return nil, &apperr.Error{Kind: apperr.KindInvalid, Code: "proposals_from_a_browser_only",
			Message: "Only a signed-in browser shares proposals or decides them. Leave out the fields about proposals."}
	}
	if in.ProposalGeneration == nil {
		return nil, apperr.Invalid("Name the proposal_generation this text started from.")
	}
	out := &pages.ShareInput{Generation: *in.ProposalGeneration, Over: in.OverGeneration, Only: in.OnlyProposals}
	if in.ProposalDecisions != nil {
		out.Decisions = *in.ProposalDecisions
	}
	return out, out.Decisions.Check()
}
