// SPDX-License-Identifier: Apache-2.0

package permissions

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Pages nobody can open (ACC-073, spec 114): a page whose own view restriction names nobody
// who can still use it. The rule lives here, once, for the console, the worker that tells the
// people who run a space, their list and their recovery (D6).

// MaxOrphanedListed bounds a list of pages nobody can open.
const MaxOrphanedListed = 100

// maxReasonRunes bounds the reason given for a recovery.
const maxReasonRunes = 500

// RecoveredBySpaceAdministrator marks, in the audit, a recovery by someone who runs the space
// rather than an administrator of the instance.
const RecoveredBySpaceAdministrator = "space_administrator"

// heldByNobody selects the restrictions, by page and kind, that name nobody who is active, on
// pages that are not in the trash. A group counts as someone: its members can change, and an
// administrator of groups can add one.
const heldByNobody = `SELECT DISTINCT r.page_id, r.kind, p.space_id, p.updated_at FROM page_restrictions r
	JOIN pages p ON p.id = r.page_id
	WHERE p.status <> 'trashed' AND NOT EXISTS (
		SELECT 1 FROM page_restrictions other
		LEFT JOIN users u ON other.subject_type = 'user' AND u.id = other.subject_id
		WHERE other.page_id = r.page_id AND other.kind = r.kind
			AND (other.subject_type <> 'user' OR u.status = 'active'))`

// OrphanedPagesSQL selects page_id, space_id and updated_at of every page whose own view
// restriction names nobody who is active. Nobody can open such a page until it is recovered.
// The console counts and lists it; it is one rule with the rest of this file.
const OrphanedPagesSQL = `SELECT n.page_id, n.space_id, n.updated_at FROM (` + heldByNobody + `) n WHERE n.kind = 'view'`

// LeftBehind is a space where one person's leaving left pages nobody can open: how many.
type LeftBehind struct {
	SpaceID uuid.UUID
	Pages   int
}

// LeftBehindBy finds, per space, the pages whose own view restriction named the person
// directly and now names nobody who is active (spec 114, D1). Someone named only through a
// group leaves nothing behind. At most limit spaces, in a fixed order.
func LeftBehindBy(ctx context.Context, q db.Querier, person uuid.UUID, limit int) ([]LeftBehind, error) {
	rows, err := q.Query(ctx, `SELECT o.space_id, count(*)::int FROM (`+OrphanedPagesSQL+`) o
		WHERE EXISTS (SELECT 1 FROM page_restrictions mine WHERE mine.page_id = o.page_id AND mine.kind = 'view'
			AND mine.subject_type = 'user' AND mine.subject_id = $1)
		GROUP BY o.space_id ORDER BY o.space_id LIMIT $2`, person, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LeftBehind])
}

// OrphanedPage is a restricted page that nobody can open: its id and its last change, never
// its title, which nobody who may read it is left to show.
type OrphanedPage struct {
	ID        uuid.UUID `json:"id"`
	UpdatedAt time.Time `json:"updated_at"`
}

// OrphanedPagesOf lists the pages of a space that nobody can open, for someone who holds
// administer in it (spec 114, D5), at most MaxOrphanedListed.
func (s *Service) OrphanedPagesOf(ctx context.Context, c identity.Caller, spaceID uuid.UUID) ([]OrphanedPage, error) {
	if err := s.RequireSpace(ctx, s.pool, c.UserID, spaceID, SpaceAdminister); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT o.page_id, o.updated_at FROM (`+OrphanedPagesSQL+`) o
		WHERE o.space_id = $1 ORDER BY o.updated_at DESC, o.page_id LIMIT $2`, spaceID, MaxOrphanedListed)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[OrphanedPage])
	if out == nil {
		out = []OrphanedPage{}
	}
	return out, err
}

// heldRestriction is one restriction, by page and kind.
type heldRestriction struct {
	page uuid.UUID
	kind string
}

// nobodyHolds reads which restrictions among those of the pages name nobody who is active.
func nobodyHolds(ctx context.Context, q db.Querier, pages []uuid.UUID) (map[heldRestriction]bool, error) {
	rows, err := q.Query(ctx, `SELECT n.page_id, n.kind FROM (`+heldByNobody+`) n WHERE n.page_id = ANY($1)`, pages)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (heldRestriction, error) {
		var h heldRestriction
		err := r.Scan(&h.page, &h.kind)
		return h, err
	})
	out := map[heldRestriction]bool{}
	for _, h := range list {
		out[h] = true
	}
	return out, err
}

// RecoverOrphanedPage lets someone who runs a space into one of its pages that nobody can open
// (spec 114, D4). It adds them only to the restrictions that name nobody who is active: the
// view restrictions on the page and above it, and the page's edit restriction. A view
// restriction above that still has someone on it, and does not let them in already, refuses
// the whole recovery: those people chose to keep the page from them, and are there to ask.
// The page is checked again inside the transaction. It is always audited.
func (s *Service) RecoverOrphanedPage(ctx context.Context, c identity.Caller, spaceID, pageID uuid.UUID, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > maxReasonRunes {
		return apperr.Invalid("Give a reason of at most 500 characters.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.RequireSpace(ctx, tx, c.UserID, spaceID, SpaceAdminister); err != nil {
			return err
		}
		space, page, err := s.LoadPage(ctx, tx, pageID)
		if err != nil {
			return err
		}
		if space.ID != spaceID {
			return apperr.NotFound()
		}
		opened, err := s.restrictionsToOpen(ctx, tx, c.UserID, page)
		if err != nil {
			return err
		}
		for _, h := range opened {
			if _, err := tx.Exec(ctx, `INSERT INTO page_restrictions (page_id, kind, subject_type, subject_id)
				VALUES ($1, $2, 'user', $3) ON CONFLICT DO NOTHING`, h.page, h.kind, c.UserID); err != nil {
				return err
			}
		}
		return recordChange(ctx, tx, c, "access.recovered", "page", pageID.String(), spaceID.String(),
			map[string]any{"reason": reason, "by": RecoveredBySpaceAdministrator})
	})
}

// restrictionsToOpen decides what a recovery by a space administrator opens, or why it is
// refused: the page's own view restriction must name nobody who is active, and every view
// restriction above must either name nobody who is active or let the person in already.
func (s *Service) restrictionsToOpen(ctx context.Context, q db.Querier, userID uuid.UUID, page PageFacts) ([]heldRestriction, error) {
	ids := []uuid.UUID{page.ID}
	for _, level := range page.ViewChain {
		ids = append(ids, level.PageID)
	}
	empty, err := nobodyHolds(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	if !empty[heldRestriction{page.ID, "view"}] {
		return nil, apperr.Conflict("not_orphaned", "Someone can still open this page: ask them.")
	}
	person, err := s.LoadUser(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	var out []heldRestriction
	for _, level := range page.ViewChain {
		view := heldRestriction{level.PageID, "view"}
		switch {
		case empty[view]:
			out = append(out, view)
		case !person.matchesAny(level.Subjects):
			return nil, apperr.Conflict("restriction_held", "A page above this one is restricted by people who are still here: ask them.")
		}
	}
	if edit := (heldRestriction{page.ID, "edit"}); empty[edit] {
		out = append(out, edit)
	}
	return out, nil
}
