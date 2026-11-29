// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// Pending actions (spec 096, wave MC5, AC-5 and AC-6): a request of a credential that the router
// keeps for the person's approval in a signed-in session. Refusals first: another person, a
// token, a stale login, no second factor, a second run, a changed body, the end of its time;
// then what an approval does.

// everyScopeWithAdministration is every scope a token may hold, Administration included.
var everyScopeWithAdministration = append(slices.Clone(everyChoosableScope), "admin:read", "admin:write")

// pendingWorld is an administrator with an authenticator app, a page, administration through
// assistants allowed, and an assistant's token that holds every scope.
type pendingWorld struct {
	e     *env
	owner *user
	// codes are second factors not used yet: the next code of the authenticator app, then the
	// recovery codes, as each works once.
	codes *[]string
	space string
	page  string
	token string
}

func newPendingWorld(t *testing.T) pendingWorld {
	t.Helper()
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace, identity.PermAdministrator,
		identity.PermSystemAdministrator)
	space, _ := owner.space("APP")
	page := owner.page(space, nil, "Handbook", "text")
	confirmedChange(e, "assistants", map[string]any{"mode": "on", "administration": true})
	return pendingWorld{e: e, owner: owner, codes: unusedCodes(owner), space: space, page: page,
		token: assistantToken(owner, everyScopeWithAdministration, "")}
}

// unusedCodes enrols an authenticator app for u and returns second factors that each work once.
func unusedCodes(u *user) *[]string {
	u.e.t.Helper()
	secret, recovery := u.enrolTOTP()
	codes := append([]string{totpCode(u.e.t, secret, 1)}, recovery...)
	return &codes
}

// nextCode takes the next unused second factor.
func nextCode(t *testing.T, codes *[]string) string {
	t.Helper()
	if len(*codes) == 0 {
		t.Fatal("no unused second factor left")
	}
	code := (*codes)[0]
	*codes = (*codes)[1:]
	return code
}

// askedAction is what a credential learns of the pending action its request became.
type askedAction struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	EndsAt string `json:"ends_at"`
}

// ask sends a request with token and expects it to wait for approval.
func (e *env) ask(token, method, path, body string) askedAction {
	e.t.Helper()
	status, out := e.bearer(method, path, token, body)
	var answer struct {
		Error struct {
			Code          string      `json:"code"`
			PendingAction askedAction `json:"pending_action"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil || status != http.StatusForbidden ||
		answer.Error.Code != "approval_required" || answer.Error.PendingAction.ID == "" {
		e.t.Fatalf("%s %s did not wait for approval: %d %s", method, path, status, out)
	}
	return answer.Error.PendingAction
}

// askFeaturesOff asks, as w's assistant, to turn the blog off for the whole instance.
func (w pendingWorld) askFeaturesOff() askedAction {
	w.e.t.Helper()
	return w.e.ask(w.token, "PUT", "/api/v1/admin/features", `{"off":["blog"],"new_off":[]}`)
}

// approve approves an action as u with a body, and returns the status and answer.
func (u *user) approve(id string, body map[string]any) (int, string) {
	u.e.t.Helper()
	return u.do("POST", "/api/v1/pending-actions/"+id+"/approve", body)
}

func (w pendingWorld) code() string { return nextCode(w.e.t, w.codes) }

// blogOff says whether the instance has the blog turned off.
func (w pendingWorld) blogOff() bool {
	w.e.t.Helper()
	off, _ := w.owner.ok("GET", "/api/v1/admin/features", nil)["off"].([]any)
	return slices.Contains(off, any("blog"))
}

// countOf counts how often want is among got.
func countOf(got []int, want int) int {
	n := 0
	for _, g := range got {
		if g == want {
			n++
		}
	}
	return n
}

func (e *env) pendingStatus(id string) string {
	e.t.Helper()
	var status string
	if err := e.app.Pool().QueryRow(e.t.Context(), "SELECT status FROM pending_actions WHERE id = $1", id).Scan(&status); err != nil {
		e.t.Fatal(err)
	}
	return status
}

func (e *env) refusedApprovals(reason string) int {
	e.t.Helper()
	return e.audited(`action = 'pending_action.approval_refused' AND payload LIKE '%"reason":"` + reason + `"%'`)
}

func TestAnotherPersonCannotOpenOrDecideAPendingAction(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	stranger := w.e.user("stranger@example.com", identity.PermUseProduct, identity.PermAdministrator)
	if status, out := stranger.do("GET", "/api/v1/pending-actions/"+asked.ID, nil); status != http.StatusNotFound || strings.Contains(out, "blog") {
		t.Fatalf("another person opened it: %d %s", status, out)
	}
	if status, out := stranger.approve(asked.ID, map[string]any{}); status != http.StatusNotFound {
		t.Fatalf("another person approved it: %d %s", status, out)
	}
	if status, _ := stranger.do("POST", "/api/v1/pending-actions/"+asked.ID+"/refuse", map[string]any{}); status != http.StatusNotFound {
		t.Fatalf("another person refused it: %d", status)
	}
	if n := w.e.auditActions("pending_action.wrong_person"); n != 3 {
		t.Fatalf("%d tries of another person in the audit log, want 3", n)
	}
	if w.e.pendingStatus(asked.ID) != "pending" || w.blogOff() {
		t.Fatal("the tries of another person changed the action")
	}
	if status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusOK || !w.blogOff() {
		t.Fatalf("the person's own approval: %d %s", status, out)
	}
}

func TestATokenCannotApproveOrListPendingActions(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	for _, route := range [][2]string{{"POST", "/approve"}, {"POST", "/refuse"}, {"GET", ""}} {
		status, out := w.e.bearer(route[0], "/api/v1/pending-actions/"+asked.ID+route[1], w.token, `{}`)
		if status != http.StatusForbidden || !strings.Contains(out, "session_only") {
			t.Errorf("%s %s with a token: %d %s", route[0], route[1], status, out)
		}
	}
	if status, _ := w.e.bearer("GET", "/api/v1/pending-actions", w.token, ""); status != http.StatusForbidden {
		t.Fatalf("a token listed what waits: %d", status)
	}
	if n := w.e.refusedApprovals("token"); n != 2 {
		t.Fatalf("%d refusals of a token at the decide routes in the audit log, want 2", n)
	}
	if w.e.pendingStatus(asked.ID) != "pending" {
		t.Fatal("a token decided the action")
	}
}

func TestApprovingNeedsAFreshLogin(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	w.e.sql("UPDATE sessions SET created_at = now() - interval '11 minutes', reauth_at = NULL WHERE user_id = $1", w.owner.id)
	if status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusForbidden ||
		!strings.Contains(out, "reauth_required") {
		t.Fatalf("approved with a stale login: %d %s", status, out)
	}
	if w.e.refusedApprovals("stale_login") != 1 || w.e.pendingStatus(asked.ID) != "pending" || w.blogOff() {
		t.Fatal("a stale login was not refused and audited, or it changed something")
	}
	w.owner.password("/api/v1/auth/reauth")
	if status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusOK || !w.blogOff() {
		t.Fatalf("after confirming who they are: %d %s", status, out)
	}
}

func TestApprovingAChangeOfAdministrationNeedsASecondFactor(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	if status, out := w.owner.approve(asked.ID, map[string]any{}); status != http.StatusForbidden || !strings.Contains(out, "second_factor_required") {
		t.Fatalf("approved without a second factor: %d %s", status, out)
	}
	if status, _ := w.owner.approve(asked.ID, map[string]any{"code": "000000"}); status != http.StatusForbidden {
		t.Fatalf("approved with a wrong code: %d", status)
	}
	if w.e.refusedApprovals("second_factor_required") != 2 || w.e.pendingStatus(asked.ID) != "pending" || w.blogOff() {
		t.Fatal("a missing or wrong second factor was not refused and audited, or it changed something")
	}
	if status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusOK || !w.blogOff() {
		t.Fatalf("with the second factor: %d %s", status, out)
	}
}

func TestAPersonWithoutASecondFactorCannotApproveAdministration(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermAdministrator)
	confirmedChange(e, "assistants", map[string]any{"mode": "on", "administration": true})
	asked := e.ask(assistantToken(owner, everyScopeWithAdministration, ""), "PUT", "/api/v1/admin/features", `{"off":["blog"],"new_off":[]}`)
	page := owner.ok("GET", "/api/v1/pending-actions/"+asked.ID, nil)
	if page["has_second_factor"] != false || page["pending_action"].(map[string]any)["needs_second_factor"] != true {
		t.Fatalf("the page does not say a second factor is missing: %v", page)
	}
	if status, out := owner.approve(asked.ID, map[string]any{}); status != http.StatusForbidden || !strings.Contains(out, "second_factor_required") {
		t.Fatalf("approved without any second factor: %d %s", status, out)
	}
}

func TestAPendingActionRunsOnlyOnce(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	if status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusOK {
		t.Fatalf("the first approval: %d %s", status, out)
	}
	w.owner.ok("PUT", "/api/v1/admin/features", map[string]any{"off": []string{}, "new_off": []string{}})
	if status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusConflict ||
		!strings.Contains(out, "pending_not_open") {
		t.Fatalf("approved a second time: %d %s", status, out)
	}
	if w.blogOff() || w.e.auditActions("pending_action.approved") != 1 || w.e.refusedApprovals("pending_not_open") != 1 {
		t.Fatal("the action ran twice, or the second try was not audited")
	}
}

// TestTwoApprovalsAtOnceRunOnce: the claim is one conditional update, so of two approvals at the
// same moment exactly one runs the request.
func TestTwoApprovalsAtOnceRunOnce(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.e.ask(w.token, "PUT", "/api/v1/pages/"+w.page+"/restrictions", `{"kind":"edit","subjects":[{"type":"user","id":"`+w.owner.id+`"}]}`)
	var wg sync.WaitGroup
	statuses := make([]int, 8)
	for i := range statuses {
		wg.Go(func() { statuses[i], _ = w.owner.approve(asked.ID, map[string]any{}) })
	}
	wg.Wait()
	if ok, conflict := countOf(statuses, http.StatusOK), countOf(statuses, http.StatusConflict); ok != 1 || conflict != len(statuses)-1 {
		t.Fatalf("eight approvals at once answered %v, want one 200 and the rest 409", statuses)
	}
	if n := w.e.auditActions("pending_action.approved"); n != 1 {
		t.Fatalf("approved %d times", n)
	}
	if n := w.e.audited(`payload LIKE '%"pending_action_id":"` + asked.ID + `"%'`); n == 0 {
		t.Fatal("the approved request wrote nothing that names the action")
	}
}

func TestAChangedBodyNeverRuns(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	w.e.sql(`UPDATE pending_actions SET body = convert_to('{"off":["calendar"],"new_off":[]}', 'UTF8') WHERE id = $1`, asked.ID)
	if status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusConflict ||
		!strings.Contains(out, "pending_changed") {
		t.Fatalf("a changed body was approved: %d %s", status, out)
	}
	off, _ := w.owner.ok("GET", "/api/v1/admin/features", nil)["off"].([]any)
	if len(off) != 0 || w.e.pendingStatus(asked.ID) != "pending" || w.e.refusedApprovals("pending_changed") != 1 {
		t.Fatalf("a changed body ran or was not audited: off %v", off)
	}
}

func TestAPendingActionEndsAfterTenMinutes(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	w.e.sql("UPDATE pending_actions SET created_at = now() - interval '11 minutes', ends_at = now() - interval '1 minute' WHERE id = $1", asked.ID)
	if status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusConflict ||
		!strings.Contains(out, "pending_not_open") {
		t.Fatalf("approved after its end: %d %s", status, out)
	}
	if w.blogOff() {
		t.Fatal("an ended action ran")
	}
	if err := w.e.app.Pending().Purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w.e.pendingStatus(asked.ID) != "expired" || w.e.auditActions("pending_action.expired") != 1 {
		t.Fatal("the cleanup did not end the action, or did not audit it")
	}
	if _, out := w.e.bearer("GET", "/api/v1/pending-actions/"+asked.ID+"/result", w.token, ""); !strings.Contains(out, `"status":"expired"`) {
		t.Fatalf("the credential's result of an ended action: %s", out)
	}
}

func TestARefusedActionNeverRuns(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	if status, out := w.owner.do("POST", "/api/v1/pending-actions/"+asked.ID+"/refuse", map[string]any{}); status != http.StatusNoContent {
		t.Fatalf("refusing: %d %s", status, out)
	}
	if status, _ := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusConflict || w.blogOff() {
		t.Fatalf("a refused action was approved: %d", status)
	}
	if w.e.auditActions("pending_action.refused") != 1 {
		t.Fatal("the refusal is not in the audit log")
	}
	if _, out := w.e.bearer("GET", "/api/v1/pending-actions/"+asked.ID+"/result", w.token, ""); !strings.Contains(out, `"status":"refused"`) {
		t.Fatalf("the credential's result of a refused action: %s", out)
	}
}

func TestAnActionOfARevokedTokenIsNeverApproved(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	w.e.sql("UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1", w.owner.id)
	if status, out := w.owner.approve(asked.ID, map[string]any{"code": w.code()}); status != http.StatusConflict ||
		!strings.Contains(out, "pending_changed") || w.blogOff() {
		t.Fatalf("an action of a revoked token: %d %s", status, out)
	}
}

func TestAResultIsForTheCredentialThatAskedAlone(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	other := assistantToken(w.owner, everyScopeWithAdministration, "")
	if status, _ := w.e.bearer("GET", "/api/v1/pending-actions/"+asked.ID+"/result", other, ""); status != http.StatusNotFound {
		t.Fatalf("another token read the result: %d", status)
	}
	if status, _ := w.owner.do("GET", "/api/v1/pending-actions/"+asked.ID+"/result", nil); status != http.StatusNotFound {
		t.Fatalf("a session read the credential's result: %d", status)
	}
	if _, out := w.e.bearer("GET", "/api/v1/pending-actions/"+asked.ID+"/result", w.token, ""); !strings.Contains(out, `"status":"pending"`) {
		t.Fatalf("waiting: %s", out)
	}
	w.owner.approve(asked.ID, map[string]any{"code": w.code()})
	if _, out := w.e.bearer("GET", "/api/v1/pending-actions/"+asked.ID+"/result", w.token, ""); !strings.Contains(out, `"status":"done"`) ||
		!strings.Contains(out, `"result_status":204`) {
		t.Fatalf("done: %s", out)
	}
}

// TestAnApprovedActionNamesTheCredentialAndTheSession (AC-10): every event of the run names the
// credential that asked, the session that approved it and the action.
func TestAnApprovedActionNamesTheCredentialAndTheSession(t *testing.T) {
	w := newPendingWorld(t)
	asked := w.askFeaturesOff()
	w.owner.approve(asked.ID, map[string]any{"code": w.code()})
	n := w.e.audited(`actor_id = $1
		AND payload LIKE '%"kind":"token"%' AND payload LIKE '%"assistant":true%'
		AND payload LIKE '%"approved_in_session":"%' AND payload LIKE '%"pending_action_id":"`+asked.ID+`"%'`, w.owner.id)
	if n != 1 {
		t.Fatalf("%d events of the run name the credential, the session and the action, want 1", n)
	}
}

func TestABatchIsApprovedWithOneConfirmation(t *testing.T) {
	w := newPendingWorld(t)
	first := w.askFeaturesOff()
	second := w.e.ask(w.token, "PUT", "/api/v1/admin/features", `{"off":["blog","calendar"],"new_off":[]}`)
	page := w.owner.ok("GET", "/api/v1/pending-actions/"+first.ID, nil)
	if others, _ := page["others"].([]any); len(others) != 1 {
		t.Fatalf("the page lists %d other actions of the same credential, want 1", len(others))
	}
	status, out := w.owner.approve(first.ID, map[string]any{"code": w.code(), "also": []string{second.ID}})
	if status != http.StatusOK || strings.Count(out, `"result_status":204`) != 2 {
		t.Fatalf("a batch with one code: %d %s", status, out)
	}
	if w.e.pendingStatus(first.ID) != "done" || w.e.pendingStatus(second.ID) != "done" {
		t.Fatal("the batch did not run whole")
	}
}

func TestABatchOfAnotherCredentialIsRefusedWhole(t *testing.T) {
	w := newPendingWorld(t)
	mine := w.askFeaturesOff()
	other := w.e.ask(assistantToken(w.owner, everyScopeWithAdministration, ""), "PUT", "/api/v1/admin/features", `{"off":["calendar"],"new_off":[]}`)
	if status, out := w.owner.approve(mine.ID, map[string]any{"code": w.code(), "also": []string{other.ID}}); status != http.StatusConflict {
		t.Fatalf("a batch of two credentials: %d %s", status, out)
	}
	if w.e.pendingStatus(mine.ID) != "pending" || w.e.pendingStatus(other.ID) != "pending" || w.blogOff() {
		t.Fatal("part of a refused batch ran")
	}
}

// TestTheCleanupEndsCutOffRunsAndForgetsAnswers (D51, D67): a run that never wrote its answer is
// marked cut off and never runs again, a kept answer goes after its hour, and a row a week after
// it ended.
func TestTheCleanupEndsCutOffRunsAndForgetsAnswers(t *testing.T) {
	w := newPendingWorld(t)
	done := w.askFeaturesOff()
	w.owner.approve(done.ID, map[string]any{"code": w.code()})
	cut := w.askFeaturesOff()
	w.e.sql("UPDATE pending_actions SET status = 'running', decided_at = now() - interval '11 minutes' WHERE id = $1", cut.ID)
	w.e.sql("UPDATE pending_actions SET result_until = now() - interval '1 second' WHERE id = $1", done.ID)
	old := w.askFeaturesOff()
	w.e.sql("UPDATE pending_actions SET status = 'refused', decided_at = now() - interval '8 days' WHERE id = $1", old.ID)
	if err := w.e.app.Pending().Purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w.e.pendingStatus(cut.ID) != "interrupted" || w.e.auditActions("pending_action.interrupted") != 1 {
		t.Fatal("a cut-off run was not marked and audited")
	}
	if status, _ := w.owner.approve(cut.ID, map[string]any{"code": w.code()}); status != http.StatusConflict {
		t.Fatalf("a cut-off run was approved again: %d", status)
	}
	if n := w.e.count("SELECT count(*) FROM pending_actions WHERE id = $1 AND result_body IS NULL AND status = 'done'", done.ID); n != 1 {
		t.Fatal("a kept answer outlived its hour")
	}
	if n := w.e.count("SELECT count(*) FROM pending_actions WHERE id = $1", old.ID); n != 0 {
		t.Fatal("a row outlived its week")
	}
}
