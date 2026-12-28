// SPDX-License-Identifier: Apache-2.0

package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
)

// SharedText is the text of a page with the proposals people shared in it, where the editing
// service is not installed (spec 105, section 2.12).
type SharedText struct {
	// Generation goes up at every change and never down, so a draft knows whether something
	// changed since it started. Zero means that nothing was ever shared on the page.
	Generation int
	// BaseVersion is the version the text agrees with but for its proposals.
	BaseVersion int
	Title       string
	// Document is nil when nothing is shared.
	Document json.RawMessage
	// StoredAt is when the text was stored. WriteShared sets it itself.
	StoredAt time.Time
}

// ReadShared reads the shared text of a page; the zero value when nothing was ever shared.
func ReadShared(ctx context.Context, q db.Querier, pageID uuid.UUID) (SharedText, error) {
	return scanShared(q.QueryRow(ctx, "SELECT generation, base_version, title, document, updated_at FROM page_proposal_texts WHERE page_id = $1", pageID))
}

// LockShared reads the shared text of a page and keeps it from changing until tx ends. The lock on
// the page itself keeps two first shares apart, when there is no row yet.
func LockShared(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) (SharedText, error) {
	return scanShared(tx.QueryRow(ctx, "SELECT generation, base_version, title, document, updated_at FROM page_proposal_texts WHERE page_id = $1 FOR UPDATE", pageID))
}

func scanShared(row pgx.Row) (SharedText, error) {
	var t SharedText
	err := row.Scan(&t.Generation, &t.BaseVersion, &t.Title, &t.Document, &t.StoredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SharedText{}, nil
	}
	return t, err
}

// Text reads the shared text, which is empty when nothing is shared.
func (t SharedText) Text() (document.Node, error) {
	if t.Document == nil {
		return document.Node{}, nil
	}
	return document.Parse(t.Document)
}

// Proposals lists what the shared text holds.
func (t SharedText) Proposals() ([]document.Proposal, error) {
	doc, err := t.Text()
	return document.Proposals(doc), err
}

// WriteShared puts a text in the place of the shared text of a page, in the name of by. The caller
// holds the lock of LockShared and raised the generation.
func WriteShared(ctx context.Context, tx pgx.Tx, pageID, by uuid.UUID, t SharedText) error {
	_, err := tx.Exec(ctx, `INSERT INTO page_proposal_texts (page_id, base_version, generation, title, document, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (page_id) DO UPDATE SET base_version = EXCLUDED.base_version, generation = EXCLUDED.generation,
			title = EXCLUDED.title, document = EXCLUDED.document, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		pageID, t.BaseVersion, t.Generation, t.Title, t.Document, by)
	return err
}

// Standing is where a proposal of a page stands in the index.
type Standing struct {
	Author   uuid.UUID
	Open     bool
	Accepted bool
	// DecidedBy is who accepted or rejected it, or the zero id.
	DecidedBy uuid.UUID
	// SharedIn is the generation of the shared text that brought its words as they are now, or nil
	// for a proposal that only the editing service has seen.
	SharedIn *int
}

// Standings reads where the named proposals of a page stand. An id the index does not know, or of
// another page, is not in the answer.
func Standings(ctx context.Context, q db.Querier, pageID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]Standing, error) {
	out := map[uuid.UUID]Standing{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT id, author_id, state = 'open', state = 'accepted',
			COALESCE(decided_by, '00000000-0000-0000-0000-000000000000'), shared_generation FROM page_proposals
		WHERE id = ANY($1) AND page_id = $2`, ids, pageID)
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	var s Standing
	_, err = pgx.ForEachRow(rows, []any{&id, &s.Author, &s.Open, &s.Accepted, &s.DecidedBy, &s.SharedIn}, func() error {
		out[id] = s
		return nil
	})
	return out, err
}

// Settle ends in a text the proposals of others that are no longer open: an accepted one is
// accepted, any other goes, so a text from before does not bring them back in their names. The
// person's own stay, because an author may propose again.
func Settle(n document.Node, person uuid.UUID, standings map[uuid.UUID]Standing) document.Node {
	outcomes := map[string]document.Outcome{}
	for _, p := range document.Proposals(n) {
		if p.By == person || standings[p.ID].Open {
			continue
		}
		outcomes[p.ID.String()] = document.Reject
		if standings[p.ID].Accepted {
			outcomes[p.ID.String()] = document.Accept
		}
	}
	if len(outcomes) == 0 {
		return n
	}
	return document.Decide(n, func(id string) document.Outcome { return outcomes[id] })
}

// NoteSharedIn records in which generation of the shared text the named proposals got the words they
// have, so a decision made on an earlier generation is known to be about other words.
func NoteSharedIn(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, generation int, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE page_proposals SET shared_generation = $3 WHERE page_id = $1 AND id = ANY($2)", pageID, ids, generation)
	return err
}

// SharedBefore is the shared text of a page as a store of the shared draft finds it, and what that
// draft has of it.
type SharedBefore struct {
	SharedText
	// Taken is the generation of the shared text that the draft took in, or 0 for none.
	Taken int
	// Unpublished says whether a shared text holds words that are in no version.
	Unpublished func(ctx context.Context, q db.Querier, pageID uuid.UUID, t SharedText) (bool, error)
}

// FollowTogether is Follow for a store of the shared draft of the editing service. Proposals that
// were shared before the service was installed are in the shared text of the page and perhaps not
// in the shared draft yet: they are not closed for being absent there. Once the shared draft has
// taken every one of them, or they were decided, the shared text is given up, so there is one
// text again (spec 105, section 2.12), unless it holds accepted words that the draft never took and
// nobody published (D121). The caller read shared with LockShared, before it locked any proposal.
func FollowTogether(ctx context.Context, tx pgx.Tx, s Store, shared SharedBefore) error {
	if shared.Document == nil {
		return Follow(ctx, tx, s)
	}
	held, err := shared.Proposals()
	if err != nil {
		return err
	}
	absent := idsMissing(held, s.Found)
	s.Elsewhere = func(id uuid.UUID) bool { return absent[id] }
	if err := Follow(ctx, tx, s); err != nil {
		return err
	}
	standings, err := Standings(ctx, tx, s.PageID, slices.Collect(maps.Keys(absent)))
	if err != nil {
		return err
	}
	for _, standing := range standings {
		if standing.Open {
			return nil
		}
	}
	if kept, err := shared.wordsAreLeft(ctx, tx, s.PageID, len(held)); err != nil || kept {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE page_proposal_texts SET document = NULL, title = '', generation = generation + 1, updated_at = now()
		WHERE page_id = $1`, s.PageID)
	return err
}

// wordsAreLeft says whether the shared text, whose proposals are all done with, holds words that
// would be lost with it.
func (b SharedBefore) wordsAreLeft(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, held int) (bool, error) {
	if b.Taken == b.Generation {
		return false, nil
	}
	if held == 0 {
		return true, nil // only words that are in no version keep a text without a proposal
	}
	return b.Unpublished(ctx, tx, pageID, b.SharedText)
}

// IDsOf are the ids of proposals, in their order.
func IDsOf(list []document.Proposal) []uuid.UUID {
	ids := make([]uuid.UUID, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	return ids
}

// idsMissing are the ids of the proposals in a list that another list lacks.
func idsMissing(from, in []document.Proposal) map[uuid.UUID]bool {
	missing, known := idSet(from), idSet(in)
	maps.DeleteFunc(missing, func(id uuid.UUID, _ bool) bool { return known[id] })
	return missing
}

func idSet(list []document.Proposal) map[uuid.UUID]bool {
	out := make(map[uuid.UUID]bool, len(list))
	for _, p := range list {
		out[p.ID] = true
	}
	return out
}
