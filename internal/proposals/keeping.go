// SPDX-License-Identifier: Apache-2.0

package proposals

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

const (
	// keepDecided is how long a decided proposal and its words are kept (D22).
	keepDecided = 90 * 24 * time.Hour
	// purgeBatch is how many rows one statement removes.
	purgeBatch = 1000
)

// Purge removes the proposals that were decided, withdrawn, closed or dropped 90 days ago. The
// audit log still says who decided what, without a word of it.
func (s *Service) Purge(ctx context.Context) error {
	for {
		var removed int64
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			// An open proposal can carry a decision that waits for its store, so the state counts.
			tag, err := tx.Exec(ctx, `DELETE FROM page_proposals WHERE id IN (SELECT id FROM page_proposals
				WHERE decided_at < now() - make_interval(secs => $1) AND state IN ('accepted', 'rejected', 'withdrawn', 'closed', 'dropped')
				ORDER BY decided_at LIMIT $2 FOR UPDATE SKIP LOCKED)`, keepDecided.Seconds(), purgeBatch)
			removed = tag.RowsAffected()
			if err != nil || removed == 0 {
				return err
			}
			_, err = audit.Record(ctx, tx, audit.Event{ActorType: audit.ActorSystem, Action: "proposal.purged", ObjectType: "proposals",
				Result: audit.ResultSuccess, Details: map[string]any{"count": removed}})
			return err
		})
		if err != nil || removed < purgeBatch {
			return err
		}
	}
}

// BlankDecided takes the words out of the decided proposals of a page, when a version of it is
// removed for what it says: a proposal that was accepted into it repeats those words (section 10).
func BlankDecided(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE page_proposals SET before = '', after = ''
		WHERE page_id = $1 AND state IN ('accepted', 'rejected', 'withdrawn', 'closed', 'dropped')`, pageID)
	return err
}

// Own is a proposal in the export of a person's own data.
type Own struct {
	PageID uuid.UUID `json:"page_id"`
	// PageTitle, and the words a proposal takes from the page, are given only while the person may
	// edit the page: they are of others, and of a draft (D100).
	PageTitle string     `json:"page_title,omitempty"`
	Kind      string     `json:"kind"`
	State     string     `json:"state"`
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Before    string     `json:"before,omitempty"`
	After     string     `json:"after,omitempty"`
}

// OwnProposals lists every proposal a person made that is still kept, for the export of their own
// data. The words they added are theirs, whatever they may do on the page now.
func (s *Service) OwnProposals(ctx context.Context, c identity.Caller) ([]Own, error) {
	// The title is a display column of pages, joined in the one statement (ARC-027).
	rows, err := s.pool.Query(ctx, `SELECT p.page_id, CASE WHEN e.page_id IS NOT NULL THEN g.title ELSE '' END, p.kind, p.state, p.created_at, p.decided_at,
			CASE WHEN e.page_id IS NOT NULL THEN p.before ELSE '' END,
			CASE WHEN e.page_id IS NOT NULL OR p.kind = 'insert' THEN p.after ELSE '' END
		FROM page_proposals p JOIN pages g ON g.id = p.page_id
		LEFT JOIN perm_editable_pages($1, $2) e ON e.page_id = p.page_id
		WHERE p.author_id = $1 ORDER BY p.created_at, p.id`, c.UserID, permissions.CredentialSpaces(ctx))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Own])
	if out == nil {
		out = []Own{}
	}
	return out, err
}
