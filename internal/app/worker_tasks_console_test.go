// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/restore"
	"github.com/kenwerk/kenwerk/internal/worker"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// Spec 118, wave CS2b: the requests the console makes of the worker, the routes of them, and the
// reads that a token with admin:system makes (D23).

// workerKinds are the kinds these tests register: no kind of task exists before waves CS3 to CS5.
func workerKinds(t *testing.T, run func(ctx context.Context, r *worktask.Running) error) worktask.Kinds {
	t.Helper()
	words := func(what string) func(worktask.Params) string {
		return func(p worktask.Params) string { return what }
	}
	judge := func(tier worktask.Tier) func(worktask.Params) (worktask.Tier, error) {
		return func(worktask.Params) (worktask.Tier, error) { return tier, nil }
	}
	kinds, err := worktask.NewKinds(
		worktask.Kind{Name: "probe", Highest: worktask.TierSession, Limit: time.Hour, Judge: judge(worktask.TierSession), Words: words("probe the installation"), Run: run},
		worktask.Kind{Name: "adjust", Highest: worktask.TierFreshLogin, Limit: time.Hour, Judge: judge(worktask.TierFreshLogin), Words: words("adjust the installation"), Run: run},
		worktask.Kind{Name: "retire", Highest: worktask.TierCode, Limit: time.Hour, Judge: judge(worktask.TierCode), Words: words("retire the old key"), Run: run},
	)
	if err != nil {
		t.Fatal(err)
	}
	return kinds
}

// workerEnv is an installation that knows the test kinds and has a worker that reported.
func workerEnv(t *testing.T, run func(ctx context.Context, r *worktask.Running) error) (*env, *worktask.Worker, *[]string) {
	t.Helper()
	e := newEnv(t)
	w, said := workerOn(t, e, run)
	return e, w, said
}

// workerOn makes the installation of e know the test kinds and gives it a worker that reported.
func workerOn(t *testing.T, e *env, run func(ctx context.Context, r *worktask.Running) error) (*worktask.Worker, *[]string) {
	t.Helper()
	kinds := workerKinds(t, run)
	e.app.UseWorkerKindsForTest(kinds)
	id := uuid.New()
	gate := restore.NewGate(func(purpose string, message []byte) []byte {
		mac := hmac.New(sha256.New, []byte("a key for the test"))
		mac.Write([]byte(purpose))
		mac.Write([]byte{0})
		mac.Write(message)
		return mac.Sum(nil)
	})
	var said []string
	w := worktask.NewWorker(e.app.Pool(), kinds, id, gate, func(line string) { said = append(said, line) },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := worker.Beat(context.Background(), e.app.Pool(), worker.Report{ID: id, Platform: "compose", Version: "test",
		Capabilities: w.Capabilities(true)}); err != nil {
		t.Fatal(err)
	}
	return w, &said
}

var workerCodeIn = regexp.MustCompile(`\d{5}-\d{5}`)

func finishes(ctx context.Context, r *worktask.Running) error { return r.Step(ctx, "counting") }

func listedTasks(t *testing.T, u *user) []map[string]any {
	t.Helper()
	var out struct {
		Tasks []map[string]any `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(u.want(http.StatusOK, "GET", "/api/v1/admin/worker-tasks", nil)), &out); err != nil {
		t.Fatal(err)
	}
	return out.Tasks
}

// A request is judged by its kind: the first tier needs an administrator, the second a system
// administrator with a recent login, the third also a second factor, given now (D26).
func TestARequestForATaskNeedsWhatItsTierNeeds(t *testing.T) {
	e, _, _ := workerEnv(t, finishes)
	member := e.user("member@example.com", identity.PermUseProduct)
	clerk := e.user("clerk@example.com", identity.PermUseProduct, identity.PermAdministrator)
	root := admin(e)
	_, recovery := root.enrolTOTP()
	const route = "/api/v1/admin/worker-tasks"

	member.want(http.StatusForbidden, "POST", route, askFor("probe", nil))
	if out := clerk.want(http.StatusBadRequest, "POST", route, askFor("explode", nil)); !strings.Contains(out, "does not know") {
		t.Fatalf("an unknown kind: %s", out)
	}
	clerk.want(http.StatusForbidden, "POST", route, askFor("adjust", nil))
	clerk.want(http.StatusForbidden, "POST", route, askFor("retire", map[string]any{"code": recovery[0]}))
	wantTaskCount(t, root, 0, "a refused request")

	root.want(http.StatusAccepted, "POST", route, askFor("probe", nil))
	root.want(http.StatusAccepted, "POST", route, askFor("adjust", nil))

	// A tier three request with no or a wrong code is refused, and costs nothing.
	root.want(http.StatusForbidden, "POST", route, askFor("retire", nil))
	root.want(http.StatusForbidden, "POST", route, askFor("retire", map[string]any{"code": "000000"}))
	wantTaskCount(t, root, 2, "a refused request")
	root.want(http.StatusAccepted, "POST", route, askFor("retire", map[string]any{"code": recovery[0]}))

	// A login older than ten minutes is asked again before anything of the second tier.
	e.staleLogin(root)
	e.sql("DELETE FROM ops.tasks WHERE kind = 'adjust'")
	if out := root.want(http.StatusForbidden, "POST", route, askFor("adjust", nil)); !strings.Contains(out, "reauth_required") {
		t.Fatalf("an old login: %s", out)
	}
	if e.auditActions(worktask.ActionRequested) != 3 {
		t.Fatalf("the audit log holds %d requests, want 3", e.auditActions(worktask.ActionRequested))
	}
}

// askFor is the body of a request for a task of the kind, with what the request adds, such as the
// code of a second factor.
func askFor(kind string, extra map[string]any) map[string]any {
	body := map[string]any{"kind": kind, "params": map[string]any{}}
	for k, v := range extra {
		body[k] = v
	}
	return body
}

// wantTaskCount ends the test unless the list the console shows holds this many tasks.
func wantTaskCount(t *testing.T, u *user, want int, what string) {
	t.Helper()
	if n := len(listedTasks(t, u)); n != want {
		t.Fatalf("%s left %d tasks, want %d", what, n, want)
	}
}

// The whole way of a task of the third tier through the console and the worker: the code is in
// the worker's log only, a system administrator enters it, also during maintenance, and the task
// runs and ends done (CSL-430, CSL-942).
func TestATaskOfTheThirdTierRunsOnlyAfterTheCodeFromTheWorkersLog(t *testing.T) {
	ran := false
	e, w, said := workerEnv(t, func(ctx context.Context, r *worktask.Running) error { ran = true; return r.Step(ctx, "counting") })
	root := admin(e)
	clerk := e.user("clerk@example.com", identity.PermUseProduct, identity.PermAdministrator)
	_, recovery := root.enrolTOTP()
	made := root.ok("POST", "/api/v1/admin/worker-tasks", map[string]any{"kind": "retire", "params": map[string]any{}, "code": recovery[0]})
	id := made["id"].(string)
	if made["state"] != "requested" || made["tier"] != float64(3) {
		t.Fatalf("task: %v", made)
	}

	roundOf(t, w)
	code := theCodeTheWorkerSaid(t, *said)
	wantListHoldsNeitherCodeNorSeal(t, root, code)

	path := "/api/v1/admin/worker-tasks/" + id + "/code"
	clerk.want(http.StatusForbidden, "POST", path, map[string]any{"code": code})
	root.want(http.StatusBadRequest, "POST", path, map[string]any{"code": "123"})
	// During maintenance only the code may be entered; nothing else of the tasks is open.
	root.ok("PUT", "/api/v1/admin/maintenance", map[string]any{"on": true, "message": "Working"})
	root.want(http.StatusServiceUnavailable, "POST", "/api/v1/admin/worker-tasks/"+id+"/cancel", nil)
	root.want(http.StatusNoContent, "POST", path, map[string]any{"code": code})
	root.want(http.StatusServiceUnavailable, "POST", "/api/v1/admin/worker-tasks", map[string]any{"kind": "probe", "params": map[string]any{}})
	root.ok("PUT", "/api/v1/admin/maintenance", map[string]any{"on": false, "message": ""})

	roundOf(t, w)
	if !ran {
		t.Fatal("the task did not run after the right code")
	}
	tasks := listedTasks(t, root)
	if len(tasks) != 1 || tasks[0]["state"] != "done" {
		t.Fatalf("tasks: %v", tasks)
	}
}

// roundOf has the worker do one round and ends the test when the round fails.
func roundOf(t *testing.T, w *worktask.Worker) {
	t.Helper()
	if _, err := w.Round(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// theCodeTheWorkerSaid reads the code from the one line the worker wrote, which must also say in
// words what the code confirms.
func theCodeTheWorkerSaid(t *testing.T, said []string) string {
	t.Helper()
	if len(said) != 1 {
		t.Fatalf("the worker said %v", said)
	}
	code := workerCodeIn.FindString(said[0])
	if code == "" || !strings.Contains(said[0], "retire the old key") {
		t.Fatalf("the line of the worker: %v", said)
	}
	return code
}

// wantListHoldsNeitherCodeNorSeal reads the list of tasks as the console shows it and looks for what
// only the worker may know.
func wantListHoldsNeitherCodeNorSeal(t *testing.T, u *user, code string) {
	t.Helper()
	body, err := json.Marshal(listedTasks(t, u))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{code, "code_entered", "seal"} {
		if strings.Contains(string(body), secret) {
			t.Fatalf("the list holds the code or a seal: %s", body)
		}
	}
}

// Any administrator may cancel a task that has not begun, a member may not, and cancelling is
// audited (D29, CSL-596).
func TestAnyAdministratorCancelsATaskBeforeItRuns(t *testing.T) {
	e, _, _ := workerEnv(t, finishes)
	root := admin(e)
	clerk := e.user("clerk@example.com", identity.PermUseProduct, identity.PermAdministrator)
	member := e.user("member@example.com", identity.PermUseProduct)
	id := root.ok("POST", "/api/v1/admin/worker-tasks", map[string]any{"kind": "probe", "params": map[string]any{}})["id"].(string)
	path := "/api/v1/admin/worker-tasks/" + id + "/cancel"

	member.want(http.StatusForbidden, "POST", path, nil)
	root.want(http.StatusNotFound, "POST", "/api/v1/admin/worker-tasks/not-an-id/cancel", nil)
	clerk.want(http.StatusNoContent, "POST", path, nil)
	if tasks := listedTasks(t, root); len(tasks) != 1 || tasks[0]["state"] != "cancelled" {
		t.Fatalf("tasks: %v", tasks)
	}
	root.want(http.StatusConflict, "POST", path, nil)
	if e.auditActions(worktask.ActionCancelled) != 1 {
		t.Fatalf("cancels audited: %d", e.auditActions(worktask.ActionCancelled))
	}

	again := root.ok("POST", "/api/v1/admin/worker-tasks", map[string]any{"kind": "probe", "params": map[string]any{}})["id"].(string)
	e.sql("UPDATE ops.tasks SET state = 'running', claimed_by = gen_random_uuid(), claimed_at = now() WHERE id = $1", again)
	root.want(http.StatusConflict, "POST", "/api/v1/admin/worker-tasks/"+again+"/cancel", nil)
}

// A person who is disabled has the requests cancelled that have not begun (CSL-946).
func TestTheRequestsOfAPersonWhoIsDisabledAreCancelled(t *testing.T) {
	e, _, _ := workerEnv(t, finishes)
	root := admin(e)
	leaver := e.user("leaver@example.com", identity.PermUseProduct, identity.PermAdministrator)
	leaver.ok("POST", "/api/v1/admin/worker-tasks", map[string]any{"kind": "probe", "params": map[string]any{}})
	root.ok("POST", "/api/v1/admin/users/"+leaver.id+"/disable", nil)
	if err := e.app.DeliverEvents(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tasks := listedTasks(t, root); len(tasks) != 1 || tasks[0]["state"] != "cancelled" {
		t.Fatalf("tasks of a person who was disabled: %v", tasks)
	}
}

// A person who is removed from the group that made them a system administrator has the request
// taken back that needed it (D42).
func TestARequestOfAPersonRemovedFromTheGroupThatMadeThemSystemAdministratorIsTakenBack(t *testing.T) {
	e, _, _ := workerEnv(t, finishes)
	root := admin(e)
	operator := e.user("operator@example.com", identity.PermUseProduct, identity.PermAdministrator)
	group := root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Operators"})["id"].(string)
	root.want(http.StatusNoContent, "PUT", "/api/v1/admin/groups/"+group+"/permissions", map[string]any{"permissions": []string{identity.PermSystemAdministrator}})
	member := "/api/v1/admin/groups/" + group + "/members/" + operator.id
	root.want(http.StatusNoContent, "PUT", member, nil)

	operator.want(http.StatusAccepted, "POST", "/api/v1/admin/worker-tasks", askFor("adjust", nil))
	root.want(http.StatusNoContent, "DELETE", member, nil)
	if err := e.app.DeliverEvents(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tasks := listedTasks(t, root); len(tasks) != 1 || tasks[0]["state"] != "cancelled" {
		t.Fatalf("the request of a person who left the group: %v", tasks)
	}
}

// A request the installation would refuse for its own state does not spend the second factor of
// the person asking, so the same code works for the request that follows (D43).
func TestARefusedRequestForATaskOfTheThirdTierSpendsNoSecondFactor(t *testing.T) {
	e, w, _ := workerEnv(t, finishes)
	root := admin(e)
	_, recovery := root.enrolTOTP()
	const route = "/api/v1/admin/worker-tasks"
	id := root.ok("POST", route, askFor("retire", map[string]any{"code": recovery[0]}))["id"].(string)

	root.want(http.StatusConflict, "POST", route, askFor("retire", map[string]any{"code": recovery[1]}))
	root.want(http.StatusNoContent, "POST", route+"/"+id+"/cancel", nil)

	e.sql("DELETE FROM ops.workers")
	root.want(http.StatusConflict, "POST", route, askFor("retire", map[string]any{"code": recovery[1]}))
	if _, err := worker.Beat(context.Background(), e.app.Pool(), worker.Report{ID: uuid.New(), Platform: "compose", Version: "test",
		Capabilities: w.Capabilities(true)}); err != nil {
		t.Fatal(err)
	}
	root.want(http.StatusAccepted, "POST", route, askFor("retire", map[string]any{"code": recovery[1]}))
}

// A plain administrator approves no request of the second tier or above that a service account
// made, even when the account itself holds system administration: the approver is the second pair
// of eyes, and holds the right the tier asks of the person (D38).
func TestAPlainAdministratorCannotApproveATaskOfTheSecondTierForAServiceAccount(t *testing.T) {
	w := newPendingWorld(t)
	workerOn(t, w.e, finishes)
	plain := w.e.user("plain@example.com", identity.PermUseProduct, identity.PermAdministrator)
	system := w.e.user("system@example.com", identity.PermUseProduct, identity.PermAdministrator, identity.PermSystemAdministrator)
	account, secret := administrationAccount(w.owner)
	w.e.sql("SELECT rbac_add_permissions(NULL, 'user', $1::uuid, ARRAY['system_administrator'])", account)
	const route = "/api/v1/admin/worker-tasks"
	body := `{"kind":"adjust","params":{}}`

	// The refusal comes before the approver's second factor is used, so it spends none (D43).
	asked := w.e.ask(secret, "POST", route, body)
	status, out := plain.approve(asked.ID, map[string]any{"code": nextCode(t, unusedCodes(plain))})
	if status != http.StatusForbidden {
		t.Fatalf("an administrator without system administration approved it: %d %s", status, out)
	}
	if n := w.e.count("SELECT count(*) FROM ops.tasks"); n != 0 {
		t.Fatalf("a task was made on the approval of a plain administrator: %d", n)
	}

	asked = w.e.ask(secret, "POST", route, body)
	status, out = system.approve(asked.ID, map[string]any{"code": nextCode(t, unusedCodes(system))})
	if status != http.StatusOK || !strings.Contains(out, `"result_status":202`) {
		t.Fatalf("a system administrator approving it: %d %s", status, out)
	}
	if n := w.e.count("SELECT count(*) FROM ops.tasks"); n != 1 {
		t.Fatalf("tasks after the approval of a system administrator: %d", n)
	}
}

// What the installation refuses for its own state is refused at approval before the approver's
// second factor is used, so the same code works when the cause is gone: the refusal of the route
// comes before the factor on the road of approval as on the road of a person's own request (D43).
func TestAnApprovalOfATaskTheInstallationRefusesSpendsNoSecondFactor(t *testing.T) {
	w := newPendingWorld(t)
	kept, _ := workerOn(t, w.e, finishes)
	system := w.e.user("system@example.com", identity.PermUseProduct, identity.PermAdministrator, identity.PermSystemAdministrator)
	account, secret := administrationAccount(w.owner)
	w.e.sql("SELECT rbac_add_permissions(NULL, 'user', $1::uuid, ARRAY['system_administrator'])", account)
	code := nextCode(t, unusedCodes(system))
	const route = "/api/v1/admin/worker-tasks"

	asked := w.e.ask(secret, "POST", route, `{"kind":"adjust","params":{}}`)
	w.e.sql("DELETE FROM ops.workers")
	status, out := system.approve(asked.ID, map[string]any{"code": code})
	if status != http.StatusConflict || !strings.Contains(out, "no_worker") {
		t.Fatalf("an approval while no worker runs: %d %s", status, out)
	}
	if _, err := worker.Beat(context.Background(), w.e.app.Pool(), worker.Report{ID: uuid.New(), Platform: "compose", Version: "test",
		Capabilities: kept.Capabilities(true)}); err != nil {
		t.Fatal(err)
	}
	status, out = system.approve(asked.ID, map[string]any{"code": code})
	if status != http.StatusOK || !strings.Contains(out, `"result_status":202`) {
		t.Fatalf("the same code after a worker runs: %d %s", status, out)
	}
}

// A request that names a kind or params no kind accepts is refused at approval too, with the
// reason, and nothing is asked of the second factor (D43).
func TestAnApprovalOfARequestNoKindAcceptsIsRefusedBeforeTheSecondFactor(t *testing.T) {
	w := newPendingWorld(t)
	workerOn(t, w.e, finishes)
	system := w.e.user("system@example.com", identity.PermUseProduct, identity.PermAdministrator, identity.PermSystemAdministrator)
	account, secret := administrationAccount(w.owner)
	w.e.sql("SELECT rbac_add_permissions(NULL, 'user', $1::uuid, ARRAY['system_administrator'])", account)
	asked := w.e.ask(secret, "POST", "/api/v1/admin/worker-tasks", `{"kind":"explode","params":{}}`)
	// No code is given: a refusal that came after the second factor would ask for one.
	status, out := system.approve(asked.ID, map[string]any{})
	if status != http.StatusBadRequest {
		t.Fatalf("an approval of a kind this release does not know: %d %s", status, out)
	}
}

// A request for a task no running worker can do is refused with the reason (CSL-433).
func TestARequestWithNoWorkerThatCanDoItIsRefused(t *testing.T) {
	e, _, _ := workerEnv(t, finishes)
	root := admin(e)
	e.sql("DELETE FROM ops.workers")
	if out := root.want(http.StatusConflict, "POST", "/api/v1/admin/worker-tasks", map[string]any{"kind": "probe", "params": map[string]any{}}); !strings.Contains(out, "no_worker") {
		t.Fatalf("answer: %s", out)
	}
}
