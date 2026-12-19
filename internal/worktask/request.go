// SPDX-License-Identifier: Apache-2.0

package worktask

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/restore"
	"github.com/kenwerk/kenwerk/internal/worker"
)

// The audit actions of a task (CSL-440). They carry the prefix worker_task because task.* names
// the tasks of documents. The server writes requested, code_entered and cancelled; the worker
// writes the rest, in the transaction of the change.
const (
	ActionRequested   = "worker_task.requested"
	ActionCodeEntered = "worker_task.code_entered"
	ActionCodeWrong   = "worker_task.code_wrong"
	ActionConfirmed   = "worker_task.confirmed"
	ActionRefused     = "worker_task.refused"
	ActionStarted     = "worker_task.started"
	ActionDone        = "worker_task.done"
	ActionFailed      = "worker_task.failed"
	ActionCancelled   = "worker_task.cancelled"
)

// objectType is what the audit events of a task name as their object.
const objectType = "worker_task"

// Directory is what the service asks of people: what a person holds, who the administrators are,
// and the names of those who asked.
type Directory interface {
	HasGlobalPermission(ctx context.Context, person uuid.UUID, permission string) (bool, error)
	AdministratorRecipients(ctx context.Context, q db.Querier) ([]identity.Recipient, error)
	SystemAdministratorRecipients(ctx context.Context, q db.Querier) ([]identity.Recipient, error)
	DisplayNames(ctx context.Context, q db.Querier, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Mailer queues the mail of a request and of a failure. Ready says whether a mail server is in
// force now; without one nothing is queued, as mail that waits for a server would arrive days
// after the request.
type Mailer interface {
	Ready() bool
	Send(ctx context.Context, q db.Querier, m identity.AccountMail) error
}

// Service is what the server does with tasks: ask for one, enter its code, cancel it, list them
// and mail about them. The worker's half is Worker.
type Service struct {
	pool    db.Pool
	kinds   atomic.Pointer[Kinds]
	people  Directory
	mailer  Mailer
	console string
}

// NewService returns the server's half of the tasks. console is the address of the Worker
// section, which the mails link to.
func NewService(pool db.Pool, kinds Kinds, people Directory, mailer Mailer, console string) *Service {
	s := &Service{pool: pool, people: people, mailer: mailer, console: console}
	s.UseKinds(kinds)
	return s
}

// UseKinds replaces the list of kinds the service knows. A running installation never calls it;
// tests do, because no kind of task exists before waves CS3 to CS5.
func (s *Service) UseKinds(kinds Kinds) { s.kinds.Store(&kinds) }

func (s *Service) currentKinds() Kinds { return *s.kinds.Load() }

// Proof is what the person asking has shown, which the route established before the request.
type Proof struct {
	// SystemAdministrator says the person holds system administration (spec 066).
	SystemAdministrator bool
	// FreshLogin says they proved who they are less than ten minutes ago.
	FreshLogin bool
	// SecondFactor says they gave a second factor for this request.
	SecondFactor bool
}

// Holds says whether the proof is enough for the tier. A tier it does not know needs more than
// any proof gives, so an error here refuses.
func (p Proof) Holds(t Tier) bool {
	switch t {
	case TierSession:
		return true
	case TierFreshLogin:
		return p.SystemAdministrator && p.FreshLogin
	case TierCode:
		return p.SystemAdministrator && p.FreshLogin && p.SecondFactor
	}
	return false
}

// Ask is a request for a task.
type Ask struct {
	Kind   string
	Params Params
	Caller identity.Caller
	// Name is how the person asking is called in the mail to the other administrators.
	Name string
}

// Admit says whether a request for the kind could be taken now, as far as the state of the
// installation goes: a worker runs that can do it, no task of the kind is open, and the last one is
// not too recent. The route asks it before it uses a second factor, so a request that is refused
// anyway spends none (D43); Request asks again in its own transaction, which is the check that
// holds.
func (s *Service) Admit(ctx context.Context, kind string) error {
	k := s.currentKinds().Find(kind)
	if k == nil {
		return asInvalid(ErrUnknownKind)
	}
	if err := s.workerCan(ctx, kind); err != nil {
		return err
	}
	// The restore is read through its own package, which owns the table.
	latest, err := restore.Latest(ctx, s.pool)
	if err != nil {
		return err
	}
	if latest != nil && latest.Open() {
		return errRestoreOpen()
	}
	var open bool
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ops.tasks WHERE kind = $1 AND state = ANY($2))`, kind, openStates).Scan(&open)
	if IsMissingTable(err) {
		return refusedInsert(err)
	}
	if err != nil {
		return err
	}
	if open {
		return apperr.Conflict("task_open", "A task of this kind is already open.")
	}
	return tooSoon(ctx, s.pool, *k)
}

// Judge validates a request and says its tier, so the route can ask for the proof it needs before
// it asks for anything that costs the person a code. It changes nothing.
func (s *Service) Judge(kind string, params Params) (Tier, error) {
	_, tier, err := s.currentKinds().Judge(kind, params)
	return tier, asInvalid(err)
}

// asInvalid turns what a kind says about params into an answer for the person.
func asInvalid(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrUnknownKind):
		return apperr.Invalid("This release does not know that kind of task.")
	}
	if _, ok := apperr.As(err); ok {
		return err
	}
	return apperr.Invalid(err.Error())
}

// Request asks the worker for a task. It refuses an unknown kind, params the kind does not accept,
// a proof that is less than the tier needs, a second task of the kind, one asked for too soon after
// the last, and any task beside a restore. A request of the second and third tier is mailed to
// every system administrator in the same transaction (CSL-454).
func (s *Service) Request(ctx context.Context, a Ask, proof Proof) (Task, error) {
	canon, tier, err := s.currentKinds().Judge(a.Kind, a.Params)
	if err != nil {
		return Task{}, asInvalid(err)
	}
	if !proof.Holds(tier) || a.Caller.UserID == uuid.Nil {
		return Task{}, apperr.Forbidden()
	}
	kind := s.currentKinds().Find(a.Kind)
	if err := s.workerCan(ctx, a.Kind); err != nil {
		return Task{}, err
	}
	out, err := s.insertRequest(ctx, a, canon, tier, *kind)
	if err != nil {
		return Task{}, err
	}
	return s.currentKinds().show(out), nil
}

// insertRequest adds the request, its audit event and, from the second tier, its mail in one
// transaction. It takes the lock of the kind first and then reads the limit of the kind (D44).
func (s *Service) insertRequest(ctx context.Context, a Ask, canon Params, tier Tier, kind Kind) (row, error) {
	var out row
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockKind(ctx, tx, a.Kind); err != nil {
			return err
		}
		if err := tooSoon(ctx, tx, kind); err != nil {
			return err
		}
		var err error
		out, err = scanRow(tx.QueryRow(ctx, `INSERT INTO ops.tasks (id, kind, params, tier, state, requested_by)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+rowColumns, ids.New(), a.Kind, canon, int(tier), StateRequested, a.Caller.UserID))
		if err != nil {
			return refusedInsert(err)
		}
		if _, err := audit.Record(ctx, tx, a.Caller.Event(ActionRequested, objectType, out.ID.String(), "",
			map[string]any{"kind": a.Kind, "tier": int(tier), "words": kind.Words(canon)})); err != nil {
			return err
		}
		if tier < TierFreshLogin {
			return nil
		}
		return s.mailRequest(ctx, tx, a, kind.Words(canon), tier)
	})
	return out, err
}

// workerCan refuses a request no worker that runs now can do: a request nobody takes would wait
// until a person wonders why. A task of the third tier also needs a worker with the backup key,
// which a worker without it leaves out of its capabilities (CSL-433).
func (s *Service) workerCan(ctx context.Context, kind string) error {
	workers, err := worker.List(ctx, s.pool)
	if err != nil && !worker.IsMissingTable(err) {
		return err
	}
	for _, w := range workers {
		if w.Live && w.Can(CapabilityOf(kind)) {
			return nil
		}
	}
	return apperr.Conflict("no_worker", "No worker that is running can do this task. Start a worker with the keys it needs, then ask again.")
}

// refusedInsert says in words why the table refused a request.
func refusedInsert(err error) error {
	switch {
	case db.IsUniqueViolation(err):
		return apperr.Conflict("task_open", "A task of this kind is already open.")
	case isExclusion(err):
		return errRestoreOpen()
	case IsMissingTable(err):
		return apperr.Conflict("no_worker", "The database is not ready for tasks yet. Try again after the upgrade.")
	}
	return err
}

// errRestoreOpen is the answer to a request made while a restore of a backup is open, whether Admit
// saw the restore or the table refused the insert beside it.
func errRestoreOpen() error {
	return apperr.Conflict("restore_open", "A restore of a backup is open. Ask for this after it ends.")
}

// lockKind holds the lock of a kind until the end of the transaction, so two requests of a kind
// are taken one after the other and the second reads the first when it checks the limit of the
// kind (D44). The table alone cannot hold that: a task of the kind that already ended no longer
// stands in the way of the index of open tasks.
func lockKind(ctx context.Context, tx db.Querier, kind string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "ops task "+kind)
	return err
}

// tooSoon refuses a request within the limit of its kind of the last one that was not cancelled
// (CSL-408), and says when the next may be made.
func tooSoon(ctx context.Context, tx db.Querier, k Kind) error {
	if k.Every <= 0 {
		return nil
	}
	var next *time.Time
	err := tx.QueryRow(ctx, `SELECT max(requested_at) + make_interval(secs => $2) FROM ops.tasks
		WHERE kind = $1 AND state <> $3`, k.Name, k.Every.Seconds(), StateCancelled).Scan(&next)
	if err != nil {
		return err
	}
	var now time.Time
	// The clock, as requested_at is: a request that waited for the lock of its kind started its
	// transaction before the one it waited for added its row.
	if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		return err
	}
	if next != nil && next.After(now) {
		return apperr.Busy(fmt.Sprintf("This kind of task can be asked for again at %s.", next.UTC().Format("2006-01-02 15:04 UTC")))
	}
	return nil
}

// EnterCode stores the code a person read in the worker's log, beside the task that waits for it.
// The worker compares it in its next round, and the code is never recorded in the audit log. Only
// a system administrator may enter it; the route checks that before this runs (CSL-945).
func (s *Service) EnterCode(ctx context.Context, c identity.Caller, id uuid.UUID, code string) error {
	clean, ok := restore.CleanCode(code)
	if !ok {
		return apperr.Invalid(fmt.Sprintf("A confirmation code has %d digits, such as 12345-67890.", restore.CodeDigits))
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var kind string
		err := tx.QueryRow(ctx, `UPDATE ops.tasks SET code_entered = $2
			WHERE id = $1 AND state = $3 AND code_shown_at IS NOT NULL AND code_entered IS NULL RETURNING kind`,
			id, clean, StateAwaitingCode).Scan(&kind)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.Conflict("no_code_awaited",
				"No task waits for a confirmation code, or the last one entered has not been checked yet.")
		}
		if err != nil {
			return err
		}
		_, err = audit.Record(ctx, tx, c.Event(ActionCodeEntered, objectType, id.String(), "", map[string]any{"kind": kind}))
		return err
	})
}

// Cancel takes a task back before it runs; a task that began cannot be taken back, and one that
// ended or was cancelled already is not found as open. Any administrator may cancel, so the other
// administrators are a check on one stolen session (CSL-454, D29). A task cancelled leaves nothing
// changed, and its record stays (CSL-455).
func (s *Service) Cancel(ctx context.Context, c identity.Caller, id uuid.UUID, reason string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		cancelled, err := cancelOne(ctx, tx, c, `WHERE id = $1`, id, reason)
		if err != nil {
			return err
		}
		if cancelled == 0 {
			return apperr.Conflict("task_begun", "No such task waits to run; one that began cannot be taken back.")
		}
		return nil
	})
}

// CancelOf cancels every task the person asked for that has not begun to run, such as when they are
// disabled or their account ended (CSL-946). It reports how many.
func (s *Service) CancelOf(ctx context.Context, person uuid.UUID, reason string) (int, error) {
	var n int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		n, err = cancelOne(ctx, tx, identity.SystemCaller("worktask"), `WHERE requested_by = $1`, person, reason)
		return err
	})
	if IsMissingTable(err) {
		return 0, nil
	}
	return n, err
}

// cancelOne moves the tasks that where picks and that have not begun to run to cancelled, and
// records each in the audit log. The condition on the state is part of the statement, so a task
// the worker took in between is left alone; the trigger of the table allows nothing else.
func cancelOne(ctx context.Context, tx pgx.Tx, c identity.Caller, where string, arg any, reason string) (int, error) {
	rows, err := tx.Query(ctx, `UPDATE ops.tasks SET state = $2 `+where+` AND state IN ($3, $4, $5)
		RETURNING id, kind, state`, arg, StateCancelled, StateRequested, StateAwaitingCode, StateConfirmed)
	if err != nil {
		return 0, err
	}
	type cancelled struct {
		id   uuid.UUID
		kind string
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (cancelled, error) {
		var x cancelled
		var state string
		err := r.Scan(&x.id, &x.kind, &state)
		return x, err
	})
	if err != nil {
		return 0, err
	}
	for _, x := range list {
		details := map[string]any{"kind": x.kind}
		if reason != "" {
			details["reason"] = reason
		}
		if _, err := audit.Record(ctx, tx, c.Event(ActionCancelled, objectType, x.id.String(), "", details)); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}
