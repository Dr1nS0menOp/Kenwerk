// SPDX-License-Identifier: Apache-2.0

package worktask_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	eventstream "github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/restore"
	"github.com/kenwerk/kenwerk/internal/testutil"
	"github.com/kenwerk/kenwerk/internal/worker"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// holding is a global permission of a person, the unit of what a test takes away.
type holding struct {
	person     uuid.UUID
	permission string
}

// people is the directory of these tests: two system administrators and one administrator. Every
// person holds every global permission, except those a test puts in lacks.
type people struct{ lacks map[holding]bool }

func (p people) HasGlobalPermission(_ context.Context, person uuid.UUID, permission string) (bool, error) {
	return !p.lacks[holding{person, permission}], nil
}

func (people) AdministratorRecipients(context.Context, db.Querier) ([]identity.Recipient, error) {
	return []identity.Recipient{{Email: "sys1@example.test"}, {Email: "sys2@example.test"}, {Email: "admin@example.test"}}, nil
}

func (people) SystemAdministratorRecipients(context.Context, db.Querier) ([]identity.Recipient, error) {
	return []identity.Recipient{{Email: "sys1@example.test"}, {Email: "sys2@example.test"}}, nil
}

func (people) DisplayNames(context.Context, db.Querier, []uuid.UUID) (map[uuid.UUID]string, error) {
	return map[uuid.UUID]string{}, nil
}

// outbox records the mail the service queues.
type outbox struct {
	mu   sync.Mutex
	sent []identity.AccountMail
}

func (o *outbox) Ready() bool { return true }

func (o *outbox) Send(_ context.Context, _ db.Querier, m identity.AccountMail) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sent = append(o.sent, m)
	return nil
}

func (o *outbox) kinds() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []string
	for _, m := range o.sent {
		out = append(out, m.Kind+" "+m.To)
	}
	sort.Strings(out)
	return out
}

type fixture struct {
	owner, app *pgxpool.Pool
	service    *worktask.Service
	mail       *outbox
	people     people
}

func newFixture(t *testing.T, run kindRun) fixture {
	t.Helper()
	tdb := testutil.InstalledDatabase(t)
	app := testutil.AppPool(t, tdb)
	mail := &outbox{}
	directory := people{lacks: map[holding]bool{}}
	f := fixture{owner: tdb.Pool, app: app, mail: mail, people: directory,
		service: worktask.NewService(app, testKinds(t, run), directory, mail, "https://kenwerk.test/admin/worker")}
	f.workerRuns(t, "probe", "adjust", "retire")
	return f
}

// workerRuns makes a worker that is running now and can do the kinds, as its report says.
func (f fixture) workerRuns(t *testing.T, kinds ...string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	var caps []string
	for _, k := range kinds {
		caps = append(caps, worktask.CapabilityOf(k))
	}
	if _, err := worker.Beat(context.Background(), f.owner, worker.Report{ID: id, Platform: "compose", Version: "test", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	return id
}

var (
	admin     = identity.Caller{UserID: uuid.New(), Meta: identity.RequestMeta{IP: "192.0.2.7"}}
	allProofs = worktask.Proof{SystemAdministrator: true, FreshLogin: true, SecondFactor: true}
)

func (f fixture) request(t *testing.T, kind, params string, proof worktask.Proof) (worktask.Task, error) {
	t.Helper()
	return f.service.Request(context.Background(), worktask.Ask{Kind: kind, Params: worktask.Params(params), Caller: admin, Name: "Dana"}, proof)
}

// actions lists the audit actions recorded for an object, sorted.
func actions(t *testing.T, pool *pgxpool.Pool, object string) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT action FROM audit_pending WHERE object_id = $1
		UNION ALL SELECT action FROM audit_events WHERE object_id = $1`, object)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

func wantInvalid(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s was accepted", what)
	}
	if e, ok := apperr.As(err); !ok || e.Kind != apperr.KindInvalid {
		t.Fatalf("%s: %v, want an invalid request", what, err)
	}
}

// noError ends the test at once when err is set.
func noError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// wantKind ends the test unless err is a refusal of the given kind.
func wantKind(t *testing.T, err error, kind apperr.Kind, what string) {
	t.Helper()
	if e, ok := apperr.As(err); !ok || e.Kind != kind {
		t.Fatalf("%s: %v, want the kind %v", what, err, kind)
	}
}

// asOwner runs a statement as the owner of the tables, to set up what only the worker writes.
func (f fixture) asOwner(t *testing.T, sql string, args ...any) {
	t.Helper()
	_, err := f.owner.Exec(context.Background(), sql, args...)
	noError(t, err)
}

// mustRequest asks for a task that has to be accepted.
func (f fixture) mustRequest(t *testing.T, kind, params string, proof worktask.Proof) worktask.Task {
	t.Helper()
	task, err := f.request(t, kind, params, proof)
	noError(t, err)
	return task
}

// stateOf reads the state of a task as the owner.
func (f fixture) stateOf(t *testing.T, id string) string {
	t.Helper()
	var state string
	noError(t, f.owner.QueryRow(context.Background(), `SELECT state FROM ops.tasks WHERE id = $1`, id).Scan(&state))
	return state
}

// wantActions ends the test unless the audit log holds exactly these actions for the task, sorted.
func wantActions(t *testing.T, pool *pgxpool.Pool, id string, want ...string) {
	t.Helper()
	if got := actions(t, pool, id); !slices.Equal(got, want) {
		t.Fatalf("audit of %s: %v, want %v", id, got, want)
	}
}

// Failures first: the proof a tier needs is checked before anything is written.
func TestARequestWithLessProofThanItsTierNeedsIsForbiddenAndWritesNothing(t *testing.T) {
	f := newFixture(t, nil)
	for _, c := range []struct {
		name, kind, params string
		proof              worktask.Proof
	}{
		{"a second tier task without a recent login", "adjust", `{}`, worktask.Proof{SystemAdministrator: true}},
		{"a second tier task by an administrator who is not a system administrator", "adjust", `{}`, worktask.Proof{FreshLogin: true}},
		{"a third tier task without a second factor", "retire", `{"direction":"lower"}`, worktask.Proof{SystemAdministrator: true, FreshLogin: true}},
		{"a third tier task without a recent login", "retire", `{"direction":"lower"}`, worktask.Proof{SystemAdministrator: true, SecondFactor: true}},
	} {
		_, err := f.request(t, c.kind, c.params, c.proof)
		if e, ok := apperr.As(err); !ok || e.Kind != apperr.KindForbidden {
			t.Errorf("%s: %v, want forbidden", c.name, err)
		}
	}
	list, err := f.service.List(context.Background())
	if err != nil || len(list) != 0 {
		t.Fatalf("a refused request left %d tasks: %v", len(list), err)
	}
	if got := f.mail.kinds(); len(got) != 0 {
		t.Fatalf("a refused request was mailed: %v", got)
	}
}

func TestARequestForAnUnknownKindOrBadParamsIsInvalid(t *testing.T) {
	f := newFixture(t, nil)
	_, err := f.request(t, "explode", `{}`, allProofs)
	wantInvalid(t, err, "an unknown kind")
	_, err = f.request(t, "retire", `{"direction":"sideways"}`, allProofs)
	wantInvalid(t, err, "params the kind refuses")
	_, err = f.request(t, "probe", `[1]`, allProofs)
	wantInvalid(t, err, "params that are not an object")
}

// A request that no running worker can do is refused at once, instead of waiting for a worker
// that may never come (CSL-433): none runs, one is gone, or none has the key a code needs.
func TestARequestNoRunningWorkerCanDoIsRefused(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	if _, err := f.owner.Exec(ctx, `DELETE FROM ops.workers`); err != nil {
		t.Fatal(err)
	}
	wantNoWorker := func(why, kind, params string, proof worktask.Proof) {
		t.Helper()
		_, err := f.request(t, kind, params, proof)
		if e, ok := apperr.As(err); !ok || e.Kind != apperr.KindConflict || e.Code != "no_worker" {
			t.Fatalf("%s: %v, want the conflict no_worker", why, err)
		}
	}
	wantNoWorker("no worker at all", "probe", `{}`, worktask.Proof{})

	id := f.workerRuns(t, "probe")
	wantNoWorker("a worker that cannot do this kind", "adjust", `{}`, worktask.Proof{SystemAdministrator: true, FreshLogin: true})

	if _, err := f.owner.Exec(ctx, `UPDATE ops.workers SET seen_at = now() - interval '1 hour' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	wantNoWorker("a worker that stopped reporting", "probe", `{}`, worktask.Proof{})

	if _, err := f.owner.Exec(ctx, `UPDATE ops.workers SET seen_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.request(t, "probe", `{}`, worktask.Proof{}); err != nil {
		t.Fatalf("a worker that runs and can: %v", err)
	}
}

func TestARequestIsRecordedAuditedAndMailedByItsTier(t *testing.T) {
	f := newFixture(t, nil)
	first := f.mustRequest(t, "probe", `{}`, worktask.Proof{})
	if first.State != worktask.StateRequested || first.Tier != 1 {
		t.Fatalf("task: %+v", first)
	}
	wantActions(t, f.app, first.ID, worktask.ActionRequested)
	if got := f.mail.kinds(); len(got) != 0 {
		t.Fatalf("a task of the first tier was mailed: %v", got)
	}

	second := f.mustRequest(t, "adjust", `{}`, worktask.Proof{SystemAdministrator: true, FreshLogin: true})
	third := f.mustRequest(t, "retire", `{"direction":"lower"}`, allProofs)
	if second.Tier != 2 || third.Tier != 3 {
		t.Fatalf("tiers: %d and %d, want 2 and 3", second.Tier, third.Tier)
	}
	f.wantOneMailToEachSystemAdministratorForEachOfTwoTasks(t)
}

// wantOneMailToEachSystemAdministratorForEachOfTwoTasks checks the mails of the tasks of the
// second and third tier: who got them, and that each carries the link and the words of the task.
func (f fixture) wantOneMailToEachSystemAdministratorForEachOfTwoTasks(t *testing.T) {
	t.Helper()
	want := []string{
		"worker_task_asked sys1@example.test", "worker_task_asked sys1@example.test",
		"worker_task_asked sys2@example.test", "worker_task_asked sys2@example.test",
	}
	if got := f.mail.kinds(); !slices.Equal(got, want) {
		t.Fatalf("mail: %v, want one to each system administrator for each of two tasks", got)
	}
	for _, m := range f.mail.sent {
		if m.Link != "https://kenwerk.test/admin/worker" || m.Detail == "" {
			t.Fatalf("a mail without its link or its detail: %+v", m)
		}
	}
}

func TestOnlyOneTaskOfAKindIsAskedForAtATime(t *testing.T) {
	f := newFixture(t, nil)
	if _, err := f.request(t, "probe", `{}`, worktask.Proof{}); err != nil {
		t.Fatal(err)
	}
	_, err := f.request(t, "probe", `{}`, worktask.Proof{})
	if e, ok := apperr.As(err); !ok || e.Kind != apperr.KindConflict {
		t.Fatalf("a second open task of a kind: %v, want a conflict", err)
	}
}

// A kind with a rate limit cannot be asked for again within it, unless the earlier one was
// cancelled, and the answer says when (CSL-408).
func TestAKindWithALimitCannotBeAskedForAgainTooSoon(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	first, err := f.request(t, "retire", `{"direction":"raise"}`, worktask.Proof{SystemAdministrator: true, FreshLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.Cancel(ctx, admin, uuid.MustParse(first.ID), ""); err != nil {
		t.Fatal(err)
	}
	// A cancelled task does not count against the limit.
	second, err := f.request(t, "retire", `{"direction":"raise"}`, worktask.Proof{SystemAdministrator: true, FreshLogin: true})
	if err != nil {
		t.Fatalf("a request after a cancelled one: %v", err)
	}
	if _, err := f.owner.Exec(ctx, `UPDATE ops.tasks SET state = 'done', finished_at = now() WHERE id = $1`, second.ID); err != nil {
		t.Fatal(err)
	}
	_, err = f.request(t, "retire", `{"direction":"raise"}`, worktask.Proof{SystemAdministrator: true, FreshLogin: true})
	if e, ok := apperr.As(err); !ok || e.Kind != apperr.KindBusy {
		t.Fatalf("a request within the limit: %v, want busy", err)
	}
	if _, err := f.owner.Exec(ctx, `UPDATE ops.tasks SET requested_at = now() - interval '25 hours'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.request(t, "retire", `{"direction":"raise"}`, worktask.Proof{SystemAdministrator: true, FreshLogin: true}); err != nil {
		t.Fatalf("a request after the limit: %v", err)
	}
}

func TestACodeIsEnteredOnlyForATaskThatWaitsForOne(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	task := f.mustRequest(t, "retire", `{"direction":"lower"}`, allProofs)
	id := uuid.MustParse(task.ID)

	for _, bad := range []string{"", "12345", "abcde-fghij", "12345-678901"} {
		wantInvalid(t, f.service.EnterCode(ctx, admin, id, bad), "the code "+bad)
	}
	// The worker has not shown a code yet, so none is awaited.
	wantKind(t, f.service.EnterCode(ctx, admin, id, "12345-67890"), apperr.KindConflict, "a code before the worker showed one")
	f.asOwner(t, `UPDATE ops.tasks SET state = 'awaiting_code', code_shown_at = now() WHERE id = $1`, id)
	noError(t, f.service.EnterCode(ctx, admin, id, "12345-67890"))
	// One that waits to be checked cannot be overwritten, so a second administrator cannot race the first.
	wantKind(t, f.service.EnterCode(ctx, admin, id, "00000-00000"), apperr.KindConflict, "a second code before the first was checked")
	wantActions(t, f.app, task.ID, worktask.ActionCodeEntered, worktask.ActionRequested)
	var recorded int
	noError(t, f.owner.QueryRow(ctx, `SELECT count(*) FROM audit_pending WHERE object_id = $1 AND payload::text LIKE '%12345%'`, task.ID).Scan(&recorded))
	if recorded != 0 {
		t.Fatalf("the code was written to the audit log: %d", recorded)
	}
}

func TestATaskIsCancelledBeforeItRunsAndNeverAfter(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	if err := f.service.Cancel(ctx, admin, uuid.New(), ""); err == nil {
		t.Fatal("a task that does not exist was cancelled")
	}
	task := f.mustRequest(t, "probe", `{}`, worktask.Proof{})
	id := uuid.MustParse(task.ID)
	noError(t, f.service.Cancel(ctx, admin, id, "asked by mistake"))
	wantActions(t, f.app, task.ID, worktask.ActionCancelled, worktask.ActionRequested)
	// Cancelling twice finds nothing open.
	wantKind(t, f.service.Cancel(ctx, admin, id, ""), apperr.KindConflict, "cancel a task that was cancelled")

	again := f.mustRequest(t, "probe", `{}`, worktask.Proof{})
	f.asOwner(t, `UPDATE ops.tasks SET state = 'running', claimed_by = gen_random_uuid(), claimed_at = now() WHERE id = $1`, again.ID)
	wantKind(t, f.service.Cancel(ctx, admin, uuid.MustParse(again.ID), ""), apperr.KindConflict, "cancel a task that runs")
	wantActions(t, f.app, again.ID, worktask.ActionRequested) // a refused cancel is not audited
}

// A person who is disabled or whose account ended has their requests taken back, and only those
// that have not begun to run (CSL-946).
func TestTheRequestsOfAPersonWhoLeftAreCancelledExceptThoseThatRun(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	leaver := identity.Caller{UserID: uuid.New()}
	other := identity.Caller{UserID: uuid.New()}
	ask := func(kind string, c identity.Caller) worktask.Task {
		task, err := f.service.Request(ctx, worktask.Ask{Kind: kind, Params: worktask.Params(`{}`), Caller: c}, worktask.Proof{SystemAdministrator: true, FreshLogin: true})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	waiting := ask("probe", leaver)
	running := ask("adjust", leaver)
	kept := ask("retire", other)
	if _, err := f.owner.Exec(ctx, `UPDATE ops.tasks SET state = 'running', claimed_by = gen_random_uuid(), claimed_at = now() WHERE id = $1`, running.ID); err != nil {
		t.Fatal(err)
	}
	n, err := f.service.CancelOf(ctx, leaver.UserID, "the account was disabled")
	if err != nil || n != 1 {
		t.Fatalf("cancelled %d: %v", n, err)
	}
	state := func(id string) string {
		var s string
		if err := f.owner.QueryRow(ctx, `SELECT state FROM ops.tasks WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if state(waiting.ID) != worktask.StateCancelled || state(running.ID) != worktask.StateRunning || state(kept.ID) != worktask.StateRequested {
		t.Fatalf("states: %s %s %s", state(waiting.ID), state(running.ID), state(kept.ID))
	}
	var details string
	if err := f.owner.QueryRow(ctx, `SELECT payload::text FROM audit_pending WHERE object_id = $1 AND action = $2`, waiting.ID, worktask.ActionCancelled).Scan(&details); err != nil {
		t.Fatalf("the cancel was not audited: %v", err)
	}
}

// The event of a person who was disabled and the event of one whose account expired take their
// requests back; any other event, and a payload that names no person, take nothing (CSL-946).
func TestOnlyTheEventsOfAPersonWhoLeftTakeTheirRequestsBack(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	leaver := identity.Caller{UserID: uuid.New()}
	ask := func() worktask.Task {
		task, err := f.service.Request(ctx, worktask.Ask{Kind: "probe", Params: worktask.Params(`{}`), Caller: leaver}, worktask.Proof{SystemAdministrator: true, FreshLogin: true})
		noError(t, err)
		return task
	}
	leaverEvent := func(kind string) eventstream.Message { return personEvent(t, kind, leaver.UserID.String()) }

	task := ask()
	for _, kind := range []string{"user.created", "user.enabled"} {
		noError(t, f.service.Handle(ctx, leaverEvent(kind)))
		if state := f.stateOf(t, task.ID); state != worktask.StateRequested {
			t.Fatalf("the event %s took a request back: %s", kind, state)
		}
	}
	if err := f.service.Handle(ctx, personEvent(t, "user.disabled", "not-a-person")); err == nil {
		t.Fatal("an event that names no person was taken")
	}
	for _, kind := range []string{"user.disabled", "user.expired", "user.anonymised"} {
		noError(t, f.service.Handle(ctx, leaverEvent(kind)))
		if state := f.stateOf(t, task.ID); state != worktask.StateCancelled {
			t.Fatalf("the event %s left the request: %s", kind, state)
		}
		task = ask()
	}
}

// personEvent is an event of the stream that names a person as its object.
func personEvent(t *testing.T, kind, person string) eventstream.Message {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"object_id": person})
	noError(t, err)
	return eventstream.Message{ID: uuid.New(), Type: kind, Payload: payload}
}

// A request through the console always names its asker; one that names nobody is refused before the
// table is asked (D41).
func TestARequestThatNamesNoAskerIsForbidden(t *testing.T) {
	f := newFixture(t, nil)
	_, err := f.service.Request(context.Background(), worktask.Ask{Kind: "probe", Params: worktask.Params(`{}`), Caller: identity.Caller{}}, worktask.Proof{})
	wantKind(t, err, apperr.KindForbidden, "a request that names nobody")
	if list, err := f.service.List(context.Background()); err != nil || len(list) != 0 {
		t.Fatalf("a refused request left %d tasks: %v", len(list), err)
	}
}

// askedBy asks for a task as the person, with the proof of a system administrator who just signed in.
func (f fixture) askedBy(t *testing.T, person uuid.UUID, kind string) worktask.Task {
	t.Helper()
	task, err := f.service.Request(context.Background(), worktask.Ask{Kind: kind, Params: worktask.Params(`{}`), Caller: identity.Caller{UserID: person}},
		worktask.Proof{SystemAdministrator: true, FreshLogin: true})
	noError(t, err)
	return task
}

// rightsEvent is an event after which what a person holds may have changed: the object is a group,
// a role or a person, and the service reads none of them but asks the directory.
func rightsEvent(t *testing.T, kind string) eventstream.Message {
	t.Helper()
	return personEvent(t, kind, uuid.NewString())
}

// A person who no longer holds what the tier of their request needs, directly or through a group
// or a role, has the request taken back before it runs (D42). The tier is the one the kind judges
// now, so a column made lower than the kind says does not keep a request.
func TestARequestOfAPersonWhoLostWhatItsTierNeedsIsTakenBack(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	systemAdmin, clerk := uuid.New(), uuid.New()
	for _, event := range []string{"permission.global.revoked", "group.member_removed", "group.deleted", "role.assigned", "role.changed", "role.deleted"} {
		second, first := f.askedBy(t, systemAdmin, "adjust"), f.askedBy(t, clerk, "probe")

		noError(t, f.service.Handle(ctx, rightsEvent(t, event)))
		if f.stateOf(t, second.ID) != worktask.StateRequested || f.stateOf(t, first.ID) != worktask.StateRequested {
			t.Fatalf("the event %s took a request back from people who lost nothing", event)
		}

		f.people.lacks[holding{systemAdmin, identity.PermSystemAdministrator}] = true
		noError(t, f.service.Handle(ctx, rightsEvent(t, event)))
		if got := f.stateOf(t, second.ID); got != worktask.StateCancelled {
			t.Fatalf("after %s the request of a person who lost system administration is %s", event, got)
		}
		if got := f.stateOf(t, first.ID); got != worktask.StateRequested {
			t.Fatalf("after %s a request of the first tier lost with system administration: %s", event, got)
		}

		delete(f.people.lacks, holding{systemAdmin, identity.PermSystemAdministrator})
		f.asOwner(t, `UPDATE ops.tasks SET state = 'cancelled', finished_at = now() WHERE id = $1`, first.ID)
	}
}

func TestARequestOfTheFirstTierGoesWhenItsAskerIsNoLongerAnAdministrator(t *testing.T) {
	f := newFixture(t, nil)
	clerk := uuid.New()
	task := f.askedBy(t, clerk, "probe")
	f.people.lacks[holding{clerk, identity.PermAdministrator}] = true
	noError(t, f.service.Handle(context.Background(), rightsEvent(t, "permission.global.revoked")))
	if got := f.stateOf(t, task.ID); got != worktask.StateCancelled {
		t.Fatalf("the request of a person who is no longer an administrator: %s", got)
	}
	wantActions(t, f.app, task.ID, worktask.ActionCancelled, worktask.ActionRequested)
}

func TestAForgedTierColumnDoesNotKeepARequestOfAPersonWhoLostSystemAdministration(t *testing.T) {
	f := newFixture(t, nil)
	person := uuid.New()
	task := f.askedBy(t, person, "adjust")
	f.asOwner(t, `UPDATE ops.tasks SET tier = 1 WHERE id = $1`, task.ID)
	f.people.lacks[holding{person, identity.PermSystemAdministrator}] = true
	noError(t, f.service.Handle(context.Background(), rightsEvent(t, "group.member_removed")))
	if got := f.stateOf(t, task.ID); got != worktask.StateCancelled {
		t.Fatalf("a request whose column says the first tier: %s", got)
	}
}

// A task that runs is not taken back when its asker loses a right: it ends by its limit (D29).
func TestARunningTaskStaysWhenItsAskerLosesARight(t *testing.T) {
	f := newFixture(t, nil)
	person := uuid.New()
	task := f.askedBy(t, person, "adjust")
	f.asOwner(t, `UPDATE ops.tasks SET state = 'running', claimed_by = gen_random_uuid(), claimed_at = now() WHERE id = $1`, task.ID)
	f.people.lacks[holding{person, identity.PermSystemAdministrator}] = true
	noError(t, f.service.Handle(context.Background(), rightsEvent(t, "permission.global.revoked")))
	if got := f.stateOf(t, task.ID); got != worktask.StateRunning {
		t.Fatalf("a task that runs: %s", got)
	}
}

// Admit refuses what Request would refuse for the state of the installation, before the person is
// asked for a second factor that the refusal would spend (D43): no worker, a task of the kind open,
// a request too soon after the last.
func TestAdmitRefusesWhatARequestWouldRefuseForTheStateOfTheInstallation(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	wantCode := func(err error, kind apperr.Kind, code, why string) {
		t.Helper()
		if e, ok := apperr.As(err); !ok || e.Kind != kind || e.Code != code {
			t.Fatalf("%s: %v, want %v %s", why, err, kind, code)
		}
	}

	noError(t, f.service.Admit(ctx, "retire"))
	f.asOwner(t, `DELETE FROM ops.workers`)
	wantCode(f.service.Admit(ctx, "retire"), apperr.KindConflict, "no_worker", "no worker runs")
	f.workerRuns(t, "probe", "adjust", "retire")

	task := f.mustRequest(t, "retire", `{"direction":"lower"}`, allProofs)
	wantCode(f.service.Admit(ctx, "retire"), apperr.KindConflict, "task_open", "a task of the kind is open")
	noError(t, f.service.Admit(ctx, "probe"))

	f.asOwner(t, `UPDATE ops.tasks SET state = 'done', finished_at = now() WHERE id = $1`, task.ID)
	wantKind(t, f.service.Admit(ctx, "retire"), apperr.KindBusy, "a request within the limit of the kind")
	wantInvalid(t, f.service.Admit(ctx, "explode"), "an unknown kind")
}

// A restore that is open refuses every task, and Admit says so before the person is asked for a
// second factor, instead of the table at the insert (D43).
func TestAdmitRefusesWhileARestoreIsOpen(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	noError(t, f.service.Admit(ctx, "probe"))
	f.asOwner(t, `INSERT INTO ops.restores (id, backup_name, requested_by_name, state) VALUES (gen_random_uuid(), 'kenwerk-20260101T000000Z', 'someone', 'requested')`)
	if err := f.service.Admit(ctx, "probe"); err == nil {
		t.Fatal("a task was admitted beside an open restore")
	} else if e, ok := apperr.As(err); !ok || e.Kind != apperr.KindConflict || e.Code != "restore_open" {
		t.Fatalf("a task beside an open restore: %v, want a conflict restore_open", err)
	}
	f.asOwner(t, `UPDATE ops.restores SET finished_at = now(), state = 'done'`)
	noError(t, f.service.Admit(ctx, "probe"))
}

// A request takes the lock of its kind before it reads the limit of the kind, so two requests of a
// kind cannot both pass it: the second waits, and then finds the first (D44). A kind that is not
// asked for is not held up.
func TestARequestTakesTheLockOfItsKindBeforeItReadsTheLimit(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	holder, err := f.owner.Begin(ctx)
	noError(t, err)
	defer func() { _ = holder.Rollback(ctx) }()
	_, err = holder.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ops task retire'))`)
	noError(t, err)

	asked := make(chan error, 1)
	go func() {
		_, err := f.request(t, "retire", `{"direction":"raise"}`, worktask.Proof{SystemAdministrator: true, FreshLogin: true})
		asked <- err
	}()
	select {
	case err := <-asked:
		t.Fatalf("a request went on while another held the lock of its kind: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if _, err := f.request(t, "probe", `{}`, worktask.Proof{}); err != nil {
		t.Fatalf("a request of another kind waited for the lock: %v", err)
	}

	// The other request lands, and ends, within the limit of the kind.
	_, err = holder.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state, finished_at) VALUES (gen_random_uuid(), 'retire', 2, 'done', now())`)
	noError(t, err)
	noError(t, holder.Commit(ctx))
	wantKind(t, <-asked, apperr.KindBusy, "the second request within the limit of its kind")
}

// A request whose kind no longer accepts its params is held to the highest tier, so it stays only
// for a system administrator: what cannot be judged is denied by default, not left to the column (D42).
func TestARequestThatNoKindJudgesAnyMoreStaysOnlyForASystemAdministrator(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	clerk, system := uuid.New(), uuid.New()
	f.people.lacks[holding{clerk, identity.PermSystemAdministrator}] = true
	for _, c := range []struct {
		asker uuid.UUID
		want  string
	}{{clerk, worktask.StateCancelled}, {system, worktask.StateRequested}} {
		id := uuid.NewString()
		f.asOwner(t, `INSERT INTO ops.tasks (id, kind, params, tier, state, requested_by) VALUES ($1, 'retire', '{"direction":"sideways"}', 1, 'requested', $2)`, id, c.asker)
		noError(t, f.service.Handle(ctx, rightsEvent(t, "role.changed")))
		if got := f.stateOf(t, id); got != c.want {
			t.Fatalf("a request the kind refuses now, of a person with system administration %v: %s, want %s", c.asker == system, got, c.want)
		}
	}
}

func TestTheListNeverHoldsACodeOrASeal(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	task := f.mustRequest(t, "retire", `{"direction":"lower"}`, allProofs)
	f.asOwner(t, `UPDATE ops.tasks SET state = 'awaiting_code', code_shown_at = now(), code_entered = '1234567890',
		seal = decode(repeat('ab', 32), 'hex') WHERE id = $1`, task.ID)
	list, err := f.service.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %v", list, err)
	}
	if !list[0].CodeShown || list[0].CodeValidUntil == nil || list[0].TriesLeft != worktask.Tries {
		t.Fatalf("the list does not say a code waits: %+v", list[0])
	}
	body, err := json.Marshal(list[0])
	noError(t, err)
	for _, leak := range []string{"1234567890", "abababab", "code_entered", "seal"} {
		if strings.Contains(string(body), leak) {
			t.Fatalf("the list holds %q: %s", leak, body)
		}
	}
}

// With a request refused after a failure, the failure mail is folded: one mail per kind in 12
// hours however many tasks failed (CSL-442).
func TestFailuresOfAKindAreMailedOncePerTwelveHours(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	fail := func() {
		f.asOwner(t, `INSERT INTO ops.tasks (id, kind, tier, state, step, finished_at)
			VALUES (gen_random_uuid(), 'probe', 1, 'failed', 'failed while counting', now())`)
	}
	// wantMails mails the failures and ends the test unless the mails sent so far number want.
	wantMails := func(want int, what string) {
		t.Helper()
		noError(t, f.service.MailFailures(ctx))
		if got := f.mail.kinds(); len(got) != want {
			t.Fatalf("%s: %v, want %d mails", what, got, want)
		}
	}
	wantMails(0, "a mail with no failure")
	fail()
	wantMails(3, "mail for a failure, one to each of three administrators")
	wantMails(3, "the same failure mailed again")
	// Another within 12 hours is folded into the mail already sent.
	fail()
	wantMails(3, "a second failure within 12 hours")
	f.asOwner(t, `UPDATE ops.task_mails SET sent_at = now() - interval '13 hours'`)
	fail()
	wantMails(6, "a failure after 12 hours")
}

func TestTheCleanerKeepsWhatIsOpenAndWhatEndedRecently(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	w := worktask.NewWorker(f.owner, testKinds(t, nil), uuid.New(), restore.NewGate(nil), func(string) {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	insert := func(kind, state, ended string) string {
		id := uuid.NewString()
		finished := "NULL"
		if ended != "" {
			finished = "now() - interval '" + ended + "'"
		}
		if _, err := f.owner.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state, requested_at, finished_at)
			VALUES ($1, $2, 1, $3, now() - interval '500 days', `+finished+`)`, id, kind, state); err != nil {
			t.Fatal(err)
		}
		return id
	}
	old := insert("probe", "done", "401 days")
	oldFailed := insert("adjust", "failed", "450 days")
	recent := insert("retire", "done", "399 days")
	open := insert("probe", "requested", "")
	n, err := w.Clean(ctx)
	if err != nil || n != 2 {
		t.Fatalf("cleaned %d: %v", n, err)
	}
	exists := func(id string) bool {
		var c int
		if err := f.owner.QueryRow(ctx, `SELECT count(*) FROM ops.tasks WHERE id = $1`, id).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c == 1
	}
	if exists(old) || exists(oldFailed) || !exists(recent) || !exists(open) {
		t.Fatalf("kept: old %v oldFailed %v recent %v open %v", exists(old), exists(oldFailed), exists(recent), exists(open))
	}
}
