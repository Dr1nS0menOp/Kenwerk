// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pending"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// secretShownInBrowser is all a credential keeps of the answer of a route that makes a secret.
var secretShownInBrowser = []byte(`{"secret_shown_in_browser":true}`)

// runApproved runs a claimed action through the router, as the approving session, inside the
// space limit of the credential that asked, and keeps its answer for that credential (D50,
// D52). The whole answer goes back to the approving browser; a secret never reaches the table.
func (s *Server) runApproved(outer *http.Request, approver *identity.Principal, a pending.Action, confirmed bool) (approvedJSON, error) {
	principal, err := s.principalOfRun(outer.Context(), approver, a)
	if err != nil {
		// Left running, the action is marked cut off by the cleanup and never runs (D51).
		return approvedJSON{}, err
	}
	status, contentType, body, tooLarge := s.runInner(outer, principal, a, confirmed)
	kept, hidden := keptAnswer(a, status, contentType, body, tooLarge)
	if err := s.deps.Pending.Finish(outer.Context(), a.ID, pending.Answer{Status: status, Body: kept}); err != nil {
		return approvedJSON{}, err
	}
	out := approvedJSON{ID: a.ID, Route: a.Route, ResultStatus: status, SecretAnswer: hidden}
	if media, _, _ := mime.ParseMediaType(contentType); media == "application/json" && !tooLarge && len(body) > 0 {
		out.Result = json.RawMessage(body)
	}
	return out, nil
}

// principalOfRun is who an approved request runs as: the approving session, its fresh login
// and its person's rights, carrying the asking credential's via with the session, the action and
// the approver, so every event it writes names them (AC-10). A service account's request runs as
// the account inside that session, so it never reaches more than the account itself may: the
// approver's own right to the route was checked at approval (D71).
func (s *Server) principalOfRun(ctx context.Context, approver *identity.Principal, a pending.Action) (*identity.Principal, error) {
	principal := *approver
	via := *a.Via
	via.ApprovedInSession, via.PendingActionID, via.ApprovedBy = approver.SessionID.String(), a.ID.String(), approver.User.ID.String()
	principal.Approved = &via
	if a.ServiceAccount {
		account, err := s.deps.Identity.ActiveUser(ctx, a.UserID)
		if err != nil {
			return nil, err
		}
		principal.User = account
	}
	return &principal, nil
}

// runInner is the approved request as the router serves it, as principal.
func (s *Server) runInner(outer *http.Request, principal *identity.Principal, a pending.Action, confirmed bool) (int, string, []byte, bool) {
	ctx := context.WithValue(outer.Context(), ctxPrincipal, principal)
	ctx = permissions.WithCredentialSpaces(ctx, principal.User.ID, a.Spaces)
	ctx = context.WithValue(ctx, ctxWordsSeen, a.Words)
	if confirmed {
		ctx = withSecondFactorConfirmed(ctx)
	}
	target := a.Path
	if a.Query != "" {
		target += "?" + a.Query
	}
	r, err := http.NewRequestWithContext(ctx, a.Method, target, bytes.NewReader(a.Body))
	if err != nil {
		// The path and method were a request the router served once; one that no longer parses
		// is answered as a failure of the run, never run again.
		s.deps.Log.Error("build an approved request", "error", err, "pending_action_id", a.ID)
		return http.StatusInternalServerError, "", nil, false
	}
	r.RemoteAddr, r.Host = outer.RemoteAddr, outer.Host
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", outer.Header.Get("User-Agent"))
	if len(a.Body) > 0 {
		r.Header.Set("Content-Type", "application/json")
	}
	answer := &answerRecorder{header: http.Header{}}
	s.inner.ServeHTTP(answer, r)
	if answer.status == 0 {
		answer.status = http.StatusOK
	}
	return answer.status, answer.header.Get("Content-Type"), answer.body.Bytes(), answer.tooLarge
}

// answerSecretNames are the fields of an answer that hold a secret or a link that works as one.
var answerSecretNames = []string{"secret", "password", "token", "link"}

// kenwerkSecret is a secret Kenwerk makes: it starts with kenwerk_ so scanners find it.
var kenwerkSecret = regexp.MustCompile(`kenwerk_[A-Za-z0-9_-]{20,}`)

// answerHoldsSecret says whether a successful JSON answer holds a string field named like a
// secret or a link, or a value shaped like a Kenwerk secret: the second guard beside
// secretRoutes, so a route that answers with one later is not kept for the credential either.
func answerHoldsSecret(body []byte) bool {
	if kenwerkSecret.Match(body) {
		return true
	}
	var v any
	return json.Unmarshal(body, &v) == nil && holdsSecretString(v)
}

func holdsSecretString(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		for key, value := range t {
			if text, ok := value.(string); ok && text != "" && slices.ContainsFunc(answerSecretNames, func(name string) bool {
				key := strings.ToLower(key)
				return key == name || strings.HasSuffix(key, "_"+name)
			}) {
				return true
			}
			if holdsSecretString(value) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(t, holdsSecretString)
	}
	return false
}

// keptAnswer is what the credential that asked may read of an answer, and whether a secret was
// held back: nothing of a secret, the answer itself when it is JSON or text of at most 64 kB, and
// otherwise its type and size (D52, D68).
func keptAnswer(a pending.Action, status int, contentType string, body []byte, tooLarge bool) ([]byte, bool) {
	if a.SecretAnswer || (status >= 200 && status < 300 && answerHoldsSecret(body)) {
		return secretShownInBrowser, true
	}
	return readableAnswer(contentType, body, tooLarge), false
}

// readableAnswer is an answer as a credential reads it: JSON or text of at most 64 kB as itself,
// anything else as its type and size.
func readableAnswer(contentType string, body []byte, tooLarge bool) []byte {
	media, _, _ := mime.ParseMediaType(contentType)
	fits := !tooLarge && len(body) <= pending.MaxBody
	switch {
	case fits && (media == "application/json" || len(body) == 0):
		return body
	case fits && media == "text/plain" && utf8.Valid(body):
		if text, err := json.Marshal(map[string]string{"text": string(body)}); err == nil && len(text) <= pending.MaxBody {
			return text
		}
	}
	summary, _ := json.Marshal(map[string]any{"type": media, "bytes": len(body), "too_large": tooLarge,
		"note": "This answer is not kept for the assistant. The person can get it in the browser."}) // a map of plain values always marshals
	return summary
}

// pendingResultJSON is what the asking credential reads of its request.
type pendingResultJSON struct {
	ID           string          `json:"id"`
	Status       string          `json:"status"`
	URL          string          `json:"url"`
	EndsAt       time.Time       `json:"ends_at"`
	ResultStatus *int            `json:"result_status,omitempty"`
	Result       json.RawMessage `json:"result,omitempty"`
}

// handlePendingResult answers the credential that asked with the state of its request and, once
// it ran, the answer kept for it. To anyone else the action does not exist (D57).
func (s *Server) handlePendingResult(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p := PrincipalFrom(r.Context())
	if !p.ViaToken {
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	a, err := s.deps.Pending.Result(r.Context(), id, p.TokenID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := pendingResultJSON{ID: a.ID.String(), Status: pendingOf(a, time.Now()).Status, URL: s.pendingURL(a.ID), EndsAt: a.EndsAt,
		ResultStatus: a.ResultStatus}
	if len(a.ResultBody) > 0 {
		out.Result = a.ResultBody
	}
	writeJSON(w, http.StatusOK, out)
}
