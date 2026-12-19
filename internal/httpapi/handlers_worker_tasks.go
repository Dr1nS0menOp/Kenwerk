// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pending"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// registerWorkerTaskRoutes are the requests the console makes of the worker (spec 118, wave
// CS2b). Reading them is a read of what runs the installation, open to a token with admin:system
// (D23). Asking for one and cancelling one are changes of Administration: a session, or a token
// whose request a person approves. The tier of a request depends on its kind and its params, so
// the route only asks for an administrator; the module asks for what the tier needs (D26).
func (s *Server) registerWorkerTaskRoutes() {
	r := s.router
	admin := Permission(identity.PermAdministrator)
	r.HandleFunc("GET /api/v1/admin/worker-tasks", admin, s.handleWorkerTasks)
	r.HandleFunc(workerTaskRequestRoute, SessionOnly(admin), s.handleWorkerTaskRequest)
	// Any administrator may take a task back before it runs: the other administrators are the check
	// against one stolen session (D29).
	r.HandleFunc("POST /api/v1/admin/worker-tasks/{id}/cancel", SessionOnly(admin), s.handleWorkerTaskCancel)
	// The code comes from the worker's own log, and only a system administrator enters it; it
	// stays open during maintenance, as the code of a restore does (D34).
	r.HandleFunc("POST /api/v1/admin/worker-tasks/{id}/code", SessionOnly(Permission(identity.PermSystemAdministrator)), s.handleWorkerTaskCode)
}

// workerTaskRequestRoute is the route that asks for a task; approval reads its own pattern.
const workerTaskRequestRoute = "POST /api/v1/admin/worker-tasks"

// workerTaskAsk is the body of a request for a task.
type workerTaskAsk struct {
	Kind   string          `json:"kind"`
	Params worktask.Params `json:"params"`
	Code   string          `json:"code"`
}

func (s *Server) handleWorkerTasks(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.WorkerTasks.List(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": list, "code_lifetime_minutes": int(worktask.CodeLifetime.Minutes()), "tries": worktask.Tries})
}

// handleWorkerTaskRequest asks the worker for a task. The kind and its params are judged first,
// so a mistake costs no second factor; then the proof the tier needs is gathered: system
// administration, a login at most ten minutes old, and for the third tier a second factor now.
func (s *Server) handleWorkerTaskRequest(w http.ResponseWriter, r *http.Request) {
	var in workerTaskAsk
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	tier, err := s.deps.WorkerTasks.Judge(in.Kind, in.Params)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// What the state of the installation refuses is refused before the second factor is used, so a
	// refusal costs the person no code (D43).
	if err := s.deps.WorkerTasks.Admit(r.Context(), in.Kind); err != nil {
		s.fail(w, r, err)
		return
	}
	proof, ok := s.workerTaskProof(w, r, tier, in.Code)
	if !ok {
		return
	}
	name := PrincipalFrom(r.Context()).User.DisplayName
	task, err := s.deps.WorkerTasks.Request(r.Context(), worktask.Ask{Kind: in.Kind, Params: in.Params, Caller: s.caller(r), Name: name}, proof)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, task)
}

// workerTaskProof gathers what the tier of a task needs from the person asking, and answers the
// request itself when something is missing: a second tier needs a system administrator with a
// login at most ten minutes old, the third also a second factor now. It answers false then.
func (s *Server) workerTaskProof(w http.ResponseWriter, r *http.Request, tier worktask.Tier, code string) (worktask.Proof, bool) {
	p := PrincipalFrom(r.Context())
	proof := worktask.Proof{FreshLogin: time.Since(p.ConfirmedAt) <= identity.ReauthWindow}
	if tier < worktask.TierFreshLogin {
		return proof, true
	}
	isSystem, err := s.deps.Identity.HasGlobalPermission(r.Context(), p.User.ID, identity.PermSystemAdministrator)
	if err != nil {
		s.internalError(w, r, err)
		return proof, false
	}
	if !isSystem {
		s.fail(w, r, apperr.Forbidden())
		return proof, false
	}
	if !s.approverHoldsSystemAdministration(w, r, p) {
		return proof, false
	}
	proof.SystemAdministrator = true
	if !proof.FreshLogin {
		s.refuse(w, r, "stale_login", "reauth_required", "Confirm who you are to do this.")
		return proof, false
	}
	if tier == worktask.TierCode {
		if !s.confirmSecondFactor(w, r, code) {
			return proof, false
		}
		proof.SecondFactor = true
	}
	return proof, true
}

// approverHoldsSystemAdministration answers the request itself, forbidden, unless the person who
// approved a request that waited for approval holds system administration. A service account's
// request runs as the account, so the check of the account alone would let a plain administrator
// approve a task of the second tier or above that the account may ask for (D38). A request nobody
// approved, which a person made in their own session, has no approver to check; one whose approver
// cannot be read is refused.
func (s *Server) approverHoldsSystemAdministration(w http.ResponseWriter, r *http.Request, p *identity.Principal) bool {
	if p.Approved == nil {
		return true
	}
	approver, err := uuid.Parse(p.Approved.ApprovedBy)
	if err != nil {
		s.fail(w, r, apperr.Forbidden())
		return false
	}
	holds, err := s.deps.Identity.HasGlobalPermission(r.Context(), approver, identity.PermSystemAdministrator)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if !holds {
		s.fail(w, r, apperr.Forbidden())
	}
	return holds
}

// workerTaskApprovable is what approval checks of a waiting request for a task before the
// approver's second factor is used, so a refusal costs the approver no code (D43): the kind and the
// params still judge, the installation would still take the task, and for the second tier and above
// the approver holds system administration (D38). The run checks all of it again, and what it finds
// then decides.
func (s *Server) workerTaskApprovable(r *http.Request, a pending.Action) error {
	var in workerTaskAsk
	if err := json.Unmarshal(a.Body, &in); err != nil {
		return pending.ErrChanged()
	}
	tier, err := s.deps.WorkerTasks.Judge(in.Kind, in.Params)
	if err != nil {
		return err
	}
	if err := s.deps.WorkerTasks.Admit(r.Context(), in.Kind); err != nil {
		return err
	}
	if tier < worktask.TierFreshLogin {
		return nil
	}
	held, err := s.deps.Identity.HasGlobalPermission(r.Context(), PrincipalFrom(r.Context()).User.ID, identity.PermSystemAdministrator)
	if err != nil {
		return err
	}
	if !held {
		return apperr.Forbidden()
	}
	return nil
}

func (s *Server) handleWorkerTaskCode(w http.ResponseWriter, r *http.Request) {
	id, ok := s.workerTaskID(w, r)
	if !ok {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	if err := s.deps.WorkerTasks.EnterCode(r.Context(), s.caller(r), id, in.Code); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleWorkerTaskCancel(w http.ResponseWriter, r *http.Request) {
	id, ok := s.workerTaskID(w, r)
	if !ok {
		return
	}
	if err := s.deps.WorkerTasks.Cancel(r.Context(), s.caller(r), id, ""); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// workerTaskID reads the id of the route; a malformed one is a task that is not there.
func (s *Server) workerTaskID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, apperr.NotFound())
		return uuid.Nil, false
	}
	return id, true
}

// isWorkerTaskCode says whether the request enters the code of a task of the worker, which stays
// open during maintenance. The router has not matched the request yet when maintenance is
// checked, so the path is read by its parts.
func isWorkerTaskCode(r *http.Request) bool {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	return r.Method == http.MethodPost && len(parts) == 6 && strings.Join(parts[:4], "/") == "api/v1/admin/worker-tasks" && parts[5] == "code"
}
