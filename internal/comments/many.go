// SPDX-License-Identifier: Apache-2.0

package comments

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/document"
)

// ReleaseEditorsOnlyMany is ReleaseEditorsOnly for many pages, each with the document it
// publishes, in three statements (spec 122).
func ReleaseEditorsOnlyMany(ctx context.Context, tx pgx.Tx, docs map[uuid.UUID]document.Node) error {
	if len(docs) == 0 {
		return nil
	}
	list := make([]uuid.UUID, 0, len(docs))
	for id := range docs {
		list = append(list, id)
	}
	rows, err := tx.Query(ctx, "SELECT page_id, id, anchor FROM comments WHERE page_id = ANY($1) AND editors_only AND parent_id IS NULL AND proposal_id IS NULL", list)
	if err != nil {
		return err
	}
	type thread struct {
		page uuid.UUID
		anchored
	}
	threads, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (thread, error) {
		var t thread
		err := r.Scan(&t.page, &t.id, &t.anchor)
		return t, err
	})
	if err != nil {
		return err
	}
	opened := []uuid.UUID{}
	for _, t := range threads {
		if reachedReaders(t.anchor, docs[t.page]) {
			opened = append(opened, t.id)
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE comments SET editors_only = false WHERE id = ANY($1) OR parent_id = ANY($1)", opened); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE comments SET editors_only = false WHERE page_id = ANY($1) AND editors_only
		AND parent_id IN (SELECT r.id FROM comments r WHERE r.page_id = ANY($1) AND r.parent_id IS NULL AND NOT r.editors_only)`, list)
	return err
}
