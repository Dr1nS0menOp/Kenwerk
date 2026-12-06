// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"bytes"
	"context"
	"maps"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// maxHandedOver bounds the pages one hand-over moves; the button hands over the rest.
const maxHandedOver = 5000

// ownedBy is true for a page p that a person owns as the user's screen counts it: published,
// not a template's own page, owned by them or created by them where nobody was made owner
// (spec 114, D8). identity.UserReach counts the same pages.
const ownedBy = `COALESCE(p.owner_id, p.created_by) = $1 AND p.status = 'published' AND p.kind <> 'template'`

// HandOver is what a hand-over did: the pages that went, and those that stay with the person
// because the receiver cannot see them, or because there were more than one request moves.
type HandOver struct {
	Handed int `json:"handed"`
	Kept   int `json:"kept"`
}

// HandOverPages gives the pages a person owns to a colleague, as far as the colleague may view
// them (spec 114, D7 to D9, ADM-010). Ownership gives no right, so nobody's access changes. Only
// the owner changes: the pages do not look changed, and search is not rewritten. The receiver
// is an active member who is not the person; the route requires administrator. Each space gets
// its own audit event, so the audit of every space shows the hand-over.
func (s *Service) HandOverPages(ctx context.Context, c identity.Caller, from, to uuid.UUID) (HandOver, error) {
	var out HandOver
	if from == to {
		return out, apperr.Invalid("Hand the pages over to someone else.")
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.checkHandOver(ctx, tx, from, to); err != nil {
			return err
		}
		perSpace, err := handOverRows(ctx, tx, from, to)
		if err != nil {
			return err
		}
		if out.Handed, err = (handOverAudit{caller: c, from: from, to: to}).record(ctx, tx, perSpace); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM pages p WHERE "+ownedBy, from).Scan(&out.Kept); err != nil {
			return err
		}
		_, err = outbox.Enqueue(ctx, tx, "user.pages_handed_over",
			map[string]any{"object_id": from, "to": to, "actor_id": c.UserID, "pages": out.Handed})
		return err
	})
	return out, err
}

// checkHandOver refuses a hand-over from someone unknown, or to someone who cannot take pages:
// only an active member can (D7).
func (s *Service) checkHandOver(ctx context.Context, tx pgx.Tx, from, to uuid.UUID) error {
	leaver, err := s.perms.LoadUser(ctx, tx, from)
	if err != nil {
		return err
	}
	if leaver.Type == "" {
		return apperr.NotFound()
	}
	receiver, err := s.perms.LoadUser(ctx, tx, to)
	if err != nil {
		return err
	}
	if !receiver.Active || receiver.Type != identity.TypeMember {
		return apperr.Invalid("Hand the pages over to a member whose account is active.")
	}
	return nil
}

// handOverAudit is who handed whose pages to whom, for the audit of each space.
type handOverAudit struct {
	caller   identity.Caller
	from, to uuid.UUID
}

// record audits the hand-over once per space, in a fixed order of spaces, and returns the
// number of pages handed over (D9).
func (h handOverAudit) record(ctx context.Context, tx pgx.Tx, perSpace map[uuid.UUID]int) (int, error) {
	spaces := slices.SortedFunc(maps.Keys(perSpace), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	from, to := h.from, h.to
	handed := 0
	for _, space := range spaces {
		n := perSpace[space]
		handed += n
		if _, err := audit.Record(ctx, tx, h.caller.Event("page.owners_handed_over", "user", from.String(), space.String(),
			map[string]any{"to": to, "pages": n})); err != nil {
			return 0, err
		}
	}
	return handed, nil
}

// handOverRows moves the owner of the pages the receiver may view, and counts them per space.
// The route is for administrators, which no credential with a space limit reaches, so the
// limit passed on is none in practice; it is passed as every list passes it (spec 096).
func handOverRows(ctx context.Context, tx pgx.Tx, from, to uuid.UUID) (map[uuid.UUID]int, error) {
	rows, err := tx.Query(ctx, `UPDATE pages SET owner_id = $2 WHERE id IN (
			SELECT p.id FROM pages p WHERE `+ownedBy+`
				AND p.id IN (SELECT v.page_id FROM perm_visible_pages($2, $4) v)
			ORDER BY p.id LIMIT $3)
		RETURNING space_id`, from, to, maxHandedOver, permissions.CredentialSpaces(ctx))
	if err != nil {
		return nil, err
	}
	spaces, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]int{}
	for _, space := range spaces {
		out[space]++
	}
	return out, nil
}
