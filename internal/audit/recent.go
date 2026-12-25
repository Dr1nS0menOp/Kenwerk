// SPDX-License-Identifier: Apache-2.0

package audit

import (
	"context"
	"fmt"
	"time"

	"github.com/kenwerk/kenwerk/internal/db"
)

// Recent names an event by its action, its actor and one of its details, since a moment.
type Recent struct {
	Action, Actor string
	// Key and Value are the detail. It must not be one that holds personal data, which lives apart.
	Key, Value string
	Since      time.Time
}

// Happened says whether such an event was recorded at Since or later, in the chain or still waiting for
// it, so a caller that holds a lock of its own can record something at most once in a while, whatever
// node it runs on. It reads through the index on occurred_at, so a short while stays cheap however long
// the log is.
func Happened(ctx context.Context, q db.Querier, r Recent) (bool, error) {
	var found bool
	err := q.QueryRow(ctx, `SELECT
		EXISTS (SELECT FROM audit_pending WHERE occurred_at >= $1 AND action = $2 AND actor_id = $3
			AND payload::jsonb -> 'details' ->> $4 = $5)
		OR EXISTS (SELECT FROM audit_events WHERE occurred_at >= $1 AND action = $2 AND actor_id = $3
			AND payload::jsonb -> 'details' ->> $4 = $5)`, r.Since, r.Action, r.Actor, r.Key, r.Value).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("audit: look for a recent %s: %w", r.Action, err)
	}
	return found, nil
}
