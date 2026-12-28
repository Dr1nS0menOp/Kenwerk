// SPDX-License-Identifier: Apache-2.0

package search

import (
	"context"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/db"
)

// Entry is the searchable text of one page, for IndexMany.
type Entry struct {
	PageID      uuid.UUID
	Title, Body string
}

// IndexMany is Index for many pages in one statement (spec 122), by page id, as the text pass takes them.
func IndexMany(ctx context.Context, q db.Querier, entries []Entry) error {
	if len(entries) == 0 {
		return nil
	}
	list := make([]uuid.UUID, 0, len(entries))
	titles := make([]string, 0, len(entries))
	bodies := make([]string, 0, len(entries))
	for _, e := range entries {
		list, titles, bodies = append(list, e.PageID), append(titles, e.Title), append(bodies, truncate(e.Body, maxBodyBytes))
	}
	_, err := q.Exec(ctx, `INSERT INTO search_documents (page_id, title, body)
		SELECT * FROM unnest($1::uuid[], $2::text[], $3::text[]) ORDER BY 1
		ON CONFLICT (page_id) DO UPDATE SET title = EXCLUDED.title, body = EXCLUDED.body, updated_at = now()`, list, titles, bodies)
	return err
}

// RefreshNamesMany is RefreshNames for many pages in two statements (spec 122). The caller holds the entries
// already, as IndexMany wrote them in the same transaction.
func RefreshNamesMany(ctx context.Context, q db.Querier, list []uuid.UUID) error {
	if len(list) == 0 {
		return nil
	}
	if _, err := q.Exec(ctx, "UPDATE search_documents SET attachment_names = left(search_names(page_id), $2), updated_at = now() WHERE page_id = ANY($1)",
		list, maxBodyBytes); err != nil {
		return err
	}
	_, err := q.Exec(ctx, "UPDATE search_working SET attachment_names = left(search_working_names(page_id), $2), updated_at = now() WHERE page_id = ANY($1)",
		list, maxBodyBytes)
	return err
}

// DropWorkingMany is DropWorking for many pages in one statement (spec 122).
func DropWorkingMany(ctx context.Context, q db.Querier, list []uuid.UUID) error {
	if len(list) == 0 {
		return nil
	}
	_, err := q.Exec(ctx, "DELETE FROM search_working WHERE page_id = ANY($1)", list)
	return err
}
