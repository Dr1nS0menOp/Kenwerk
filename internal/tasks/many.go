// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/ids"
)

// PageDocument is a document of one page, whose tasks get ids before its version is written.
type PageDocument struct {
	PageID uuid.UUID
	Doc    *document.Node
}

// AssignIDsMany is AssignIDs for many pages in one statement (spec 122).
func AssignIDsMany(ctx context.Context, tx pgx.Tx, list []PageDocument) error {
	all := []uuid.UUID{}
	for _, d := range list {
		all = append(all, taskIDs(*d.Doc)...)
	}
	type held struct{ page, id uuid.UUID }
	var stored []held
	if len(all) > 0 {
		rows, err := tx.Query(ctx, "SELECT page_id, id FROM page_tasks WHERE id = ANY($1)", all)
		if err != nil {
			return err
		}
		if stored, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (held, error) {
			var h held
			err := r.Scan(&h.page, &h.id)
			return h, err
		}); err != nil {
			return err
		}
	}
	for _, d := range list {
		taken := func(id uuid.UUID) bool {
			return slices.ContainsFunc(stored, func(h held) bool { return h.id == id && h.page != d.PageID })
		}
		document.AssignTaskIDs(d.Doc, taken, ids.New)
	}
	return nil
}

// ClearMany empties the index of pages whose versions keep no task rows, such as twins in a
// published space (PUB-817): Sync of an empty document for each, in one statement.
func ClearMany(ctx context.Context, tx pgx.Tx, pageIDs []uuid.UUID) error {
	if len(pageIDs) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, "DELETE FROM page_tasks WHERE page_id = ANY($1)", pageIDs)
	return err
}
