// SPDX-License-Identifier: Apache-2.0

// Package comments owns comments on pages and pieces of text (spec 010, C1 to C3).
// Every method takes the Caller and checks permissions itself.
package comments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/trash"
)

// Thread statuses.
const (
	StatusOpen     = "open"
	StatusResolved = "resolved"
)

// The kinds of anchor.
const (
	AnchorText  = "text"
	AnchorImage = "image"
)

const (
	maxExactRunes    = 1000
	maxContextRunes  = 32
	maxPerMinute     = 30
	defaultThreads   = 30
	maxThreads       = 100
	maxInlineThreads = 500
	trashTitleRunes  = 80
)

// Anchor points a thread at text or an image. It is kept beside the document, so a
// reader can comment without a new version (spec 010, D1).
type Anchor struct {
	Kind         string     `json:"kind"`
	Exact        string     `json:"exact,omitempty"`
	Prefix       string     `json:"prefix,omitempty"`
	Suffix       string     `json:"suffix,omitempty"`
	Offset       int        `json:"offset,omitempty"`
	Version      int        `json:"version,omitempty"`
	AttachmentID *uuid.UUID `json:"attachment_id,omitempty"`
	// ProposalID, By (its author), what it removes and adds, and what became of it are those of a
	// thread on a proposal (spec 105, section 2.9). The server fills in all but the first.
	ProposalID *uuid.UUID `json:"proposal_id,omitempty"`
	By         *uuid.UUID `json:"by,omitempty"`
	Before     string     `json:"before,omitempty"`
	After      string     `json:"after,omitempty"`
	Outcome    string     `json:"outcome,omitempty"`
}

// Can says what the caller may do with a comment.
type Can struct {
	Edit    bool `json:"edit"`
	Delete  bool `json:"delete"`
	Resolve bool `json:"resolve"`
}

// Comment is one comment, with its replies when it starts a thread.
type Comment struct {
	ID           uuid.UUID       `json:"id"`
	PageID       uuid.UUID       `json:"page_id"`
	ParentID     *uuid.UUID      `json:"parent_id"`
	AuthorID     uuid.UUID       `json:"author_id"`
	AuthorName   string          `json:"author_name"`
	AuthorActive bool            `json:"author_active"`
	Body         json.RawMessage `json:"body"`
	Anchor       *Anchor         `json:"anchor"`
	Status       string          `json:"status"`
	EditorsOnly  bool            `json:"editors_only"`
	Removed      bool            `json:"removed"`
	Unread       bool            `json:"unread"`
	CreatedAt    time.Time       `json:"created_at"`
	EditedAt     *time.Time      `json:"edited_at"`
	ResolvedAt   *time.Time      `json:"resolved_at"`
	ResolvedBy   string          `json:"resolved_by"`
	Reactions    []ReactionCount `json:"reactions"`
	Can          Can             `json:"can"`
	Replies      []Comment       `json:"replies"`
}

// Service manages comments.
type Service struct {
	pool       db.Pool
	perms      *permissions.Service
	settings   *settings.Service
	features   *features.Service
	pages      PageGate
	proposals  ProposalGate
	instanceID uuid.UUID
}

// PageGate tells whether a page takes new comments. The switch is a column of the page, so
// the pages module decides it; comments only asks, inside its own transaction (ARC-027, spec 041).
// It is defined here, where it is used, because pages already imports comments.
type PageGate interface {
	CommentsClosed(ctx context.Context, q db.Querier, pageID uuid.UUID) (bool, error)
	// WorkingDiffers says a controlled page has a working version readers do not see yet
	// (spec 064, DOC-500).
	WorkingDiffers(ctx context.Context, q db.Querier, pageID uuid.UUID) (bool, error)
}

// NewService creates the service.
func NewService(pool db.Pool, perms *permissions.Service, st *settings.Service, f *features.Service, pages PageGate, proposals ProposalGate,
	instanceID uuid.UUID) *Service {
	return &Service{pool: pool, perms: perms, settings: st, features: f, pages: pages, proposals: proposals, instanceID: instanceID}
}

type row struct {
	Comment
	spaceID   uuid.UUID
	trashed   bool
	purged    bool
	rawAnchor []byte
}

const columns = `c.id, c.page_id, c.parent_id, c.space_id, c.author_id, COALESCE(u.display_name, ''), COALESCE(u.status = 'active', false),
	c.body, c.anchor, c.status, c.editors_only, c.trash_item_id IS NOT NULL, c.purged, c.created_at, c.edited_at, c.resolved_at,
	COALESCE(r.display_name, '')`

const fromComments = ` FROM comments c
	LEFT JOIN users u ON u.id = c.author_id
	LEFT JOIN users r ON r.id = c.resolved_by `

func scan(r pgx.Row) (row, error) {
	var v row
	err := r.Scan(&v.ID, &v.PageID, &v.ParentID, &v.spaceID, &v.AuthorID, &v.AuthorName, &v.AuthorActive,
		&v.Body, &v.rawAnchor, &v.Status, &v.EditorsOnly, &v.trashed, &v.purged, &v.CreatedAt, &v.EditedAt, &v.ResolvedAt, &v.ResolvedBy)
	if err != nil {
		return v, err
	}
	if v.rawAnchor != nil {
		v.Anchor = &Anchor{}
		if err := json.Unmarshal(v.rawAnchor, v.Anchor); err != nil {
			return v, fmt.Errorf("comments: read anchor: %v", err)
		}
	}
	return v, nil
}

func load(ctx context.Context, q db.Querier, id uuid.UUID) (row, error) {
	v, err := scan(q.QueryRow(ctx, "SELECT "+columns+fromComments+"WHERE c.id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return v, apperr.NotFound()
	}
	return v, err
}

func record(ctx context.Context, tx pgx.Tx, c identity.Caller, action string, v row, payload map[string]any) error {
	if _, err := audit.Record(ctx, tx, c.Event(action, "comment", v.ID.String(), v.spaceID.String(), map[string]any{"page_id": v.PageID})); err != nil {
		return err
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload["comment_id"], payload["page_id"], payload["space_id"], payload["actor_id"] = v.ID, v.PageID, v.spaceID, c.UserID
	c.Stamp(payload)
	_, err := outbox.Enqueue(ctx, tx, action, payload)
	return err
}

// visible requires that the caller may see this comment. A thread for editors stays
// hidden from everyone else until the page is published (spec 010, C2).
func (s *Service) visible(ctx context.Context, q db.Querier, c identity.Caller, v row) error {
	if err := s.perms.RequirePage(ctx, q, c.UserID, v.PageID, permissions.ActionPageView, uuid.Nil); err != nil {
		return err
	}
	if !v.EditorsOnly {
		return nil
	}
	d, err := s.perms.CheckPage(ctx, q, c.UserID, v.PageID, permissions.PageEdit, uuid.Nil)
	if err != nil {
		return err
	}
	if !d.Allowed {
		return apperr.NotFound()
	}
	return nil
}

// aboutWorking says a new comment belongs to the working version of a controlled page: its
// writer sees that version, and it differs from what readers see. Such a comment is kept for
// those who may edit, as a thread made while editing is, until a version that holds what it
// points at is approved (spec 064, DOC-500).
//
// A reviewer who may not edit reads the working version too, but would not see a thread kept
// for editors, so their remarks go in the review, which readers never see (DOC-251, DOC-501).
func (s *Service) aboutWorking(ctx context.Context, q db.Querier, c identity.Caller, pageID uuid.UUID) (bool, error) {
	differs, err := s.pages.WorkingDiffers(ctx, q, pageID)
	if err != nil || !differs {
		return false, err
	}
	working, err := s.perms.ReadsWorking(ctx, q, c.UserID, pageID)
	if err != nil || !working {
		return false, err
	}
	editor, err := s.perms.CheckPage(ctx, q, c.UserID, pageID, permissions.PageEdit, uuid.Nil)
	if err != nil {
		return false, err
	}
	if !editor.Allowed {
		return false, apperr.Conflict("comment_in_review", "This version is not approved yet. Put your remark in the review.")
	}
	return true, nil
}

// NewComment is what a person posts.
type NewComment struct {
	Body        json.RawMessage
	ParentID    *uuid.UUID
	Anchor      *Anchor
	EditorsOnly bool
}

func clip(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit])
}

func (s *Service) cleanAnchor(ctx context.Context, q db.Querier, pageID uuid.UUID, a *Anchor) (*Anchor, error) {
	if a == nil {
		return nil, nil
	}
	switch a.Kind {
	case AnchorText:
		count := utf8.RuneCountInString(a.Exact)
		if strings.TrimSpace(a.Exact) == "" || !utf8.ValidString(a.Exact) {
			return nil, apperr.Invalid("Select some words to comment on.")
		}
		if count > maxExactRunes {
			return nil, apperr.Invalid("A comment can point at most at 1000 characters.")
		}
		return &Anchor{Kind: AnchorText, Exact: a.Exact, Prefix: clip(a.Prefix, maxContextRunes), Suffix: clip(a.Suffix, maxContextRunes),
			Offset: max(a.Offset, 0), Version: max(a.Version, 0)}, nil
	case AnchorImage:
		if a.AttachmentID == nil {
			return nil, apperr.Invalid("Choose an image to comment on.")
		}
		if err := attachmentsOnPage(ctx, q, pageID, []uuid.UUID{*a.AttachmentID}); err != nil {
			return nil, err
		}
		return &Anchor{Kind: AnchorImage, AttachmentID: a.AttachmentID}, nil
	}
	return nil, apperr.Invalid("A comment points at text or an image.")
}

func attachmentsOnPage(ctx context.Context, q db.Querier, pageID uuid.UUID, list []uuid.UUID) error {
	if len(list) == 0 {
		return nil
	}
	var found int
	err := q.QueryRow(ctx, "SELECT count(*) FROM attachments WHERE page_id = $1 AND id = ANY($2) AND status = 'active'", pageID, list).Scan(&found)
	if err != nil {
		return err
	}
	if found != len(list) {
		return apperr.Invalid("An image in a comment must be an attachment of this page.")
	}
	return nil
}

func (s *Service) checkOpen(ctx context.Context, q db.Querier, pageID, spaceID uuid.UUID) error {
	on, err := s.features.Enabled(ctx, q, spaceID, features.Comments)
	if err != nil {
		return err
	}
	closed, err := s.pages.CommentsClosed(ctx, q, pageID)
	if err != nil {
		return err
	}
	if !on || closed {
		return apperr.Conflict("comments_closed", "Comments are closed here.")
	}
	return nil
}

func (s *Service) checkRate(ctx context.Context, q db.Querier, user uuid.UUID) error {
	var recent int
	err := q.QueryRow(ctx, "SELECT count(*) FROM comments WHERE author_id = $1 AND created_at > now() - interval '1 minute'", user).Scan(&recent)
	if err != nil {
		return err
	}
	if recent >= maxPerMinute {
		return apperr.Conflict("too_many_comments", "That is a lot of comments in one minute. Try again in a moment.")
	}
	return nil
}

func (s *Service) spaceOf(ctx context.Context, q db.Querier, pageID uuid.UUID) (uuid.UUID, error) {
	var space uuid.UUID
	err := q.QueryRow(ctx, "SELECT space_id FROM pages WHERE id = $1", pageID).Scan(&space)
	if errors.Is(err, pgx.ErrNoRows) {
		return space, apperr.NotFound()
	}
	return space, err
}

// threadRoot finds the comment a reply belongs to. A reply to a reply joins the same
// thread (spec 010, D5).
func (s *Service) threadRoot(ctx context.Context, q db.Querier, c identity.Caller, pageID, parent uuid.UUID) (row, error) {
	root, err := load(ctx, q, parent)
	if err != nil {
		return root, err
	}
	if root.PageID != pageID {
		return root, apperr.Invalid("A reply stays on the page of its comment.")
	}
	if err := s.visible(ctx, q, c, root); err != nil {
		return root, err
	}
	if root.ParentID == nil {
		return root, nil
	}
	return load(ctx, q, *root.ParentID)
}

// Create posts a comment or a reply, and gives it as List does.
func (s *Service) Create(ctx context.Context, c identity.Caller, pageID uuid.UUID, in NewComment) (Comment, error) {
	body, raw, err := normalizeBody(in.Body)
	if err != nil {
		return Comment{}, err
	}
	var listed Comment
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		spaceID, err := s.checkMayComment(ctx, tx, c, pageID, body)
		if err != nil {
			return err
		}
		place, err := s.placeComment(ctx, tx, c, pageID, in)
		if err != nil {
			return err
		}
		editorsOnly := place.editorsOnly
		if !editorsOnly {
			if editorsOnly, err = s.aboutWorking(ctx, tx, c, pageID); err != nil {
				return err
			}
		}
		out, err := s.insert(ctx, tx, newRow{spaceID: spaceID, pageID: pageID, parent: place.parent, author: c.UserID,
			body: raw, anchor: place.anchor, editorsOnly: editorsOnly})
		if err != nil {
			return err
		}
		if err := markSeen(ctx, tx, c.UserID, pageID); err != nil {
			return err
		}
		if listed, err = s.asListed(ctx, tx, c, out); err != nil {
			return err
		}
		return record(ctx, tx, c, "comment.created", out, map[string]any{"parent_id": place.parent, "editors_only": editorsOnly,
			"proposal_by": place.proposalBy, "mentions": document.MentionedUsers(body), "mentioned_groups": document.MentionedGroups(body)})
	})
	if err != nil {
		return Comment{}, err
	}
	return listed, nil
}

// normalizeBody cleans the body of a comment, and gives it as a node and as JSON.
func normalizeBody(rawBody json.RawMessage) (document.Node, []byte, error) {
	body, err := document.NormalizeComment(rawBody)
	if err != nil {
		return body, nil, err
	}
	raw, err := document.Marshal(body)
	return body, raw, err
}

// checkMayComment refuses a comment the caller may not post on the page: without the
// permission, where comments are closed, too many at once, or with a file of another page.
// It returns the space of the page.
func (s *Service) checkMayComment(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID, body document.Node) (uuid.UUID, error) {
	if err := s.perms.RequirePage(ctx, tx, c.UserID, pageID, permissions.CommentAdd, uuid.Nil); err != nil {
		return uuid.Nil, err
	}
	spaceID, err := s.spaceOf(ctx, tx, pageID)
	if err != nil {
		return uuid.Nil, err
	}
	if err := s.checkOpen(ctx, tx, pageID, spaceID); err != nil {
		return uuid.Nil, err
	}
	if err := s.checkRate(ctx, tx, c.UserID); err != nil {
		return uuid.Nil, err
	}
	if err := attachmentsOnPage(ctx, tx, pageID, document.AttachmentIDs(body)); err != nil {
		return uuid.Nil, err
	}
	return spaceID, nil
}

// placement is where a new comment goes: the thread it replies to or the words it is about,
// and whether it is for editors only.
type placement struct {
	parent      *uuid.UUID
	anchor      *Anchor
	editorsOnly bool
	// proposalBy is the author of the proposal the thread is on, and nil in any other thread.
	proposalBy *uuid.UUID
}

// placeComment places a new comment. A reply joins its thread and is for editors when the
// thread is; a new thread is about the words of its anchor, and only an editor may start one
// for editors.
func (s *Service) placeComment(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID, in NewComment) (placement, error) {
	if in.ParentID != nil {
		root, err := s.threadRoot(ctx, tx, c, pageID, *in.ParentID)
		if err != nil {
			return placement{}, err
		}
		return placement{parent: &root.ID, editorsOnly: root.EditorsOnly, proposalBy: proposalAuthor(root)}, nil
	}
	if in.Anchor != nil && in.Anchor.Kind == AnchorProposal {
		return s.aboutProposal(ctx, tx, c, pageID, in.Anchor)
	}
	anchor, err := s.cleanAnchor(ctx, tx, pageID, in.Anchor)
	if err != nil {
		return placement{}, err
	}
	if in.EditorsOnly {
		if err := s.perms.RequirePage(ctx, tx, c.UserID, pageID, permissions.PageEdit, uuid.Nil); err != nil {
			return placement{}, err
		}
	}
	return placement{anchor: anchor, editorsOnly: in.EditorsOnly}, nil
}

// newRow is a comment to insert.
type newRow struct {
	spaceID, pageID uuid.UUID
	parent          *uuid.UUID
	author          uuid.UUID
	body            []byte
	anchor          *Anchor
	editorsOnly     bool
}

// insert stores a new comment and reads it back.
func (s *Service) insert(ctx context.Context, tx pgx.Tx, n newRow) (row, error) {
	rawAnchor, proposal, err := storedAnchor(n.anchor)
	if err != nil {
		return row{}, err
	}
	id := ids.New()
	if _, err := tx.Exec(ctx, `INSERT INTO comments (id, origin_instance_id, space_id, page_id, parent_id, author_id, body, anchor, editors_only, proposal_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		id, s.instanceID, n.spaceID, n.pageID, n.parent, n.author, n.body, rawAnchor, n.editorsOnly, proposal); err != nil {
		return row{}, err
	}
	return load(ctx, tx, id)
}

// Edit changes a comment. Only its author or a space administrator may. A mention that
// is new in this edit is told, and one that was already there is not. The answer is the comment
// as List gives it.
func (s *Service) Edit(ctx context.Context, c identity.Caller, id uuid.UUID, rawBody json.RawMessage) (Comment, error) {
	body, raw, err := normalizeBody(rawBody)
	if err != nil {
		return Comment{}, err
	}
	var listed Comment
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		v, err := s.editable(ctx, tx, c, id, body)
		if err != nil {
			return err
		}
		added, err := addedMentions(v.Body, body)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE comments SET body = $2, edited_at = now(), edited_by = $3 WHERE id = $1", id, raw, c.UserID); err != nil {
			return err
		}
		out, err := load(ctx, tx, id)
		if err != nil {
			return err
		}
		if listed, err = s.asListed(ctx, tx, c, out); err != nil {
			return err
		}
		return record(ctx, tx, c, "comment.edited", out, map[string]any{"mentions": added, "editors_only": v.EditorsOnly})
	})
	if err != nil {
		return Comment{}, err
	}
	return listed, nil
}

// editable loads a comment the caller may change to body: one they can see and that is not
// in the trash, theirs or in a space they administer, on a page they may comment on, with
// files of that page only.
func (s *Service) editable(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID, body document.Node) (row, error) {
	v, err := load(ctx, tx, id)
	if err != nil {
		return v, err
	}
	if err := s.visible(ctx, tx, c, v); err != nil {
		return v, err
	}
	if v.trashed || v.purged {
		return v, apperr.NotFound()
	}
	if v.AuthorID != c.UserID {
		if err := s.perms.RequirePage(ctx, tx, c.UserID, v.PageID, permissions.SpaceAdminister, uuid.Nil); err != nil {
			return v, err
		}
	}
	if err := s.perms.RequirePage(ctx, tx, c.UserID, v.PageID, permissions.CommentAdd, uuid.Nil); err != nil {
		return v, err
	}
	return v, attachmentsOnPage(ctx, tx, v.PageID, document.AttachmentIDs(body))
}

// addedMentions lists the people body mentions that the stored body did not.
func addedMentions(stored []byte, body document.Node) ([]uuid.UUID, error) {
	old, err := document.Parse(stored)
	if err != nil {
		return nil, err
	}
	before := document.MentionedUsers(old)
	added := []uuid.UUID{}
	for _, person := range document.MentionedUsers(body) {
		if !slices.Contains(before, person) {
			added = append(added, person)
		}
	}
	return added, nil
}

// untitledComment names a comment in the trash that shows none of its words there.
const untitledComment = "Comment"

func trashTitle(raw []byte) string {
	n, err := document.Parse(raw)
	if err != nil {
		return untitledComment
	}
	if words := clip(strings.TrimSpace(document.BlockText(n)), trashTitleRunes); words != "" {
		return words
	}
	return untitledComment
}

// Delete sends a comment to the trash of the space.
func (s *Service) Delete(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	retention, err := s.settings.TrashRetention(ctx)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		v, err := load(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.visible(ctx, tx, c, v); err != nil {
			return err
		}
		if v.trashed || v.purged {
			return apperr.NotFound()
		}
		if err := s.perms.RequirePage(ctx, tx, c.UserID, v.PageID, permissions.ActionCommentDelete, v.AuthorID); err != nil {
			return err
		}
		return s.trashOne(ctx, tx, c, v, retention)
	})
}

// trashOne does the work of a delete. The caller has checked the rights, and they are asked again after the wait.
func (s *Service) trashOne(ctx context.Context, tx pgx.Tx, c identity.Caller, v row, retention time.Duration) error {
	title, err := titleInTrash(ctx, tx, v)
	if err != nil {
		return err
	}
	item, err := trash.Add(ctx, tx, trash.Item{SpaceID: v.spaceID, ObjectType: trash.TypeComment, ObjectID: v.ID,
		Title: title, DeletedBy: c.UserID}, retention)
	if err != nil {
		return err
	}
	// This can wait for a move of the page, so the space counts that the comment is in after it, and for
	// another delete, which then has it in the trash.
	err = tx.QueryRow(ctx, `UPDATE comments SET trash_item_id = $2
		WHERE id = $1 AND trash_item_id IS NULL AND NOT purged RETURNING space_id`, v.ID, item).Scan(&v.spaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound()
	}
	if err != nil {
		return err
	}
	if err := trash.PutInSpace(ctx, tx, item, v.spaceID); err != nil {
		return err
	}
	if err := s.perms.RequirePage(ctx, tx, c.UserID, v.PageID, permissions.ActionCommentDelete, v.AuthorID); err != nil {
		return err
	}
	return record(ctx, tx, c, "comment.trashed", v, nil)
}

// HoldOfPages locks the comments of some pages until tx ends, for a purge of those pages. The lock lets a
// new reply through, which only needs its comment to stay.
func HoldOfPages(ctx context.Context, tx pgx.Tx, pageIDs []uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT 1 FROM comments WHERE page_id = ANY($1) ORDER BY id FOR NO KEY UPDATE", pageIDs)
	return err
}

// Restore implements trash.Handler.
func (s *Service) Restore(ctx context.Context, tx pgx.Tx, c identity.Caller, it trash.Item) error {
	v, err := load(ctx, tx, it.ObjectID)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, "UPDATE comments SET trash_item_id = NULL WHERE id = $1", it.ObjectID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound() // it went for good while this waited
	}
	return record(ctx, tx, c, "comment.restored", v, nil)
}

// Purge implements trash.Handler. The words go for good. A comment with replies keeps
// its place as a line that says it was removed, so the thread stays readable. A comment
// that is not in the trash under this item stays as it is.
func (s *Service) Purge(ctx context.Context, tx pgx.Tx, c identity.Caller, it trash.Item) error {
	var replies bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM comments WHERE parent_id = $1)", it.ObjectID).Scan(&replies)
	if err != nil {
		return err
	}
	var gone pgconn.CommandTag
	if replies {
		// A thread on a proposal stays one, without the words: only its place is kept.
		gone, err = tx.Exec(ctx, `UPDATE comments SET purged = true, trash_item_id = NULL,
			anchor = CASE WHEN proposal_id IS NOT NULL THEN anchor - 'before' - 'after' END,
			body = '{"type":"doc","content":[{"type":"paragraph"}]}' WHERE id = $1 AND trash_item_id = $2`, it.ObjectID, it.ID)
	} else {
		gone, err = tx.Exec(ctx, "DELETE FROM comments WHERE id = $1 AND trash_item_id = $2", it.ObjectID, it.ID)
	}
	if err != nil || gone.RowsAffected() == 0 {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("comment.purged", "comment", it.ObjectID.String(), it.SpaceID.String(), nil)); err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, "comment.purged", map[string]any{"comment_id": it.ObjectID, "space_id": it.SpaceID})
	return err
}

func (s *Service) setStatus(ctx context.Context, c identity.Caller, id uuid.UUID, status, action string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		v, err := load(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.visible(ctx, tx, c, v); err != nil {
			return err
		}
		if err := s.perms.RequirePage(ctx, tx, c.UserID, v.PageID, permissions.PageEdit, uuid.Nil); err != nil {
			return err
		}
		if v.ParentID != nil {
			return apperr.Invalid("Only a whole thread can be resolved.")
		}
		var by *uuid.UUID
		if status == StatusResolved {
			by = &c.UserID
		}
		if _, err := tx.Exec(ctx, `UPDATE comments SET status = $2, resolved_by = $3,
			resolved_at = CASE WHEN $2 = 'resolved' THEN now() END WHERE id = $1`, id, status, by); err != nil {
			return err
		}
		return record(ctx, tx, c, action, v, nil)
	})
}

// Resolve ends a thread.
func (s *Service) Resolve(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return s.setStatus(ctx, c, id, StatusResolved, "comment.resolved")
}

// Reopen brings a thread back.
func (s *Service) Reopen(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return s.setStatus(ctx, c, id, StatusOpen, "comment.reopened")
}

func markSeen(ctx context.Context, q db.Querier, user, pageID uuid.UUID) error {
	_, err := q.Exec(ctx, `INSERT INTO comment_seen (user_id, page_id) VALUES ($1, $2)
		ON CONFLICT (user_id, page_id) DO UPDATE SET seen_at = now()`, user, pageID)
	return err
}

// MarkSeen moves the moment before which comments count as read.
func (s *Service) MarkSeen(ctx context.Context, c identity.Caller, pageID uuid.UUID) error {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.ActionPageView, uuid.Nil); err != nil {
		return err
	}
	return markSeen(ctx, s.pool, c.UserID, pageID)
}

// anchored is a thread with what it points at.
type anchored struct {
	id     uuid.UUID
	anchor *Anchor
}

func scanAnchored(r pgx.CollectableRow) (anchored, error) {
	var a anchored
	err := r.Scan(&a.id, &a.anchor)
	return a, err
}

// quotingOnly names the threads of a page that quote words of one document and not of the other.
func quotingOnly(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, removed, current document.Node) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, "SELECT id, anchor FROM comments WHERE page_id = $1 AND anchor ->> 'exact' IS NOT NULL", pageID)
	if err != nil {
		return nil, err
	}
	threads, err := pgx.CollectRows(rows, scanAnchored)
	if err != nil {
		return nil, err
	}
	quoting := []uuid.UUID{}
	for _, t := range threads {
		if document.HoldsQuote(removed, t.anchor.Exact) && !document.HoldsQuote(current, t.anchor.Exact) {
			quoting = append(quoting, t.id)
		}
	}
	return quoting, nil
}

// BlankQuotes takes the words of a removed version out of the threads that quote them.
// An anchor copies text from the page, so otherwise the words live on after the version
// is gone (SEC-407). The thread stays, and says its text is no longer in the page. Words
// that are still in the current version stay too. Removing a version calls this.
func BlankQuotes(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID, removed, current document.Node) error {
	blanked, err := quotingOnly(ctx, tx, pageID, removed, current)
	if err != nil {
		return err
	}
	threadsBlanked, err := blankDecided(ctx, tx, pageID)
	threadsBlanked += len(blanked)
	if err != nil || threadsBlanked == 0 {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE comments SET anchor = anchor - 'exact' - 'prefix' - 'suffix' - 'offset' WHERE id = ANY($1)", blanked); err != nil {
		return err
	}
	var spaceID uuid.UUID
	if err := tx.QueryRow(ctx, "SELECT space_id FROM pages WHERE id = $1", pageID).Scan(&spaceID); err != nil {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("comment.quote_blanked", "page", pageID.String(), spaceID.String(), map[string]any{"threads": threadsBlanked})); err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, "comment.quote_blanked", map[string]any{"page_id": pageID, "space_id": spaceID})
	return err
}

// reachedReaders reports whether what a thread points at is in a published document.
func reachedReaders(a *Anchor, doc document.Node) bool {
	switch {
	case a == nil:
		return true
	case a.Kind == AnchorImage && a.AttachmentID != nil:
		return document.HoldsAttachment(doc, *a.AttachmentID)
	}
	return document.HoldsQuote(doc, a.Exact)
}

// ReleaseEditorsOnly opens threads made while editing, in the transaction that
// publishes the page. A thread opens only when its quote is in the published text: a
// sentence that was never published must not reach readers through a comment. A thread on a
// proposal never opens (spec 105, D20).
func ReleaseEditorsOnly(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, doc document.Node) error {
	rows, err := tx.Query(ctx, "SELECT id, anchor FROM comments WHERE page_id = $1 AND editors_only AND parent_id IS NULL AND proposal_id IS NULL", pageID)
	if err != nil {
		return err
	}
	threads, err := pgx.CollectRows(rows, scanAnchored)
	if err != nil {
		return err
	}
	opened := []uuid.UUID{}
	for _, t := range threads {
		if reachedReaders(t.anchor, doc) {
			opened = append(opened, t.id)
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE comments SET editors_only = false WHERE id = ANY($1) OR parent_id = ANY($1)", opened); err != nil {
		return err
	}
	// A reply about a working version, in a thread readers see, reaches them with the version
	// it was about (spec 064, DOC-500).
	_, err = tx.Exec(ctx, `UPDATE comments SET editors_only = false WHERE page_id = $1 AND editors_only
		AND parent_id IN (SELECT r.id FROM comments r WHERE r.page_id = $1 AND r.parent_id IS NULL AND NOT r.editors_only)`, pageID)
	return err
}
