// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
)

// DecideProposals applies decisions about proposals to the text people share where the editing
// service is not installed, and records them, for a caller without a browser (spec 105, section 4.9).
// It is one transaction, so all of it happens or nothing. Someone whose draft started from the text
// before is told when they publish.
func (s *Service) DecideProposals(ctx context.Context, c identity.Caller, id uuid.UUID, r proposals.Request) (proposals.Counts, error) {
	if err := r.Check(); err != nil {
		return proposals.Counts{}, err
	}
	var decided proposals.Decisions
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := lockPage(ctx, tx, id); err != nil {
			return err
		}
		if err := s.perms.RequirePage(ctx, tx, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
			return err
		}
		if err := s.requireTurns(ctx, tx); err != nil {
			return err
		}
		h, err := s.decideShared(ctx, tx, c, id, r)
		if err != nil || h.recorded == nil {
			return err
		}
		decided = h.Decisions
		return h.recorded.Announce(ctx, tx)
	})
	if err != nil {
		return proposals.Counts{}, err
	}
	return decided.Counts(), nil
}

// decideShared puts the decided text in the place of the shared text. What it recorded is nil when
// "all" named nothing. The caller holds the row of the page, and announces last.
func (s *Service) decideShared(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID, r proposals.Request) (*sharing, error) {
	if s.sharedDrafts != nil {
		// In the order of a publish and of a store of the editing service (openSharing).
		if _, _, err := s.sharedDrafts.LockDraft(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	stored, err := proposals.LockShared(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	h := &sharing{caller: c, pageID: id, byServer: true}
	if h.shared, err = s.currentShared(ctx, tx, id, stored); err != nil {
		return nil, err
	}
	h.Generation = h.shared.Generation
	text, err := h.shared.Text()
	if err != nil {
		return nil, err
	}
	if h.Decisions, err = r.In(ctx, tx, id, c.UserID, document.Proposals(text)); err != nil || h.Decisions.Empty() {
		return h, err
	}
	if h.working, err = h.Decisions.Apply(text); err != nil {
		return nil, err
	}
	if err := h.compare(ctx, tx); err != nil {
		return nil, err
	}
	return h, s.keepShared(ctx, tx, h, h.shared.Title, h.shared.BaseVersion)
}
