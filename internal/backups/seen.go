// SPDX-License-Identifier: Apache-2.0

package backups

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
)

// SeenWorker is the backup worker as backup_worker last saw it: every worker asks what to do
// through Next, also one of a release from before the worker reported itself (spec 118, D17).
type SeenWorker struct {
	SeenAt     time.Time `json:"seen_at"`
	KeyPresent bool      `json:"key_present"`
	// Recent says whether it was seen within WorkerAbsentAfter, by the database's clock.
	Recent bool `json:"recent"`
}

// LastSeenWorker reads backup_worker, or nil when no worker ever asked.
func LastSeenWorker(ctx context.Context, q db.Querier) (*SeenWorker, error) {
	var w SeenWorker
	err := q.QueryRow(ctx, `SELECT seen_at, COALESCE(key_fingerprint, '') <> '', seen_at > now() - make_interval(secs => $1)
		FROM backup_worker WHERE id = 1`, WorkerAbsentAfter.Seconds()).Scan(&w.SeenAt, &w.KeyPresent, &w.Recent)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("backups: read when the worker was seen: %w", err)
	}
	return &w, nil
}
