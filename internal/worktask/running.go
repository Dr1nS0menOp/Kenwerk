// SPDX-License-Identifier: Apache-2.0

package worktask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// progressEvery is the least time between two writes of a task's progress (CSL-441): a task that
// counts thousands of values must not write thousands of rows.
const progressEvery = 5 * time.Second

// Running is a task while the worker runs it. A kind says where it is with Step, how far with
// Progress, and what came of it with SetResult; the worker records them, and ends the task when
// Run returns.
type Running struct {
	ID     uuid.UUID
	Kind   string
	Params Params

	w            *Worker
	row          row
	tier         Tier
	step         string
	result       json.RawMessage
	lastProgress time.Time
}

// Step records the step the task is at, in words that name no path, address or secret (CSL-443),
// and checks first that the task is still this worker's and, for a task of the third tier, that its
// seal still holds (CSL-431). A task whose params changed after it was confirmed ends refused, and
// Step returns ErrClaimLost so Run stops.
func (r *Running) Step(ctx context.Context, step string) error {
	r.step = step
	var params Params
	var seal []byte
	err := r.w.owner.QueryRow(ctx, `UPDATE ops.tasks SET step = $3 WHERE id = $1 AND claimed_by = $2 AND state = $4
		RETURNING params, seal`, r.ID, r.w.id, clip(step), StateRunning).Scan(&params, &seal)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrClaimLost
	}
	if err != nil {
		return fmt.Errorf("worktask: record the step: %w", err)
	}
	if r.tier == TierCode {
		// The database hands params back in its own spelling; the seal was made over the canonical one.
		canon, err := Canonical(params)
		if err != nil {
			return fmt.Errorf("worktask: read the params: %w", err)
		}
		held := r.row
		held.Params, held.Seal = canon, seal
		if !r.w.sealHolds(held, canon) {
			if err := r.w.refuse(ctx, held, "the request changed after it was confirmed; it stopped before "+step); err != nil {
				return err
			}
			return ErrClaimLost
		}
	}
	return nil
}

// Progress records how far the task is, such as 1,200 of 5,000, at most every five seconds
// (CSL-441). A call in between returns at once.
func (r *Running) Progress(ctx context.Context, done, of int64) error {
	if !r.lastProgress.IsZero() && time.Since(r.lastProgress) < progressEvery {
		return nil
	}
	r.lastProgress = time.Now()
	body, err := json.Marshal(map[string]int64{"done": done, "of": of})
	if err != nil {
		return err
	}
	tag, err := r.w.owner.Exec(ctx, `UPDATE ops.tasks SET progress = $3 WHERE id = $1 AND claimed_by = $2 AND state = $4`,
		r.ID, r.w.id, body, StateRunning)
	if err != nil {
		return fmt.Errorf("worktask: record the progress: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrClaimLost
	}
	return nil
}

// SetResult sets what the task writes into its record when it ends well, as a small JSON object
// that names no secret.
func (r *Running) SetResult(result map[string]any) error {
	body, err := json.Marshal(result)
	if err != nil {
		return err
	}
	r.result = body
	return nil
}
