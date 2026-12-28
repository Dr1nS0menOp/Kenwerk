// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/pending"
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
	r.HandleFunc("GET /api/v1/pages/{id}/proposals/text", edit, on(s.handleWorkingText))
	r.HandleFunc("POST /api/v1/pages/{id}/proposals/decisions", edit, on(s.handleProposalDecisions))
	r.HandleFunc("DELETE /api/v1/pages/{id}/proposals/{proposal}", edit, on(s.handleWithdrawProposal))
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

// handleWorkingText gives the text a decision on its proposals changes, as it was last stored.
func (s *Server) handleWorkingText(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	text, err := s.deps.Pages.WorkingText(r.Context(), s.caller(r), id, r.URL.Query().Get("as"), formatLevel(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, text)
}

// handleWithdrawProposal withdraws one proposal of the caller. A person made every proposal there is by
// hand, which no assistant takes back for them (spec 105, D50 and D112).
func (s *Server) handleWithdrawProposal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	proposal, ok := pathID(w, r, "proposal")
	if !ok {
		return
	}
	if PrincipalFrom(r.Context()).Assistant {
		writeError(w, http.StatusForbidden, "not_an_assistants_proposal", "This proposal was made in the editor. Only its author can withdraw it there.")
		return
	}
	if err := s.deps.Proposals.RequireOwn(r.Context(), s.caller(r), id, proposal); err != nil {
		s.fail(w, r, err)
		return
	}
	s.decideByServer(w, r, id, proposals.Request{Decisions: proposals.Decisions{Withdraw: []uuid.UUID{proposal}}})
}

// decisionsBody is a request to decide, or a report of decisions. The lists stay raw until read,
// because one of them can say "all" in place of ids.
type decisionsBody struct {
	Accept   json.RawMessage `json:"accept"`
	Reject   json.RawMessage `json:"reject"`
	Withdraw json.RawMessage `json:"withdraw"`
	// AuthorID narrows "all" to the proposals of one person.
	AuthorID uuid.UUID `json:"author_id"`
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

// nameTheProposals refuses "all" in a request that a person approves: they would approve words that
// come only after they looked (spec 105, section 5.3).
func nameTheProposals() error {
	return &apperr.Error{Kind: apperr.KindInvalid, Code: "name_the_proposals",
		Message: `Name the proposals by their ids. The person who approves this must see which they are, so "all" is not taken.`}
}

// isAll says whether a list says "all" in place of ids.
func isAll(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte(`"all"`)) }

// idList reads one list of ids: absent or null is empty.
func idList(raw json.RawMessage) ([]uuid.UUID, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var ids []uuid.UUID
	if err := json.Unmarshal(trimmed, &ids); err != nil {
		return nil, apperr.Invalid(`Name the proposals as a list of their ids, or say "all" in one list.`)
	}
	return ids, nil
}

// appliedBy says who applies the decisions. Only a signed-in browser's own request may say that it did.
func (in decisionsBody) appliedBy(p *identity.Principal) (proposals.Applier, error) {
	if in.Applied != nil && (p.ViaToken || p.Approved != nil) {
		return "", appliedFromABrowserOnly()
	}
	if in.Applied != nil && *in.Applied {
		return proposals.AppliedInEditor, nil
	}
	return proposals.AppliedByServer, nil
}

// decisions reads the lists of a request and who applies them. A browser that applied them knows
// which they were, so it names them.
func (in decisionsBody) decisions(p *identity.Principal) (proposals.Request, proposals.Applier, error) {
	req := proposals.Request{AuthorID: in.AuthorID}
	by, err := in.appliedBy(p)
	if err != nil {
		return req, "", err
	}
	for _, list := range []struct {
		raw  json.RawMessage
		name proposals.List
		ids  *[]uuid.UUID
	}{{in.Accept, proposals.ListAccept, &req.Accept}, {in.Reject, proposals.ListReject, &req.Reject}, {in.Withdraw, proposals.ListWithdraw, &req.Withdraw}} {
		switch {
		case !isAll(list.raw):
			*list.ids, err = idList(list.raw)
		case p.Assistant || p.Approved != nil:
			err = nameTheProposals()
		case by == proposals.AppliedInEditor:
			err = apperr.Invalid(`Name the proposals you decided by their ids; "all" is for decisions the server applies.`)
		case req.All != "":
			err = apperr.Invalid(`Only one list can say "all".`)
		default:
			req.All = list.name
		}
		if err != nil {
			return req, "", err
		}
	}
	return req, by, nil
}

// decisionsMayBeAsked refuses, before a person is asked to approve them, decisions that could never
// run: while the part is off, reported as applied, naming "all", or in lists no request may have.
func (s *Server) decisionsMayBeAsked(w http.ResponseWriter, r *http.Request, p *identity.Principal) bool {
	if err := s.deps.Features.RequireExperimental(r.Context(), s.deps.Pool, features.ExperimentalSuggestMode); err != nil {
		s.fail(w, r, err)
		return false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, pending.MaxBody+1))
	if err != nil {
		answerUnreadableBody(w, err)
		return false
	}
	// The pending action reads the body again.
	r.Body = io.NopCloser(bytes.NewReader(body))
	if len(body) > pending.MaxBody {
		return true // the pending action refuses it for its size
	}
	probe := *r
	probe.Body = io.NopCloser(bytes.NewReader(body))
	var in decisionsBody
	if err := decodeJSON(w, &probe, maxDecisionsBody, &in); err != nil {
		badOrLargeBody(w, err)
		return false
	}
	req, _, err := in.decisions(p)
	if err == nil {
		err = req.Check()
	}
	if err != nil {
		s.fail(w, r, err)
		return false
	}
	return true
}

// wordsToDecide is the fingerprint of the words of the proposals a request names, as whoever is asked
// to approve it can see them. The request was checked by decisionsMayBeAsked.
func (s *Server) wordsToDecide(r *http.Request, p *identity.Principal, body []byte) ([]byte, error) {
	var in decisionsBody
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	req, _, err := in.decisions(p)
	if err == nil {
		err = req.Check()
	}
	if err != nil {
		return nil, err
	}
	id, _ := uuid.Parse(r.PathValue("id")) // anything else is the id of no page, which reads as one
	return s.deps.Pages.WordsOfProposals(r.Context(), s.caller(r), id, req.IDs())
}

// wordsSeen is the fingerprint an approved request kept, never nil: one that kept none was approved for
// words nobody knows, and fits no text.
func wordsSeen(ctx context.Context) []byte {
	if seen, ok := ctx.Value(ctxWordsSeen).([]byte); ok && seen != nil {
		return seen
	}
	return []byte{}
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
	p := PrincipalFrom(r.Context())
	req, by, err := in.decisions(p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if p.Approved != nil {
		req.Seen = wordsSeen(r.Context())
	}
	if by == proposals.AppliedByServer {
		s.decideByServer(w, r, id, req)
		return
	}
	if !s.deps.Collab.Installed() {
		by = proposals.AppliedInDraft
	}
	counts, err := s.deps.Proposals.Decide(r.Context(), s.caller(r), id, req.Decisions, by)
	s.answerDecided(w, r, counts, err)
}

// decideByServer has the server apply the decisions of a request. That is heavy work, and counted here
// because the address does not tell it from the reports of an editor, which come one for every click.
// While it waits for the editing service it holds a place for saving, and the store it waits for needs
// one too: so only a part of the places can wait like that at once (spec 105, D117).
func (s *Server) decideByServer(w http.ResponseWriter, r *http.Request, id uuid.UUID, req proposals.Request) {
	p := PrincipalFrom(r.Context())
	if !s.personLimits.heavy.allow(p.User.ID.String()) {
		s.refuseOverLimit(w, r, p, limitHeavy)
		return
	}
	if !s.deps.Collab.Installed() {
		counts, err := s.deps.Pages.DecideProposals(r.Context(), s.caller(r), id, req)
		s.answerDecided(w, r, counts, err)
		return
	}
	serveBehind([]*gate{s.admission.deciding}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		counts, err := s.deps.Collab.DecideProposals(r.Context(), s.caller(r), id, req)
		s.answerDecided(w, r, counts, err)
	}), w, r)
}

func (s *Server) answerDecided(w http.ResponseWriter, r *http.Request, counts proposals.Counts, err error) {
	if e, ok := apperr.As(err); ok && e.Kind == apperr.KindUnreachable {
		s.deps.Log.Warn("the editing service could not decide on proposals", "error", logText(err.Error()), "request_id", RequestIDFrom(r.Context()))
	}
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
