// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// What a release of many pages reads and writes of pages set by set (spec 122, M5): the same as
// the functions of release.go, page by page, in a few statements for the whole set.

// SourcesForRelease is SourceForRelease for many pages, in three statements. A page that is
// gone is left out.
func SourcesForRelease(ctx context.Context, q db.Querier, list []uuid.UUID) (map[uuid.UUID]ReleaseSource, error) {
	out := map[uuid.UUID]ReleaseSource{}
	if len(list) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, "SELECT "+pageColumns+" FROM pages WHERE id = ANY($1)", list)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Page, error) { return scanPage(r) })
	if err != nil {
		return nil, err
	}
	for _, p := range found {
		out[p.ID] = ReleaseSource{Page: p, Labels: []string{}, Ancestors: []uuid.UUID{}}
	}
	if err := addReleaseLabels(ctx, q, list, out); err != nil {
		return nil, err
	}
	return out, addReleaseAncestors(ctx, q, list, out)
}

func addReleaseLabels(ctx context.Context, q db.Querier, list []uuid.UUID, out map[uuid.UUID]ReleaseSource) error {
	rows, err := q.Query(ctx, `SELECT page_id, array_agg(label ORDER BY label) FROM page_labels WHERE page_id = ANY($1) GROUP BY page_id`, list)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var labels []string
		if err := rows.Scan(&id, &labels); err != nil {
			return err
		}
		if src, ok := out[id]; ok {
			src.Labels = labels
			out[id] = src
		}
	}
	return rows.Err()
}

func addReleaseAncestors(ctx context.Context, q db.Querier, list []uuid.UUID, out map[uuid.UUID]ReleaseSource) error {
	rows, err := q.Query(ctx, `SELECT descendant_id, ancestor_id FROM page_tree WHERE descendant_id = ANY($1) AND depth > 0
		ORDER BY descendant_id, depth`, list)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, ancestor uuid.UUID
		if err := rows.Scan(&id, &ancestor); err != nil {
			return err
		}
		if src, ok := out[id]; ok {
			src.Ancestors = append(src.Ancestors, ancestor)
			out[id] = src
		}
	}
	return rows.Err()
}

// VersionKey names one version of one page.
type VersionKey struct {
	PageID uuid.UUID
	Number int
}

// VersionsForRelease is VersionForRelease for many versions, in one statement. A version that is
// not there has no entry: the caller says "not found" when it needs it, as VersionForRelease
// does.
func VersionsForRelease(ctx context.Context, q db.Querier, list []VersionKey) (map[VersionKey]ReleasedVersion, error) {
	out := map[VersionKey]ReleasedVersion{}
	if len(list) == 0 {
		return out, nil
	}
	pageIDs := make([]uuid.UUID, 0, len(list))
	numbers := make([]int, 0, len(list))
	for _, k := range list {
		pageIDs, numbers = append(pageIDs, k.PageID), append(numbers, k.Number)
	}
	rows, err := q.Query(ctx, `SELECT v.page_id, v.number, v.title, v.document, page_pair_content_hash(v.document), v.summary
		FROM unnest($1::uuid[], $2::int[]) AS w(page_id, number) JOIN page_versions v ON v.page_id = w.page_id AND v.number = w.number`,
		pageIDs, numbers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k VersionKey
		var v ReleasedVersion
		var raw []byte
		if err := rows.Scan(&k.PageID, &k.Number, &v.Title, &raw, &v.Hash, &v.Summary); err != nil {
			return nil, err
		}
		if v.Doc, err = document.Parse(raw); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// StoredVersion is the document of a version as it is stored.
type StoredVersion struct {
	PageID   uuid.UUID
	Document string
}

// StoredVersions reads the documents of versions. A version that is not there has no entry. It
// checks no access.
func StoredVersions(ctx context.Context, q db.Querier, list []VersionKey) ([]StoredVersion, error) {
	pageIDs := make([]uuid.UUID, 0, len(list))
	numbers := make([]int, 0, len(list))
	for _, k := range list {
		pageIDs, numbers = append(pageIDs, k.PageID), append(numbers, k.Number)
	}
	rows, err := q.Query(ctx, `SELECT v.page_id, v.document::text
		FROM unnest($1::uuid[], $2::int[]) AS w(page_id, number) JOIN page_versions v ON v.page_id = w.page_id AND v.number = w.number`,
		pageIDs, numbers)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StoredVersion])
}

// TwinHashes reads the content hash of versions of twins, as VersionForRelease gives it, in one
// statement. A version that is not there has no entry.
func TwinHashes(ctx context.Context, q db.Querier, list []VersionKey) (map[VersionKey]string, error) {
	out := map[VersionKey]string{}
	if len(list) == 0 {
		return out, nil
	}
	pageIDs := make([]uuid.UUID, 0, len(list))
	numbers := make([]int, 0, len(list))
	for _, k := range list {
		pageIDs, numbers = append(pageIDs, k.PageID), append(numbers, k.Number)
	}
	rows, err := q.Query(ctx, `SELECT v.page_id, v.number, page_pair_content_hash(v.document)
		FROM unnest($1::uuid[], $2::int[]) AS w(page_id, number) JOIN page_versions v ON v.page_id = w.page_id AND v.number = w.number`,
		pageIDs, numbers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k VersionKey
		var hash string
		if err := rows.Scan(&k.PageID, &k.Number, &hash); err != nil {
			return nil, err
		}
		out[k] = hash
	}
	return out, rows.Err()
}

// NewTwin is a twin that MakeTwins adds. Its id is made beforehand, so a twin below it in the same
// set can name it as its parent.
type NewTwin struct {
	ID     uuid.UUID
	Parent *uuid.UUID
	Src    Page
}

// MakeTwins is MakeTwin for many twins of one published space, in the order given: each takes
// its place at the end of its siblings, as one MakeTwin after another would give it. A parent is
// a twin that exists already, or one earlier in the list.
func (s *Service) MakeTwins(ctx context.Context, tx pgx.Tx, c identity.Caller, spaceID uuid.UUID, list []NewTwin) error {
	if len(list) == 0 {
		return nil
	}
	if err := lockTree(ctx, tx, spaceID); err != nil {
		return err
	}
	positions, err := twinPositions(ctx, tx, spaceID, list)
	if err != nil {
		return err
	}
	made, err := s.insertTwins(ctx, tx, c, spaceID, list, positions)
	if err != nil {
		return err
	}
	if err := insertTwinTree(ctx, tx, list); err != nil {
		return err
	}
	events := make([]audit.Event, 0, len(list))
	sent := make([]outbox.Event, 0, len(list))
	for _, t := range list {
		e, out := pageEvent(c, "page.created", made[t.ID], map[string]any{"parent_id": t.Parent, "kind": made[t.ID].Kind}, nil)
		events, sent = append(events, e), append(sent, out)
	}
	if err := audit.RecordMany(ctx, tx, events); err != nil {
		return err
	}
	if err := outbox.EnqueueMany(ctx, tx, sent); err != nil {
		return err
	}
	return s.settleNewMany(ctx, tx, c, list)
}

// twinPositions works out the position of each new twin: after the siblings it has, and after
// the twins before it in the list that go below the same parent. Kinds outside the tree take a
// position and leave none taken, as insert does.
func twinPositions(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID, list []NewTwin) ([]int, error) {
	newIDs := map[uuid.UUID]bool{}
	var parents []uuid.UUID
	top := false
	for _, t := range list {
		newIDs[t.ID] = true
		switch {
		case t.Parent == nil:
			top = true
		case !newIDs[*t.Parent] && !slices.Contains(parents, *t.Parent):
			parents = append(parents, *t.Parent)
		}
	}
	next, err := nextPositions(ctx, tx, spaceID, parents, top)
	if err != nil {
		return nil, err
	}
	out := make([]int, 0, len(list))
	for _, t := range list {
		key := uuid.Nil
		if t.Parent != nil {
			key = *t.Parent
		}
		pos := next[key]
		out = append(out, pos)
		if slices.Contains(treeKinds, kindOrPage(t.Src.Kind)) {
			next[key] = pos + 1
		}
	}
	return out, nil
}

// nextPositions reads the next free position below each parent, and at the top of the space
// when top is set; uuid.Nil stands for the top. A parent with no children has no entry.
func nextPositions(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID, parents []uuid.UUID, top bool) (map[uuid.UUID]int, error) {
	rows, err := tx.Query(ctx, `SELECT COALESCE(parent_id, $4::uuid), max(position) + 1 FROM pages
		WHERE space_id = $1 AND kind = ANY($2) AND (parent_id = ANY($3) OR ($5 AND parent_id IS NULL)) GROUP BY parent_id`,
		spaceID, treeKinds, parents, uuid.Nil, top)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	next := map[uuid.UUID]int{}
	for rows.Next() {
		var parent uuid.UUID
		var n int
		if err := rows.Scan(&parent, &n); err != nil {
			return nil, err
		}
		next[parent] = n
	}
	return next, rows.Err()
}

func kindOrPage(kind string) string {
	if kind == "" {
		return KindPage
	}
	return kind
}

// insertTwins adds the rows of new twins, as insert adds the row of one.
func (s *Service) insertTwins(ctx context.Context, tx pgx.Tx, c identity.Caller, spaceID uuid.UUID, list []NewTwin, positions []int) (map[uuid.UUID]Page, error) {
	newIDs := make([]uuid.UUID, 0, len(list))
	parents := make([]*uuid.UUID, 0, len(list))
	titles := make([]string, 0, len(list))
	kinds := make([]string, 0, len(list))
	links := make([]string, 0, len(list))
	displays := make([]string, 0, len(list))
	for _, t := range list {
		newIDs, parents = append(newIDs, t.ID), append(parents, t.Parent)
		titles, kinds, links = append(titles, t.Src.Title), append(kinds, kindOrPage(t.Src.Kind)), append(links, t.Src.LinkTarget)
		displays = append(displays, displayOrOpen(t.Src.LinkDisplay))
	}
	rows, err := tx.Query(ctx, `INSERT INTO pages (id, origin_instance_id, space_id, parent_id, position, title, status,
			created_by, updated_by, owner_id, kind, link_target, link_display, title_align)
		SELECT t.id, $2, $3, t.parent, t.position, t.title, 'draft', $4, $4, $4, t.kind, t.link, t.display, (SELECT title_align FROM spaces WHERE id = $3)
		FROM unnest($1::uuid[], $5::uuid[], $6::int[], $7::text[], $8::text[], $9::text[], $10::text[])
			WITH ORDINALITY AS t(id, parent, position, title, kind, link, display, ord)
		ORDER BY t.ord
		RETURNING `+pageColumns,
		newIDs, s.instanceID, spaceID, c.UserID, parents, positions, titles, kinds, links, displays)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Page, error) { return scanPage(r) })
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]Page{}
	for _, p := range found {
		out[p.ID] = p
	}
	return out, nil
}

// insertTwinTree adds the closure rows of new twins: each below the ancestors of its parent, a
// parent made in the same list included.
func insertTwinTree(ctx context.Context, tx pgx.Tx, list []NewTwin) error {
	var known []uuid.UUID
	for _, t := range list {
		if t.Parent != nil {
			known = append(known, *t.Parent)
		}
	}
	above, err := treeLinksOf(ctx, tx, known)
	if err != nil {
		return err
	}
	var ancestors, descendants []uuid.UUID
	var depths []int
	for _, t := range list {
		mine := []treeLink{{ancestor: t.ID, depth: 0}}
		if t.Parent != nil {
			for _, l := range above[*t.Parent] {
				mine = append(mine, treeLink{ancestor: l.ancestor, depth: l.depth + 1})
			}
		}
		above[t.ID] = mine
		for _, l := range mine {
			ancestors, descendants, depths = append(ancestors, l.ancestor), append(descendants, t.ID), append(depths, l.depth)
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO page_tree (ancestor_id, descendant_id, depth)
		SELECT * FROM unnest($1::uuid[], $2::uuid[], $3::int[])`, ancestors, descendants, depths)
	return err
}

// treeLink is a row of the closure of the tree, seen from the page below.
type treeLink struct {
	ancestor uuid.UUID
	depth    int
}

// treeLinksOf reads the closure rows of pages, by the page below.
func treeLinksOf(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID][]treeLink, error) {
	rows, err := tx.Query(ctx, "SELECT descendant_id, ancestor_id, depth FROM page_tree WHERE descendant_id = ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]treeLink{}
	for rows.Next() {
		var id uuid.UUID
		var l treeLink
		if err := rows.Scan(&id, &l.ancestor, &l.depth); err != nil {
			return nil, err
		}
		out[id] = append(out[id], l)
	}
	return out, rows.Err()
}

// settleNewMany is settleNew for each new twin, in one statement when nothing governs them, as
// nothing does in a published space (PUB-703).
func (s *Service) settleNewMany(ctx context.Context, tx pgx.Tx, c identity.Caller, list []NewTwin) error {
	newIDs := make([]uuid.UUID, 0, len(list))
	for _, t := range list {
		newIDs = append(newIDs, t.ID)
	}
	gov, err := governingOf(ctx, tx, newIDs)
	if err != nil {
		return err
	}
	for _, id := range newIDs {
		if _, ok := gov[id]; !ok {
			continue
		}
		if _, err := s.settle(ctx, tx, c, []uuid.UUID{id}, settleCreated); err != nil {
			return err
		}
	}
	return nil
}

// SetTwinOwners is SetTwinOwner for many twins, in one statement.
func SetTwinOwners(ctx context.Context, tx pgx.Tx, list []uuid.UUID, owner uuid.UUID) error {
	if len(list) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE pages SET owner_id = $2 WHERE id = ANY($1)", list, owner)
	return err
}
