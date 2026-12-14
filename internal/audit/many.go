// SPDX-License-Identifier: Apache-2.0

package audit

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// RecordMany records events inside tx in one statement, in the order given: the sealer takes
// them in that order, as it would take them from one Record after another (spec 122, M5). An
// event that does not pass the check stops the lot, and nothing of it is written.
func RecordMany(ctx context.Context, tx pgx.Tx, events []Event) error {
	if len(events) == 0 {
		return nil
	}
	var cols manyColumns
	for _, e := range events {
		p, err := prepare(e)
		if err != nil {
			return err
		}
		cols.add(p)
	}
	// WITH ORDINALITY and ORDER BY keep the order of the list in the identity column pend.
	_, err := tx.Exec(ctx, `INSERT INTO audit_pending
		(id, occurred_at, actor_type, actor_id, action, object_type, object_id, space_id, result, ip, request_id, payload, salt, data)
		SELECT id, occurred_at, actor_type, actor_id, action, object_type, object_id, space_id, result, ip, request_id, payload, salt, data
		FROM unnest($1::uuid[], $2::timestamptz[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[], $9::text[],
			$10::text[], $11::text[], $12::text[], $13::bytea[], $14::text[])
			WITH ORDINALITY AS e(id, occurred_at, actor_type, actor_id, action, object_type, object_id, space_id, result, ip, request_id,
				payload, salt, data, ord)
		ORDER BY ord`,
		cols.ids, cols.occurred, cols.actorTypes, cols.actorIDs, cols.actions, cols.objectTypes, cols.objectIDs, cols.spaceIDs,
		cols.results, cols.ips, cols.requestIDs, cols.payloads, cols.salts, cols.data)
	if err != nil {
		return fmt.Errorf("audit: insert: %w", err)
	}
	return nil
}

// manyColumns are the events of RecordMany, column by column.
type manyColumns struct {
	ids                                        []uuid.UUID
	occurred                                   []time.Time
	actorTypes, actorIDs, actions, objectTypes []string
	objectIDs, spaceIDs, results, ips          []string
	requestIDs, payloads                       []string
	salts                                      [][]byte
	data                                       []*string
}

func (m *manyColumns) add(p prepared) {
	e := p.event
	m.ids = append(m.ids, e.ID)
	m.occurred = append(m.occurred, e.OccurredAt)
	m.actorTypes = append(m.actorTypes, e.ActorType)
	m.actorIDs = append(m.actorIDs, e.ActorID)
	m.actions = append(m.actions, e.Action)
	m.objectTypes = append(m.objectTypes, e.ObjectType)
	m.objectIDs = append(m.objectIDs, e.ObjectID)
	m.spaceIDs = append(m.spaceIDs, e.SpaceID)
	m.results = append(m.results, e.Result)
	m.ips = append(m.ips, p.chainedIP)
	m.requestIDs = append(m.requestIDs, e.RequestID)
	m.payloads = append(m.payloads, p.payload)
	m.salts = append(m.salts, p.salt)
	m.data = append(m.data, p.data)
}
