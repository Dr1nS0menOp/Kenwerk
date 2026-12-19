// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pending"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// The routes of pending actions (spec 096, wave MC5): what the approval page reads and sends,
// and the result the asking credential reads.
func (s *Server) registerPendingRoutes() {
	r := s.router
	signedIn := SessionOnly(Authenticated())
	r.HandleFunc("GET /api/v1/pending-actions", signedIn, s.handlePendingList)
	r.HandleFunc("GET /api/v1/pending-actions/{id}", signedIn, s.handlePendingGet)
	// A login at most ten minutes old: the approval is the proof the browser itself would need.
	r.HandleFunc("POST /api/v1/pending-actions/{id}/approve", Sensitive(Authenticated()), s.handlePendingApprove)
	r.HandleFunc("POST /api/v1/pending-actions/{id}/refuse", signedIn, s.handlePendingRefuse)
	// Every credential: the outcome of its own request, and nothing for anyone else (D57).
	r.HandleFunc("GET /api/v1/pending-actions/{id}/result", Authenticated(), s.handlePendingResult)
}

// approvalKey marks the context of a run whose second factor the approval confirmed.
type approvalKey struct{}

// withSecondFactorConfirmed is the context of an approved run whose person confirmed a second
// factor on the approval page. Only the approval sets it (D49).
func withSecondFactorConfirmed(ctx context.Context) context.Context {
	return context.WithValue(ctx, approvalKey{}, true)
}

// secondFactorConfirmedByApproval says whether the person confirmed a second factor for this
// request on the approval page, so a guarded route asks for no second code.
func secondFactorConfirmedByApproval(ctx context.Context) bool {
	confirmed, _ := ctx.Value(approvalKey{}).(bool)
	return confirmed
}

// pendingJSON is a pending action as the approval page and the list show it.
type pendingJSON struct {
	ID                uuid.UUID       `json:"id"`
	Status            string          `json:"status"`
	Method            string          `json:"method"`
	Path              string          `json:"path"`
	Query             string          `json:"query"`
	Route             string          `json:"route"`
	Body              json.RawMessage `json:"body"`
	Reason            string          `json:"reason"`
	AskerName         string          `json:"asker_name"`
	AskerKind         string          `json:"asker_kind"`
	Assistant         bool            `json:"assistant"`
	ServiceAccount    bool            `json:"service_account"`
	NeedsSecondFactor bool            `json:"needs_second_factor"`
	SecretAnswer      bool            `json:"secret_answer"`
	CreatedAt         time.Time       `json:"created_at"`
	EndsAt            time.Time       `json:"ends_at"`
}

func pendingOf(a pending.Action, now time.Time) pendingJSON {
	status := a.Status
	if status == pending.StatusPending && !a.Open(now) {
		status = pending.StatusExpired
	}
	out := pendingJSON{ID: a.ID, Status: status, Method: a.Method, Path: a.Path, Query: a.Query, Route: a.Route,
		Reason: a.Reason, AskerName: a.AskerName, AskerKind: a.CredentialKind, Assistant: a.Via != nil && a.Via.Assistant,
		ServiceAccount: a.ServiceAccount, NeedsSecondFactor: a.NeedsSecondFactor, SecretAnswer: a.SecretAnswer,
		CreatedAt: a.CreatedAt, EndsAt: a.EndsAt}
	if len(a.Body) > 0 {
		out.Body = a.Body
	}
	return out
}

// mayDecide says whether the signed-in person may approve or refuse an action: the person whose
// credential asked, or for a service account an administrator other than the maker of its
// token, unless no other administrator exists (D60).
func (s *Server) mayDecide(ctx context.Context, p *identity.Principal, a pending.Action) (bool, error) {
	if !a.ServiceAccount {
		return a.UserID == p.User.ID, nil
	}
	admin, err := s.deps.Identity.HasGlobalPermission(ctx, p.User.ID, identity.PermAdministrator)
	if err != nil || !admin || a.CredentialKind != pending.CredentialToken {
		return admin && err == nil, err
	}
	facts, err := s.deps.Identity.TokenFactsOf(ctx, a.CredentialID)
	if err != nil || facts.Maker == nil || *facts.Maker != p.User.ID {
		return err == nil, err
	}
	other, err := s.deps.Identity.OtherAdministratorExists(ctx, p.User.ID)
	return !other, err
}

// decidable reads an action and checks that this person may decide it; anyone else is told it
// does not exist, and the attempt is audited (the phishing guard of the MCP specification).
func (s *Server) decidable(w http.ResponseWriter, r *http.Request, id uuid.UUID) (pending.Action, bool) {
	p := PrincipalFrom(r.Context())
	a, err := s.deps.Pending.Get(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return pending.Action{}, false
	}
	ok, err := s.mayDecide(r.Context(), p, a)
	if err != nil {
		s.internalError(w, r, err)
		return pending.Action{}, false
	}
	if !ok {
		if err := s.deps.Pending.RecordWrongPerson(r.Context(), s.caller(r), id); err != nil {
			s.internalError(w, r, err)
			return pending.Action{}, false
		}
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
		return pending.Action{}, false
	}
	return a, true
}

// handlePendingList lists what waits for the signed-in person.
func (s *Server) handlePendingList(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	admin, err := s.deps.Identity.HasGlobalPermission(r.Context(), p.User.ID, identity.PermAdministrator)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	open, err := s.deps.Pending.OpenFor(r.Context(), p.User.ID, admin)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out, err := s.decidableOnly(r.Context(), p, open)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pending_actions": out})
}

// decidableOnly keeps the actions this person may decide, as the page shows them.
func (s *Server) decidableOnly(ctx context.Context, p *identity.Principal, actions []pending.Action) ([]pendingJSON, error) {
	now := time.Now()
	out := []pendingJSON{}
	for _, a := range actions {
		ok, err := s.mayDecide(ctx, p, a)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, pendingOf(a, now))
		}
	}
	return out, nil
}

// handlePendingGet is the approval page's read: the action, the other open actions of the same
// credential this person may approve with it, and whether the person has a second factor.
func (s *Server) handlePendingGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	a, ok := s.decidable(w, r, id)
	if !ok {
		return
	}
	p := PrincipalFrom(r.Context())
	siblings, err := s.deps.Pending.OpenOfCredential(r.Context(), a.CredentialID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	siblings = slices.DeleteFunc(siblings, func(o pending.Action) bool { return o.ID == a.ID })
	others, err := s.decidableOnly(r.Context(), p, siblings)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	hasFactor, err := s.deps.Identity.HasSecondFactor(r.Context(), p.User.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pending_action": pendingOf(a, time.Now()), "others": others,
		"has_second_factor": hasFactor})
}

// decision is the body of approving or refusing: the actions besides the one in the path, and
// for approving the second factor's code.
type decision struct {
	Also []uuid.UUID `json:"also"`
	Code string      `json:"code"`
}

// decidedActions reads the body of a decision and every action it names, each one this person
// may decide. It answers the request when it refuses.
func (s *Server) decidedActions(w http.ResponseWriter, r *http.Request) ([]pending.Action, decision, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return nil, decision{}, false
	}
	var in decision
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return nil, decision{}, false
	}
	ids := []uuid.UUID{id}
	for _, other := range in.Also {
		if !slices.Contains(ids, other) {
			ids = append(ids, other)
		}
	}
	if len(ids) > pending.MaxBatch {
		s.fail(w, r, apperr.Invalid("Decide at most 20 requests at once."))
		return nil, decision{}, false
	}
	actions := make([]pending.Action, 0, len(ids))
	for _, one := range ids {
		a, ok := s.decidable(w, r, one)
		if !ok {
			return nil, decision{}, false
		}
		actions = append(actions, a)
	}
	return actions, in, true
}

// refuseDecision audits why a decision was refused and answers it.
func (s *Server) refuseDecision(w http.ResponseWriter, r *http.Request, id uuid.UUID, err error) {
	reason := "error"
	if e, ok := apperr.As(err); ok {
		reason = e.Code
	}
	if rerr := s.deps.Pending.RecordApprovalRefused(r.Context(), s.caller(r), id, reason); rerr != nil {
		s.internalError(w, r, rerr)
		return
	}
	s.fail(w, r, err)
}

// handlePendingRefuse ends the named actions without running them.
func (s *Server) handlePendingRefuse(w http.ResponseWriter, r *http.Request) {
	actions, _, ok := s.decidedActions(w, r)
	if !ok {
		return
	}
	p := PrincipalFrom(r.Context())
	if err := s.deps.Pending.Refuse(r.Context(), s.caller(r), pending.Decision{IDs: idsOf(actions), SessionID: p.SessionID}); err != nil {
		s.refuseDecision(w, r, actions[0].ID, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func idsOf(actions []pending.Action) []uuid.UUID {
	out := make([]uuid.UUID, len(actions))
	for i, a := range actions {
		out[i] = a.ID
	}
	return out
}

// approvedJSON is what the approving browser learns of each action it ran: the whole answer,
// a secret included, which the credential never gets (AC-6).
type approvedJSON struct {
	ID           uuid.UUID `json:"id"`
	Route        string    `json:"route"`
	ResultStatus int       `json:"result_status"`
	Result       any       `json:"result"`
	SecretAnswer bool      `json:"secret_answer"`
}

// handlePendingApprove runs the named actions from this session, once each, after checking the
// person, the second factor and that each may still run (spec 096, MC5).
func (s *Server) handlePendingApprove(w http.ResponseWriter, r *http.Request) {
	actions, in, ok := s.decidedActions(w, r)
	if !ok {
		return
	}
	first := actions[0].ID
	if err := s.stillApprovable(r, actions); err != nil {
		s.refuseDecision(w, r, first, err)
		return
	}
	confirmed := slices.ContainsFunc(actions, func(a pending.Action) bool { return a.NeedsSecondFactor })
	if confirmed {
		// One confirmation for the whole approval: a typed code works once (D49).
		if err := s.confirmApprovalFactor(r, in.Code); err != nil {
			s.refuseDecision(w, r, first, err)
			return
		}
	}
	p := PrincipalFrom(r.Context())
	claimed, err := s.deps.Pending.Claim(r.Context(), s.caller(r), pending.Decision{IDs: idsOf(actions), SessionID: p.SessionID},
		s.lockCredentialLive)
	if err != nil {
		s.refuseDecision(w, r, first, err)
		return
	}
	out := make([]approvedJSON, 0, len(claimed))
	for _, a := range claimed {
		done, err := s.runApproved(r, p, a, confirmed)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out = append(out, done)
	}
	writeJSON(w, http.StatusOK, map[string]any{"approved": out})
}

// stillApprovable checks, at the moment of approval, that each action's request still reaches
// the route it asked for, which still asks, and that the switches still allow it (D50, D58). For
// a service account it checks the four eyes can be shown and that the approver holds the
// route's own permission (D70, D71). A request for a task of the worker is also judged as the route
// would judge it, because the route's refusals come before the second factor (D43). Whether the
// credential still works is checked when the actions are claimed, in the same transaction
// (lockCredentialLive).
func (s *Server) stillApprovable(r *http.Request, actions []pending.Action) error {
	for _, a := range actions {
		if err := s.actionApprovable(r, a); err != nil {
			return err
		}
	}
	return nil
}

// actionApprovable is stillApprovable for one action.
func (s *Server) actionApprovable(r *http.Request, a pending.Action) error {
	route, found := s.router.routeOf(a.Method, a.Path)
	if !found || route.Pattern != a.Route || !route.Access.CanWait() || route.Access.Scope() == identity.ScopeNone {
		return pending.ErrChanged()
	}
	may, err := s.assistantStillMay(r, a)
	if err != nil {
		return err
	}
	if !may {
		return pending.ErrChanged()
	}
	if a.ServiceAccount {
		if err := s.accountActionApprovable(r, a, route.Access); err != nil {
			return err
		}
	}
	if route.Pattern == workerTaskRequestRoute {
		return s.workerTaskApprovable(r, a)
	}
	return nil
}

// accountActionApprovable checks a service account's action for its approver: the token's maker
// must be known, or the four eyes cannot be shown (D70), and the approver must hold the global
// permission of the route's rule, which the run itself checks of the account only (D71).
func (s *Server) accountActionApprovable(r *http.Request, a pending.Action, rule Access) error {
	if a.CredentialKind == pending.CredentialToken {
		facts, err := s.deps.Identity.TokenFactsOf(r.Context(), a.CredentialID)
		if errors.Is(err, identity.ErrNoSession) {
			return pending.ErrChanged()
		}
		if err != nil {
			return err
		}
		if facts.Maker == nil {
			return errMakerUnknown()
		}
	}
	if rule.kind != accessPermission {
		return nil
	}
	held, err := s.deps.Identity.HasGlobalPermission(r.Context(), PrincipalFrom(r.Context()).User.ID, rule.permission)
	if err != nil {
		return err
	}
	if !held {
		return apperr.Forbidden()
	}
	return nil
}

// errMakerUnknown refuses a service account's request whose token has no recorded maker: a token
// made before Kenwerk recorded makers, or whose maker was removed. Who may approve it as a second
// pair of eyes cannot be shown, so it waits for nobody (D70).
func errMakerUnknown() error {
	return &apperr.Error{Kind: apperr.KindForbidden, Code: "token_maker_unknown",
		Message: "Kenwerk does not know who made this service account's token, so it cannot show that another administrator approves its requests. An administrator makes a new token for the account under Administration, Service accounts, and the script uses that one."}
}

// lockCredentialLive is the check of a claim that the credential that asked still works, inside
// the claim's transaction, holding the credential so its revocation or end waits (D50, D69).
func (s *Server) lockCredentialLive(ctx context.Context, tx pgx.Tx, kind string, id uuid.UUID) (bool, error) {
	if kind == pending.CredentialGrant {
		return s.deps.Assistants.LockLiveGrant(ctx, tx, id)
	}
	return s.deps.Identity.LockLiveToken(ctx, tx, id)
}

// confirmApprovalFactor confirms the second factor of an approval, once for all of it. A person
// whose only second factor is a passkey is told to confirm with it on the page: the passkey of
// the sign-in does not count, and no code can (D72).
func (s *Server) confirmApprovalFactor(r *http.Request, code string) error {
	err := s.checkSecondFactor(r, code)
	if e, ok := apperr.As(err); !ok || e.Code != "second_factor_required" {
		return err
	}
	onlyPasskeys, ferr := s.deps.Identity.OnlyPasskeys(r.Context(), PrincipalFrom(r.Context()).User.ID)
	if ferr != nil {
		return ferr
	}
	if onlyPasskeys {
		return &apperr.Error{Kind: apperr.KindForbidden, Code: "passkey_confirmation_required",
			Message: "Confirm with your passkey: press Approve with a passkey. The passkey you signed in with does not count for an approval."}
	}
	return err
}

// assistantStillMay applies the switches for assistants again to an assistant's action: off,
// read only for a change, or a change of Administration while that is not allowed.
func (s *Server) assistantStillMay(r *http.Request, a pending.Action) (bool, error) {
	if a.Via == nil || !a.Via.Assistant {
		return true, nil
	}
	section := settings.DefaultAssistants
	if err := s.deps.Settings.ReadSection(r.Context(), settings.SectionAssistants, &section); err != nil {
		return false, err
	}
	switch mode := section.InForce(); {
	case mode == settings.AssistantsOff:
		return false, nil
	case mode == settings.AssistantsReadOnly && a.Method != http.MethodGet && a.Method != http.MethodHead:
		return false, nil
	case strings.HasPrefix(a.Path, adminPathPrefix):
		return section.AdministrationAllowed(), nil
	}
	return true, nil
}
