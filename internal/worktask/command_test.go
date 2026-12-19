// SPDX-License-Identifier: Apache-2.0

package worktask_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/restore"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// A request from the command line is refused for what no worker could carry out, as the console
// refuses it: an unknown kind, params the kind does not accept, a third-tier task without the key.
func TestACommandLineRequestIsRefusedForWhatNoWorkerCouldDo(t *testing.T) {
	f := newWorkerFixture(t, restore.Gate{}, finishes())
	ctx := context.Background()
	for what, ask := range map[string]struct{ kind, params string }{
		"an unknown kind":        {"nothing", `{}`},
		"params that are no map": {"probe", `[1]`},
		"bad params for a kind":  {"retire", `{"direction":"sideways"}`},
	} {
		if _, err := f.w.AskByCommand(ctx, ask.kind, worktask.Params(ask.params)); err == nil {
			t.Errorf("%s was asked for", what)
		}
	}
	_, err := f.w.AskByCommand(ctx, "retire", worktask.Params(`{"direction":"lower"}`))
	if e, ok := apperr.As(err); !ok || e.Code != "no_key" {
		t.Fatalf("a task that needs a code, without a key: %v", err)
	}
	var open int
	if err := f.owner.QueryRow(ctx, `SELECT count(*) FROM ops.tasks`).Scan(&open); err != nil || open != 0 {
		t.Fatalf("%d tasks were recorded by refused requests: %v", open, err)
	}
}

// A task of the first tier asked for from the command line runs in the next round, and the audit
// log says the command line asked.
func TestACommandLineRequestOfTheFirstTierRuns(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	task, err := f.w.AskByCommand(context.Background(), "probe", worktask.Params(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !f.round(t) {
		t.Fatal("the worker did not take the task")
	}
	if state, _ := f.state(t, task.ID); state != worktask.StateDone {
		t.Fatalf("the task is %s", state)
	}
	var event string
	if err := f.owner.QueryRow(context.Background(), `SELECT payload::text FROM audit_pending
		WHERE action = $1 AND object_id = $2`, worktask.ActionRequested, task.ID).Scan(&event); err != nil {
		t.Fatalf("the request was not audited: %v", err)
	}
	if !strings.Contains(event, "command line") || !strings.Contains(event, "cli") {
		t.Fatalf("the audit log does not say the command line asked: %s", event)
	}
}

// A task of the third tier asked for inside the worker is confirmed by the worker's own key, with
// no person to carry the code; it runs once and its code is never recorded.
func TestACommandLineRequestOfTheThirdTierNeedsNoPersonToCarryTheCode(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	task, err := f.w.AskByCommand(context.Background(), "retire", worktask.Params(`{"direction":"lower"}`))
	if err != nil {
		t.Fatal(err)
	}
	if task.State != worktask.StateAwaitingCode {
		t.Fatalf("the task is %s", task.State)
	}
	if !f.round(t) {
		t.Fatal("the worker did not confirm and run the task")
	}
	if state, _ := f.state(t, task.ID); state != worktask.StateDone {
		t.Fatalf("the task is %s", state)
	}
	if len(f.book.all()) != 0 {
		t.Fatalf("the worker wrote a code to its log for a request that needed none: %v", f.book.all())
	}
	var events string
	if err := f.owner.QueryRow(context.Background(), `SELECT string_agg(payload::text, ' ') FROM audit_pending WHERE object_id = $1`, task.ID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`\b\d{10}\b`).MatchString(events) {
		t.Fatalf("the audit log holds a code: %s", events)
	}
}

// Only one task of a kind is open at a time, for a request from the command line as for the console.
func TestACommandLineRequestWaitsForTheOpenTaskOfItsKind(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	if _, err := f.w.AskByCommand(context.Background(), "probe", worktask.Params(`{}`)); err != nil {
		t.Fatal(err)
	}
	_, err := f.w.AskByCommand(context.Background(), "probe", worktask.Params(`{}`))
	if e, ok := apperr.As(err); !ok || e.Code != "task_open" {
		t.Fatalf("a second request of the kind: %v", err)
	}
}
