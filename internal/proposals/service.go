// SPDX-License-Identifier: Apache-2.0

package proposals

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// OpenLimit is how many open proposals a page holds at most (spec 105, section 2.14).
const OpenLimit = 500

// The sizes of a page of the list.
const (
	defaultListed = 100
	maxListed     = 500
)

// The filters of the list by state.
const (
	FilterAll     = "all"
	FilterOpen    = "open"
	FilterDecided = "decided"
)

// Service answers people about the proposals of a page. Every method checks in the module that
// the caller may edit the page: proposals are draft material (spec 105, section 3).
type Service struct {
	pool  db.Pool
	perms *permissions.Service
	parts *features.Service
}

// NewService creates the service.
func NewService(pool db.Pool, perms *permissions.Service, parts *features.Service) *Service {
	return &Service{pool: pool, perms: perms, parts: parts}
}

// Applier says who applies the decisions of a request to the working text.
type Applier string

const (
	// AppliedInEditor is a browser that applied the decisions in its editor and reports them.
	AppliedInEditor Applier = "editor"
	// AppliedByServer asks the server to apply them (section 4.9).
	AppliedByServer Applier = "server"
	// AppliedInDraft is a browser that applied them in a private draft, where the editing service
	// is not installed. They count once that text is shared or published, which carries them
	// (section 2.12): recorded before, they would say of the shared text what it does not show.
	AppliedInDraft Applier = "draft"
)

// Decide records the decisions a browser applied in its editor, on a page the caller may edit. Who may
// decide is checked first, so the answer tells nobody more.
func (s *Service) Decide(ctx context.Context, c identity.Caller, pageID uuid.UUID, d Decisions, by Applier) (Counts, error) {
	var counts Counts
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequirePage(ctx, tx, c.UserID, pageID, permissions.PageEdit, uuid.Nil); err != nil {
			return err
		}
		if by != AppliedInEditor {
			return apperr.Conflict("decisions_come_with_the_text", "Your decisions are recorded when you share or publish this text.")
		}
		var err error
		counts, err = Report(ctx, tx, ReportInput{PageID: pageID, Caller: c, Decisions: d})
		return err
	})
	return counts, err
}

// RequireOwn answers "not found" for a proposal that someone else made, or that is not on the page. The
// caller must be allowed to edit the page to hear even that.
func (s *Service) RequireOwn(ctx context.Context, c identity.Caller, pageID, id uuid.UUID) error {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.PageEdit, uuid.Nil); err != nil {
		return err
	}
	standings, err := Standings(ctx, s.pool, pageID, []uuid.UUID{id})
	if err != nil {
		return err
	}
	if standing, known := standings[id]; !known || standing.Author != c.UserID {
		return apperr.NotFound()
	}
	return nil
}

// AcceptedAuthors names the authors of the proposals of a page that were accepted after the
// version before version was made and up to version itself, all of them for a first version, so
// the version names everyone whose accepted proposal is in it (spec 105, section 2.8). The times
// of the versions are read in the same statement: collab, which asks, sits below pages. An acceptance
// counts once it is final: until the text without the proposal is stored, an Undo may take it back.
func AcceptedAuthors(ctx context.Context, q db.Querier, pageID uuid.UUID, version int) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `WITH bounds AS (
			SELECT max(created_at) FILTER (WHERE number < $2) AS since, max(created_at) FILTER (WHERE number = $2) AS upto
			FROM page_versions WHERE page_id = $1 AND number <= $2)
		SELECT DISTINCT p.author_id FROM page_proposals p CROSS JOIN bounds b
		WHERE p.page_id = $1 AND p.state = 'accepted'
		  AND (b.since IS NULL OR p.decided_at > b.since) AND (b.upto IS NULL OR p.decided_at <= b.upto)`, pageID, version)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// AcceptedUnpublished counts the proposals of a page that were accepted after its newest version: only
// the working text holds their words.
func AcceptedUnpublished(ctx context.Context, q db.Querier, pageID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM page_proposals WHERE page_id = $1 AND state = 'accepted'
		AND decided_at > COALESCE((SELECT max(created_at) FROM page_versions WHERE page_id = $1), '-infinity')`, pageID).Scan(&n)
	return n, err
}

// Filter narrows the list of a page's proposals.
type Filter struct {
	// State is FilterAll, FilterOpen (open with no reported decision) or FilterDecided (decided,
	// closed, or open with a reported decision). Empty is FilterAll.
	State string
	// AuthorID keeps one person's proposals; uuid.Nil keeps everyone's.
	AuthorID uuid.UUID
	// Limit is at most maxListed; zero or less is defaultListed.
	Limit  int
	Offset int
}

// Author is the person who made a proposal, as people who may edit the page see them.
type Author struct {
	ID          uuid.UUID `json:"id"`
	DisplayName string    `json:"display_name"`
	Active      bool      `json:"active"`
}

// Decider is the person who decided a proposal.
type Decider struct {
	ID          uuid.UUID `json:"id"`
	DisplayName string    `json:"display_name"`
}

// Listed is one proposal of the list.
type Listed struct {
	ID        uuid.UUID `json:"id"`
	Kind      string    `json:"kind"`
	State     string    `json:"state"`
	Author    Author    `json:"author"`
	CreatedAt time.Time `json:"created_at"`
	Before    string    `json:"before"`
	After     string    `json:"after"`
	// Comments counts the comments of the threads on the proposal.
	Comments  int        `json:"comments"`
	Decision  *string    `json:"decision,omitempty"`
	DecidedBy *Decider   `json:"decided_by,omitempty"`
	DecidedAt *time.Time `json:"decided_at,omitempty"`
}

// Listing is one page of the list, with how many match in all.
type Listing struct {
	Proposals []Listed `json:"proposals"`
	Total     int      `json:"total"`
	OpenLimit int      `json:"open_limit"`
}

// filterWhere selects the rows of a page that match a filter; $1 is the page, $2 the author or
// NULL, $3 the state filter.
const filterWhere = ` WHERE p.page_id = $1 AND ($2::uuid IS NULL OR p.author_id = $2)
	AND CASE $3::text
		WHEN 'open' THEN p.state = 'open' AND p.decision IS NULL
		WHEN 'decided' THEN p.state IN ('accepted', 'rejected', 'withdrawn', 'closed', 'dropped') OR (p.state = 'open' AND p.decision IS NOT NULL)
		ELSE true END`

// List lists the proposals of a page for someone who may edit it, oldest first, and the decided
// ones by when that was, newest first. Someone who may
// view the page and not edit it is refused, never told a number; someone who may not view it gets
// not found, as for the page.
func (s *Service) List(ctx context.Context, c identity.Caller, pageID uuid.UUID, f Filter) (Listing, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.PageEdit, uuid.Nil); err != nil {
		return Listing{}, err
	}
	if err := f.normalize(); err != nil {
		return Listing{}, err
	}
	var author *uuid.UUID
	if f.AuthorID != uuid.Nil {
		author = &f.AuthorID
	}
	out := Listing{OpenLimit: OpenLimit}
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM page_proposals p"+filterWhere, pageID, author, f.State).Scan(&out.Total); err != nil {
		return Listing{}, err
	}
	// Names are display columns of identity, joined in the one statement (ARC-027).
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.kind, p.state, p.author_id, COALESCE(a.display_name, ''),
			COALESCE(a.status = 'active', false), p.created_at, p.before, p.after, p.decision, p.decided_by,
			COALESCE(d.display_name, ''), p.decided_at
		FROM page_proposals p LEFT JOIN users a ON a.id = p.author_id LEFT JOIN users d ON d.id = p.decided_by`+filterWhere+`
		ORDER BY CASE WHEN $3 = 'decided' THEN p.decided_at END DESC, p.created_at, p.id LIMIT $4 OFFSET $5`, pageID, author, f.State, f.Limit, f.Offset)
	if err != nil {
		return Listing{}, err
	}
	if out.Proposals, err = pgx.CollectRows(rows, scanListed); err != nil {
		return Listing{}, err
	}
	if out.Proposals == nil {
		out.Proposals = []Listed{}
	}
	return out, s.countComments(ctx, out.Proposals)
}

// countComments fills in how many comments the listed proposals have.
func (s *Service) countComments(ctx context.Context, list []Listed) error {
	ids := make([]uuid.UUID, len(list))
	for i, l := range list {
		ids[i] = l.ID
	}
	counts, err := comments.CountOnProposals(ctx, s.pool, ids)
	for i := range list {
		list[i].Comments = counts[list[i].ID]
	}
	return err
}

// normalize checks the state filter and puts the defaults and bounds in place.
func (f *Filter) normalize() error {
	switch f.State {
	case "":
		f.State = FilterAll
	case FilterAll, FilterOpen, FilterDecided:
	default:
		return apperr.Invalid("state must be one of open, decided, all.")
	}
	if f.Limit <= 0 {
		f.Limit = defaultListed
	}
	f.Limit, f.Offset = min(f.Limit, maxListed), max(f.Offset, 0)
	return nil
}

// scanListed reads one proposal of the list. Who decided and when are given only with a decision:
// a closed proposal has a time and no decision.
func scanListed(row pgx.CollectableRow) (Listed, error) {
	var l Listed
	var decidedBy *uuid.UUID
	var deciderName string
	var decidedAt *time.Time
	err := row.Scan(&l.ID, &l.Kind, &l.State, &l.Author.ID, &l.Author.DisplayName, &l.Author.Active,
		&l.CreatedAt, &l.Before, &l.After, &l.Decision, &decidedBy, &deciderName, &decidedAt)
	if err != nil || l.Decision == nil {
		return l, err
	}
	if decidedBy != nil {
		l.DecidedBy = &Decider{ID: *decidedBy, DisplayName: deciderName}
	}
	l.DecidedAt = decidedAt
	return l, nil
}
