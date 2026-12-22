// SPDX-License-Identifier: Apache-2.0

package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
)

// Payload reads what a stored event says. It is nil for an event that is not there, as one is
// after PurgePublished.
func Payload(ctx context.Context, q db.Querier, id uuid.UUID) (map[string]any, error) {
	var raw []byte
	err := q.QueryRow(ctx, "SELECT payload FROM outbox_events WHERE id = $1", id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("outbox: read event: %w", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("outbox: decode payload: %w", err)
	}
	return payload, nil
}
