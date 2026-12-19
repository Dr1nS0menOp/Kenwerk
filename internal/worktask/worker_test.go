// SPDX-License-Identifier: Apache-2.0

package worktask_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/restore"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// keyed is a gate with a key, as a worker that holds the backup key has.
func keyed(key string) restore.Gate {
	return restore.NewGate(func(purpose string, message []byte) []byte {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(purpose))
		mac.Write([]byte{0})
		mac.Write(message)
		return mac.Sum(nil)
	})
}

// logbook is the log of a worker: the lines it says.
type logbook struct {
	mu    sync.Mutex
	lines []string
}

func (l *logbook) say(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
}

func (l *logbook) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

var codeInLine = regexp.MustCompile(`\d{5}-\d{5}`)

// code is the code in the last line the worker said.
func (l *logbook) code(t *testing.T) string {
	t.Helper()
	lines := l.all()
	if len(lines) == 0 {
		t.Fatal("the worker said nothing")
	}
	code := codeInLine.FindString(lines[len(lines)-1])
	if code == "" {
		t.Fatalf("no code in %q", lines[len(lines)-1])
	}
	return code
}

type workerFixture struct {
	fixture
	book *logbook
	w    *worktask.Worker
}

func newWorkerFixture(t *testing.T, gate restore.Gate, run kindRun) workerFixture {
	t.Helper()
	f := newFixture(t, run)
	book := &logbook{}
	w := worktask.NewWorker(f.owner, testKinds(t, run), uuid.New(), gate, book.say, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return workerFixture{fixture: f, book: book, w: w}
}

func (f workerFixture) round(t *testing.T) bool {
	t.Helper()
	did, err := f.w.Round(context.Background())
	if err != nil {
		t.Fatalf("round: %v", err)
	}
	return did
}

func (f workerFixture) state(t *testing.T, id string) (state, step string) {
	t.Helper()
	if err := f.owner.QueryRow(context.Background(), `SELECT state, step FROM ops.tasks WHERE id = $1`, id).Scan(&state, &step); err != nil {
		t.Fatal(err)
	}
	return state, step
}

func finishes() kindRun {
	return func(ctx context.Context, r *worktask.Running) error {
		if err := r.Step(ctx, "counting"); err != nil {
			return err
		}
		return r.SetResult(map[string]any{"counted": 3})
	}
}

// Nothing open costs the round one read and does nothing (CSL-700).
func TestARoundWithNothingOpenDoesNothing(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	if f.round(t) {
		t.Fatal("a round with nothing open did something")
	}
	if len(f.book.all()) != 0 {
		t.Fatalf("the worker said %v", f.book.all())
	}
}

// statementCounter counts the statements a pool sends, to hold a round to its budget.
type statementCounter struct{ sent atomic.Int64 }

func (c *statementCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.sent.Add(1)
	return ctx
}

func (c *statementCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// With nothing open a round sends one statement, the read of the oldest open task by the index of
// open tasks (CSL-700): the cost of a worker that has no work stays one probe a minute.
func TestAnIdleRoundSendsOneStatement(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	counter := &statementCounter{}
	cfg := f.owner.Config()
	cfg.ConnConfig.Tracer = counter
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	noError(t, err)
	t.Cleanup(pool.Close)
	w := worktask.NewWorker(pool, testKinds(t, finishes()), uuid.New(), keyed("k"), func(string) {}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	// The connection is made and its set-up statements are sent before the round is counted.
	noError(t, pool.Ping(ctx))
	counter.sent.Store(0)

	did, err := w.Round(ctx)
	noError(t, err)
	if did {
		t.Fatal("a round with nothing open did something")
	}
	if n := counter.sent.Load(); n != 1 {
		t.Fatalf("an idle round sent %d statements, want 1", n)
	}
}

func TestATaskOfTheFirstAndSecondTierRunsAndEndsDone(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	first := f.mustRequest(t, "probe", `{}`, worktask.Proof{})
	second := f.mustRequest(t, "adjust", `{}`, worktask.Proof{SystemAdministrator: true, FreshLogin: true})
	for range 2 {
		if !f.round(t) {
			t.Fatal("the worker did not take both tasks")
		}
	}
	for _, id := range []string{first.ID, second.ID} {
		if state, step := f.state(t, id); state != worktask.StateDone || step != "counting" {
			t.Fatalf("task %s: %s %q", id, state, step)
		}
		wantActions(t, f.app, id, worktask.ActionDone, worktask.ActionRequested, worktask.ActionStarted)
	}
	var result string
	noError(t, f.owner.QueryRow(context.Background(), `SELECT result->>'counted' FROM ops.tasks WHERE id = $1`, first.ID).Scan(&result))
	if result != "3" {
		t.Fatalf("result: %q", result)
	}
	if f.round(t) {
		t.Fatal("a round after the work did something")
	}
}

// A kind that fails ends failed with the step it was in, and the audit event says failure (CSL-423).
func TestATaskThatFailsEndsFailedWithItsStep(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), func(ctx context.Context, r *worktask.Running) error {
		if err := r.Step(ctx, "pruning"); err != nil {
			return err
		}
		return errors.New("disk is full")
	})
	task, err := f.request(t, "probe", `{}`, worktask.Proof{})
	if err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if state, step := f.state(t, task.ID); state != worktask.StateFailed || step != "failed while pruning" {
		t.Fatalf("task: %s %q", state, step)
	}
	if strings.Contains(strings.Join(actions(t, f.app, task.ID), ","), worktask.ActionDone) {
		t.Fatal("a failed task was audited as done")
	}
}

// A kind that breaks does not take the worker with it.
func TestATaskThatPanicsEndsFailed(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), func(ctx context.Context, r *worktask.Running) error {
		_ = r.Step(ctx, "reading")
		panic("boom")
	})
	task, err := f.request(t, "probe", `{}`, worktask.Proof{})
	if err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if state, step := f.state(t, task.ID); state != worktask.StateFailed || step != "failed while reading" {
		t.Fatalf("task: %s %q", state, step)
	}
}

// The context of a task ends with the limit of its kind, and the task then ends failed with the
// step it had reached (CSL-423).
func TestATaskThatRunsPastItsLimitEndsFailedWithItsStep(t *testing.T) {
	kinds, err := worktask.NewKinds(worktask.Kind{Name: "slow", Highest: worktask.TierSession, Limit: 300 * time.Millisecond,
		Judge: func(worktask.Params) (worktask.Tier, error) { return worktask.TierSession, nil },
		Words: func(worktask.Params) string { return "go slowly" },
		Run: func(ctx context.Context, r *worktask.Running) error {
			if err := r.Step(ctx, "waiting"); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		}})
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, nil)
	f.service.UseKinds(kinds)
	f.workerRuns(t, "slow")
	w := worktask.NewWorker(f.owner, kinds, uuid.New(), keyed("k"), func(string) {}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	task, err := f.request(t, "slow", `{}`, worktask.Proof{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Round(context.Background()); err != nil {
		t.Fatal(err)
	}
	var state, step string
	if err := f.owner.QueryRow(context.Background(), `SELECT state, step FROM ops.tasks WHERE id = $1`, task.ID).Scan(&state, &step); err != nil {
		t.Fatal(err)
	}
	if state != worktask.StateFailed || step != "ran past its limit while waiting" {
		t.Fatalf("task: %s %q", state, step)
	}
}

// A worker that is asked to stop leaves its task running; the claim lapses after the limit and
// another round takes it again, never at once (CSL-901).
func TestATaskLeftRunningByAStoppedWorkerIsTakenAgainOnlyAfterItsClaimLapses(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	task, err := f.request(t, "probe", `{}`, worktask.Proof{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.owner.Exec(context.Background(), `UPDATE ops.tasks SET state = 'running', claimed_by = gen_random_uuid(), claimed_at = now() WHERE id = $1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if f.round(t) {
		t.Fatal("the task was taken while another worker's claim held")
	}
	if _, err := f.owner.Exec(context.Background(), `UPDATE ops.tasks SET claimed_at = now() - interval '61 minutes' WHERE id = $1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if !f.round(t) {
		t.Fatal("a lapsed claim was not taken again")
	}
	if state, _ := f.state(t, task.ID); state != worktask.StateDone {
		t.Fatalf("task: %s", state)
	}
}

// A task another worker holds does not hold back the next one behind it (CSL-407, CSL-902).
func TestATaskAnotherWorkerHoldsDoesNotHoldBackTheNext(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	held, err := f.request(t, "probe", `{}`, worktask.Proof{})
	if err != nil {
		t.Fatal(err)
	}
	next, err := f.request(t, "adjust", `{}`, worktask.Proof{SystemAdministrator: true, FreshLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.owner.Exec(context.Background(), `UPDATE ops.tasks SET state = 'running', claimed_by = gen_random_uuid(), claimed_at = now() WHERE id = $1`, held.ID); err != nil {
		t.Fatal(err)
	}
	if !f.round(t) {
		t.Fatal("the worker did nothing while another worker held the first task")
	}
	if state, _ := f.state(t, next.ID); state != worktask.StateDone {
		t.Fatalf("the task behind the held one: %s", state)
	}
	if state, _ := f.state(t, held.ID); state != worktask.StateRunning {
		t.Fatalf("the held task: %s", state)
	}
}

// Two workers in one round: one takes the task, the other leaves it alone (CSL-407).
func TestTwoWorkersDoNotRunTheSameTask(t *testing.T) {
	var mu sync.Mutex
	runs := 0
	f := newWorkerFixture(t, keyed("k"), func(ctx context.Context, r *worktask.Running) error {
		mu.Lock()
		runs++
		mu.Unlock()
		time.Sleep(200 * time.Millisecond)
		return r.Step(ctx, "counting")
	})
	other := worktask.NewWorker(f.owner, testKinds(t, func(ctx context.Context, r *worktask.Running) error {
		mu.Lock()
		runs++
		mu.Unlock()
		time.Sleep(200 * time.Millisecond)
		return r.Step(ctx, "counting")
	}), uuid.New(), keyed("k"), func(string) {}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := f.request(t, "probe", `{}`, worktask.Proof{}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, w := range []*worktask.Worker{f.w, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := w.Round(context.Background()); err != nil {
				t.Errorf("round: %v", err)
			}
		}()
	}
	wg.Wait()
	if runs != 1 {
		t.Fatalf("the task ran %d times", runs)
	}
}

// Failure paths of the code first: no key, a wrong code, too many wrong codes, a code too late.

func (f workerFixture) askThirdTier(t *testing.T) string {
	t.Helper()
	task, err := f.request(t, "retire", `{"direction":"lower","years":2}`, allProofs)
	if err != nil {
		t.Fatal(err)
	}
	return task.ID
}

// A worker without the backup key leaves a task that needs a code to a worker that has it: the
// task stays as it was, nothing is written to the log, and the task behind it is not held back
// (CSL-433, D39).
func TestAWorkerWithoutTheKeyLeavesATaskThatNeedsACodeToAWorkerThatHasIt(t *testing.T) {
	f := newWorkerFixture(t, restore.NewGate(nil), finishes())
	id := f.askThirdTier(t)
	next := f.mustRequest(t, "probe", `{}`, worktask.Proof{})
	if !f.round(t) {
		t.Fatal("the worker without the key did nothing, though a task it can run waits behind the first")
	}
	if state := f.mustState(t, next.ID); state != worktask.StateDone {
		t.Fatalf("the task behind the one that needs a code: %s", state)
	}
	f.wantLeftAsItWas(t, id)
	if got := f.w.Capabilities(false); strings.Contains(strings.Join(got, ","), "task:retire") || len(got) != 2 {
		t.Fatalf("capabilities without a key: %v", got)
	}
	if got := f.w.Capabilities(true); len(got) != 3 {
		t.Fatalf("capabilities with a key: %v", got)
	}

	book := &logbook{}
	keyHolder := worktask.NewWorker(f.owner, testKinds(t, finishes()), uuid.New(), keyed("k"), book.say, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := keyHolder.Round(context.Background()); err != nil {
		t.Fatal(err)
	}
	if state := f.mustState(t, id); state != worktask.StateAwaitingCode || len(book.all()) != 1 {
		t.Fatalf("a worker with the key: %s, said %v", state, book.all())
	}
}

// wantLeftAsItWas ends the test unless the task is still as it was requested, and this worker
// neither wrote a line to its log nor did anything in another round.
func (f workerFixture) wantLeftAsItWas(t *testing.T, id string) {
	t.Helper()
	if state, step := f.state(t, id); state != worktask.StateRequested || step != "" {
		t.Fatalf("task: %s %q, want it left as it was", state, step)
	}
	if f.round(t) || len(f.book.all()) != 0 || len(actions(t, f.app, id)) != 1 {
		t.Fatalf("a worker without the key acted on the task: said %v, audit %v", f.book.all(), actions(t, f.app, id))
	}
}
func (f workerFixture) mustState(t *testing.T, id string) string {
	t.Helper()
	state, _ := f.state(t, id)
	return state
}

func TestTheCodeIsWrittenToTheLogOnceAndAgainAfterARestart(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	id := f.askThirdTier(t)
	f.round(t)
	if state, _ := f.state(t, id); state != worktask.StateAwaitingCode {
		t.Fatalf("state: %s", state)
	}
	lines := f.book.all()
	if len(lines) != 1 || !strings.Contains(lines[0], "retire the old key") || !strings.Contains(lines[0], "valid 30 minutes") {
		t.Fatalf("the line: %v", lines)
	}
	first := f.book.code(t)
	f.round(t)
	f.round(t)
	if len(f.book.all()) != 1 {
		t.Fatalf("the code was written on every round: %v", f.book.all())
	}
	// A new process of the worker, with the same key, says it again, and it is the same code.
	book := &logbook{}
	restarted := worktask.NewWorker(f.owner, testKinds(t, finishes()), uuid.New(), keyed("k"), book.say, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := restarted.Round(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(book.all()) != 1 || book.code(t) != first {
		t.Fatalf("after a restart: %v, want the code %s", book.all(), first)
	}
}

func TestARightCodeSealsTheTaskAndItRuns(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	id := f.askThirdTier(t)
	f.round(t)
	if err := f.service.EnterCode(context.Background(), admin, uuid.MustParse(id), f.book.code(t)); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if state, _ := f.state(t, id); state != worktask.StateDone {
		t.Fatalf("task after the right code: %s", state)
	}
	var seal int
	var entered *string
	if err := f.owner.QueryRow(context.Background(), `SELECT length(seal), code_entered FROM ops.tasks WHERE id = $1`, id).Scan(&seal, &entered); err != nil {
		t.Fatal(err)
	}
	if seal != 32 || entered != nil {
		t.Fatalf("the seal is %d bytes and the code left is %v", seal, entered)
	}
	want := []string{worktask.ActionCodeEntered, worktask.ActionConfirmed, worktask.ActionDone, worktask.ActionRequested, worktask.ActionStarted}
	if got := actions(t, f.app, id); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("audit: %v, want %v", got, want)
	}
}

func TestAWrongCodeCostsATryAndThreeEndTheTask(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	id := f.askThirdTier(t)
	f.round(t)
	for try := 1; try <= 3; try++ {
		noError(t, f.service.EnterCode(context.Background(), admin, uuid.MustParse(id), "00000-00000"))
		f.round(t)
		f.wantStateAfterWrongCodes(t, id, try)
	}
	got := strings.Join(actions(t, f.app, id), ",")
	if strings.Count(got, worktask.ActionCodeWrong) != 2 || !strings.Contains(got, worktask.ActionRefused) || strings.Contains(got, worktask.ActionStarted) {
		t.Fatalf("audit: %s", got)
	}
}

// wantStateAfterWrongCodes checks the task after the given number of wrong codes: it waits for the
// next one with a word about the last, until the third ends it refused.
func (f workerFixture) wantStateAfterWrongCodes(t *testing.T, id string, wrong int) {
	t.Helper()
	state, step := f.state(t, id)
	switch {
	case wrong < 3 && (state != worktask.StateAwaitingCode || !strings.Contains(step, "wrong")):
		t.Fatalf("after %d wrong codes: %s %q", wrong, state, step)
	case wrong == 3 && state != worktask.StateRefused:
		t.Fatalf("after three wrong codes: %s %q", state, step)
	}
}

func TestACodeThatWaitedTooLongEndsTheTaskRefused(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	id := f.askThirdTier(t)
	f.round(t)
	if _, err := f.owner.Exec(context.Background(), `UPDATE ops.tasks SET code_shown_at = now() - interval '31 minutes' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if state, step := f.state(t, id); state != worktask.StateRefused || !strings.Contains(step, "30 minutes") {
		t.Fatalf("task: %s %q", state, step)
	}
}

// A code that was entered in time stays good, however late the worker reads the task: the worker
// does one task at a time, and a task that ran first must not turn a right code into a refusal
// (D44). The time of the entry is the database's.
func TestACodeEnteredInTimeIsNotLostToATaskThatRanFirst(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	id := f.askThirdTier(t)
	f.round(t)
	noError(t, f.service.EnterCode(context.Background(), admin, uuid.MustParse(id), f.book.code(t)))
	f.asOwner(t, `UPDATE ops.tasks SET code_shown_at = now() - interval '40 minutes', code_entered_at = now() - interval '35 minutes' WHERE id = $1`, id)
	f.round(t)
	if state, step := f.state(t, id); state != worktask.StateDone {
		t.Fatalf("a code entered five minutes after it was shown, read after forty: %s %q", state, step)
	}
}

// A code entered after it ran out is refused, however soon the worker reads it.
func TestACodeEnteredAfterItRanOutIsRefused(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	id := f.askThirdTier(t)
	f.round(t)
	noError(t, f.service.EnterCode(context.Background(), admin, uuid.MustParse(id), f.book.code(t)))
	f.asOwner(t, `UPDATE ops.tasks SET code_shown_at = now() - interval '40 minutes', code_entered_at = now() - interval '2 minutes' WHERE id = $1`, id)
	f.round(t)
	if state, step := f.state(t, id); state != worktask.StateRefused || !strings.Contains(step, "30 minutes") {
		t.Fatalf("a code entered after thirty minutes: %s %q", state, step)
	}
}

// The seal binds the id, the kind and the params: a task whose params change after the code was
// right stops at its next step and changes nothing more (CSL-431).
func TestATaskWhoseParamsChangeAfterConfirmationStopsAtItsNextStep(t *testing.T) {
	var stepErr error
	var f workerFixture
	f = newWorkerFixture(t, keyed("k"), func(ctx context.Context, r *worktask.Running) error {
		if err := r.Step(ctx, "first step"); err != nil {
			return err
		}
		if _, err := f.owner.Exec(ctx, `UPDATE ops.tasks SET params = '{"direction":"lower","years":0}' WHERE id = $1`, r.ID.String()); err != nil {
			return err
		}
		stepErr = r.Step(ctx, "second step")
		return stepErr
	})
	id := f.askThirdTier(t)
	f.round(t)
	if err := f.service.EnterCode(context.Background(), admin, uuid.MustParse(id), f.book.code(t)); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if !errors.Is(stepErr, worktask.ErrClaimLost) {
		t.Fatalf("the second step: %v, want the claim lost", stepErr)
	}
	state, step := f.state(t, id)
	if state != worktask.StateRefused || !strings.Contains(step, "second step") {
		t.Fatalf("task: %s %q", state, step)
	}
}

// A seal that holds does not stop a task whose params the database spells in its own way: the
// check reads them back and compares them in the form the seal was made over.
func TestASealHoldsThroughEveryStepOfATaskWithParams(t *testing.T) {
	steps := 0
	f := newWorkerFixture(t, keyed("k"), func(ctx context.Context, r *worktask.Running) error {
		for _, s := range []string{"one", "two", "three"} {
			if err := r.Step(ctx, s); err != nil {
				return err
			}
			steps++
		}
		return nil
	})
	id := f.askThirdTier(t)
	f.round(t)
	if err := f.service.EnterCode(context.Background(), admin, uuid.MustParse(id), f.book.code(t)); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if state, step := f.state(t, id); state != worktask.StateDone || steps != 3 {
		t.Fatalf("task: %s %q after %d steps", state, step, steps)
	}
}

// A worker never runs a task of the third tier that has no seal, whatever its state says: the
// state column alone is not the proof (CSL-431).
func TestATaskOfTheThirdTierWithoutASealIsNeverRun(t *testing.T) {
	ran := false
	f := newWorkerFixture(t, keyed("k"), func(context.Context, *worktask.Running) error { ran = true; return nil })
	id := f.askThirdTier(t)
	if _, err := f.owner.Exec(context.Background(), `UPDATE ops.tasks SET state = 'confirmed' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if ran {
		t.Fatal("a task without a seal ran")
	}
	if state, _ := f.state(t, id); state != worktask.StateRefused {
		t.Fatalf("task: %s", state)
	}
}

// A task of a kind this worker does not list, from a release that has other kinds, is left for a
// worker that does: in a rolling upgrade an old worker would otherwise end the new kind for good.
// It does not hold back the task behind it either (D39).
func TestATaskOfAKindThisWorkerDoesNotKnowIsLeftAloneAndDoesNotHoldBackTheNext(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	id := uuid.NewString()
	if _, err := f.owner.Exec(context.Background(), `INSERT INTO ops.tasks (id, kind, tier, state) VALUES ($1, 'from_a_later_release', 1, 'requested')`, id); err != nil {
		t.Fatal(err)
	}
	next := f.mustRequest(t, "probe", `{}`, worktask.Proof{})
	if !f.round(t) || f.mustState(t, next.ID) != worktask.StateDone {
		t.Fatalf("the task behind the unknown kind: %s", f.mustState(t, next.ID))
	}
	if f.round(t) {
		t.Fatal("the worker acted on a kind it does not list")
	}
	if state, step := f.state(t, id); state != worktask.StateRequested || step != "" || len(actions(t, f.app, id)) != 0 {
		t.Fatalf("task: %s %q, audit %v, want it left as it was", state, step, actions(t, f.app, id))
	}
}

// A kind this worker lists but has no way to run is left alone too: the worker reports no
// capability for it, so another worker takes it (D39).
func TestATaskOfAKindThisWorkerCannotRunIsLeftAlone(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), nil)
	task := f.mustRequest(t, "probe", `{}`, worktask.Proof{})
	if f.round(t) || f.mustState(t, task.ID) != worktask.StateRequested {
		t.Fatalf("a task this worker cannot run: %s", f.mustState(t, task.ID))
	}
	if got := f.w.Capabilities(true); len(got) != 0 {
		t.Fatalf("capabilities of a worker that runs nothing: %v", got)
	}
}

// A task that waits for its code holds nobody back: while it waits, the worker does the task behind
// it, and it comes back to the code when the code is entered or has waited too long (D40).
func TestATaskWaitingForItsCodeDoesNotHoldBackTheNext(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	waiting := f.askThirdTier(t)
	f.round(t)
	next := f.mustRequest(t, "probe", `{}`, worktask.Proof{})
	if !f.round(t) || f.mustState(t, next.ID) != worktask.StateDone {
		t.Fatalf("the task behind the one that waits for its code: %s", f.mustState(t, next.ID))
	}
	if f.mustState(t, waiting) != worktask.StateAwaitingCode {
		t.Fatalf("the task that waits for its code: %s", f.mustState(t, waiting))
	}
	if f.round(t) {
		t.Fatal("a round with nothing but a task that waits for its code did something")
	}
}

// A restarted worker says the code of a waiting task again, and the next round does the task
// behind it (CSL-910, D40).
func TestARestartedWorkerSaysTheCodeAndThenDoesTheTaskBehindIt(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	f.askThirdTier(t)
	f.round(t)
	next := f.mustRequest(t, "probe", `{}`, worktask.Proof{})
	book := &logbook{}
	restarted := worktask.NewWorker(f.owner, testKinds(t, finishes()), uuid.New(), keyed("k"), book.say, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for round := range 2 {
		did, err := restarted.Round(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !did {
			t.Fatalf("round %d of a restarted worker did nothing, though it said a code or ran a task", round+1)
		}
	}
	if len(book.all()) != 1 || f.mustState(t, next.ID) != worktask.StateDone {
		t.Fatalf("after two rounds of a restarted worker: said %v, the task behind: %s", book.all(), f.mustState(t, next.ID))
	}
}

// The wait for a code ends at its limit even when other tasks are open: the worker reads the task
// that waited too long, though it skips one that still waits (D40).
func TestACodeThatWaitedTooLongEndsTheTaskWhileAnotherIsOpen(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	id := f.askThirdTier(t)
	f.round(t)
	f.mustRequest(t, "probe", `{}`, worktask.Proof{})
	f.asOwner(t, `UPDATE ops.tasks SET code_shown_at = now() - interval '31 minutes' WHERE id = $1`, id)
	f.round(t)
	if state, _ := f.state(t, id); state != worktask.StateRefused {
		t.Fatalf("a code that waited too long: %s", state)
	}
}

// The worker judges the tier again: a request that says tier 1 for a kind whose params need the
// third is held to the third, so a forged column does not lower the bar (CSL-453).
func TestTheWorkerJudgesTheTierAgainAndIgnoresTheColumn(t *testing.T) {
	ran := false
	f := newWorkerFixture(t, keyed("k"), func(context.Context, *worktask.Running) error { ran = true; return nil })
	id := uuid.NewString()
	if _, err := f.owner.Exec(context.Background(), `INSERT INTO ops.tasks (id, kind, params, tier, state) VALUES ($1, 'retire', '{"direction":"lower"}', 1, 'requested')`, id); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if ran {
		t.Fatal("a task judged as the first tier by its column ran without a code")
	}
	if state, _ := f.state(t, id); state != worktask.StateAwaitingCode {
		t.Fatalf("task: %s, want it to wait for a code", state)
	}
}

// A task with a date waits for it (CSL-535).
func TestATaskThatWaitsForItsDateIsNotTakenEarly(t *testing.T) {
	f := newWorkerFixture(t, keyed("k"), finishes())
	task, err := f.request(t, "probe", `{}`, worktask.Proof{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.owner.Exec(context.Background(), `UPDATE ops.tasks SET not_before = now() + interval '1 hour' WHERE id = $1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if f.round(t) {
		t.Fatal("a task was taken before its date")
	}
	if _, err := f.owner.Exec(context.Background(), `UPDATE ops.tasks SET not_before = now() - interval '1 second' WHERE id = $1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if !f.round(t) {
		t.Fatal("a task was not taken at its date")
	}
}

// Progress is written at most every five seconds (CSL-441).
func TestProgressIsWrittenAtMostEveryFiveSeconds(t *testing.T) {
	var after1, after2 string
	var f workerFixture
	read := func(ctx context.Context, id string) string {
		var p *string
		if err := f.owner.QueryRow(ctx, `SELECT progress::text FROM ops.tasks WHERE id = $1`, id).Scan(&p); err != nil {
			t.Error(err)
		}
		if p == nil {
			return ""
		}
		return *p
	}
	f = newWorkerFixture(t, keyed("k"), func(ctx context.Context, r *worktask.Running) error {
		_ = r.Progress(ctx, 1, 100)
		after1 = read(ctx, r.ID.String())
		_ = r.Progress(ctx, 2, 100)
		after2 = read(ctx, r.ID.String())
		return nil
	})
	if _, err := f.request(t, "probe", `{}`, worktask.Proof{}); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if !strings.Contains(after1, `"done": 1`) || after2 != after1 {
		t.Fatalf("progress after the first call %q and the second %q", after1, after2)
	}
}
