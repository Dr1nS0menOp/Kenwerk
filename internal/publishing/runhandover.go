// SPDX-License-Identifier: Apache-2.0

package publishing

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// A job may run one hour, and the largest run takes longer, so a run hands the rest over to a
// fresh job between two batches, as an import does (spec 122, M5). The run stays running, with a
// heartbeat that stays fresh for HandOverLife, so no other run of its pair takes the turn while
// the fresh job waits in the queue or for a slot.

// runRowQuery reads a run as its worker reads it; $2 is uuid.Nil, for a run with no person.
const runRowQuery = `SELECT r.id, r.pair_id, COALESCE(r.actor_id, $2), r.scope, r.status, r.note, r.silent, r.batches,
		r.cancel_asked, sp.draft_space_id, r.actor_type, r.caused_by, COALESCE((r.counts->>'batch_pages')::int, 0)
	FROM release_runs r JOIN space_pairs sp ON sp.id = r.pair_id WHERE r.id = $1`

func scanRunRow(row pgx.Row) (runRow, error) {
	var r runRow
	err := row.Scan(&r.id, &r.pair, &r.actor, &r.scope, &r.status, &r.note, &r.silent, &r.batches, &r.cancelAsked, &r.draftSpace,
		&r.actorType, &r.causedBy, &r.batchPages)
	return r, err
}

// deadlineMargin is how long before the end of its job a run hands over at the latest. The
// longest batch takes seconds (decision D15 of spec 122); the margin leaves room for a slow one
// and for the hand-over itself.
const deadlineMargin = 10 * time.Minute

// jobTurn is how long one job has carried out a run, and until when the job may run.
type jobTurn struct {
	started  time.Time
	after    time.Duration
	deadline time.Time
	begun    bool
}

// newJobTurn starts the turn of a job that hands over after the given time, or sooner when the
// job's context ends first: the time a job may take counts from its claim, and the waits for a
// slot and for the pair came out of it.
func newJobTurn(ctx context.Context, after time.Duration) jobTurn {
	t := jobTurn{started: time.Now(), after: after}
	if d, ok := ctx.Deadline(); ok {
		t.deadline = d
	}
	return t
}

// due says the job should hand the run over now. A job always does one batch first, so a run
// moves on whatever the limit; a limit of zero hands over only near the job's deadline.
func (t *jobTurn) due() bool {
	if !t.begun {
		t.begun = true
		return false
	}
	if !t.deadline.IsZero() && time.Until(t.deadline) <= deadlineMargin {
		return true
	}
	return t.after > 0 && time.Since(t.started) >= t.after
}

// handOver queues a fresh job for the rest of a run, in one transaction with a heartbeat that
// stays fresh for HandOverLife, and tells it how far the twin step came.
func (s *Service) handOver(ctx context.Context, c identity.Caller, r runRow, step twinStep) error {
	lead := max(s.limits.HandOverLife-s.limits.StaleAfter, 0)
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var handedAt, handedOver time.Time
		err := tx.QueryRow(ctx, `UPDATE release_runs SET heartbeat_at = now() + $2::float8 * interval '1 second'
			WHERE id = $1 AND status = 'running' RETURNING heartbeat_at, now()`, r.id, lead.Seconds()).Scan(&handedAt, &handedOver)
		if noRows(err) {
			return nil // cancelled or closed meanwhile: nobody carries it on
		}
		if err != nil {
			return err
		}
		_, err = s.jobs.EnqueueFor(ctx, tx, JobKindRun, runPayload{RunID: r.id, Continues: true,
			TwinsAfter: step.after, TwinsDone: step.done, HandedAt: &handedAt, HandedOver: &handedOver},
			identity.Caller{UserID: r.jobOwner(), Meta: c.Meta})
		return err
	})
}

// jobOwner is who a job of the run is for: the releaser, or the person who caused a run of the
// system.
func (r runRow) jobOwner() uuid.UUID {
	switch {
	case !r.system():
		return r.actor
	case r.causedBy != nil:
		return *r.causedBy
	}
	return uuid.Nil
}

// continueTurn takes up a run that an earlier job handed over. A run that is no longer running
// was cancelled, resumed or closed meanwhile, and its new job or nobody carries it on; so is a
// run whose heartbeat is no longer the one the hand-over left, as the job of a resume carries it
// on. When the fresh job waited so long that the run looked stopped, and another run of the pair
// took the turn or a page of the pair was released meanwhile, this run stops, as one whose node
// died does, so the two never run side by side and it never writes older versions over newer
// ones (PUB-452, PUB-1060); it can be resumed, with a new preview of what changed.
func (s *Service) continueTurn(ctx context.Context, in runPayload, meta identity.RequestMeta) (runRow, bool, error) {
	var r runRow
	var mine bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if r, err = scanRunRow(tx.QueryRow(ctx, runRowQuery, in.RunID, uuid.Nil)); err != nil {
			return err
		}
		// The pair first, then the run, as takeTurn and openBatch take them.
		if _, err := tx.Exec(ctx, "SELECT 1 FROM space_pairs WHERE id = $1 FOR UPDATE", r.pair); err != nil {
			return err
		}
		var heartbeat *time.Time
		if err := tx.QueryRow(ctx, "SELECT status, heartbeat_at FROM release_runs WHERE id = $1 FOR UPDATE", in.RunID).
			Scan(&r.status, &heartbeat); err != nil {
			return err
		}
		if r.status != "running" || in.HandedAt == nil || in.HandedOver == nil || heartbeat == nil || !heartbeat.Equal(*in.HandedAt) {
			return nil
		}
		other, err := s.anotherRunCame(ctx, tx, r, *in.HandedOver)
		if err != nil {
			return err
		}
		if other {
			return s.closeRun(ctx, tx, r.caller(meta), r, "stopped", stopFailed)
		}
		mine = true
		_, err = tx.Exec(ctx, "UPDATE release_runs SET heartbeat_at = now() WHERE id = $1", r.id)
		return err
	})
	return r, mine, err
}

// anotherRunCame says another run of the pair is going, or began or showed a sign of life after
// the hand-over: a release of one page, a start, or a run that took the turn or was written.
func (s *Service) anotherRunCame(ctx context.Context, tx pgx.Tx, r runRow, handedOver time.Time) (bool, error) {
	var other bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM release_runs WHERE pair_id = $1 AND id <> $2
		AND ((status = 'running' AND heartbeat_at > now() - $3::interval) OR started_at > $4 OR heartbeat_at > $4))`,
		r.pair, r.id, s.limits.StaleAfter.String(), handedOver).Scan(&other)
	return other, err
}
