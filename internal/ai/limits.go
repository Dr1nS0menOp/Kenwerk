// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/ids"
)

// ErrAllPlacesTaken refuses a request while the AI writes as many as it may at once, on this node or in
// the installation. Nothing was sent.
var ErrAllPlacesTaken = apperr.TooMany("ai_all_busy", "The AI is busy with the requests of others. Try again in a moment.")

// The other refusals of the limits. Nothing was sent when one of them is given.
var (
	errAlreadyWriting = apperr.TooMany("ai_already_writing", "The AI is still writing your previous request. Wait for it or stop it first.")
	errDayUsed        = apperr.TooMany("ai_day_used", "You have used the requests to the AI that you may make in a day. Try again later.")
	errChangedSince   = apperr.Conflict("ai_changed", "An administrator just changed the AI connection. Nothing was sent. Open this again.")
)

// reserve takes a place for one request of a person, for all nodes together (D88). The row of the
// connection is locked, so requests side by side are counted one after the other; it must still be on
// and have the notice the person accepted, so nothing goes to an address nobody told them of (D87).
// The clock is read at each statement: the transaction can have waited for the lock.
func (s *Service) reserve(ctx context.Context, person uuid.UUID, conn Connection) (uuid.UUID, error) {
	id := ids.New()
	return id, pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var atOnce, daily int
		err := tx.QueryRow(ctx, `SELECT at_once, daily_limit FROM ai_connections WHERE id = $1 AND notice_id = $2 AND enabled
			FOR NO KEY UPDATE`, conn.ID, conn.noticeID).Scan(&atOnce, &daily)
		if errors.Is(err, pgx.ErrNoRows) {
			return errChangedSince
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM ai_requests WHERE started_at < clock_timestamp() - interval '24 hours'"); err != nil {
			return err
		}
		var running, mine, today int
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM ai_requests WHERE running_until > clock_timestamp()),
				(SELECT count(*) FROM ai_requests WHERE running_until > clock_timestamp() AND user_id = $1),
				(SELECT count(*) FROM ai_requests WHERE user_id = $1)`, person).Scan(&running, &mine, &today); err != nil {
			return err
		}
		switch {
		case mine > 0:
			return errAlreadyWriting
		case today >= daily:
			return errDayUsed
		case running >= atOnce:
			return ErrAllPlacesTaken
		}
		_, err = tx.Exec(ctx, `INSERT INTO ai_requests (id, user_id, started_at, running_until)
			VALUES ($1, $2, clock_timestamp(), clock_timestamp() + make_interval(secs => $3))`, id, person, placeHeld.Seconds())
		return err
	})
}

// giveBack ends a reservation for which nothing was sent, so it does not count.
func (s *Service) giveBack(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM ai_requests WHERE id = $1", id)
	return err
}

// leavePlace frees the place of a request that went out; it still counts for the day.
func (s *Service) leavePlace(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, "UPDATE ai_requests SET running_until = clock_timestamp() WHERE id = $1", id)
	return err
}
