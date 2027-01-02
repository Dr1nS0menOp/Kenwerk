// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// maxReplaces is how many revisions a request may name: an editor adds one only for a lost answer.
// That many fit the address of a request that waits for approval (pending.MaxQuery).
const maxReplaces = 50

const codeDraftChanged = "draft_changed"

// DraftClaim is what an editor knows of the draft it writes or publishes, so that it cannot take
// the place of a newer text that another window of the same person saved.
type DraftClaim struct {
	// Revision is the one its caller gives the draft this leaves; nil lets the database choose.
	Revision *uuid.UUID
	// Replaces holds the revisions the caller opened or sent. Empty says that it knew of no draft with
	// one; nil says nothing, and then the draft is replaced unasked, as it is for a script.
	Replaces []uuid.UUID
	// Leave is for a text that did not start from the private draft: a draft that Replaces does not name
	// stays as it is, and that is no conflict. An empty Replaces then names the draft without a revision.
	Leave bool
}

// claimOf is the claim of someone who read a draft; nil is one from before revisions, or none.
func claimOf(revision *uuid.UUID) DraftClaim {
	claim := DraftClaim{Replaces: []uuid.UUID{}}
	if revision != nil {
		claim.Replaces = append(claim.Replaces, *revision)
	}
	return claim
}

func (d DraftClaim) check() error {
	if len(d.Replaces) > maxReplaces {
		return apperr.Invalid(fmt.Sprintf("A draft can replace at most %d revisions.", maxReplaces))
	}
	return nil
}

func errDraftChanged() error {
	return apperr.Conflict(codeDraftChanged, "You saved a newer draft of this page somewhere else.")
}

// storeDraft writes a draft and fills in what the database decides. It compares the claim while it
// holds the row, so nothing comes in between. A request that is sent again after its answer got lost
// finds its own revision, which is no newer text.
func (s *Service) storeDraft(ctx context.Context, c identity.Caller, d *Draft, in DraftInput) error {
	if err := in.DraftClaim.check(); err != nil {
		return err
	}
	err := s.pool.QueryRow(ctx, `INSERT INTO drafts (page_id, user_id, title, document, schema_version, base_version, proposal_generation, proposal_decisions, revision)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::uuid)
		ON CONFLICT (page_id, user_id) DO UPDATE SET title = EXCLUDED.title, document = EXCLUDED.document,
			schema_version = EXCLUDED.schema_version, base_version = EXCLUDED.base_version, updated_at = now(), warned_at = NULL,
			proposal_generation = COALESCE(EXCLUDED.proposal_generation, drafts.proposal_generation),
			proposal_decisions = COALESCE(EXCLUDED.proposal_decisions, drafts.proposal_decisions),
			revision = EXCLUDED.revision
		WHERE $10::uuid[] IS NULL OR drafts.revision IS NULL OR drafts.revision = ANY($10) OR drafts.revision = $9
		RETURNING updated_at, proposal_generation, proposal_decisions, revision`, d.PageID, c.UserID, d.Title, d.Document, d.SchemaVersion, d.BaseVersion,
		in.ProposalGeneration, in.ProposalDecisions, in.Revision, in.Replaces).Scan(&d.UpdatedAt, &d.ProposalGeneration, &d.ProposalDecisions, &d.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return errDraftChanged()
	}
	return err
}

// removeDraft takes away the draft of a person whose text was published, shared or thrown away, unless
// it holds a text the claim does not know: that one is in neither.
func removeDraft(ctx context.Context, q db.Querier, c identity.Caller, pageID uuid.UUID, claim DraftClaim) error {
	removed, err := q.Exec(ctx, `DELETE FROM drafts WHERE page_id = $1 AND user_id = $2
		AND (revision = ANY($3::uuid[]) OR (NOT $4 AND $3::uuid[] IS NULL)
			OR (revision IS NULL AND (NOT $4 OR cardinality($3::uuid[]) = 0)))`, pageID, c.UserID, claim.Replaces, claim.Leave)
	if err != nil || claim.Leave || removed.RowsAffected() > 0 {
		return err
	}
	var stays bool
	err = q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM drafts WHERE page_id = $1 AND user_id = $2)", pageID, c.UserID).Scan(&stays)
	if err != nil || !stays {
		return err
	}
	return errDraftChanged()
}
