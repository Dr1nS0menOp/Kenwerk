// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/db"
)

// FilesGone says whether one of files, which was copied at the given version, may not be shown any
// more: it was deleted, also for good, moved to a page that is not among shownPages, or rejected by
// the virus scanner, or that version was removed.
func FilesGone(ctx context.Context, q db.Querier, files map[uuid.UUID]int, shownPages []uuid.UUID) (bool, error) {
	if len(files) == 0 {
		return false, nil
	}
	list := make([]uuid.UUID, 0, len(files))
	numbers := make([]int, 0, len(files))
	for file, number := range files {
		list = append(list, file)
		numbers = append(numbers, number)
	}
	var gone bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unnest($1::uuid[], $2::int[]) AS s (id, number)
		WHERE NOT EXISTS (SELECT 1 FROM attachments a JOIN attachment_versions v ON v.attachment_id = a.id AND v.number = s.number
			WHERE a.id = s.id AND a.status = 'active' AND a.page_id = ANY($3)
			AND NOT EXISTS (SELECT 1 FROM file_quarantine q WHERE q.object_key = v.object_key AND q.state = 'rejected')))`,
		list, numbers, shownPages).Scan(&gone)
	return gone, err
}

// ShownPage is a page with the document that readers of a copy see.
type ShownPage struct {
	PageID   uuid.UUID
	Document string
}

// Copied is when a copy of pages and their files was made. Changes from Since on count as later: a
// change may begin before the copy and end after it.
type Copied struct {
	Since, Made time.Time
}

// FilesTaken is FilesGone for a copy that kept no list of its files. It looks for a file that a page
// shows and that went since then. A version went when the one before the first newer version is
// missing. A file that was deleted for good has no moment any more, so one that the page still
// names counts as gone since then.
func FilesTaken(ctx context.Context, q db.Querier, shown []ShownPage, copied Copied) (bool, error) {
	pages := make([]uuid.UUID, 0, len(shown))
	documents := make([]string, 0, len(shown))
	for _, page := range shown {
		pages = append(pages, page.PageID)
		documents = append(documents, page.Document)
	}
	var taken bool
	err := q.QueryRow(ctx, `WITH went AS (
			SELECT page_id, attachment_id FROM attachment_events
				WHERE page_id = ANY($1) AND created_at > $3 AND action IN ('removed', 'moved_away')
			UNION SELECT a.page_id, a.id FROM attachments a JOIN file_quarantine f ON f.attachment_id = a.id AND f.state = 'rejected'
				JOIN attachment_versions v ON v.object_key = f.object_key AND v.created_at <= $4
				WHERE a.page_id = ANY($1) AND f.scanned_at > $3
			UNION SELECT a.page_id, a.id FROM attachments a
				JOIN LATERAL (SELECT min(v.number) AS number FROM attachment_versions v WHERE v.attachment_id = a.id AND v.created_at > $3) newer ON newer.number > 1
				WHERE a.page_id = ANY($1)
				AND NOT EXISTS (SELECT 1 FROM attachment_versions v WHERE v.attachment_id = a.id AND v.number = newer.number - 1)),
		shown AS (SELECT * FROM unnest($1::uuid[], $2::text[]) AS s (page_id, document))
		SELECT EXISTS (SELECT 1 FROM shown JOIN went ON went.page_id = shown.page_id
				WHERE position(went.attachment_id::text IN shown.document) > 0)
			OR EXISTS (SELECT 1 FROM shown, jsonb_path_query(shown.document::jsonb, '$.**.attachment_id') AS named (id)
				WHERE named.id #>> '{}' ~* '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
				AND NOT EXISTS (SELECT 1 FROM attachments a WHERE a.id = (named.id #>> '{}')::uuid))`,
		pages, documents, copied.Since, copied.Made).Scan(&taken)
	return taken, err
}
