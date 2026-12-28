// SPDX-License-Identifier: Apache-2.0

// Package pages owns pages, the page tree, versions and drafts (spec 001).
// Every method takes the Caller and checks permissions itself.
package pages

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

	"github.com/kenwerk/kenwerk/internal/address"
	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/plaintext"
	"github.com/kenwerk/kenwerk/internal/search"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/tasks"
)

// Page statuses.
const (
	StatusDraft     = "draft"
	StatusPublished = "published"
	StatusTrashed   = "trashed"
)

// Kinds of page. They share versions, drafts, restrictions and search, so a blog
// post is a page that does not sit in the tree (spec 011, D1).
const (
	KindPage     = "page"
	KindPost     = "post"
	KindFolder   = "folder"
	KindLink     = "link"
	KindDatabase = "database"
	// KindWhiteboard is a drawing on an open surface, edited by one person at a time (spec 128).
	KindWhiteboard = "whiteboard"
	KindTemplate   = permissions.KindTemplate
)

const maxTitleRunes = 255

// Page is the metadata of a page.
type Page struct {
	ID             uuid.UUID  `json:"id"`
	SpaceID        uuid.UUID  `json:"space_id"`
	ParentID       *uuid.UUID `json:"parent_id"`
	Position       int        `json:"position"`
	Title          string     `json:"title"`
	Status         string     `json:"status"`
	CurrentVersion int        `json:"current_version"`
	CreatedBy      uuid.UUID  `json:"created_by"`
	UpdatedBy      uuid.UUID  `json:"updated_by"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	Kind           string     `json:"kind"`
	OwnerID        uuid.UUID  `json:"owner_id"`
	StageText      string     `json:"stage_text"`
	StageColor     string     `json:"stage_color"`
	ReviewOn       string     `json:"review_on"`
	ArchivedAt     *time.Time `json:"archived_at"`
	ArchivedBy     *uuid.UUID `json:"archived_by"`
	PublishedAt    *time.Time `json:"published_at"`
	LinkTarget     string     `json:"link_target"`
	LinkDisplay    string     `json:"link_display"`
	CommentsClosed bool       `json:"comments_closed"`
	Look
	// Live says the page is a live document: it needs no publishing (spec 127).
	Live bool `json:"live"`

	// working says this is the head of a controlled page as its authors see it, which
	// readers do not see yet (spec 064). What follows a change must not tell watchers.
	working bool
	// onlyShared says a publish shared proposals and made no version (spec 105, section 2.12).
	onlyShared bool
}

// OnlyShared says whether the publish that gave this page only shared proposals.
func (p Page) OnlyShared() bool { return p.onlyShared }

// Crumb is one step of the breadcrumb trail.
type Crumb struct {
	ID    uuid.UUID `json:"id"`
	Title string    `json:"title"`
	Emoji string    `json:"emoji"`
}

// Detail is a page with everything the reading view needs.
type Detail struct {
	Page
	Document      json.RawMessage `json:"document,omitempty"`
	SchemaVersion int             `json:"schema_version"`
	CreatedByName string          `json:"created_by_name"`
	UpdatedByName string          `json:"updated_by_name"`
	Breadcrumbs   []Crumb         `json:"breadcrumbs"`
	HasDraft      bool            `json:"has_draft"`
	Favourite     bool            `json:"favourite"`
	Restricted    bool            `json:"restricted"`
	Can           map[string]bool `json:"can"`
	// ReviewOnly says the person reads this page only because they are asked to review it:
	// the screen shows the page and its review, and nothing around it (DOC-203).
	ReviewOnly    bool      `json:"review_only"`
	OwnerName     string    `json:"owner_name"`
	OwnerDisabled bool      `json:"owner_disabled"`
	Labels        []string  `json:"labels"`
	Verified      *Verified `json:"verified"`
	// SeenVersion is the version this person read last time, or 0 on a first visit.
	SeenVersion int        `json:"seen_version"`
	Scheduled   *Scheduled `json:"scheduled"`
	Approval    *Approval  `json:"approval"`
	// Control is the workflow of a controlled page, nil for an ordinary page (spec 064).
	Control *ControlInfo `json:"control"`
	// LiveInfo is what a live document shows beyond a page, nil for any other.
	LiveInfo *LiveInfo `json:"live_info,omitempty"`
	// WrittenWith is the name of the AI that wrote the page from a request, until its first publish
	// (spec 127, D93).
	WrittenWith string `json:"written_with,omitempty"`

	Features map[string]bool `json:"features"`
	// SpaceKey is the current key of the page's space, and Address the page's canonical address
	// in this installation, without the origin (spec 094).
	SpaceKey string `json:"space_key"`
	Address  string `json:"address"`
}

// Service manages pages.
type Service struct {
	pool        db.Pool
	perms       *permissions.Service
	attachments *attachments.Service
	settings    *settings.Service
	features    *features.Service
	jobs        *jobs.Service
	instanceID  uuid.UUID
	// confirmations is the identity module's part in signing (spec 064, DC4).
	confirmations Confirmations
	// sharedDrafts is editing together, for a scheduled publish (spec 106, D8).
	sharedDrafts SharedDrafts
	// reviewCap is how many runs a rule may make in an hour (spec 127, wave AT2).
	reviewCap func(context.Context) (int, error)
	// hasDrawingService says a draw.io service is set up now (SetDrawingService).
	hasDrawingService func() bool
	// addressNames names a smart link that got no title (spec 127, D9).
	addressNames AddressNames
	// officeSessions ends the sessions of office items in the trash (SetOfficeSessions).
	officeSessions OfficeSessions
}

// NewService creates the service.
func NewService(pool db.Pool, perms *permissions.Service, att *attachments.Service, st *settings.Service,
	ft *features.Service, jb *jobs.Service, instanceID uuid.UUID) *Service {
	s := &Service{pool: pool, perms: perms, attachments: att, settings: st, features: ft, jobs: jb, instanceID: instanceID}
	// A copy of a branch runs for minutes, so it takes a slot of the long jobs (spec 122, D37).
	jb.RegisterLong(jobCopy, s.runCopyJob)
	jb.Register(jobContent, s.runContentJob)
	return s
}

func cleanTitle(title string) (string, error) {
	title = strings.TrimSpace(plaintext.WithoutDirectionMarks(title))
	if title == "" {
		return "", apperr.Invalid("A page needs a title.")
	}
	if !utf8.ValidString(title) || utf8.RuneCountInString(title) > maxTitleRunes {
		return "", apperr.Invalid("A title can have at most 255 characters.")
	}
	if strings.ContainsAny(title, "\r\n\x00") {
		return "", apperr.Invalid("A title must be one line.")
	}
	return title, nil
}

const pageColumns = `id, space_id, parent_id, position, title, status, current_version, created_by, updated_by, created_at, updated_at,
	comments_closed, emoji, full_width, title_align, hide_children, header_attachment_id, header_position, language,
	kind, COALESCE(owner_id, created_by), stage_text, stage_color, COALESCE(to_char(review_on, 'YYYY-MM-DD'), ''),
	archived_at, archived_by, published_at, link_target, link_display, live`

func scanPage(r pgx.Row) (Page, error) {
	return scanPageAnd(r)
}

// scanPageAnd reads a page and the columns a query adds after pageColumns.
func scanPageAnd(r pgx.Row, more ...any) (Page, error) {
	var p Page
	err := r.Scan(append([]any{&p.ID, &p.SpaceID, &p.ParentID, &p.Position, &p.Title, &p.Status, &p.CurrentVersion,
		&p.CreatedBy, &p.UpdatedBy, &p.CreatedAt, &p.UpdatedAt, &p.CommentsClosed,
		&p.Emoji, &p.FullWidth, &p.TitleAlign, &p.HideChildren, &p.HeaderAttachmentID, &p.HeaderPosition, &p.Language,
		&p.Kind, &p.OwnerID, &p.StageText, &p.StageColor, &p.ReviewOn, &p.ArchivedAt, &p.ArchivedBy, &p.PublishedAt, &p.LinkTarget, &p.LinkDisplay, &p.Live}, more...)...)
	return p, err
}

func load(ctx context.Context, q db.Querier, id uuid.UUID) (Page, error) {
	p, err := scanPage(q.QueryRow(ctx, "SELECT "+pageColumns+" FROM pages WHERE id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, apperr.NotFound()
	}
	return p, err
}

// lockTree makes tree changes within a space take turns, so two concurrent
// moves cannot create a loop. NO KEY keeps foreign-key checks unblocked.
func lockTree(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID) error {
	var id uuid.UUID
	err := tx.QueryRow(ctx, "SELECT id FROM spaces WHERE id = $1 FOR NO KEY UPDATE", spaceID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound()
	}
	return err
}

func record(ctx context.Context, tx pgx.Tx, c identity.Caller, action string, p Page, details map[string]any) error {
	return recordEvent(ctx, tx, c, action, p, details, nil)
}

// recordEvent is record with more in the event for other modules. Events hold ids,
// never a title or a sentence.
func recordEvent(ctx context.Context, tx pgx.Tx, c identity.Caller, action string, p Page, details, payload map[string]any) error {
	e, out := pageEvent(c, action, p, details, payload)
	if _, err := audit.Record(ctx, tx, e); err != nil {
		return err
	}
	_, err := outbox.Enqueue(ctx, tx, out.Type, out.Payload)
	return err
}

// pageEvent is what recordEvent writes: the audit event and the event for other modules. A
// run of many pages writes the same, many at once (spec 122).
func pageEvent(c identity.Caller, action string, p Page, details, payload map[string]any) (audit.Event, outbox.Event) {
	if details == nil {
		details = map[string]any{}
	}
	details["title"] = p.Title
	e := c.Event(action, "page", p.ID.String(), p.SpaceID.String(), details)
	if payload == nil {
		payload = map[string]any{}
	}
	payload["page_id"], payload["space_id"], payload["version"], payload["kind"] = p.ID, p.SpaceID, p.CurrentVersion, p.Kind
	if _, set := payload["actor_id"]; !set {
		payload["actor_id"] = c.UserID
	}
	// Those who send notifications must know who an event is for.
	for _, key := range []string{"owner_id", "user_id"} {
		if v, ok := details[key]; ok {
			payload[key] = v
		}
	}
	c.Stamp(payload)
	return e, outbox.Event{Type: action, Payload: payload}
}

// newPage is a row to add.
type newPage struct {
	// id is made beforehand when links must point to the page before it exists (TPL-111).
	id      uuid.UUID
	spaceID uuid.UUID
	parent  *uuid.UUID
	title   string
	author  uuid.UUID
	kind    string
	link    string
	// display is how a link entry opens; empty is DisplayOpen.
	display string
}

// insert adds a page row and its closure rows, at the end of its siblings. Kinds
// outside the tree take no position, or they would leave gaps between pages.
func (s *Service) insert(ctx context.Context, tx pgx.Tx, c identity.Caller, in newPage) (Page, error) {
	id := in.id
	if id == uuid.Nil {
		id = ids.New()
	}
	if in.kind == "" {
		in.kind = KindPage
	}
	in.display = displayOrOpen(in.display)
	var pos int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(position) + 1, 0) FROM pages
		WHERE space_id = $1 AND parent_id IS NOT DISTINCT FROM $2 AND kind = ANY($3)`, in.spaceID, in.parent, treeKinds).Scan(&pos); err != nil {
		return Page{}, err
	}
	p, err := scanPage(tx.QueryRow(ctx, `INSERT INTO pages (id, origin_instance_id, space_id, parent_id, position, title, status,
			created_by, updated_by, owner_id, kind, link_target, link_display, title_align)
		VALUES ($1, $2, $3, $4, $5, $6, 'draft', $7, $7, $7, $8, $9, $10, (SELECT title_align FROM spaces WHERE id = $3)) RETURNING `+pageColumns,
		id, s.instanceID, in.spaceID, in.parent, pos, in.title, in.author, in.kind, in.link, in.display))
	if err != nil {
		return p, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO page_tree (ancestor_id, descendant_id, depth)
		SELECT ancestor_id, $2::uuid, depth + 1 FROM page_tree WHERE descendant_id = $1
		UNION ALL SELECT $2::uuid, $2::uuid, 0`, in.parent, id); err != nil {
		return p, err
	}
	// The kind says which create permission made it: a post and a database have their own.
	if err := record(ctx, tx, c, "page.created", p, map[string]any{"parent_id": in.parent, "kind": in.kind}); err != nil {
		return p, err
	}
	return p, s.settleNew(ctx, tx, c, id)
}

// NewPage is the input for Create.
type NewPage struct {
	SpaceID  uuid.UUID
	ParentID *uuid.UUID
	Title    string
	// Untitled starts a page whose title comes later. It cannot be published
	// until it has one (PAG-003).
	Untitled bool
	Kind     string
	Link     string
	// Drawing is the diagram a new whiteboard starts with; empty starts an empty board.
	Drawing string
	// Display is how a link entry opens: DisplayCard makes it a smart link, which may leave its title
	// to the address. Empty is DisplayOpen, and the only one of the other kinds.
	Display string
}

// placement is where an item of a kind goes: below parent, in a space.
type placement struct {
	spaceID uuid.UUID
	parent  uuid.UUID
	kind    string
}

// checkParent makes sure an item may go under its parent. Making it there asks for the
// permission of its kind, so a database below a page needs database.create (spec 045).
func (s *Service) checkParent(ctx context.Context, q db.Querier, c identity.Caller, at placement) error {
	if err := s.perms.RequirePage(ctx, q, c.UserID, at.parent, permissions.CreatePermission(at.kind), uuid.Nil); err != nil {
		return err
	}
	pp, err := load(ctx, q, at.parent)
	if err != nil {
		return err
	}
	if pp.SpaceID != at.spaceID {
		return apperr.Invalid("The parent page is in another space.")
	}
	if pp.Status != StatusPublished {
		return apperr.Conflict("parent_unpublished", "Publish the parent page first.")
	}
	return nil
}

// Create starts a new unpublished page, visible only to its creator.
func (s *Service) Create(ctx context.Context, c identity.Caller, in NewPage) (Page, error) {
	if err := in.checkDisplay(); err != nil {
		return Page{}, err
	}
	link, err := in.cleanedLink()
	if err != nil {
		return Page{}, err
	}
	if in.TakesTitleOfAddress() {
		if in.Title, err = s.titleOfAddress(ctx, c, in, link); err != nil {
			return Page{}, err
		}
	}
	title, err := in.cleanedTitle()
	if err != nil {
		return Page{}, err
	}
	// The gate runs before the transaction: reading a large drawing holds no connection. Who
	// cannot make a board is told so before it runs.
	if in.Kind == KindWhiteboard && in.Drawing != "" {
		if err := s.mayMakeWhiteboard(ctx, c, in.SpaceID); err != nil {
			return Page{}, err
		}
	}
	board, err := in.firstBoard()
	if err != nil {
		return Page{}, err
	}
	first := in.firstDocument(board)
	// A live document is a page with a flag: it asks for what a page asks for (D75).
	live := in.Kind == KindLive
	if live {
		in.Kind = KindPage
	}
	var p Page
	var stored attachments.NewBoardPictures
	create := func(tx pgx.Tx) error {
		if err := s.perms.RequireSpace(ctx, tx, c.UserID, in.SpaceID, permissions.CreatePermission(in.Kind)); err != nil {
			return err
		}
		if in.Kind == KindPost {
			if err := s.requireFeature(ctx, tx, in.SpaceID, features.Blog); err != nil {
				return err
			}
		}
		// Databases are an experimental part (spec 069): while off, no new one is made,
		// and one made before keeps working.
		if in.Kind == KindDatabase {
			if err := s.features.RequireExperimental(ctx, tx, features.ExperimentalDatabases); err != nil {
				return err
			}
		}
		if live {
			if err := s.checkLiveAllowed(ctx, tx, in.SpaceID, nil); err != nil {
				return err
			}
		}
		if err := lockTree(ctx, tx, in.SpaceID); err != nil {
			return err
		}
		if in.Kind == KindWhiteboard {
			if err := s.requireWhiteboardService(ctx, tx, in.SpaceID); err != nil {
				return err
			}
		}
		if in.ParentID != nil {
			if err := s.checkParent(ctx, tx, c, placement{spaceID: in.SpaceID, parent: *in.ParentID, kind: in.Kind}); err != nil {
				return err
			}
		}
		p, err = s.insert(ctx, tx, c, newPage{spaceID: in.SpaceID, parent: in.ParentID, title: title, author: c.UserID, kind: in.Kind, link: link, display: in.Display})
		if err == nil && live {
			p, err = s.startLive(ctx, tx, c, p)
			return err
		}
		if err != nil || first == nil {
			return err
		}
		if len(board.Pictures) > 0 {
			p, err = s.startDrawnBoard(ctx, tx, c, p, boardSave{board: board, stored: stored})
			return err
		}
		p, err = s.appendVersion(ctx, tx, c, p, newVersion{Title: title, Doc: *first, Author: c.UserID})
		return err
	}
	// Only a board with pictures stores anything here; the board itself is not there yet.
	err = s.withPictures(ctx, uuid.Nil, board, func(pictures attachments.NewBoardPictures) error {
		stored = pictures
		return pgx.BeginFunc(ctx, s.pool, create)
	})
	return p, err
}

func (in NewPage) cleanedTitle() (string, error) {
	switch in.Kind {
	case "", KindPage, KindPost, KindFolder, KindLink, KindDatabase, KindWhiteboard, KindLive:
	default:
		return "", apperr.Invalid("That is not a kind of page.")
	}
	if in.Kind == KindPost && in.ParentID != nil {
		return "", apperr.Invalid("A blog post has no place in the tree.")
	}
	if in.Untitled && strings.TrimSpace(in.Title) == "" {
		return "", nil
	}
	return cleanTitle(in.Title)
}

// firstBoard is the drawing a new whiteboard starts with, read by the gate, or the zero value when
// none was given.
func (in NewPage) firstBoard() (document.Board, error) {
	if in.Drawing == "" {
		return document.Board{}, nil
	}
	if in.Kind != KindWhiteboard {
		return document.Board{}, apperr.Invalid("Only a whiteboard starts with a diagram.")
	}
	return document.ReadBoard(in.Drawing)
}

// firstDocument is the text a new item is published with at once, or nil for an item that
// starts as an unpublished draft. A link entry and a folder have nothing to write, a
// database starts as an empty sheet and a whiteboard as a board.
func (in NewPage) firstDocument(board document.Board) *document.Node {
	var doc document.Node
	switch in.Kind {
	case KindLink, KindFolder:
		doc = document.Empty()
	case KindDatabase:
		doc = document.EmptySheet(firstColumnName, secondColumnName)
	case KindWhiteboard:
		doc = document.EmptyBoard()
		if board.Drawing != "" {
			doc = document.StoredBoard(board.Drawing)
		}
	default:
		return nil
	}
	return &doc
}

func (in NewPage) cleanedLink() (string, error) {
	if in.Kind != KindLink {
		return "", nil
	}
	link, err := document.SafeHref(in.Link)
	if err != nil {
		return "", apperr.Invalid("A link entry goes to an address in this instance, or to an http or https address.")
	}
	return link, nil
}

// CreatePublished adds a published page inside tx. The caller has already
// checked permissions. It is for home pages, copies and imports.
func (s *Service) CreatePublished(ctx context.Context, tx pgx.Tx, c identity.Caller, spaceID uuid.UUID, parent *uuid.UUID, title string, doc document.Node, author uuid.UUID) (Page, error) {
	p, err := s.insert(ctx, tx, c, newPage{spaceID: spaceID, parent: parent, title: title, author: author})
	if err != nil {
		return p, err
	}
	return s.appendVersion(ctx, tx, c, p, newVersion{Title: title, Doc: doc, Author: author})
}

// newVersion is what the next version of a page holds.
type newVersion struct {
	Title        string
	Doc          document.Node
	Author       uuid.UUID
	Summary      string
	RestoredFrom *int
	Silent       bool // reaches no watcher, and the history still shows it (PAG-025)
	// Released marks a version a release writes on a twin: its tasks are read-only and are in
	// nobody's Tasks screen (PUB-817).
	Released bool
	// Run is the bulk run that wrote it, whose watchers hear of the run once instead of each
	// page (PUB-813).
	Run *uuid.UUID
	// Set is the template set that made the page, whose watchers hear of the set once
	// (spec 074, TPL-720).
	Set *uuid.UUID
	// Automatic marks a version the worker made of a live document: it is audited, but it is no
	// event for rules, webhooks or watchers (spec 127, D80).
	Automatic bool
	// TitleOnly marks a rename, which leaves the text as it was.
	TitleOnly bool
	// Told receives who an automatic version newly mentions and assigns.
	Told *told
	// Session is the editing a version of a whiteboard was made of (spec 128, D84).
	Session *boardSession
}

// syncMentions keeps the list of people and groups a page mentions, and returns those
// that are new in this version, so nobody is told again on every later edit.
func syncMentions(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, doc document.Node) (people, groups []uuid.UUID, err error) {
	rows, err := tx.Query(ctx, "SELECT user_id FROM page_mentions WHERE page_id = $1", pageID)
	if err != nil {
		return nil, nil, err
	}
	before, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, nil, err
	}
	m := newMentions(before, doc)
	if _, err := tx.Exec(ctx, "DELETE FROM page_mentions WHERE page_id = $1", pageID); err != nil {
		return nil, nil, err
	}
	_, err = tx.Exec(ctx, "INSERT INTO page_mentions (page_id, user_id) SELECT $1, person FROM unnest($2::uuid[]) AS person",
		pageID, m.stored)
	return m.people, m.groups, err
}

// mentionsOf is what a version mentions: every person and group as stored, and those that
// were not mentioned before.
type mentionsOf struct {
	stored, people, groups []uuid.UUID
}

func newMentions(before []uuid.UUID, doc document.Node) mentionsOf {
	isNew := func(list []uuid.UUID) []uuid.UUID {
		return slices.DeleteFunc(slices.Clone(list), func(id uuid.UUID) bool { return slices.Contains(before, id) })
	}
	current, currentGroups := document.MentionedUsers(doc), document.MentionedGroups(doc)
	return mentionsOf{stored: append(slices.Clone(current), currentGroups...), people: isNew(current), groups: isNew(currentGroups)}
}

// checkVersionText refuses a text that the page cannot hold: one of another kind of item, or one
// with a first rule button while the previous release still runs.
func (s *Service) checkVersionText(ctx context.Context, tx pgx.Tx, p Page, doc document.Node) error {
	if err := checkDocumentKind(p.Kind, doc); err != nil {
		return err
	}
	return s.refuseFirstButton(ctx, tx, p, doc)
}

// appendVersion writes the next version and updates the page and search index. On a
// controlled page that readers see approved, the version waits for review instead: the
// page row, search and links keep the approved version (spec 064, DOC-310). The Page
// returned is then what its authors see, marked working.
func (s *Service) appendVersion(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, in newVersion) (Page, error) {
	title, doc, author := in.Title, in.Doc, in.Author
	if p.Status == StatusTrashed {
		return Page{}, apperr.NotFound()
	}
	if document.HasProposals(doc) {
		// Every caller takes proposals out first (document.ForPublish); one that forgot is stopped
		// here, so unapproved words never reach a reader (spec 105, principle 1).
		return Page{}, errVersionWithProposal
	}
	if err := s.checkVersionText(ctx, tx, p, doc); err != nil {
		return Page{}, err
	}
	if err := tasks.AssignIDs(ctx, tx, p.ID, &doc); err != nil {
		return p, err
	}
	raw, err := document.Marshal(doc)
	if err != nil {
		return p, err
	}
	ctl, controlled, err := lockControl(ctx, tx, p.ID)
	if err != nil {
		return p, err
	}
	if controlled {
		if err := refuseWhileLocked(ctx, tx, ctl); err != nil {
			return p, err
		}
	}
	number, err := nextVersionNumber(ctx, tx, p)
	if err != nil {
		return p, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id, summary, restored_from, silent, automatic, title_only, session_started_at, session_ended_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
		ids.New(), s.instanceID, p.ID, number, title, raw, document.SchemaVersion, author, in.Summary, in.RestoredFrom, in.Silent,
		in.Automatic, in.TitleOnly, in.Session.start(), in.Session.end()); err != nil {
		return p, err
	}
	if err := attachments.RecordUse(ctx, tx, p.ID, number, doc); err != nil {
		return p, err
	}
	if controlled {
		// Each version of a controlled page keeps the files it shows as they are now (DOC-510).
		if err := attachments.Pin(ctx, tx, p.ID, number); err != nil {
			return p, err
		}
	}
	cause := causeChanged
	if in.RestoredFrom != nil {
		cause = causeRestored
	}
	if controlled && ctl.approved() {
		working := p
		working.Title, working.CurrentVersion, working.working = title, number, true
		if err := recordAudit(ctx, tx, c, "page.working_published", "page", p.ID, p.SpaceID,
			map[string]any{"version": number, "silent": in.Silent, "restored_from": in.RestoredFrom}); err != nil {
			return p, err
		}
		waits, err := s.restartReview(ctx, tx, c, p, ctl, number, cause)
		if err != nil || !waits {
			return working, err
		}
		return working, s.announceWorking(ctx, tx, c, p, max(ctl.headVersion, p.CurrentVersion), in, number)
	}
	p, err = s.makeCurrent(ctx, tx, c, p, current{number: number, title: title, doc: doc, author: author, version: in})
	if err != nil || !controlled {
		return p, err
	}
	_, err = s.restartReview(ctx, tx, c, p, ctl, number, cause)
	return p, err
}

// current is a version that becomes the one readers see.
type current struct {
	number int
	title  string
	doc    document.Node
	author uuid.UUID
	// version says how it was written; an approval passes the zero value.
	version newVersion
	// approval says a workflow approved it: watchers and held mentions hear of it through
	// the approval itself (DOC-603, DOC-606).
	approval bool
}

// makeCurrent makes a written version the current one: the page row, search, links,
// blocks, mentions and tasks follow it, and watchers hear of it. A page in the trash is not found: this publishes
// the page, and what is published while its trash item stays would be deleted for good with that item.
func (s *Service) makeCurrent(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, in current) (Page, error) {
	number, title, doc, author := in.number, in.title, in.doc, in.author
	first := p.CurrentVersion == 0
	if p.PublishedAt == nil {
		if _, err := tx.Exec(ctx, `UPDATE pages p SET review_on = (now() + make_interval(months => s.review_months))::date
			FROM spaces s WHERE p.id = $1 AND s.id = p.space_id AND p.review_on IS NULL AND s.review_months > 0`, p.ID); err != nil {
			return p, err
		}
	}
	p, err := scanPage(tx.QueryRow(ctx, `UPDATE pages SET current_version = $2, title = $3, status = 'published', updated_by = $4, updated_at = now(),
			published_at = COALESCE(published_at, now())
		WHERE id = $1 AND status <> 'trashed' RETURNING `+pageColumns, p.ID, number, title, author))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, apperr.NotFound()
	}
	if err != nil {
		return p, err
	}
	if p.Kind == KindTemplate {
		return p, nil // a template is never found, and has no page to link from
	}
	text, err := searchText(ctx, tx, p, doc)
	if err != nil {
		return p, err
	}
	if err := search.Index(ctx, tx, p.ID, title, text); err != nil {
		return p, err
	}
	// What readers see is now the newest version, so search needs no second entry (DOC-1302).
	if err := search.DropWorking(ctx, tx, p.ID); err != nil {
		return p, err
	}
	if err := syncLinks(ctx, tx, p.ID, doc); err != nil {
		return p, err
	}
	if err := syncBlocks(ctx, tx, p.ID, doc); err != nil {
		return p, err
	}
	mentions, mentionedGroups, err := syncMentions(ctx, tx, p.ID, doc)
	if err != nil {
		return p, err
	}
	taskDoc := doc
	if in.version.Released {
		taskDoc = document.Node{Type: document.TypeDoc} // a twin keeps no task rows (PUB-817)
	}
	assigned, err := tasks.Sync(ctx, tx, p.ID, p.SpaceID, author, taskDoc)
	if err != nil {
		return p, err
	}
	if err := comments.ReleaseEditorsOnly(ctx, tx, p.ID, doc); err != nil {
		return p, err
	}
	// File names and labels were not indexed while the page had no search row yet.
	if err := search.RefreshNames(ctx, tx, p.ID); err != nil {
		return p, err
	}
	fresh := told{mentions: mentions, groups: mentionedGroups, assigned: assigned}
	if in.version.Automatic {
		if in.version.Told != nil {
			*in.version.Told = fresh
		}
		return p, recordAutomatic(ctx, tx, c, p, number, fresh)
	}
	details, payload := publishedEvent(in, first, fresh)
	return p, recordEvent(ctx, tx, c, "page.published", p, details, payload)
}

// recordAutomatic audits an automatic version, which writes no event of its own. A person who is
// mentioned or given a task hears of it at once all the same: that is a message to one person,
// and page.live_mentions reaches nothing but the notifications (D80).
func recordAutomatic(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, number int, fresh told) error {
	if err := recordAudit(ctx, tx, c, "page.published", "page", p.ID, p.SpaceID,
		map[string]any{"version": number, "title": p.Title, "automatic": true}); err != nil {
		return err
	}
	if len(fresh.mentions)+len(fresh.groups)+len(fresh.assigned) == 0 {
		return nil
	}
	payload := map[string]any{"page_id": p.ID, "space_id": p.SpaceID, "actor_id": c.UserID, "version": number,
		"mentions": fresh.mentions, "mentioned_groups": fresh.groups, "assigned": fresh.assigned}
	c.Stamp(payload)
	_, err := outbox.Enqueue(ctx, tx, "page.live_mentions", payload)
	return err
}

// told is who a new current version tells: the people and groups it mentions first, and those
// who got a task in it.
type told struct {
	mentions, groups, assigned []uuid.UUID
}

// publishedEvent is the details and the payload of page.published for a version that became
// current.
func publishedEvent(in current, first bool, t told) (details, payload map[string]any) {
	details = map[string]any{"version": in.number}
	if in.version.RestoredFrom != nil {
		details["restored_from"] = *in.version.RestoredFrom
	}
	if in.version.Silent {
		details["silent"] = true
	}
	payload = map[string]any{"actor_id": in.author, "silent": in.version.Silent, "first": first, "version": in.number,
		"mentions": t.mentions, "mentioned_groups": t.groups, "assigned": t.assigned, "approval": in.approval}
	if in.version.Run != nil {
		payload["release_run_id"] = *in.version.Run
	}
	if in.version.Set != nil {
		payload["set_id"] = *in.version.Set
	}
	if session := in.version.Session; session != nil {
		details["kind"], details["session_started_at"], details["session_ended_at"] = KindWhiteboard, session.started, session.ended
	}
	return details, payload
}

// breadcrumbs is the way back to a page the person may see, through the pages above it that
// they may see. A restriction to view is inherited, so the only page above it the rule can hide
// is a controlled page that waits for its first approval or was withdrawn: a key lookup marks
// those, and the rule is asked only when one is there (NAV-005, spec 080).
func (s *Service) breadcrumbs(ctx context.Context, userID, id uuid.UUID) ([]Crumb, error) {
	type row struct {
		crumb  Crumb
		marked bool
	}
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.title, p.emoji, EXISTS (SELECT 1 FROM page_control pc
			WHERE pc.page_id = p.id AND (pc.approved_version IS NULL OR pc.state_kind = 'obsolete'))
		FROM page_tree t JOIN pages p ON p.id = t.ancestor_id
		WHERE t.descendant_id = $1 AND t.depth > 0 ORDER BY t.depth DESC`, id)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var b row
		err := r.Scan(&b.crumb.ID, &b.crumb.Title, &b.crumb.Emoji, &b.marked)
		return b, err
	})
	if err != nil {
		return nil, err
	}
	var marked []uuid.UUID
	for _, b := range found {
		if b.marked {
			marked = append(marked, b.crumb.ID)
		}
	}
	hidden := []uuid.UUID{}
	if len(marked) > 0 {
		rows, err := s.pool.Query(ctx, "SELECT c.page_id FROM perm_control_hidden_pages($1) c WHERE c.page_id = ANY($2)", userID, marked)
		if err != nil {
			return nil, err
		}
		if hidden, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
			return nil, err
		}
	}
	out := []Crumb{}
	for _, b := range found {
		if !slices.Contains(hidden, b.crumb.ID) {
			out = append(out, b.crumb)
		}
	}
	return out, nil
}

// Get returns a page for reading, and remembers it in the user's recent list.
func (s *Service) Get(ctx context.Context, c identity.Caller, id uuid.UUID) (Detail, error) {
	reviewOnly, err := s.readerOrReviewer(ctx, c, id)
	if err != nil {
		return Detail{}, err
	}
	// Whether the page is controlled rides along, so an ordinary page costs no extra query.
	var controlled bool
	p, err := scanPageAnd(s.pool.QueryRow(ctx, "SELECT "+pageColumns+", EXISTS (SELECT 1 FROM page_control WHERE page_id = pages.id) FROM pages WHERE id = $1", id), &controlled)
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, apperr.NotFound()
	}
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Page: p, ReviewOnly: reviewOnly}
	if d.Features, err = s.features.ForSpace(ctx, s.pool, p.SpaceID); err != nil {
		return d, err
	}
	if d.Can, err = s.capabilities(ctx, c, p); err != nil {
		return d, err
	}
	if controlled {
		if err := s.fillControl(ctx, c.UserID, &d); err != nil {
			return d, err
		}
	}
	if d.Live && d.Kind == KindPage && !reviewOnly {
		if d.LiveInfo, err = s.liveInfo(ctx, p, d.Can[permissions.PageEdit]); err != nil {
			return d, err
		}
	}
	if d.CurrentVersion > 0 {
		err = s.pool.QueryRow(ctx, "SELECT document, schema_version FROM page_versions WHERE page_id = $1 AND number = $2", id, d.CurrentVersion).
			Scan(&d.Document, &d.SchemaVersion)
		if err != nil {
			return d, err
		}
		if d.Document, err = document.Upgrade(d.Document, d.SchemaVersion); err != nil {
			return d, err
		}
		d.SchemaVersion = document.SchemaVersion
		if d.Document, err = s.withNames(ctx, d.Document); err != nil {
			return d, err
		}
	} else {
		d.Document, _ = document.Marshal(document.Empty())
		d.SchemaVersion = document.SchemaVersion
	}
	if d.Breadcrumbs, err = s.breadcrumbs(ctx, c.UserID, id); err != nil {
		return d, err
	}
	if d.Breadcrumbs == nil || reviewOnly {
		// Being asked to review opens this page, never the pages around it (DOC-203).
		d.Breadcrumbs = []Crumb{}
	}
	// The key of the space rides along for the address (spec 094), as a display column.
	var home bool
	err = s.pool.QueryRow(ctx, `SELECT
			EXISTS (SELECT 1 FROM drafts WHERE page_id = $1 AND user_id = $2),
			EXISTS (SELECT 1 FROM favourites WHERE page_id = $1 AND user_id = $2),
			EXISTS (SELECT 1 FROM page_tree t JOIN page_restrictions r ON r.page_id = t.ancestor_id
			        WHERE t.descendant_id = $1 AND (r.kind = 'view' OR t.depth = 0)),
			sp.key, sp.home_page_id IS NOT DISTINCT FROM $1,
			COALESCE((SELECT written_with FROM pages WHERE id = $1 AND current_version = 0), '')
		FROM spaces sp WHERE sp.id = $3`, id, c.UserID, p.SpaceID).
		Scan(&d.HasDraft, &d.Favourite, &d.Restricted, &d.SpaceKey, &home, &d.WrittenWith)
	if err != nil {
		return d, err
	}
	d.Address = address.Page(d.SpaceKey, id, home)
	if d.CreatedByName, d.UpdatedByName, err = s.authorNames(ctx, p); err != nil {
		return d, err
	}
	if err := s.fillOrganising(ctx, c, &d); err != nil {
		return d, err
	}
	if d.HeaderAttachmentID != nil {
		// A file in the trash shows no header, and comes back with a restore.
		shown, err := s.attachments.IsImageOf(ctx, s.pool, *d.HeaderAttachmentID, id)
		if err != nil {
			return d, err
		}
		if !shown {
			d.HeaderAttachmentID = nil
		}
	}
	if !reviewOnly {
		s.touchRecent(ctx, c.UserID, d.Page)
	}
	return d, nil
}

// readerOrReviewer decides who reads a page: whoever may view it, or else a reviewer of its
// open round, who reads it past restrictions and "never approved" for the round only
// (DOC-203). It answers whether the reading is the reviewer's alone.
func (s *Service) readerOrReviewer(ctx context.Context, c identity.Caller, id uuid.UUID) (bool, error) {
	viewErr := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil)
	if viewErr == nil || !apperr.IsNotFound(viewErr) {
		return false, viewErr
	}
	asked, err := s.perms.Reviews(ctx, s.pool, c.UserID, id)
	if err != nil {
		return false, err
	}
	if !asked {
		return false, viewErr
	}
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionApprovalRead, uuid.Nil); err != nil {
		return false, viewErr
	}
	return true, nil
}

// readable parses a stored document and fills in today's names. A stored document holds
// ids only, so a mention follows a rename and survives anonymising (spec 010, D6).
func (s *Service) readable(ctx context.Context, raw json.RawMessage) (document.Node, error) {
	n, err := document.Parse(raw)
	if err != nil {
		return n, fmt.Errorf("pages: read document: %v", err)
	}
	names, err := identity.DisplayNames(ctx, s.pool, append(document.MentionedUsers(n), document.MentionedGroups(n)...))
	if err != nil {
		return n, err
	}
	document.FillMentionNames(&n, names)
	return n, nil
}

// withNames is readable for a document on its way out as JSON.
func (s *Service) withNames(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	if !document.HasMentions(raw) {
		return raw, nil
	}
	n, err := s.readable(ctx, raw)
	if err != nil {
		return nil, err
	}
	return document.Marshal(n)
}

func (s *Service) authorNames(ctx context.Context, p Page) (created, updated string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT
			COALESCE((SELECT display_name FROM users WHERE id = $1), ''),
			COALESCE((SELECT display_name FROM users WHERE id = $2), '')`, p.CreatedBy, p.UpdatedBy).
		Scan(&created, &updated)
	if err != nil {
		return "", "", fmt.Errorf("pages: read author names: %v", err)
	}
	return created, updated, nil
}

// capabilities tells the UI which buttons to show. The server still checks
// every action; this only avoids offering what would be refused.
func (s *Service) capabilities(ctx context.Context, c identity.Caller, p Page) (map[string]bool, error) {
	u, err := s.perms.LoadUser(ctx, s.pool, c.UserID)
	if err != nil {
		return nil, err
	}
	space, page, err := s.perms.LoadPage(ctx, s.pool, p.ID)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, action := range []string{permissions.PageEdit, permissions.PageCreate, permissions.PageArchive, permissions.ActionPageDelete,
		permissions.AttachmentAdd, permissions.AttachmentDeleteAny, permissions.RestrictionManage, permissions.SpaceExport, permissions.SpaceAdminister,
		permissions.CommentAdd, permissions.ActionReact, permissions.SitePublish, permissions.SpaceTemplates,
		permissions.PageWatchers, permissions.PageMoveOut, permissions.PostCreate, permissions.DatabaseCreate, permissions.PageWorkflow} {
		d := permissions.Evaluate(permissions.Input{User: u, Space: space, Page: &page, Action: action, Owner: page.CreatedBy})
		out[action] = d.Allowed
	}
	out[capabilityVerify] = out[permissions.PageEdit] && (p.OwnerID == c.UserID || out[permissions.SpaceAdminister])
	return out, nil
}

// touchRecent is a convenience list, so a failure must never fail the read.
func (s *Service) touchRecent(ctx context.Context, userID uuid.UUID, p Page) {
	_, _ = s.pool.Exec(ctx, `INSERT INTO recent_pages (user_id, page_id, seen_version) VALUES ($1, $2, $3)
		ON CONFLICT (user_id, page_id) DO UPDATE SET viewed_at = now(), seen_version = EXCLUDED.seen_version
		WHERE recent_pages.viewed_at < now() - interval '1 minute'
			OR recent_pages.seen_version IS DISTINCT FROM EXCLUDED.seen_version
			OR EXISTS (SELECT 1 FROM recent_pages newer WHERE newer.user_id = $1 AND newer.viewed_at > recent_pages.viewed_at)`, userID, p.ID, p.CurrentVersion)
}

// recentPagesKept is how long a person's recent list may get.
const recentPagesKept = 50

// TrimRecent keeps each person's recent list short. It is a task, so a view of a
// page costs one small write at most (ARC-198).
func (s *Service) TrimRecent(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM recent_pages r USING
		(SELECT user_id, page_id, row_number() OVER (PARTITION BY user_id ORDER BY viewed_at DESC) AS position FROM recent_pages) ranked
		WHERE r.user_id = ranked.user_id AND r.page_id = ranked.page_id AND ranked.position > $1`, recentPagesKept)
	return err
}

// treeKinds are the kinds that have a place in the tree.
var treeKinds = []string{KindPage, KindFolder, KindLink, KindDatabase, KindWhiteboard, KindOffice}

// Node is one entry of the page tree, with what its row shows. HasDraft and
// VisitedAt are about the person asking.
type Node struct {
	Kind          string     `json:"kind"`
	LinkTarget    string     `json:"link_target"`
	LinkDisplay   string     `json:"link_display"`
	OwnerName     string     `json:"owner_name"`
	StageText     string     `json:"stage_text"`
	StageColor    string     `json:"stage_color"`
	ID            uuid.UUID  `json:"id"`
	ParentID      *uuid.UUID `json:"parent_id"`
	Position      int        `json:"position"`
	Title         string     `json:"title"`
	Status        string     `json:"status"`
	Emoji         string     `json:"emoji"`
	Restricted    bool       `json:"restricted"`
	HasDraft      bool       `json:"has_draft"`
	UpdatedAt     time.Time  `json:"updated_at"`
	UpdatedByName string     `json:"updated_by_name"`
	VisitedAt     *time.Time `json:"visited_at"`
	// HasChildren says that this person gets rows below this one. The whole tree of a
	// space leaves it out: its rows show that by themselves.
	HasChildren bool `json:"has_children"`
}

// Tree returns the pages of a space the user may see, in order.
func (s *Service) Tree(ctx context.Context, c identity.Caller, spaceID uuid.UUID) ([]Node, error) {
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.SpaceView); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.parent_id, p.position, p.title, p.status, p.emoji,
			EXISTS (SELECT 1 FROM page_restrictions r WHERE r.page_id = p.id),
			d.page_id IS NOT NULL, p.updated_at, COALESCE(u.display_name, ''), rp.viewed_at,
			p.kind, p.link_target, p.link_display, COALESCE(o.display_name, ''), p.stage_text, p.stage_color
		FROM pages p JOIN perm_listed_pages($1, $4) v ON v.page_id = p.id
		LEFT JOIN users u ON u.id = p.updated_by
		LEFT JOIN users o ON o.id = COALESCE(p.owner_id, p.created_by)
		LEFT JOIN drafts d ON d.page_id = p.id AND d.user_id = $1
		LEFT JOIN recent_pages rp ON rp.page_id = p.id AND rp.user_id = $1
		WHERE p.space_id = $2 AND p.kind = ANY($3) ORDER BY p.parent_id NULLS FIRST, p.position, p.id`, c.UserID, spaceID, treeKinds, permissions.CredentialSpaces(ctx))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Node, error) {
		var n Node
		err := r.Scan(&n.ID, &n.ParentID, &n.Position, &n.Title, &n.Status, &n.Emoji,
			&n.Restricted, &n.HasDraft, &n.UpdatedAt, &n.UpdatedByName, &n.VisitedAt,
			&n.Kind, &n.LinkTarget, &n.LinkDisplay, &n.OwnerName, &n.StageText, &n.StageColor)
		return n, err
	})
	if out == nil {
		out = []Node{}
	}
	return out, err
}
