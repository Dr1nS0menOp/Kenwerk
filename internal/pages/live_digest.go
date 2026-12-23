// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// maxDigestsPerRun bounds one run of the digest task.
const maxDigestsPerRun = 200

// SendLiveDigests tells what changed in the live documents whose hour is over: one event
// page.live_digest each, which rules, webhooks, the feed and watchers see instead of one event
// per automatic version (D80). It is a periodic task.
func (s *Service) SendLiveDigests(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, "SELECT page_id FROM live_documents WHERE digest_due <= now() ORDER BY digest_due LIMIT $1", maxDigestsPerRun)
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	var failed error
	for _, id := range due {
		failed = errors.Join(failed, s.sendLiveDigest(ctx, id))
	}
	return failed
}

// sendLiveDigest sends one digest and marks it sent in the same transaction, so it goes out once.
func (s *Service) sendLiveDigest(ctx context.Context, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := lockPage(ctx, tx, id)
		if apperr.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		digest, due, err := claimDigest(ctx, tx, id)
		if err != nil || !due {
			return err
		}
		actor := uuid.Nil
		switch {
		case digest.writer != nil:
			actor = *digest.writer
		case len(digest.editors) > 0:
			actor = digest.editors[0]
		}
		// A page in the trash tells nobody, and its digest is dropped.
		if p.Status == StatusPublished {
			if _, err := outbox.Enqueue(ctx, tx, "page.live_digest", map[string]any{"page_id": p.ID, "space_id": p.SpaceID,
				"kind": p.Kind, "version": p.CurrentVersion, "actor_id": actor, "editors": digest.editors, "mentions": digest.mentions,
				"assigned": digest.assigned, "silent": false}); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE live_documents SET told_at = now(), told_version = $2, told_by = $3 WHERE page_id = $1",
				id, p.CurrentVersion, actor); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE live_documents SET digest_due = NULL, digest_editors = '{}', digest_mentions = '{}',
			digest_assigned = '{}' WHERE page_id = $1`, id)
		return err
	})
}

// liveDigest is what a digest that is due tells.
type liveDigest struct {
	editors, mentions, assigned []uuid.UUID
	// writer is who wrote the last automatic version, not whoever typed since.
	writer *uuid.UUID
}

// claimDigest takes the digest of a live document, when it is still due.
func claimDigest(ctx context.Context, tx pgx.Tx, id uuid.UUID) (liveDigest, bool, error) {
	var d liveDigest
	err := tx.QueryRow(ctx, `SELECT digest_editors, digest_mentions, digest_assigned,
			(SELECT author_id FROM page_versions WHERE page_id = $1 AND automatic ORDER BY number DESC LIMIT 1)
		FROM live_documents WHERE page_id = $1 AND digest_due <= now() FOR UPDATE`, id).Scan(&d.editors, &d.mentions, &d.assigned, &d.writer)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, false, nil
	}
	return d, err == nil, err
}
