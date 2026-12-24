// SPDX-License-Identifier: Apache-2.0

package proposals

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// Telling people of proposals and of what became of them (spec 105, section 2.10). A worker
// collects both, so nobody hears of what was typed and undone, or decided and undone.
const (
	// announceAfter is how long a proposal stands before it is announced.
	announceAfter = 5 * time.Minute
	// tellWithin is how old news may be: what happened longer ago is not told any more, such as the
	// proposals of a time in which the part was off (D95).
	tellWithin = 24 * time.Hour
	// tellBatch is how many proposals one transaction takes, and maxTellBatches how many of those one
	// run makes; what is left is for the next run.
	tellBatch      = 200
	maxTellBatches = 50
	// maxNamed is how many proposals an event names, for the two lines of the excerpt.
	maxNamed = 2
)

// Tell announces the proposals that stood long enough, and tells authors what became of theirs once
// that can no longer change. Every worker runs it: a proposal is taken by one of them, and told once.
func (s *Service) Tell(ctx context.Context) error {
	on, err := s.parts.ExperimentalOn(ctx, s.pool, features.ExperimentalSuggestMode)
	if err != nil || !on {
		return err
	}
	if err := s.inBatches(ctx, announceMade); err != nil {
		return err
	}
	return s.inBatches(ctx, tellOutcomes)
}

// inBatches runs take, each time in a transaction of its own, until it finds less than a batch.
func (s *Service) inBatches(ctx context.Context, take func(context.Context, pgx.Tx) (int, error)) error {
	for range maxTellBatches {
		var taken int
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			var err error
			taken, err = take(ctx, tx)
			return err
		})
		if err != nil || taken < tellBatch {
			return err
		}
	}
	return nil
}

// made groups what is announced: one event for each page and author.
type made struct{ page, author uuid.UUID }

// announceMade takes the proposals that are due and writes an event for each page and author.
func announceMade(ctx context.Context, tx pgx.Tx) (int, error) {
	rows, err := tx.Query(ctx, `WITH due AS (
			SELECT id FROM page_proposals
			WHERE announced_at IS NULL AND state = 'open' AND decision IS NULL
			  AND created_at <= now() - make_interval(secs => $1) AND created_at > now() - make_interval(secs => $2)
			ORDER BY created_at, id LIMIT $3 FOR UPDATE SKIP LOCKED),
		taken AS (UPDATE page_proposals p SET announced_at = now() FROM due WHERE p.id = due.id RETURNING p.id, p.page_id, p.author_id, p.created_at)
		SELECT id, page_id, author_id FROM taken ORDER BY created_at, id`, announceAfter.Seconds(), tellWithin.Seconds(), tellBatch)
	if err != nil {
		return 0, err
	}
	groups := map[made][]uuid.UUID{}
	order := []made{}
	n := 0
	var id uuid.UUID
	var m made
	if _, err := pgx.ForEachRow(rows, []any{&id, &m.page, &m.author}, func() error {
		if groups[m] == nil {
			order = append(order, m)
		}
		groups[m] = append(groups[m], id)
		n++
		return nil
	}); err != nil {
		return 0, err
	}
	for _, m := range order {
		ids := groups[m]
		if err := tell(ctx, tx, "proposal.announced", m.page, map[string]any{"actor_id": m.author, "count": len(ids),
			"proposals": ids[:min(len(ids), maxNamed)]}); err != nil {
			return 0, err
		}
	}
	return n, nil
}

// ended groups the outcomes one author hears of: those of one page and one decider, who is the zero
// id for proposals that were closed while people were editing.
type ended struct{ page, author, decider uuid.UUID }

// outcomes counts what became of the proposals of a group, and names the first of them.
type outcomes struct {
	accepted, rejected, closed int
	ids                        []uuid.UUID
}

func (o *outcomes) add(state string, id uuid.UUID) {
	switch state {
	case decisionAccepted:
		o.accepted++
	case decisionRejected:
		o.rejected++
	default:
		o.closed++
	}
	if len(o.ids) < maxNamed {
		o.ids = append(o.ids, id)
	}
}

// takeOutcomes takes, once, the proposals whose outcome can no longer change.
const takeOutcomes = `WITH due AS (
		SELECT id FROM page_proposals
		WHERE outcome_told_at IS NULL AND state IN ('accepted', 'rejected', 'closed')
		  AND decided_at <= now() - make_interval(secs => $1) AND decided_at > now() - make_interval(secs => $2)
		ORDER BY decided_at, id LIMIT $3 FOR UPDATE SKIP LOCKED),
	taken AS (UPDATE page_proposals p SET outcome_told_at = now() FROM due WHERE p.id = due.id
		RETURNING p.id, p.page_id, p.author_id, p.state, p.decided_by, p.decided_at, p.closed_by)
	SELECT id, page_id, author_id, state, COALESCE(decided_by, '00000000-0000-0000-0000-000000000000'),
		state = 'closed' AND author_id = ANY (closed_by)
	FROM taken ORDER BY decided_at, id`

// tellOutcomes takes the proposals whose outcome is final and writes an event for each page, author
// and decider. An author who was among the people editing when a proposal closed hears nothing of
// that one: it may well have been their own doing.
func tellOutcomes(ctx context.Context, tx pgx.Tx) (int, error) {
	rows, err := tx.Query(ctx, takeOutcomes, upgradeWithin.Seconds(), tellWithin.Seconds(), tellBatch)
	if err != nil {
		return 0, err
	}
	groups := map[ended]*outcomes{}
	order := []ended{}
	n := 0
	var id uuid.UUID
	var e ended
	var state string
	var ownDoing bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &e.page, &e.author, &state, &e.decider, &ownDoing}, func() error {
		n++
		if ownDoing {
			return nil
		}
		if groups[e] == nil {
			groups[e] = &outcomes{}
			order = append(order, e)
		}
		groups[e].add(state, id)
		return nil
	}); err != nil {
		return 0, err
	}
	for _, e := range order {
		o := groups[e]
		if err := tell(ctx, tx, "proposal.told", e.page, map[string]any{"actor_id": e.decider, "user_id": e.author,
			"accepted": o.accepted, "rejected": o.rejected, "closed": o.closed, "proposals": o.ids}); err != nil {
			return 0, err
		}
	}
	return n, nil
}

// tell writes an event about proposals of a page, in the space the page is in now.
func tell(ctx context.Context, tx pgx.Tx, event string, page uuid.UUID, payload map[string]any) error {
	space, err := spaceOfPage(ctx, tx, page)
	if err != nil {
		return err
	}
	payload["page_id"], payload["space_id"] = page, space
	_, err = outbox.Enqueue(ctx, tx, event, payload)
	return err
}

// Excerpt is the start of what a proposal removes and adds.
type Excerpt struct {
	PageID        uuid.UUID
	Open          bool
	Before, After string
}

// Excerpts reads the named proposals. The caller has checked that who gets them may edit the page.
func Excerpts(ctx context.Context, q db.Querier, ids []uuid.UUID) (map[uuid.UUID]Excerpt, error) {
	rows, err := q.Query(ctx, `SELECT id, page_id, state = 'open' AND decision IS NULL, before, after FROM page_proposals WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]Excerpt{}
	var id uuid.UUID
	var e Excerpt
	_, err = pgx.ForEachRow(rows, []any{&id, &e.PageID, &e.Open, &e.Before, &e.After}, func() error {
		out[id] = e
		return nil
	})
	return out, err
}
