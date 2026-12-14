// SPDX-License-Identifier: Apache-2.0

package outbox

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/tracing"
)

// Event is one event for EnqueueMany.
type Event struct {
	Type    string
	Payload any
}

// EnqueueMany stores events inside tx in one statement. Their ids rise in the order given and
// they share the moment of the transaction, so they are sent in that order, as events of one
// Enqueue after another are (spec 122, M5).
func EnqueueMany(ctx context.Context, tx pgx.Tx, events []Event) error {
	if len(events) == 0 {
		return nil
	}
	list := make([]uuid.UUID, 0, len(events))
	types := make([]string, 0, len(events))
	bodies := make([]string, 0, len(events))
	for _, e := range events {
		if !typePattern.MatchString(e.Type) {
			return fmt.Errorf("outbox: invalid event type %q", e.Type)
		}
		body, err := json.Marshal(e.Payload)
		if err != nil {
			return fmt.Errorf("outbox: encode payload: %w", err)
		}
		list, types, bodies = append(list, ids.New()), append(types, e.Type), append(bodies, string(body))
	}
	var trace *string
	if tp := tracing.Traceparent(ctx); tp != "" {
		trace = &tp
	}
	if _, err := tx.Exec(ctx, `INSERT INTO outbox_events (id, type, payload, trace)
		SELECT id, type, payload::jsonb, $4 FROM unnest($1::uuid[], $2::text[], $3::text[]) AS e(id, type, payload)`,
		list, types, bodies, trace); err != nil {
		return fmt.Errorf("outbox: insert: %w", err)
	}
	return nil
}
