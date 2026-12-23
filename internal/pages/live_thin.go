// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Thinning keeps the history of live documents from growing without end (spec 127, D82): of the
// automatic versions older than a week one a day stays, the last of the day, and of those older
// than ninety days one a week. Days and weeks are those of UTC.

const (
	thinDailyAfter  = 7 * 24 * time.Hour
	thinWeeklyAfter = 90 * 24 * time.Hour
	// thinPages and thinVersions are the size of one batch.
	thinPages    = 100
	thinVersions = 500
)

// thinSQL removes up to $3 automatic versions of the page $1 that are not the last of their day,
// or of their week past $2 days, and that nothing points to. A page under document control, with
// signatures or rounds, or half of a publishing pair, is left alone as a whole.
const thinSQL = `WITH old AS (
		SELECT number, row_number() OVER (PARTITION BY
				created_at < now() - make_interval(days => $2),
				date_trunc(CASE WHEN created_at < now() - make_interval(days => $2) THEN 'week' ELSE 'day' END, created_at AT TIME ZONE 'UTC')
			ORDER BY number DESC) AS place,
			max(number) OVER (PARTITION BY
				created_at < now() - make_interval(days => $2),
				date_trunc(CASE WHEN created_at < now() - make_interval(days => $2) THEN 'week' ELSE 'day' END, created_at AT TIME ZONE 'UTC')) AS stays
		FROM page_versions WHERE page_id = $1 AND automatic AND created_at < now() - make_interval(days => $4)
	), gone AS (
		SELECT o.number, o.stays FROM old o JOIN pages p ON p.id = $1
		WHERE o.place > 1 AND o.number <> p.current_version
		  AND NOT EXISTS (SELECT 1 FROM page_control x WHERE x.page_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM signatures x WHERE x.page_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM version_hashes x WHERE x.page_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM imported_signatures x WHERE x.page_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM workflow_rounds x WHERE x.page_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM read_requests x WHERE x.page_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM read_confirmations x WHERE x.page_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM periodic_reviews x WHERE x.page_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM page_pairs x WHERE x.draft_page_id = $1 OR x.twin_page_id = $1)
		  -- What points to one version.
		  AND NOT EXISTS (SELECT 1 FROM comments x WHERE x.page_id = $1 AND x.anchor ->> 'version' = o.number::text)
		  AND NOT EXISTS (SELECT 1 FROM drafts x WHERE x.page_id = $1 AND x.base_version = o.number)
		  AND NOT EXISTS (SELECT 1 FROM collab_documents x WHERE x.page_id = $1 AND x.base_version = o.number)
		  AND NOT EXISTS (SELECT 1 FROM page_proposal_texts x WHERE x.page_id = $1 AND x.base_version = o.number)
		  AND NOT EXISTS (SELECT 1 FROM live_documents x WHERE x.page_id = $1 AND (x.agreed_version = o.number OR x.told_version = o.number))
		  AND NOT EXISTS (SELECT 1 FROM recent_pages x WHERE x.page_id = $1 AND x.seen_version = o.number)
		  AND NOT EXISTS (SELECT 1 FROM page_view_people x WHERE x.page_id = $1 AND x.last_version = o.number)
		  AND NOT EXISTS (SELECT 1 FROM page_verifications x WHERE x.page_id = $1 AND x.version = o.number)
		  AND NOT EXISTS (SELECT 1 FROM approval_rounds x WHERE x.page_id = $1 AND (x.base_version = o.number OR x.approved_version = o.number))
		  AND NOT EXISTS (SELECT 1 FROM public_links x WHERE x.page_id = $1 AND x.version = o.number)
		  AND NOT EXISTS (SELECT 1 FROM import_items x WHERE x.page_id = $1 AND x.version = o.number)
		  AND NOT EXISTS (SELECT 1 FROM page_versions x WHERE x.page_id = $1 AND x.restored_from = o.number)
		  AND NOT EXISTS (SELECT 1 FROM release_run_pages x WHERE x.draft_page_id = $1 AND x.draft_version = o.number)
		  AND NOT EXISTS (SELECT 1 FROM release_run_pages x WHERE x.twin_page_id = $1 AND x.twin_version = o.number)
		ORDER BY o.number LIMIT $3
	), authors AS (
		DELETE FROM page_version_authors a USING gone WHERE a.page_id = $1 AND a.number = gone.number
		RETURNING gone.stays AS number, a.user_id
	), kept AS (
		-- Who wrote in a removed version took part in the one that stays for it.
		INSERT INTO page_version_authors (page_id, number, user_id)
		SELECT $1, number, user_id FROM authors ON CONFLICT DO NOTHING
	)
	DELETE FROM page_versions v USING gone WHERE v.page_id = $1 AND v.number = gone.number AND v.automatic`

// ThinLiveVersions thins the automatic versions of every document that has old ones. It is a
// nightly task and writes one audit event for each document it thinned.
func (s *Service) ThinLiveVersions(ctx context.Context) error {
	after := uuid.Nil
	var failed error
	for {
		rows, err := s.pool.Query(ctx, `SELECT DISTINCT page_id FROM page_versions
			WHERE automatic AND page_id > $1 AND created_at < now() - make_interval(secs => $2) ORDER BY page_id LIMIT $3`,
			after, thinDailyAfter.Seconds(), thinPages)
		if err != nil {
			return errors.Join(failed, err)
		}
		list, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return errors.Join(failed, err)
		}
		if len(list) == 0 {
			return failed
		}
		after = list[len(list)-1]
		for _, id := range list {
			if err := ctx.Err(); err != nil {
				return errors.Join(failed, err)
			}
			failed = errors.Join(failed, s.thinDocument(ctx, id))
		}
	}
}

// thinDocument thins one document, a batch in each transaction, under the lock of its page, so a
// restore or a publish never runs beside it.
func (s *Service) thinDocument(ctx context.Context, id uuid.UUID) error {
	total := 0
	var space uuid.UUID
	for {
		var removed int
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			p, err := lockPage(ctx, tx, id)
			if apperr.IsNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			space = p.SpaceID
			tag, err := tx.Exec(ctx, thinSQL, id, int(thinWeeklyAfter.Hours()/24), thinVersions, int(thinDailyAfter.Hours()/24))
			removed = int(tag.RowsAffected())
			if err != nil {
				return err
			}
			if total+removed == 0 || removed == thinVersions {
				return nil
			}
			return recordAudit(ctx, tx, identity.SystemCaller("live"), "page.versions_thinned", "page", id, space,
				map[string]any{"removed": total + removed})
		})
		if err != nil {
			return err
		}
		total += removed
		if removed < thinVersions {
			return nil
		}
	}
}
