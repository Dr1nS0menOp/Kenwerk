// SPDX-License-Identifier: Apache-2.0

package comments

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// AnchorProposal is the kind of anchor of a thread on a proposal in the working text of a page
// (spec 105, section 2.9). Such a thread is for people who may edit the page, for good: it is about
// words that perhaps nobody ever publishes.
const AnchorProposal = "proposal"

// NotOnProposal is the condition that leaves the threads on proposals out of what goes out of the
// page: exports and bundles hold no word of a proposal. It is about a comment `c`.
const NotOnProposal = `c.proposal_id IS NULL
	AND NOT EXISTS (SELECT 1 FROM comments pr WHERE pr.id = c.parent_id AND pr.proposal_id IS NOT NULL)`

// ProposalGate knows the proposals of a page. The proposals module implements it; it is defined
// here, where it is used, because that module already imports comments.
type ProposalGate interface {
	// HoldOpen reads an open proposal of a page and keeps it from ending until tx ends. It answers
	// not found for one of another page, and refuses one that is not open.
	HoldOpen(ctx context.Context, tx pgx.Tx, pageID, id uuid.UUID) (ProposalWords, error)
}

// ProposalWords is what a thread keeps of the proposal it is about.
type ProposalWords struct {
	Author        uuid.UUID
	Before, After string
}

// aboutProposal places a thread on a proposal. It asks for the right to edit first, so somebody
// without it learns nothing of the proposal, and takes the words from the index (D93).
func (s *Service) aboutProposal(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID, a *Anchor) (placement, error) {
	if err := s.features.RequireExperimental(ctx, tx, features.ExperimentalSuggestMode); err != nil {
		return placement{}, err
	}
	if err := s.perms.RequirePage(ctx, tx, c.UserID, pageID, permissions.PageEdit, uuid.Nil); err != nil {
		return placement{}, err
	}
	if a.ProposalID == nil {
		return placement{}, apperr.Invalid("Choose a proposal to comment on.")
	}
	words, err := s.proposals.HoldOpen(ctx, tx, pageID, *a.ProposalID)
	if err != nil {
		return placement{}, err
	}
	return placement{editorsOnly: true, proposalBy: &words.Author, anchor: &Anchor{Kind: AnchorProposal, ProposalID: a.ProposalID, By: &words.Author,
		Before: words.Before, After: words.After}}, nil
}

// Ending is what became of a proposal, and of whose doing; By is the zero id when nobody is named.
type Ending struct {
	Outcome string
	By      uuid.UUID
}

// ProposalChange is a change of proposals of a page that their threads follow, in its transaction.
type ProposalChange struct {
	PageID, SpaceID uuid.UUID
	// Caller is the person whose request it is; nil for a store of the editing service.
	Caller *identity.Caller
}

// ProposalsEnded notes on the threads of proposals what became of these, and resolves those that
// are open (D94). A thread that knew of an end already keeps its status: a person may have opened
// it again since.
func ProposalsEnded(ctx context.Context, tx pgx.Tx, p ProposalChange, endings map[uuid.UUID]Ending) error {
	ids, outcomes, deciders := []uuid.UUID{}, []string{}, []*uuid.UUID{}
	for id, e := range endings {
		var by *uuid.UUID
		if e.By != uuid.Nil {
			by = &e.By
		}
		ids, outcomes, deciders = append(ids, id), append(outcomes, e.Outcome), append(deciders, by)
	}
	tag, err := tx.Exec(ctx, `UPDATE comments c SET
			anchor = c.anchor || jsonb_build_object('outcome', e.outcome)
				|| CASE WHEN NOT c.anchor ? 'outcome' AND c.status = 'open' THEN '{"resolved_by_outcome": true}'::jsonb ELSE '{}' END,
			resolved_by = CASE WHEN NOT c.anchor ? 'outcome' AND c.status = 'open' THEN e.decider ELSE c.resolved_by END,
			resolved_at = CASE WHEN NOT c.anchor ? 'outcome' AND c.status = 'open' THEN now() ELSE c.resolved_at END,
			status = CASE WHEN NOT c.anchor ? 'outcome' THEN 'resolved' ELSE c.status END
		FROM unnest($2::uuid[], $3::text[], $4::uuid[]) AS e (id, outcome, decider)
		WHERE c.proposal_id = e.id AND c.page_id = $1`, p.PageID, ids, outcomes, deciders)
	if err != nil {
		return err
	}
	return p.record(ctx, tx, "comment.resolved_with_proposal", tag.RowsAffected())
}

// ProposalsBack opens the threads that the end of these proposals resolved, now that an Undo
// brought the proposals back. One that a person resolved stays resolved.
func ProposalsBack(ctx context.Context, tx pgx.Tx, p ProposalChange, ids []uuid.UUID) error {
	tag, err := tx.Exec(ctx, `UPDATE comments SET anchor = anchor - 'outcome' - 'resolved_by_outcome',
			resolved_by = CASE WHEN anchor ? 'resolved_by_outcome' THEN NULL ELSE resolved_by END,
			resolved_at = CASE WHEN anchor ? 'resolved_by_outcome' THEN NULL ELSE resolved_at END,
			status = CASE WHEN anchor ? 'resolved_by_outcome' THEN 'open' ELSE status END
		WHERE page_id = $1 AND proposal_id = ANY($2) AND anchor ? 'outcome'`, p.PageID, ids)
	if err != nil {
		return err
	}
	return p.record(ctx, tx, "comment.reopened_with_proposal", tag.RowsAffected())
}

// record writes one event for all the threads of a page that a change of proposals touched.
func (p ProposalChange) record(ctx context.Context, tx pgx.Tx, action string, threads int64) error {
	if threads == 0 {
		return nil
	}
	details := map[string]any{"threads": threads}
	e := audit.Event{ActorType: audit.ActorSystem, Action: action, ObjectType: "page", ObjectID: p.PageID.String(),
		SpaceID: p.SpaceID.String(), Result: audit.ResultSuccess, Details: details}
	if p.Caller != nil {
		e = p.Caller.Event(action, "page", p.PageID.String(), p.SpaceID.String(), details)
	}
	if _, err := audit.Record(ctx, tx, e); err != nil {
		return err
	}
	_, err := outbox.Enqueue(ctx, tx, action, map[string]any{"page_id": p.PageID, "space_id": p.SpaceID, "threads": threads})
	return err
}

// CountOnProposals counts the comments of the threads on each proposal. The caller has checked that
// they are for someone who may edit the page.
func CountOnProposals(ctx context.Context, q db.Querier, ids []uuid.UUID) (map[uuid.UUID]int, error) {
	out := map[uuid.UUID]int{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT r.proposal_id, (CASE WHEN r.trash_item_id IS NULL AND NOT r.purged THEN 1 ELSE 0 END
			+ (SELECT count(*) FROM comments c WHERE c.parent_id = r.id AND c.trash_item_id IS NULL AND NOT c.purged))::int
		FROM comments r WHERE r.proposal_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	var n int
	_, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error {
		out[id] += n
		return nil
	})
	return out, err
}

// anchorLeft is what a removed first comment of a thread still says of its place. Its words and
// quote go; that it stood on a proposal stays, so the thread is still listed there.
func anchorLeft(v row) *Anchor {
	if v.Anchor == nil || v.Anchor.Kind != AnchorProposal {
		return nil
	}
	return &Anchor{Kind: AnchorProposal, ProposalID: v.Anchor.ProposalID, By: v.Anchor.By, Outcome: v.Anchor.Outcome}
}

// proposalAuthor is who made the proposal the thread of root is on, and nil in any other thread.
func proposalAuthor(root row) *uuid.UUID {
	if root.Anchor == nil || root.Anchor.Kind != AnchorProposal {
		return nil
	}
	return root.Anchor.By
}

// onProposal says whether a comment is in a thread on a proposal.
func onProposal(ctx context.Context, q db.Querier, v row) (bool, error) {
	var on bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM comments WHERE id = $1 AND proposal_id IS NOT NULL)", rootOf(v)).Scan(&on)
	return on, err
}

// titleInTrash names a comment in the trash of its space. The trash is read by people who run the
// space, also by those who may not edit the page, so one on a proposal shows none of its words.
func titleInTrash(ctx context.Context, q db.Querier, v row) (string, error) {
	hidden, err := onProposal(ctx, q, v)
	if err != nil || hidden {
		return untitledComment, err
	}
	return trashTitle(v.Body), nil
}

// blankDecided takes the words out of the threads on decided proposals of a page: what one removed or
// added may be the words that a removed version must take along. It gives the number of threads.
func blankDecided(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) (int, error) {
	tag, err := tx.Exec(ctx, `UPDATE comments SET anchor = anchor - 'before' - 'after'
		WHERE page_id = $1 AND proposal_id IS NOT NULL AND anchor ? 'outcome' AND (anchor ? 'before' OR anchor ? 'after')`, pageID)
	return int(tag.RowsAffected()), err
}

func rootOf(v row) uuid.UUID {
	if v.ParentID != nil {
		return *v.ParentID
	}
	return v.ID
}

// storedAnchor gives an anchor as it is stored, and the proposal its thread is on.
func storedAnchor(a *Anchor) (raw []byte, proposal *uuid.UUID, err error) {
	if a == nil {
		return nil, nil, nil
	}
	if a.Kind == AnchorProposal {
		proposal = a.ProposalID
	}
	raw, err = json.Marshal(a)
	return raw, proposal, err
}
