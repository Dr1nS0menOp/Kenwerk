// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/mcp"
	"github.com/kenwerk/kenwerk/internal/pending"
)

// pendingPagePath is the address of the approval page of the web app.
const pendingPagePath = "/pending/"

// secretFieldNames are the fields a request that waits for approval may not carry, at any depth:
// secrets come only from the person, in the browser (spec 096, D47).
var secretFieldNames = []string{"code", "password", "secret", "token"}

// pendingRef is what a credential learns of the pending action its request became.
type pendingRef struct {
	ID     uuid.UUID `json:"id"`
	URL    string    `json:"url"`
	EndsAt time.Time `json:"ends_at"`
}

// askApproval answers a credential that must ask with a pending action, after every check the
// route itself would make of it (D46): the limits, the scope and the space limit, the switch for
// assistants and for administration through them, and the global permission of the rule.
func (s *Server) askApproval(w http.ResponseWriter, r *http.Request, a Access, p *identity.Principal) {
	if !s.tokenMayGoOn(w, r, a, p) || !s.administrationMayBeAsked(w, r, p) || !s.holdsPermission(w, r, a, p) {
		return
	}
	if check := checkBeforeAsking[r.Pattern]; check != nil && !check(s, w, r, p) {
		return
	}
	s.createPending(w, r, p)
}

// createPending turns the request, as it stands, into a pending action and answers with it. The
// checks of the credential have been made: by askApproval for a route that asks, or by the
// router before a handler that asks for some of its requests only (askWhen).
func (s *Server) createPending(w http.ResponseWriter, r *http.Request, p *identity.Principal) {
	body, ok := askedBody(w, r)
	if !ok {
		return
	}
	reason, err := pending.CleanReason(r.Header.Get(mcp.ReasonHeader))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ask, err := s.askOf(r, p, body, reason)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if read := wordsAskedAbout[r.Pattern]; read != nil {
		// The cheap limit first: the words are read from the whole text of a page.
		if err = s.deps.Pending.RoomFor(r.Context(), p.User.ID); err == nil {
			ask.Words, err = read(s, r, p, body)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	action, err := s.deps.Pending.Create(r.Context(), s.caller(r), ask)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeApprovalRequired(w, pendingRef{ID: action.ID, URL: s.pendingURL(action.ID), EndsAt: action.EndsAt})
}

// askOf builds the pending action of a request.
func (s *Server) askOf(r *http.Request, p *identity.Principal, body []byte, reason string) (pending.Ask, error) {
	ask := pending.Ask{UserID: p.User.ID, CredentialID: p.TokenID, Via: p.Via(), ServiceAccount: p.User.Type == identity.TypeService,
		Spaces: p.Spaces, Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Route: r.Pattern, Body: body,
		Reason: reason, NeedsSecondFactor: strings.HasPrefix(r.URL.Path, adminPathPrefix), SecretAnswer: secretRoutes[r.Pattern]}
	if p.Grant != nil {
		ask.CredentialKind, ask.AskerName = pending.CredentialGrant, p.Grant.ClientName
		return ask, nil
	}
	facts, err := s.deps.Identity.TokenFactsOf(r.Context(), p.TokenID)
	if err != nil {
		return pending.Ask{}, err
	}
	if ask.ServiceAccount && facts.Maker == nil {
		// Nobody could approve it as a second pair of eyes, so nobody is asked (D46, D70).
		return pending.Ask{}, errMakerUnknown()
	}
	ask.CredentialKind, ask.AskerName = pending.CredentialToken, facts.Name
	return ask, nil
}

func (s *Server) pendingURL(id uuid.UUID) string {
	return s.deps.Config.PublicOrigin() + pendingPagePath + id.String()
}

// writeApprovalRequired answers 403 approval_required with the pending action (spec 096).
func writeApprovalRequired(w http.ResponseWriter, ref pendingRef) {
	writeJSON(w, http.StatusForbidden, map[string]any{"error": map[string]any{
		"code":           "approval_required",
		"message":        "This waits for the person's approval in Kenwerk. Ask them to open the address, check it and approve it there.",
		"pending_action": ref,
	}})
}

// administrationMayBeAsked refuses an assistant's request for a change of Administration while
// administration through assistants is off (D10, D58). It answers the request when it refuses.
func (s *Server) administrationMayBeAsked(w http.ResponseWriter, r *http.Request, p *identity.Principal) bool {
	if !p.Assistant || !strings.HasPrefix(r.URL.Path, adminPathPrefix) {
		return true
	}
	allowed, err := s.administrationThroughAssistants(r)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if !allowed {
		writeError(w, http.StatusForbidden, "assistants_no_administration",
			"An administrator has not allowed assistants to ask for changes of Administration.")
	}
	return allowed
}

// askedBody reads the body of a request that asks: empty, or one JSON value of at most 64 kB
// without a field named like a secret (D47). It answers the request when it refuses.
func askedBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, pending.MaxBody+1))
	switch {
	case err != nil:
		badBody(w, err)
		return nil, false
	case len(body) > pending.MaxBody:
		writeError(w, http.StatusRequestEntityTooLarge, "approval_body_too_large",
			"A request that waits for approval has a body of at most 64 kB.")
		return nil, false
	case len(bytes.TrimSpace(body)) == 0:
		return []byte{}, true
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var v any
	if media != "application/json" || json.Unmarshal(body, &v) != nil {
		writeError(w, http.StatusUnsupportedMediaType, "approval_body_not_json",
			"Only a request with a JSON body can wait for approval. Do this in the browser.")
		return nil, false
	}
	if hasSecretField(v) {
		writeError(w, http.StatusBadRequest, "approval_secret_field",
			"A request that waits for approval may not carry a code, password, secret or token. The person enters those in the browser.")
		return nil, false
	}
	return body, true
}

// secretName says whether a field's name is one of secretFieldNames, or ends in one after an
// underscore, such as client_secret or smtp_password.
func secretName(key string) bool {
	key = strings.ToLower(key)
	return slices.ContainsFunc(secretFieldNames, func(name string) bool { return key == name || strings.HasSuffix(key, "_"+name) })
}

// hasSecretField says whether a JSON value has a field named like a secret, at any depth.
func hasSecretField(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		for key, value := range t {
			if secretName(key) || hasSecretField(value) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(t, hasSecretField)
	}
	return false
}

// holdsPermission checks the global permission of a route's rule for the person, as the rule
// itself does, and answers the request when the person lacks it. Other rules pass: the module
// behind the route decides when it runs.
func (s *Server) holdsPermission(w http.ResponseWriter, r *http.Request, a Access, p *identity.Principal) bool {
	if a.kind != accessPermission {
		return true
	}
	ok, err := s.deps.Identity.HasGlobalPermission(r.Context(), p.User.ID, a.permission)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if !ok {
		if err := s.deps.Identity.RecordAccessDenied(r.Context(), *p, a.permission, r.Method, r.URL.Path, metaFrom(r)); err != nil {
			s.internalError(w, r, err)
			return false
		}
		writeError(w, http.StatusForbidden, "forbidden", "You do not have permission to do this.")
	}
	return ok
}

// decideRoutes are the routes a person approves or refuses with; a refusal there is audited
// whoever gives it (D65).
var decideRoutes = []string{"POST /api/v1/pending-actions/{id}/approve", "POST /api/v1/pending-actions/{id}/refuse"}

// noteDecideRefusal audits a refusal the router gives at a decide route, such as a token or a
// stale login, with its reason. It reports false when it could not, and then has answered.
func (s *Server) noteDecideRefusal(w http.ResponseWriter, r *http.Request, reason string) bool {
	if !slices.Contains(decideRoutes, r.Pattern) {
		return true
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return true // no action has this id, so there is nothing to note
	}
	if err := s.deps.Pending.RecordApprovalRefused(r.Context(), s.caller(r), id, reason); err != nil {
		s.internalError(w, r, err)
		return false
	}
	return true
}

// refuse answers a refusal of the router with code and message, audited first at a decide route
// with reason (D65).
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, reason, code, message string) {
	if s.noteDecideRefusal(w, r, reason) {
		writeError(w, http.StatusForbidden, code, message)
	}
}
