// SPDX-License-Identifier: Apache-2.0

package worktask

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/restore"
)

// The purposes of the code and the seal of a task, kept apart from every other use of the backup
// key (CSL-430, CSL-431).
const (
	codePurpose = "kenwerk task code v1"
	sealPurpose = "kenwerk task seal v1"

	// readAtMost is the longest the read of the open tasks may take.
	readAtMost = 5 * time.Minute
)

// Worker is the worker's half of the tasks: it reads the oldest open task each round, shows the
// code of one of the third tier, checks the code that came back, seals it, and runs it with a
// context that ends with its limit. It writes as the owner of the tables, so a compromised
// application process, which may only add a request and cancel one, cannot make it act without
// the code (spec 070).
type Worker struct {
	owner db.Pool
	kinds Kinds
	id    uuid.UUID
	// gate makes the code and the seal from the backup key; without the key it holds none.
	gate restore.Gate
	// say writes a line to the log at every level: the code a person types into the console.
	say func(line string)
	log *slog.Logger
	// shown are the tasks whose code this process wrote to its log, so a code is written again
	// after a restart and not on every round (CSL-910).
	shown map[uuid.UUID]bool
}

// NewWorker returns the worker's half. owner must be the owner of the tables.
func NewWorker(owner db.Pool, kinds Kinds, id uuid.UUID, gate restore.Gate, say func(string), log *slog.Logger) *Worker {
	return &Worker{owner: owner, kinds: kinds, id: id, gate: gate, say: say, log: log, shown: map[uuid.UUID]bool{}}
}

// CapabilityOf is the capability a worker reports for a kind of task. The prefix keeps a kind
// from sharing a name with the duties of spec 118, such as backup.
func CapabilityOf(kind string) string { return "task:" + kind }

// Capabilities lists the kinds this worker can run, as capabilities: those with a Run, and, when
// it holds no backup key, only those that never need a code (CSL-433).
func (w *Worker) Capabilities(holdsKey bool) []string {
	out := []string{}
	for _, name := range w.runnableKinds(holdsKey) {
		out = append(out, CapabilityOf(name))
	}
	return out
}

// runnableKinds names the kinds this worker lists and can run. A worker takes no other task: one
// of a kind it does not list, such as a kind of a later release in a rolling upgrade, or one that
// needs a code it cannot make, is left to a worker that can, and never ended for being unknown
// (D39).
func (w *Worker) runnableKinds(holdsKey bool) []string {
	out := []string{}
	for _, name := range w.kinds.Names() {
		k := w.kinds.Find(name)
		if k.Run == nil || (k.Highest == TierCode && !holdsKey) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// system is who the audit log names for what the worker does.
var system = identity.SystemCaller("worker")

// Round reads the oldest open task and does what its state asks: refuse it, show its code, check
// the code that came back, or run it. It reports whether it did anything, so the loop goes on at
// once after a task, and the one statement of an idle round is the read (CSL-700).
func (w *Worker) Round(ctx context.Context) (bool, error) {
	t, now, found, err := w.oldestOpen(ctx)
	if IsMissingTable(err) || !found {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("worktask: read the oldest open task: %w", err)
	}
	k := w.kinds.Find(t.Kind)
	if k == nil {
		// The read asks only for kinds this worker lists; this guards a change of that read.
		return false, nil
	}
	canon, tier, err := w.kinds.Judge(t.Kind, t.Params)
	if err != nil {
		return true, w.refuse(ctx, t, "the request holds params this worker does not accept")
	}
	return w.act(ctx, t, *k, canon, tier, now)
}

// act does what the state of the task asks, judged by the tier the worker worked out itself.
func (w *Worker) act(ctx context.Context, t row, k Kind, canon Params, tier Tier, now time.Time) (bool, error) {
	switch {
	case t.State == StateRequested && tier == TierCode:
		return true, w.showCode(ctx, t, k, canon)
	case t.State == StateAwaitingCode:
		return w.checkCode(ctx, t, k, canon, now)
	case t.State == StateRequested && tier < TierCode:
		return w.run(ctx, t, k, canon, tier)
	case t.State == StateConfirmed || t.State == StateRunning:
		return w.run(ctx, t, k, canon, tier)
	}
	return false, nil
}

// oldestOpen reads the oldest task of a kind this worker can run that has not ended and is neither
// waiting for a date, nor held by a claim within the limit of its kind, nor waiting for a person to
// enter its code, with the database's time. One statement, by the index of open tasks, so with
// nothing open an idle round costs one probe (CSL-700, CSL-905).
func (w *Worker) oldestOpen(ctx context.Context) (row, time.Time, bool, error) {
	// A read behind a lock or on a connection that went silent would else hold every round, and the
	// backups with them.
	ctx, cancel := context.WithTimeout(ctx, readAtMost)
	defer cancel()
	rows, err := w.owner.Query(ctx, `SELECT `+rowColumns+`, now() FROM ops.tasks
		WHERE state = ANY($1) AND kind = ANY($2) AND (not_before IS NULL OR not_before <= now())
		ORDER BY requested_at, id`, openStates, w.runnableKinds(w.gate.HoldsKey()))
	if err != nil {
		return row{}, time.Time{}, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var t row
		var now time.Time
		if err := rows.Scan(append(t.scanTargets(), &now)...); err != nil {
			return row{}, time.Time{}, false, err
		}
		if w.heldByAnother(t, now) || w.waitsForItsCode(t, now) {
			continue
		}
		return t, now, true, nil
	}
	return row{}, time.Time{}, false, rows.Err()
}

// waitsForItsCode says whether the task waits for a person to enter its code and this worker has
// nothing to do for it until then: it wrote the code to its log, and the code has not run out.
// Such a task does not hold back the tasks behind it (D40); a task whose code ran out, or one this
// process has not written the code of yet, is still read.
func (w *Worker) waitsForItsCode(t row, now time.Time) bool {
	return t.State == StateAwaitingCode && t.CodeEntered == nil && w.shown[t.ID] &&
		t.CodeShownAt != nil && now.Sub(*t.CodeShownAt) < CodeLifetime
}

// heldByAnother says whether a claim that has not lapsed holds the task. The claim of this very
// worker lapses as any other's: a task this process was running when it was cut short is taken
// again after the limit, never at once (CSL-407, CSL-901).
func (w *Worker) heldByAnother(t row, now time.Time) bool {
	if t.ClaimedAt == nil || t.State != StateRunning {
		return false
	}
	limit := time.Hour
	if k := w.kinds.Find(t.Kind); k != nil {
		limit = k.Limit
	}
	return now.Sub(*t.ClaimedAt) < limit
}

// refuse ends a task that changed nothing, and records why (CSL-455). It is the one road out of
// every check that fails, so every refusal is an audit event.
func (w *Worker) refuse(ctx context.Context, t row, reason string) error {
	return w.end(ctx, t, StateRefused, reason, ActionRefused, audit.ResultFailure)
}

// end moves an open task to a final state with the step that says why, and writes the audit event
// of the change in the same transaction. A task another worker already ended is left alone.
func (w *Worker) end(ctx context.Context, t row, state, step, action, result string) error {
	return pgx.BeginFunc(ctx, w.owner, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE ops.tasks SET state = $2, step = $3, finished_at = now(), code_entered = NULL
			WHERE id = $1 AND state = ANY($4)`, t.ID, state, clip(step), openStates)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		e := system.Event(action, objectType, t.ID.String(), "", map[string]any{"kind": t.Kind, "step": clip(step)})
		e.Result = result
		_, err = audit.Record(ctx, tx, e)
		return err
	})
}

// clip keeps a step to what the table holds.
func clip(s string) string {
	if r := []rune(s); len(r) > 300 {
		return string(r[:300])
	}
	return s
}

// showCode makes the code of a task of the third tier and writes it to the worker's log, in words
// that say what will happen (CSL-430, CSL-432). A worker without the backup key never reads such a
// task (D39).
func (w *Worker) showCode(ctx context.Context, t row, k Kind, params Params) error {
	var shown bool
	err := pgx.BeginFunc(ctx, w.owner, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE ops.tasks SET state = $2, code_shown_at = now(),
				step = 'waiting for the confirmation code from the log of the worker'
			WHERE id = $1 AND state = $3`, t.ID, StateAwaitingCode, StateRequested)
		shown = err == nil && tag.RowsAffected() == 1
		return err
	})
	if err != nil || !shown {
		return err
	}
	w.sayCode(t.ID, k.Words(params), w.gate.CodeOf(codePurpose, message(t.ID, t.Kind, params)))
	return nil
}

// sayCode writes the line a person reads, and notes that this process did.
func (w *Worker) sayCode(id uuid.UUID, words, code string) {
	w.say(fmt.Sprintf("To %s, enter this confirmation code in the console: %s (valid %d minutes)",
		words, code, int(CodeLifetime.Minutes())))
	w.shown[id] = true
}

// checkCode compares the code a person entered, in constant time, and seals the task when it is
// right. A wrong code costs one of three tries, and a code that waited too long ends the task
// (CSL-430). A worker that restarted while a code waits writes its line again, with the same code
// (CSL-910); after that it skips the task until the code is entered or runs out (D40).
func (w *Worker) checkCode(ctx context.Context, t row, k Kind, params Params, now time.Time) (bool, error) {
	switch {
	case codeRanOut(t, now):
		return true, w.refuse(ctx, t, fmt.Sprintf("no confirmation code was entered within %d minutes; nothing was changed",
			int(CodeLifetime.Minutes())))
	case t.CodeEntered == nil:
		if w.shown[t.ID] {
			return false, nil
		}
		w.sayCode(t.ID, k.Words(params), w.gate.CodeOf(codePurpose, message(t.ID, t.Kind, params)))
		return true, nil
	case !w.gate.Matches(codePurpose, message(t.ID, t.Kind, params), *t.CodeEntered):
		return true, w.codeWrong(ctx, t)
	}
	seal := w.gate.Seal(sealPurpose, message(t.ID, t.Kind, params))
	confirmed, err := w.confirm(ctx, t, seal)
	if err != nil || !confirmed {
		return confirmed, err
	}
	t.State, t.Seal = StateConfirmed, seal
	return w.run(ctx, t, k, params, TierCode)
}

// codeRanOut says whether the code of the task is no longer good. A code that was entered is judged
// at the time of its entry, which the database wrote, so a task that ran first and kept this one
// waiting past the lifetime does not turn a right code into a refusal (D44); a code not entered yet
// is judged at the time of the read.
func codeRanOut(t row, now time.Time) bool {
	if t.CodeShownAt == nil {
		return false
	}
	judgedAt := now
	if t.CodeEntered != nil && t.CodeEnteredAt != nil {
		judgedAt = *t.CodeEnteredAt
	}
	return judgedAt.Sub(*t.CodeShownAt) >= CodeLifetime
}

// confirm seals the task and moves it to confirmed, recording who confirmed what.
func (w *Worker) confirm(ctx context.Context, t row, seal []byte) (bool, error) {
	var done bool
	err := pgx.BeginFunc(ctx, w.owner, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE ops.tasks SET state = $2, seal = $3, code_entered = NULL, step = 'confirmed'
			WHERE id = $1 AND state = $4 AND code_entered IS NOT NULL`, t.ID, StateConfirmed, seal, StateAwaitingCode)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		done = true
		_, err = audit.Record(ctx, tx, system.Event(ActionConfirmed, objectType, t.ID.String(), "", map[string]any{"kind": t.Kind}))
		return err
	})
	return done, err
}

// codeWrong counts a wrong code and, at the last try, ends the task refused.
func (w *Worker) codeWrong(ctx context.Context, t row) error {
	wrong := t.WrongCodes + 1
	if wrong >= Tries {
		return w.refuse(ctx, t, fmt.Sprintf("%d wrong confirmation codes; nothing was changed", wrong))
	}
	return pgx.BeginFunc(ctx, w.owner, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE ops.tasks SET code_entered = NULL, wrong_codes = $2, step = $3
			WHERE id = $1 AND state = $4`, t.ID, wrong, fmt.Sprintf("the confirmation code was wrong; %d tries left", Tries-wrong), StateAwaitingCode)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		e := system.Event(ActionCodeWrong, objectType, t.ID.String(), "", map[string]any{"kind": t.Kind, "try": wrong})
		e.Result = audit.ResultFailure
		_, err = audit.Record(ctx, tx, e)
		return err
	})
}

// sealHolds says whether the seal on the row is the seal of its id, kind and params now.
func (w *Worker) sealHolds(t row, params Params) bool {
	return w.gate.HoldsKey() && len(t.Seal) > 0 && hmac.Equal(t.Seal, w.gate.Seal(sealPurpose, message(t.ID, t.Kind, params)))
}

// ErrClaimLost means another worker took the task, or it ended, while this one worked on it.
var ErrClaimLost = errors.New("worktask: the task is no longer this worker's")

// run claims the task and runs it with a context that ends with the limit of its kind. A task of
// the third tier runs only with a seal that holds, and every step checks it again (CSL-431). A
// task cut short ends failed with the step it was in (CSL-423); one cut short because the worker
// stops keeps its claim, which lapses, and is taken again (CSL-901).
func (w *Worker) run(ctx context.Context, t row, k Kind, params Params, tier Tier) (bool, error) {
	if tier == TierCode && !w.sealHolds(t, params) {
		return true, w.refuse(ctx, t, "the request changed after it was confirmed, or its seal is missing; nothing was changed")
	}
	claimed, err := w.claim(ctx, t, k)
	if err != nil || claimed == nil {
		return claimed != nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, k.Limit)
	defer cancel()
	running := &Running{w: w, row: *claimed, ID: t.ID, Kind: t.Kind, Params: params, tier: tier, step: "starting"}
	runErr := runKind(runCtx, k, running)
	if runErr != nil && ctx.Err() != nil {
		return true, ctx.Err()
	}
	err = w.finish(ctx, running, runErr, runCtx.Err())
	if errors.Is(err, ErrClaimLost) {
		// Another worker or a refusal already wrote the end of this task; it is recorded there.
		w.log.Warn("a task of the worker was no longer its own", "kind", t.Kind, "task", t.ID)
		return true, nil
	}
	return true, err
}

// runKind runs the kind and turns a panic of a kind into an error, so one kind that breaks does
// not take the loop with it.
func runKind(ctx context.Context, k Kind, r *Running) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("the kind %s broke: %v", k.Name, p)
		}
	}()
	return k.Run(ctx, r)
}

// claim takes the task in one statement that skips a row another worker holds (CSL-407). A
// claim older than the limit of the kind is taken again.
func (w *Worker) claim(ctx context.Context, t row, k Kind) (*row, error) {
	var out *row
	err := pgx.BeginFunc(ctx, w.owner, func(tx pgx.Tx) error {
		c, err := scanRow(tx.QueryRow(ctx, `UPDATE ops.tasks SET state = $3, claimed_by = $2, claimed_at = now(),
				step = 'starting', progress = NULL
			WHERE id = (SELECT id FROM ops.tasks WHERE id = $1 AND state = ANY($4)
				AND (claimed_at IS NULL OR state <> $3 OR claimed_at < now() - make_interval(secs => $5))
				FOR UPDATE SKIP LOCKED)
			RETURNING `+rowColumns, t.ID, w.id, StateRunning, openStates, k.Limit.Seconds()))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		out = &c
		_, err = audit.Record(ctx, tx, system.Event(ActionStarted, objectType, t.ID.String(), "", map[string]any{"kind": t.Kind}))
		return err
	})
	return out, err
}

// finish records how the run ended: done, or failed with the step it was in. Only the worker that
// still holds the claim writes it.
func (w *Worker) finish(ctx context.Context, r *Running, runErr, limitErr error) error {
	state, action, result, step := StateDone, ActionDone, audit.ResultSuccess, r.step
	if runErr != nil {
		state, action, result = StateFailed, ActionFailed, audit.ResultFailure
		step = "failed while " + r.step
		switch {
		case errors.Is(limitErr, context.DeadlineExceeded):
			step = "ran past its limit while " + r.step
		case errors.Is(runErr, ErrClaimLost):
			return runErr
		}
		w.log.Warn("a task of the worker failed", "kind", r.Kind, "task", r.ID, "step", r.step, "error", runErr)
	}
	return pgx.BeginFunc(ctx, w.owner, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE ops.tasks SET state = $3, step = $4, finished_at = now(), code_entered = NULL,
				result = COALESCE($5::jsonb, result)
			WHERE id = $1 AND state = $6 AND claimed_by = $2`, r.ID, w.id, state, clip(step), []byte(r.result), StateRunning)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrClaimLost
		}
		e := system.Event(action, objectType, r.ID.String(), "", map[string]any{"kind": r.Kind, "step": clip(step)})
		e.Result = result
		_, err = audit.Record(ctx, tx, e)
		return err
	})
}

// Clean removes the tasks that ended more than KeepFinished ago, by the database's clock. An open
// task, and one that waits for its date, is never removed (CSL-444, CSL-921).
func (w *Worker) Clean(ctx context.Context) (int64, error) {
	tag, err := w.owner.Exec(ctx, `DELETE FROM ops.tasks WHERE finished_at IS NOT NULL
		AND finished_at < now() - make_interval(secs => $1) AND state = ANY($2)`, KeepFinished.Seconds(),
		[]string{StateDone, StateFailed, StateRefused, StateCancelled})
	if IsMissingTable(err) {
		return 0, nil
	}
	return tag.RowsAffected(), err
}
