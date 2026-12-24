// SPDX-License-Identifier: Apache-2.0

package proposals

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/comments"
)

// The threads on proposals live in the comments module, and follow what happens to their proposal
// in the same transaction (spec 105, section 2.9).

// HoldOpen implements comments.ProposalGate. The caller has checked that the person may edit the
// page. The lock makes a store or a report that ends the proposal wait, so the thread that is about
// to start is there when its proposal ends.
func (s *Service) HoldOpen(ctx context.Context, tx pgx.Tx, pageID, id uuid.UUID) (comments.ProposalWords, error) {
	var w comments.ProposalWords
	var state string
	err := tx.QueryRow(ctx, "SELECT author_id, before, after, state FROM page_proposals WHERE id = $1 AND page_id = $2 FOR SHARE", id, pageID).
		Scan(&w.Author, &w.Before, &w.After, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, apperr.NotFound()
	}
	if err == nil && state != stateOpen {
		return w, apperr.Conflict("proposal_closed", "This proposal is no longer open.")
	}
	return w, err
}

// tellThreads lets the threads follow what this store ended and brought back.
func (f *follower) tellThreads(ctx context.Context, tx pgx.Tx, ended map[uuid.UUID]comments.Ending) error {
	if len(ended) == 0 && len(f.reopened) == 0 {
		return nil
	}
	if err := f.readSpace(ctx, tx); err != nil {
		return err
	}
	change := comments.ProposalChange{PageID: f.PageID, SpaceID: f.spaceID, Caller: f.By}
	if len(f.reopened) > 0 {
		if err := comments.ProposalsBack(ctx, tx, change, f.reopened); err != nil {
			return err
		}
	}
	if len(ended) == 0 {
		return nil
	}
	return comments.ProposalsEnded(ctx, tx, change, ended)
}

// endings are what became of the proposals that left the text, for their threads.
func (f *follower) endings(decided map[string][]uuid.UUID) map[uuid.UUID]comments.Ending {
	out := map[uuid.UUID]comments.Ending{}
	for state, ids := range decided {
		for _, id := range ids {
			out[id] = comments.Ending{Outcome: state, By: f.known[id].decidedBy}
		}
	}
	for _, id := range f.closed {
		out[id] = comments.Ending{Outcome: stateClosed}
	}
	for _, id := range f.dropped {
		out[id] = comments.Ending{Outcome: stateDropped}
	}
	return out
}
