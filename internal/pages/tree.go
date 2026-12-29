// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/collab"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
	"github.com/kenwerk/kenwerk/internal/trash"
)

func subtree(ctx context.Context, q db.Querier, id uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, "SELECT descendant_id FROM page_tree WHERE ancestor_id = $1 ORDER BY depth", id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// viewRestricted returns the pages at or above id that carry a view restriction.
func viewRestricted(ctx context.Context, q db.Querier, id uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT DISTINCT t.ancestor_id FROM page_tree t
		JOIN page_restrictions r ON r.page_id = t.ancestor_id AND r.kind = 'view'
		WHERE t.descendant_id = $1`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// ViewRestricted says whether a page, or a page above it, carries a view restriction.
func ViewRestricted(ctx context.Context, q db.Querier, id uuid.UUID) (bool, error) {
	closed, err := viewRestricted(ctx, q, id)
	return len(closed) > 0, err
}

// MoveInput says where a page goes: under ParentID (nil = top level), before
// sibling BeforeID (nil = at the end), and to another space when SpaceID is set.
type MoveInput struct {
	SpaceID  *uuid.UUID
	ParentID *uuid.UUID
	BeforeID *uuid.UUID
}

// Move changes the parent and/or position of a page.
func (s *Service) Move(ctx context.Context, c identity.Caller, id uuid.UUID, in MoveInput) (Page, error) {
	var out Page
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		before, err := load(ctx, tx, id)
		if err != nil {
			return err
		}
		target, action := before.SpaceID, permissions.PageEdit
		if in.SpaceID != nil && *in.SpaceID != before.SpaceID {
			target, action = *in.SpaceID, permissions.PageMoveOut
		}
		p, err := s.holdInTrees(ctx, tx, c, before, target, action)
		if err != nil {
			return err
		}
		if p.Kind == KindPost && in.ParentID != nil {
			return apperr.Invalid("A blog post has no place in the tree.")
		}
		if target != p.SpaceID {
			out, err = s.moveToSpace(ctx, tx, c, p, in)
			return err
		}
		if err := s.perms.RequirePage(ctx, tx, c.UserID, id, permissions.CreatePermission(p.Kind), uuid.Nil); err != nil {
			return err
		}
		sameParent := (p.ParentID == nil && in.ParentID == nil) ||
			(p.ParentID != nil && in.ParentID != nil && *p.ParentID == *in.ParentID)
		if !sameParent {
			if err := s.reparent(ctx, tx, c, p, in.ParentID); err != nil {
				return err
			}
		}
		if err := reposition(ctx, tx, p, in); err != nil {
			return err
		}
		if !sameParent {
			// Into a branch it joins in the start state, out of one it is ordinary again (DOC-410).
			if err := s.settleBranch(ctx, tx, c, id, settleMoved); err != nil {
				return err
			}
		}
		out, err = load(ctx, tx, id)
		if err != nil {
			return err
		}
		return record(ctx, tx, c, "page.moved", out, map[string]any{"from_parent": p.ParentID, "to_parent": in.ParentID})
	})
	return out, err
}

func (s *Service) reparent(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, parent *uuid.UUID) error {
	var before, after []uuid.UUID
	var err error
	if p.ParentID != nil {
		if before, err = viewRestricted(ctx, tx, *p.ParentID); err != nil {
			return err
		}
	}
	if parent != nil {
		if err := s.checkParent(ctx, tx, c, placement{spaceID: p.SpaceID, parent: *parent, kind: p.Kind}); err != nil {
			return err
		}
		tree, err := subtree(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if slices.Contains(tree, *parent) {
			return apperr.Conflict("move_into_self", "A page cannot be moved under itself.")
		}
		if after, err = viewRestricted(ctx, tx, *parent); err != nil {
			return err
		}
	}
	// A move must not quietly lift a restriction the page inherited.
	for _, r := range before {
		if !slices.Contains(after, r) {
			if err := s.perms.RequirePage(ctx, tx, c.UserID, p.ID, permissions.RestrictionManage, uuid.Nil); err != nil {
				return err
			}
			break
		}
	}
	return relink(ctx, tx, p.ID, parent)
}

// relink detaches a branch from its old ancestors and attaches it to the new ones.
func relink(ctx context.Context, tx pgx.Tx, id uuid.UUID, parent *uuid.UUID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM page_tree
		WHERE descendant_id IN (SELECT descendant_id FROM page_tree WHERE ancestor_id = $1)
		  AND ancestor_id NOT IN (SELECT descendant_id FROM page_tree WHERE ancestor_id = $1)`, id); err != nil {
		return err
	}
	if parent != nil {
		if _, err := tx.Exec(ctx, `INSERT INTO page_tree (ancestor_id, descendant_id, depth)
			SELECT a.ancestor_id, d.descendant_id, a.depth + d.depth + 1
			FROM page_tree a CROSS JOIN page_tree d
			WHERE a.descendant_id = $1 AND d.ancestor_id = $2`, *parent, id); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, "UPDATE pages SET parent_id = $2, updated_at = now() WHERE id = $1", id, parent)
	return err
}

// reposition rewrites the order of the new siblings with the page in its place.
func reposition(ctx context.Context, tx pgx.Tx, p Page, in MoveInput) error {
	rows, err := tx.Query(ctx, `SELECT id FROM pages
		WHERE space_id = $1 AND parent_id IS NOT DISTINCT FROM $2 AND id <> $3 AND kind = ANY($4) ORDER BY position, id`,
		p.SpaceID, in.ParentID, p.ID, treeKinds)
	if err != nil {
		return err
	}
	siblings, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	at := len(siblings)
	if in.BeforeID != nil {
		at = slices.Index(siblings, *in.BeforeID)
		if at < 0 {
			return apperr.Invalid("The page to move before is not a sibling.")
		}
	}
	order := slices.Insert(siblings, at, p.ID)
	_, err = tx.Exec(ctx, `UPDATE pages SET position = o.ord - 1
		FROM unnest($1::uuid[]) WITH ORDINALITY AS o(id, ord) WHERE pages.id = o.id`, order)
	return err
}

// TitleChange changes the titles of copied pages together (PAG-049).
type TitleChange struct {
	Prefix  string
	Suffix  string
	Find    string
	Replace string
}

func (t TitleChange) isSet() bool {
	return t.Prefix != "" || t.Suffix != "" || t.Find != ""
}

func (t TitleChange) apply(title string) string {
	if t.Find != "" {
		title = strings.ReplaceAll(title, t.Find, t.Replace)
	}
	return t.Prefix + title + t.Suffix
}

// CopyInput says what to copy and where.
type CopyInput struct {
	SpaceID         *uuid.UUID
	ParentID        *uuid.UUID
	IncludeChildren bool
	KeepLabels      bool
	// KeepRestrictions defaults to yes: dropping them needs manage restrictions.
	KeepRestrictions *bool
	Titles           TitleChange
}

func (in CopyInput) keepRestrictions() bool {
	return in.KeepRestrictions == nil || *in.KeepRestrictions
}

// copyPlan is what stays the same for every page of a copy.
type copyPlan struct {
	CopyInput
	spaceID uuid.UUID
}

// Copy creates an independent copy of a page.
func (s *Service) Copy(ctx context.Context, c identity.Caller, id uuid.UUID, in CopyInput) (Page, error) {
	var out Page
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		before, err := load(ctx, tx, id)
		if err != nil {
			return err
		}
		// Whether the page is there comes before what the person may do in the target.
		if err := s.perms.RequirePage(ctx, tx, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {
			return err
		}
		plan := copyPlan{CopyInput: in, spaceID: before.SpaceID}
		if in.SpaceID != nil {
			plan.spaceID = *in.SpaceID
		}
		if err := s.perms.RequireSpace(ctx, tx, c.UserID, plan.spaceID, permissions.CreatePermission(before.Kind)); err != nil {
			return err
		}
		p, err := s.holdInTrees(ctx, tx, c, before, plan.spaceID, permissions.ActionPageView)
		if err != nil {
			return err
		}
		if p.CurrentVersion == 0 {
			return apperr.Conflict("not_published", "Publish the page before copying it.")
		}
		if in.ParentID != nil {
			if err := s.checkParent(ctx, tx, c, placement{spaceID: plan.spaceID, parent: *in.ParentID, kind: p.Kind}); err != nil {
				return err
			}
		}
		// Like a move: a copy must not quietly lift what the page inherits. Several
		// levels add up and cannot become one list, so such a copy can only be refused.
		lost, _, err := inheritedChange(ctx, tx, p, in.ParentID)
		if err != nil {
			return err
		}
		if len(lost) > 0 {
			if err := s.perms.RequirePage(ctx, tx, c.UserID, id, permissions.RestrictionManage, uuid.Nil); err != nil {
				return err
			}
		}
		title := "Copy of " + p.Title
		if in.Titles.isSet() {
			title = in.Titles.apply(p.Title)
		}
		if out, err = s.copyOne(ctx, tx, c, p, in.ParentID, title, plan); err != nil {
			return err
		}
		if !in.IncludeChildren {
			return nil
		}
		return s.copyChildren(ctx, tx, c, p.ID, out.ID, plan)
	})
	return out, err
}

func (s *Service) copyOne(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, parent *uuid.UUID, title string, plan copyPlan) (Page, error) {
	// Every copied item is made in the target space, so a database or a post below the
	// page asks for its own kind there too (spec 045).
	if err := s.perms.RequireSpace(ctx, tx, c.UserID, plan.spaceID, permissions.CreatePermission(p.Kind)); err != nil {
		return Page{}, err
	}
	if !plan.keepRestrictions() {
		if err := s.perms.RequirePage(ctx, tx, c.UserID, p.ID, permissions.RestrictionManage, uuid.Nil); err != nil {
			return Page{}, err
		}
	}
	if r := []rune(title); len(r) > maxTitleRunes {
		title = string(r[:maxTitleRunes])
	}
	title, err := cleanTitle(title)
	if err != nil {
		return Page{}, err
	}
	if err := s.copyRefused(ctx, tx, p, plan.spaceID); err != nil {
		return Page{}, err
	}
	doc, err := readersDocument(ctx, tx, p)
	if err != nil {
		return Page{}, err
	}
	// The row comes first so attachments have a page to belong to; the first
	// version follows once images point at the copied files.
	n, err := s.insert(ctx, tx, c, newPage{spaceID: plan.spaceID, parent: parent, title: title, author: c.UserID, kind: p.Kind, link: p.LinkTarget, display: p.LinkDisplay})
	if err != nil {
		return Page{}, err
	}
	mapping, err := s.attachments.CopyAll(ctx, tx, c, p.ID, n.ID, plan.spaceID)
	if err != nil {
		return Page{}, err
	}
	document.RemapAttachments(&doc, mapping)
	if err := copyOfficeRow(ctx, tx, p, n, mapping); err != nil {
		return Page{}, err
	}
	if plan.keepRestrictions() {
		if err := copyRestrictions(ctx, tx, p.ID, n.ID); err != nil {
			return Page{}, err
		}
	}
	if plan.KeepLabels {
		if err := copyLabels(ctx, tx, c, p.ID, n.ID); err != nil {
			return Page{}, err
		}
		// An exempt label of the target comes along only for someone who may set it there,
		// and then the copy follows it (DOC-402).
		if err := s.dropExemptLabels(ctx, tx, c, n); err != nil {
			return Page{}, err
		}
		if _, err := s.settle(ctx, tx, c, []uuid.UUID{n.ID}, settleExempt); err != nil {
			return Page{}, err
		}
	}
	// A copy is a new page: its tasks are its own, and nobody is told about them twice.
	if n, err = s.appendVersion(ctx, tx, c, n, newVersion{Title: title, Doc: doc, Author: c.UserID, Silent: true}); err != nil {
		return Page{}, err
	}
	return n, record(ctx, tx, c, "page.copied", n, map[string]any{"copied_from": p.ID})
}

// copyRestrictions gives a copy the restrictions of the page it was copied from.
func copyRestrictions(ctx context.Context, tx pgx.Tx, from, to uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO page_restrictions (page_id, kind, subject_type, subject_id)
		SELECT $2::uuid, kind, subject_type, subject_id FROM page_restrictions WHERE page_id = $1`, from, to)
	return err
}

// copyLabels gives a copy the labels of the page it was copied from.
func copyLabels(ctx context.Context, tx pgx.Tx, c identity.Caller, from, to uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO page_labels (page_id, label, created_by)
		SELECT $2::uuid, label, $3 FROM page_labels WHERE page_id = $1`, from, to, c.UserID)
	return err
}

// childrenToCopy lists what the user can see; hidden pages stay behind.
func childrenToCopy(ctx context.Context, q db.Querier, userID, from uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT p.id FROM pages p JOIN perm_listed_pages($1, $3) v ON v.page_id = p.id
		WHERE p.parent_id = $2 AND p.status = 'published' ORDER BY p.position, p.id`, userID, from, permissions.CredentialSpaces(ctx))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func (s *Service) copyChildren(ctx context.Context, tx pgx.Tx, c identity.Caller, from, to uuid.UUID, plan copyPlan) error {
	children, err := childrenToCopy(ctx, tx, c.UserID, from)
	if err != nil {
		return err
	}
	for _, child := range children {
		p, err := load(ctx, tx, child)
		if err != nil {
			return err
		}
		n, err := s.copyOne(ctx, tx, c, p, &to, plan.Titles.apply(p.Title), plan)
		if err != nil {
			return err
		}
		if err := s.copyChildren(ctx, tx, c, child, n.ID, plan); err != nil {
			return err
		}
	}
	return nil
}

// Delete sends a page and everything below it to the trash. It is refused when
// the user cannot delete every page in the subtree, so nobody removes content
// they cannot see.
func (s *Service) Delete(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	retention, err := s.settings.TrashRetention(ctx)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.holdInTree(ctx, tx, c, id, permissions.ActionPageDelete)
		if err != nil {
			return err
		}
		return s.trashTree(ctx, tx, c, p, retention)
	})
}

// holdInTree locks the tree of the space a page is in, and gives the page as it is then to someone who may
// do action on it. The lock can wait for a move of the page to another space, whose tree is then not
// locked. Locking that one too could deadlock with a move, so the page is refused with a conflict.
func (s *Service) holdInTree(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID, action string) (Page, error) {
	before, err := load(ctx, tx, id)
	if err != nil {
		return Page{}, err
	}
	return s.holdInTrees(ctx, tx, c, before, before.SpaceID, action)
}

// holdInTrees is holdInTree for a page that was read before, and locks the tree of the space other with it.
func (s *Service) holdInTrees(ctx context.Context, tx pgx.Tx, c identity.Caller, before Page, other uuid.UUID, action string) (Page, error) {
	// Without the right nobody waits for a tree, or makes others wait for it.
	if err := s.perms.RequirePage(ctx, tx, c.UserID, before.ID, action, uuid.Nil); err != nil {
		return Page{}, err
	}
	if err := lockSpaces(ctx, tx, before.SpaceID, other); err != nil {
		return Page{}, err
	}
	p, err := load(ctx, tx, before.ID)
	if err != nil {
		return Page{}, err
	}
	// The rights as they are now come before the conflict, which tells that the page is there.
	if err := s.perms.RequirePage(ctx, tx, c.UserID, p.ID, action, uuid.Nil); err != nil {
		return Page{}, err
	}
	if p.SpaceID != before.SpaceID {
		return Page{}, apperr.Conflict("page_moved", "This page just moved to another space. Try again.")
	}
	return p, nil
}

// trashTree sends a page and everything below it to the trash, inside tx. The caller has
// checked page.delete on the page and holds the tree lock of its space.
func (s *Service) trashTree(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, retention time.Duration) error {
	id := p.ID
	var isHome bool
	if err := tx.QueryRow(ctx, "SELECT home_page_id IS NOT DISTINCT FROM $2 FROM spaces WHERE id = $1", p.SpaceID, id).Scan(&isHome); err != nil {
		return err
	}
	if isHome {
		return apperr.Conflict("home_page", "The home page of a space cannot be deleted.")
	}
	rows, err := tx.Query(ctx, `SELECT p.id FROM pages p JOIN page_tree t ON t.descendant_id = p.id
		WHERE t.ancestor_id = $1 AND p.status <> 'trashed'`, id)
	if err != nil {
		return err
	}
	tree, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	if err := s.requireAllDeletable(ctx, tx, c, tree); err != nil {
		return err
	}
	item, err := trash.Add(ctx, tx, trash.Item{SpaceID: p.SpaceID, ObjectType: trash.TypePage, ObjectID: id,
		Title: p.Title, DeletedBy: c.UserID}, retention)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE pages SET pre_trash_status = status, status = 'trashed', trash_item_id = $2, updated_at = now()
		WHERE id = ANY($1) AND status <> 'trashed'`, tree, item)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound()
	}
	if err := s.endOfficeSessions(ctx, tx, c, tree); err != nil {
		return err
	}
	return record(ctx, tx, c, "page.trashed", p, map[string]any{"pages": len(tree)})
}

// requireAllDeletable refuses a branch with a page in it that the caller cannot delete.
func (s *Service) requireAllDeletable(ctx context.Context, tx pgx.Tx, c identity.Caller, tree []uuid.UUID) error {
	for _, page := range tree {
		d, err := s.perms.CheckPage(ctx, tx, c.UserID, page, permissions.ActionPageDelete, uuid.Nil)
		if err != nil {
			return err
		}
		if !d.Allowed {
			return apperr.Conflict("contains_protected_pages",
				"This page has pages below it that you cannot delete. Move them away or ask a space admin.")
		}
	}
	return nil
}

// HoldTree implements trash.TreeHandler. A page that is gone, or went with its space, has no tree to hold.
func (s *Service) HoldTree(ctx context.Context, tx pgx.Tx, it trash.Item) error {
	before, err := load(ctx, tx, it.ObjectID)
	if err == nil {
		err = lockTree(ctx, tx, before.SpaceID)
	}
	var p Page
	if err == nil {
		p, err = load(ctx, tx, it.ObjectID)
	}
	if apperr.IsNotFound(err) {
		return nil
	}
	if err == nil && p.SpaceID != before.SpaceID {
		err = trash.ErrMoved
	}
	return err
}

// Restore implements trash.Handler. The trash holds the tree of the page.
func (s *Service) Restore(ctx context.Context, tx pgx.Tx, c identity.Caller, it trash.Item) error {
	if newer, err := newerItem(ctx, tx, it); err != nil {
		return err
	} else if newer != nil {
		return apperr.Conflict("deleted_again", "This page was deleted again later. Restore that newer item first.")
	}
	p, err := load(ctx, tx, it.ObjectID)
	if err != nil {
		return err
	}
	if p.ParentID != nil {
		parent, err := load(ctx, tx, *p.ParentID)
		if err != nil {
			return err
		}
		if parent.Status == StatusTrashed {
			// Restoring here would drop restrictions inherited from the parent.
			return apperr.Conflict("parent_in_trash", "The parent of this page is in the trash. Restore the parent first.")
		}
	}
	// A page of the item can be in use already. It keeps the status it has.
	if _, err := tx.Exec(ctx, `UPDATE pages SET status = CASE WHEN status = 'trashed' THEN pre_trash_status ELSE status END,
			pre_trash_status = '', trash_item_id = NULL, updated_at = now()
		WHERE trash_item_id = $1`, it.ID); err != nil {
		return err
	}
	return record(ctx, tx, c, "page.restored", p, nil)
}

// holdForPurge locks what goes with a branch that is purged, in the order in which other requests take it,
// and gives the pages that are still there. The delete alone would take the comments before the
// proposals. tree has a page before the pages below it.
func holdForPurge(ctx context.Context, tx pgx.Tx, tree []uuid.UUID) ([]uuid.UUID, error) {
	// A page below can be purged on its own. A node of an earlier release that runs beside this one does that
	// without the tree of the space: it holds the item of that page, takes what is below it, and the pages are
	// gone when it is done. So the items of the pages come first, from the top down.
	if _, err := tx.Exec(ctx, "SELECT 1 FROM trash_items WHERE object_id = ANY($1) ORDER BY array_position($1, object_id) FOR UPDATE", tree); err != nil {
		return nil, err
	}
	if err := holdTrashOfPages(ctx, tx, tree); err != nil {
		return nil, err
	}
	// The files before the pages: the purge of a picture above a page writes that page.
	if err := attachments.HoldOfPages(ctx, tx, tree); err != nil {
		return nil, err
	}
	// NO KEY lets a request through that adds something to a page while it holds a proposal or a file.
	rows, err := tx.Query(ctx, "SELECT id FROM pages WHERE id = ANY($1) ORDER BY id FOR NO KEY UPDATE", tree)
	if err != nil {
		return nil, err
	}
	held, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	if err := collab.HoldForPurge(ctx, tx, held); err != nil {
		return nil, err
	}
	if _, err := proposals.HoldOfPages(ctx, tx, held); err != nil {
		return nil, err
	}
	return held, comments.HoldOfPages(ctx, tx, held)
}

// errInUse refuses a purge that would take a page that is not in the trash.
func errInUse() error {
	return apperr.Conflict("page_in_use", "A page of this item is in use, so it cannot be deleted for good. Restore the item instead.")
}

// newerItem gives the item that the page of another item is in the trash under by now, when there is one. A page
// that was in use under its item can be deleted again, alone or with a page above it.
func newerItem(ctx context.Context, tx pgx.Tx, it trash.Item) (*uuid.UUID, error) {
	var newer uuid.UUID
	err := tx.QueryRow(ctx, "SELECT trash_item_id FROM pages WHERE id = $1 AND status = 'trashed' AND trash_item_id <> $2",
		it.ObjectID, it.ID).Scan(&newer)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &newer, nil
}

// handOver gives the pages that are still under an item to a newer one, because the item goes and nothing would
// bring them back after that.
func handOver(ctx context.Context, tx pgx.Tx, from, to uuid.UUID) error {
	if _, err := tx.Exec(ctx, "SELECT 1 FROM pages WHERE trash_item_id = $1 ORDER BY id FOR NO KEY UPDATE", from); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE pages SET trash_item_id = $2 WHERE trash_item_id = $1", from, to)
	return err
}

// isUnder says whether the page of an item is in the trash under that item, and refuses an item whose page is in
// use while others are in the trash under it. The caller knows that there is no newer item, and every page in the
// trash is there under an item. Only a restore of the item takes its pages from under it, and the purge holds it.
func isUnder(ctx context.Context, tx pgx.Tx, it trash.Item) (bool, error) {
	var under, inUse bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pages WHERE id = $1 AND status = 'trashed'),
		EXISTS (SELECT 1 FROM pages WHERE id = $1 AND status <> 'trashed') AND EXISTS (SELECT 1 FROM pages WHERE trash_item_id = $2)`,
		it.ObjectID, it.ID).Scan(&under, &inUse)
	if err == nil && inUse {
		err = errInUse()
	}
	return under, err
}

// settleForPurge says whether a purge of an item takes its page. When the page is in the trash under a newer item, it
// does not, and what is still under this item goes to the newer one.
func settleForPurge(ctx context.Context, tx pgx.Tx, it trash.Item) (bool, error) {
	newer, err := newerItem(ctx, tx, it)
	if err != nil {
		return false, err
	}
	if newer != nil {
		return false, handOver(ctx, tx, it.ID, *newer)
	}
	return isUnder(ctx, tx, it)
}

// refuseInUse refuses a purge when one of the pages, which tx holds, is not in the trash.
func refuseInUse(ctx context.Context, tx pgx.Tx, tree []uuid.UUID) error {
	var inUse bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pages WHERE id = ANY($1) AND status <> 'trashed')", tree).Scan(&inUse); err != nil {
		return err
	}
	if inUse {
		return errInUse()
	}
	return nil
}

// Purge implements trash.Handler: the page and everything below it go for good.
// Pages below that were trashed earlier go too, so nothing can lose a
// restriction it inherited. A page that is not in the trash under this item stays as it is, and one that is in
// use keeps everything around it: the item then stays in the trash and can be restored.
func (s *Service) Purge(ctx context.Context, tx pgx.Tx, c identity.Caller, it trash.Item) error {
	if ours, err := settleForPurge(ctx, tx, it); err != nil || !ours {
		return err
	}
	tree, err := subtree(ctx, tx, it.ObjectID)
	if err != nil {
		return err
	}
	if tree, err = holdForPurge(ctx, tx, tree); err != nil {
		return err
	}
	if err := refuseInUse(ctx, tx, tree); err != nil {
		return err
	}
	if err := attachments.QueueDeletionForPages(ctx, tx, tree); err != nil {
		return err
	}
	if err := removeTrashOfPages(ctx, tx, tree); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM pages WHERE id = ANY($1)", tree); err != nil {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("page.purged", "page", it.ObjectID.String(), it.SpaceID.String(),
		map[string]any{"title": it.Title, "pages": len(tree)})); err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, "page.purged", map[string]any{"page_id": it.ObjectID, "space_id": it.SpaceID})
	return err
}
