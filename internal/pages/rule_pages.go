// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// RuleQuery chooses the pages a For each step of a rule goes through (spec 121, PLT-071 to
// PLT-073): the filters of the Content screen, or the pages related to one page. A field left
// empty chooses every page.
type RuleQuery struct {
	// SpaceID narrows the pages to the space of a rule of a space.
	SpaceID *uuid.UUID
	// Spaces narrows them to the chosen spaces of a rule of the instance; none means every space.
	Spaces []uuid.UUID
	// Authors and Owners match a page that one of the people wrote a version of, or owns.
	Authors []uuid.UUID
	Owners  []uuid.UUID
	// OwnerDisabled matches a page whose owner's account is not active.
	OwnerDisabled bool
	Stage         string
	Label         string
	// InactiveMonths matches a page not changed for that many months, without the pages that have
	// children unless WithParents, as the Content screen does (SPC-061).
	InactiveMonths int
	WithParents    bool
	// The first and last day of a change, and of the creation, each counted whole.
	ChangedFrom, ChangedUntil *time.Time
	CreatedFrom, CreatedUntil *time.Time
	// Related matches the children, the pages below, the pages linked to or the pages that link to
	// RelatedTo: RelatedChildren, RelatedBelow, RelatedLinksTo or RelatedLinkedFrom.
	Related   string
	RelatedTo *uuid.UUID
	Limit     int
}

// How the pages of a RuleQuery hang together with RelatedTo.
const (
	RelatedChildren   = "children"
	RelatedBelow      = "below"
	RelatedLinksTo    = "links_to"
	RelatedLinkedFrom = "linked_from"
)

// rulePagesSQL lists, as one person sees them, the pages that meet every filter, with the same
// tests as contentSQL, so a rule and the Content screen find the same pages. The order is the
// oldest change first, then the id, so the same pages come first each time.
const rulePagesSQL = `SELECT p.id FROM pages p
	JOIN perm_listed_pages($1, $2) v ON v.page_id = p.id
	LEFT JOIN users o ON o.id = COALESCE(p.owner_id, p.created_by)
	WHERE p.status = 'published' AND p.kind = ANY($3)
	  AND ($4::uuid IS NULL OR p.space_id = $4)
	  AND (cardinality($5::uuid[]) = 0 OR p.space_id = ANY($5))
	  AND (cardinality($6::uuid[]) = 0 OR EXISTS (SELECT 1 FROM page_versions w WHERE w.page_id = p.id AND w.author_id = ANY($6)))
	  AND (cardinality($7::uuid[]) = 0 OR COALESCE(p.owner_id, p.created_by) = ANY($7))
	  AND (NOT $8 OR o.status IS DISTINCT FROM 'active')
	  AND ($9 = '' OR p.stage_text = $9)
	  AND ($10 = '' OR EXISTS (SELECT 1 FROM page_labels l WHERE l.page_id = p.id AND l.label = $10))
	  AND ($11 = 0 OR (p.updated_at < now() - make_interval(months => $11)
	       AND ($12 OR NOT EXISTS (SELECT 1 FROM pages c WHERE c.parent_id = p.id AND c.status <> 'trashed' AND c.archived_at IS NULL))))
	  AND ($13::timestamptz IS NULL OR p.updated_at >= $13)
	  AND ($14::timestamptz IS NULL OR p.updated_at < $14::timestamptz + interval '1 day')
	  AND ($15::timestamptz IS NULL OR p.created_at >= $15)
	  AND ($16::timestamptz IS NULL OR p.created_at < $16::timestamptz + interval '1 day')
	  AND CASE $17
	      WHEN '' THEN true
	      WHEN 'children' THEN p.parent_id = $18
	      WHEN 'below' THEN EXISTS (SELECT 1 FROM page_tree t WHERE t.ancestor_id = $18 AND t.descendant_id = p.id AND t.depth > 0)
	      WHEN 'links_to' THEN EXISTS (SELECT 1 FROM page_links k WHERE k.source_id = $18 AND k.target_id = p.id)
	      WHEN 'linked_from' THEN EXISTS (SELECT 1 FROM page_links k WHERE k.target_id = $18 AND k.source_id = p.id)
	      ELSE false END
	ORDER BY p.updated_at, p.id
	LIMIT $19`

// PagesForRule lists the pages of a set of a rule as c sees them (spec 121, D26): only what c may
// see is listed, in one query, never more than q.Limit. The rule's run then acts on each page
// through the methods a person uses, as c, so a page in the list grants nothing.
func (s *Service) PagesForRule(ctx context.Context, c identity.Caller, q RuleQuery) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, rulePagesSQL, c.UserID, permissions.CredentialSpaces(ctx), treeKinds, q.SpaceID, noneIfNil(q.Spaces),
		noneIfNil(q.Authors), noneIfNil(q.Owners), q.OwnerDisabled, q.Stage, q.Label, q.InactiveMonths, q.WithParents,
		q.ChangedFrom, q.ChangedUntil, q.CreatedFrom, q.CreatedUntil, q.Related, q.RelatedTo, q.Limit)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if list == nil {
		list = []uuid.UUID{}
	}
	return list, err
}

// TreeKinds gives the kinds of page that have a place in the tree, the kinds a set of a rule
// holds (spec 121, D26). It is a copy, so a caller cannot change the list.
func TreeKinds() []string { return slices.Clone(treeKinds) }

// noneIfNil gives a list SQL can take, never nil.
func noneIfNil(ids []uuid.UUID) []uuid.UUID {
	if ids == nil {
		return []uuid.UUID{}
	}
	return ids
}
