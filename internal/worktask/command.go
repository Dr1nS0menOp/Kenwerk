// SPDX-License-Identifier: Apache-2.0

package worktask

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/restore"
)

// commandCaller is who the audit log names for a task asked for from the command line.
var commandCaller = identity.SystemCaller("cli")

// AskByCommand asks for a task from the command line, for an operator who has the machine and no
// console (CSL-434). Shell access to the worker is more than the console's proofs, so none is
// asked, and the audit log says the request came from the command line. A task of the third tier is
// asked for inside the worker, which holds the backup key and fills in the confirmation code itself;
// without that key the request is refused, because no code could be made. Like the restore asked for
// this way, it sends no mail: the worker has no keyring to send with.
func (w *Worker) AskByCommand(ctx context.Context, kind string, params Params) (Task, error) {
	canon, tier, err := w.kinds.Judge(kind, params)
	if err != nil {
		return Task{}, asInvalid(err)
	}
	k := w.kinds.Find(kind)
	switch {
	case k.Run == nil:
		return Task{}, apperr.Invalid("This worker cannot run that kind of task.")
	case tier == TierCode && !w.gate.HoldsKey():
		return Task{}, apperr.Conflict("no_key", "This worker has no backup key, so it cannot make the confirmation code.")
	}
	var out row
	err = pgx.BeginFunc(ctx, w.owner, func(tx pgx.Tx) error {
		if err := tooSoon(ctx, tx, *k); err != nil {
			return err
		}
		id := ids.New()
		state, code := StateRequested, ""
		if tier == TierCode {
			state = StateAwaitingCode
			code, _ = restore.CleanCode(w.gate.CodeOf(codePurpose, message(id, kind, canon)))
		}
		out, err = scanRow(tx.QueryRow(ctx, `INSERT INTO ops.tasks (id, kind, params, tier, state, code_entered, code_shown_at)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), CASE WHEN $6 = '' THEN NULL ELSE now() END) RETURNING `+rowColumns,
			id, kind, canon, int(tier), state, code))
		if err != nil {
			return refusedInsert(err)
		}
		_, err = audit.Record(ctx, tx, commandCaller.Event(ActionRequested, objectType, id.String(), "",
			map[string]any{"kind": kind, "tier": int(tier), "words": k.Words(canon), "via": "command line"}))
		return err
	})
	if err != nil {
		return Task{}, err
	}
	return w.kinds.show(out), nil
}

// KindList is the kinds this worker can run, for the usage line of the command.
func (w *Worker) KindList() string {
	names := w.kinds.Names()
	if len(names) == 0 {
		return "none in this release"
	}
	return fmt.Sprint(names)
}
