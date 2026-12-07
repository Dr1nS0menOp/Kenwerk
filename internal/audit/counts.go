// SPDX-License-Identifier: Apache-2.0

package audit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
)

// Reads that tell whether something happened, for the alerts of spec 113. They read sealed
// events only: a worker seals within a second, and a rule that runs once a minute misses
// nothing by that.

// CountSince counts the sealed events of the actions with the result that happened at since or
// later. It reads through the index on occurred_at, so a short window stays cheap however long
// the log is.
func CountSince(ctx context.Context, q db.Querier, actions []string, result string, since time.Time) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM audit_events
		WHERE occurred_at >= $1 AND action = ANY($2) AND result = $3`, since, actions, result).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("audit: count events: %w", err)
	}
	return n, nil
}

// Outcome is when the newest sealed event of an action happened, and its result.
type Outcome struct {
	At     time.Time
	Result string
}

// Newest reads the newest sealed event of an action by an actor through the index on
// (action, seq), so System health can ask every half minute however long the log is. It is nil
// when there is none.
func Newest(ctx context.Context, q db.Querier, action, actor string) (*Outcome, error) {
	var o Outcome
	err := q.QueryRow(ctx, `SELECT occurred_at, result FROM audit_events WHERE action = $1 AND actor_id = $2
		ORDER BY seq DESC LIMIT 1`, action, actor).Scan(&o.At, &o.Result)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("audit: read the newest %s: %w", action, err)
	}
	return &o, nil
}

// Mark is where a reader of one kind of event stands: the newest event of that kind, and how
// many there are after the place it stood before.
type Mark struct {
	// Newest is the seq of the newest event of the kind; zero when there is none.
	Newest int64
	// After counts the events of the kind after the seq asked about.
	After int
}

// MarkAfter reads the newest sealed event of an action, by an actor and with a result when they
// are not empty, and counts those after seq. It reads through the index on (action, seq).
func MarkAfter(ctx context.Context, q db.Querier, action, actor, result string, seq int64) (Mark, error) {
	var m Mark
	err := q.QueryRow(ctx, `SELECT COALESCE(max(seq), 0), count(*) FILTER (WHERE seq > $4) FROM audit_events
		WHERE action = $1 AND ($2 = '' OR actor_id = $2) AND ($3 = '' OR result = $3)`,
		action, actor, result, seq).Scan(&m.Newest, &m.After)
	if err != nil {
		return Mark{}, fmt.Errorf("audit: read the newest %s: %w", action, err)
	}
	return m, nil
}
