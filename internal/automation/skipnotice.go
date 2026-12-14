// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	// skipNoticeSpacer is how long the owner of a rule is left alone after being told that its steps
	// were skipped for a value (spec 121, D66).
	skipNoticeSpacer = 24 * time.Hour
	// maxSkipNoticesPerPass bounds one pass of the task that tells owners; what is left waits for the
	// next one, because a rule that was told is passed over.
	maxSkipNoticesPerPass = 500
)

// NotifySkippedValues tells the owner of a rule, at most once a day, when a step of it was skipped
// for a value on every run of the last day (D66): a value the account of the rule may not see, or
// that is gone, which makes the step do nothing, and which no failure tells. A rule whose owner
// chose to be told of no failures is left alone. It runs from a periodic task.
//
// Load: one query over the runs of the last day of rules that are on, using the index of the runs
// by rule and time, and at most 500 notices a pass.
func (s *Service) NotifySkippedValues(ctx context.Context) error {
	since := s.now().Add(-skipNoticeSpacer)
	rows, err := s.Pool.Query(ctx, `SELECT r.id FROM automation_rules r
		WHERE r.enabled AND r.paused_at IS NULL AND r.failure_notice <> $4
			AND (r.skip_told_at IS NULL OR r.skip_told_at <= $1)
			AND EXISTS (SELECT 1 FROM automation_runs x WHERE x.rule_id = r.id AND x.state = 'done' AND x.created_at > $1)
			AND NOT EXISTS (SELECT 1 FROM automation_runs x WHERE x.rule_id = r.id AND x.state = 'done' AND x.created_at > $1
				AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(x.steps) st
					WHERE st->>'state' = $2 AND st->>'note' = $3))
		ORDER BY r.id LIMIT $5`, since, stepSkipped, noteValueNotAvailable, NoticeNever, maxSkipNoticesPerPass)
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	// A rule that cannot be told leaves its day unclaimed (its transaction ends), so the next pass tries
	// it again, and it does not keep the rules after it from being told.
	var failed []error
	for _, id := range due {
		if err := s.tellSkippedValues(ctx, id, since); err != nil {
			s.logger().Error("automation: telling the owner of skipped values failed", "rule", id, "error", err)
			failed = append(failed, fmt.Errorf("rule %s: %w", id, err))
		}
	}
	return errors.Join(failed...)
}

// tellSkippedValues tells the owner of one rule. The day is claimed by the update that says so, so
// two nodes that run the task together tell once.
func (s *Service) tellSkippedValues(ctx context.Context, id uuid.UUID, since time.Time) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE automation_rules SET skip_told_at = $2 WHERE id = $1 AND (skip_told_at IS NULL OR skip_told_at <= $3)`,
			id, s.now(), since)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		rule, err := s.load(ctx, tx, id)
		if err != nil {
			return err
		}
		return s.tellOwner(ctx, tx, rule, "skipped_values", nil)
	})
}
