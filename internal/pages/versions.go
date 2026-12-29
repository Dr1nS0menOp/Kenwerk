// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
	"github.com/kenwerk/kenwerk/internal/tasks"
)

// Draft is a user's private work in progress on a page.
type Draft struct {
	PageID        uuid.UUID       `json:"page_id"`
	Title         string          `json:"title"`
	Document      json.RawMessage `json:"document"`
	SchemaVersion int             `json:"schema_version"`
	BaseVersion   int             `json:"base_version"`
	UpdatedAt     time.Time       `json:"updated_at"`
	// ProposalGeneration is that of the shared proposals the draft started from, and
	// ProposalDecisions what its writer decided about them (spec 105, section 2.12).
	ProposalGeneration *int                 `json:"proposal_generation"`
	ProposalDecisions  *proposals.Decisions `json:"proposal_decisions"`
}

// DraftInput is what autosave sends.
type DraftInput struct {
	Title       string
	Document    json.RawMessage
	BaseVersion int
	// NoBase says the sender stated no base version, which only a page without a version allows.
	NoBase bool
	// Level is the format level the browser states (spec 105, section 4.8).
	Level int
	// ProposalGeneration and ProposalDecisions are kept as they were when they are nil, so a browser
	// or a node that does not know them does not lose them.
	ProposalGeneration *int
	ProposalDecisions  *proposals.Decisions
}

// SaveDraft overwrites the user's draft. Drafts are private and autosaved, so
// they are not audited. A draft is working text: it may hold its writer's proposals.
func (s *Service) SaveDraft(ctx context.Context, c identity.Caller, id uuid.UUID, in DraftInput) (Draft, error) {
	doc, err := document.NormalizeWorking(in.Document)
	if err != nil {
		return Draft{}, err
	}
	raw, err := document.Marshal(doc)
	if err != nil {
		return Draft{}, err
	}
	title := strings.TrimSpace(in.Title)
	if !utf8.ValidString(title) || utf8.RuneCountInString(title) > maxTitleRunes || strings.ContainsAny(title, "\r\n\x00") {
		return Draft{}, apperr.Invalid("A title must be one line of at most 255 characters.")
	}
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
		return Draft{}, err
	}
	p, err := load(ctx, s.pool, id)
	if err != nil {
		return Draft{}, err
	}
	if err := s.checkDraftFits(ctx, p, in, doc); err != nil {
		return Draft{}, err
	}
	if err := s.checkDraftProposals(ctx, c, id, in.Level, doc); err != nil {
		return Draft{}, err
	}
	d := Draft{PageID: id, Title: title, Document: raw, SchemaVersion: document.SchemaVersion, BaseVersion: in.BaseVersion}
	err = s.pool.QueryRow(ctx, `INSERT INTO drafts (page_id, user_id, title, document, schema_version, base_version, proposal_generation, proposal_decisions)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (page_id, user_id) DO UPDATE SET title = EXCLUDED.title, document = EXCLUDED.document,
			schema_version = EXCLUDED.schema_version, base_version = EXCLUDED.base_version, updated_at = now(), warned_at = NULL,
			proposal_generation = COALESCE(EXCLUDED.proposal_generation, drafts.proposal_generation),
			proposal_decisions = COALESCE(EXCLUDED.proposal_decisions, drafts.proposal_decisions)
		RETURNING updated_at, proposal_generation, proposal_decisions`, id, c.UserID, title, raw, document.SchemaVersion, in.BaseVersion,
		in.ProposalGeneration, in.ProposalDecisions).Scan(&d.UpdatedAt, &d.ProposalGeneration, &d.ProposalDecisions)
	return d, err
}

// checkDraftFits refuses a draft of another kind than its page, and one without a base version on a
// page that has a version: kept with base 0, it would later read as work that someone else overtook.
func (s *Service) checkDraftFits(ctx context.Context, p Page, in DraftInput, doc document.Node) error {
	if err := checkDraftKind(p.Kind, doc); err != nil || !in.NoBase {
		return err
	}
	head, err := headVersion(ctx, s.pool, p)
	if err != nil || head == 0 {
		return err
	}
	return apperr.BaseVersionMissing()
}

// storedDraftDocument reads the text of a person's draft of a page; ok is false when there is none.
func storedDraftDocument(ctx context.Context, q db.Querier, userID, pageID uuid.UUID) (document.Node, bool, error) {
	var raw []byte
	err := q.QueryRow(ctx, "SELECT document FROM drafts WHERE page_id = $1 AND user_id = $2", pageID, userID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return document.Node{}, false, nil
	}
	if err != nil {
		return document.Node{}, false, err
	}
	doc, err := document.Parse(raw)
	return doc, err == nil, err
}

// checkDraftProposals holds a draft's proposals to their rules (spec 105, sections 4.6 and 4.8).
// A browser below the format level neither reads nor writes a draft that holds a proposal, nor
// brings one. A proposal new to the draft names its writer, and is taken only while suggest mode
// is on. Drafts are guarded draft by draft: the server reads the stored draft at every save, so
// it needs no rule for every page while the part is on (D53).
func (s *Service) checkDraftProposals(ctx context.Context, c identity.Caller, pageID uuid.UUID, level int, doc document.Node) error {
	stored, _, err := storedDraftDocument(ctx, s.pool, c.UserID, pageID)
	if err != nil {
		return err
	}
	if level < document.FormatLevelProposals && (document.HasProposals(doc) || document.HasProposals(stored)) {
		return document.ReloadNeeded()
	}
	return s.checkNewDraftProposals(ctx, c, pageID, stored, doc)
}

// checkNewDraftProposals holds each proposal new to a draft to its writer, or to the author the
// index of the page knows for one that was shared, and takes one only when it can be shared later.
func (s *Service) checkNewDraftProposals(ctx context.Context, c identity.Caller, pageID uuid.UUID, stored, doc document.Node) error {
	known := map[uuid.UUID]bool{}
	for _, p := range document.Proposals(stored) {
		known[p.ID] = true
	}
	added := slices.DeleteFunc(document.Proposals(doc), func(p document.Proposal) bool { return known[p.ID] })
	if len(added) == 0 {
		return nil
	}
	ids := []uuid.UUID{}
	for _, p := range added {
		ids = append(ids, p.ID)
	}
	standings, err := proposals.Standings(ctx, s.pool, pageID, ids)
	if err != nil {
		return err
	}
	for _, p := range added {
		if p.By != c.UserID && standings[p.ID].Author != p.By {
			return apperr.Invalid("A new proposal in your draft must be your own.")
		}
	}
	return s.requireProposing(ctx)
}

// requireProposing refuses new proposals while the part is off, and, where people take turns, while a
// node of the previous release runs: it would publish or save the draft without what it knows of the
// shared proposals.
func (s *Service) requireProposing(ctx context.Context) error {
	on, err := s.features.ExperimentalOn(ctx, s.pool, features.ExperimentalSuggestMode)
	if err != nil {
		return err
	}
	if !on {
		return apperr.Invalid("Suggest mode is off on this installation, so a new proposal is not kept.")
	}
	if s.together() {
		return nil
	}
	return s.features.RefuseWhileOlderReleaseRuns(ctx, features.ExperimentalSuggestMode)
}

// GetDraft returns the user's own draft, if any. A browser below the format level does not get
// a draft that holds a proposal (spec 105, section 4.8).
func (s *Service) GetDraft(ctx context.Context, c identity.Caller, id uuid.UUID, level int) (Draft, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {
		return Draft{}, err
	}
	d := Draft{PageID: id}
	err := s.pool.QueryRow(ctx, `SELECT title, document, schema_version, base_version, updated_at, proposal_generation, proposal_decisions
		FROM drafts WHERE page_id = $1 AND user_id = $2`, id, c.UserID).
		Scan(&d.Title, &d.Document, &d.SchemaVersion, &d.BaseVersion, &d.UpdatedAt, &d.ProposalGeneration, &d.ProposalDecisions)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, apperr.NotFound()
	}
	if err != nil {
		return d, err
	}
	doc, err := document.Parse(d.Document)
	if err != nil {
		return Draft{}, err
	}
	if document.HasProposals(doc) {
		if level < document.FormatLevelProposals {
			return Draft{}, document.ReloadNeeded()
		}
		if doc, err = s.draftFor(ctx, c, id, doc); err != nil {
			return Draft{}, err
		}
		if d.Document, err = document.Marshal(doc); err != nil {
			return Draft{}, err
		}
	}
	d.Document, err = s.withNames(ctx, d.Document)
	return d, err
}

// DiscardDraft removes the user's draft.
func (s *Service) DiscardDraft(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, "DELETE FROM drafts WHERE page_id = $1 AND user_id = $2", id, c.UserID)
	return err
}

// PublishInput is a request to publish.
type PublishInput struct {
	Title       string
	Document    json.RawMessage
	BaseVersion int
	Summary     string
	Overwrite   bool // publish even though someone else published in between
	Silent      bool // tell no watcher: a small fix (PAG-025)
	// StageText and StageColor apply when SetStage is true (PAG-057).
	SetStage   bool
	StageText  string
	StageColor string
	// Proposals shares the proposals of the text (spec 105, section 2.12). Nil leaves the shared
	// proposals of the page as they are, which every caller but the editor does.
	Proposals *ShareInput
	// SharedDraft says the content is the shared draft, which holds the automatic versions of a
	// live document (spec 127, D78).
	SharedDraft bool
	// Snapshot is which changes that shared draft holds; empty when that is not known (spec 106, D15).
	Snapshot []byte
}

func checkSummary(summary string) (string, error) {
	summary = strings.TrimSpace(summary)
	if !utf8.ValidString(summary) || utf8.RuneCountInString(summary) > 500 {
		return "", apperr.Invalid("A summary can have at most 500 characters.")
	}
	return summary, nil
}

// lockPage takes the row lock that makes publishing one at a time per page.
func lockPage(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Page, error) {
	p, err := scanPage(tx.QueryRow(ctx, "SELECT "+pageColumns+" FROM pages WHERE id = $1 FOR NO KEY UPDATE", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, apperr.NotFound()
	}
	return p, err
}

// lockPageFor is lockPage for someone who may do action on the page. The lock can wait for someone who sends
// the page to the trash, moves it or takes the right away, so the right is asked again on what is there then.
func (s *Service) lockPageFor(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID, action string) (Page, error) {
	if err := s.perms.RequirePage(ctx, tx, c.UserID, id, action, uuid.Nil); err != nil {
		return Page{}, err
	}
	p, err := lockPage(ctx, tx, id)
	if err != nil {
		return p, err
	}
	return p, s.perms.RequirePage(ctx, tx, c.UserID, id, action, uuid.Nil)
}

// errVersionWithProposal stops a caller that forgot to take the proposals out of a text.
var errVersionWithProposal = errors.New("pages: a version cannot hold a proposal")

// publishing is one publish on its way through its transaction.
type publishing struct {
	PublishInput
	caller         identity.Caller
	pageID         uuid.UUID
	title, summary string
	// working is the text the person sent, with its proposals.
	working document.Node
	// doc is what readers get, and asked the same as it was before its new tasks got their ids: an
	// approver answers for that, because a draft has no ids for them yet.
	doc   document.Node
	asked json.RawMessage
}

// reads notes what readers get of a working text.
func (w *publishing) reads(working document.Node) error {
	doc, err := document.ForPublish(working)
	if err != nil {
		return err
	}
	w.doc = doc
	w.asked, err = document.Marshal(doc)
	return err
}

func startPublishing(c identity.Caller, id uuid.UUID, in PublishInput) (*publishing, error) {
	w := &publishing{PublishInput: in, caller: c, pageID: id}
	var err error
	if w.Snapshot, err = snapshotToPublish(in); err != nil {
		return nil, err
	}
	if w.working, err = document.NormalizeWorking(in.Document); err != nil {
		return nil, err
	}
	if err := w.reads(w.working); err != nil {
		return nil, err
	}
	if w.title, err = cleanTitle(in.Title); err != nil {
		return nil, err
	}
	w.summary, err = checkSummary(in.Summary)
	return w, err
}

// Publish creates a new version from the given content. The content is working text, so it may
// hold proposals; ForPublish leaves them out, and they never reach the version (spec 105, D52).
// A publish that only shares proposals makes no version: the page comes back with OnlyShared.
func (s *Service) Publish(ctx context.Context, c identity.Caller, id uuid.UUID, in PublishInput) (Page, error) {
	w, err := startPublishing(c, id, in)
	if err != nil {
		return Page{}, err
	}
	var out Page
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		out, err = s.publishIn(ctx, tx, w)
		return err
	})
	return out, err
}

// publishIn publishes in one transaction: the version, the shared proposals and the draft change
// together or not at all.
func (s *Service) publishIn(ctx context.Context, tx pgx.Tx, w *publishing) (Page, error) {
	p, share, err := s.openPublish(ctx, tx, w)
	if err != nil {
		return Page{}, err
	}
	if share != nil {
		if err := share.prepare(ctx, tx, w); err != nil {
			return Page{}, err
		}
		only, err := share.onlyShares(ctx, tx, w)
		if err != nil {
			return Page{}, err
		}
		if only {
			p.onlyShared = true
			return p, s.shareOnly(ctx, tx, share, w.title, w.BaseVersion)
		}
	}
	out, err := s.publishVersion(ctx, tx, p, w)
	if err != nil {
		return out, err
	}
	if share != nil {
		if err := s.shareWithVersion(ctx, tx, share, w.title, out.CurrentVersion); err != nil {
			return out, err
		}
	}
	return out, s.endDraft(ctx, tx, w, out)
}

// isBehind says whether the publish builds on another version than the head and was not asked to
// replace it.
func (w *publishing) isBehind(head int) bool { return head != w.BaseVersion && !w.Overwrite }

// openPublish locks the page for a publish and refuses one that would replace something the person did
// not see. The sharing is nil for a publish that says nothing of proposals.
func (s *Service) openPublish(ctx context.Context, tx pgx.Tx, w *publishing) (Page, *sharing, error) {
	p, err := s.lockPageFor(ctx, tx, w.caller, w.pageID, permissions.PageEdit)
	if err != nil {
		return p, nil, err
	}
	head, err := headVersion(ctx, tx, p)
	if err != nil {
		return p, nil, err
	}
	// A whiteboard and an office item have no text to publish, nor proposals to share with one.
	if err := errFixedText(p.Kind); err != nil {
		return p, nil, err
	}
	share, err := s.openSharing(ctx, tx, w)
	if err != nil {
		return p, nil, err
	}
	if share != nil {
		if err := share.refuseStale(ctx, tx, head != w.BaseVersion); err != nil {
			return p, nil, err
		}
	}
	return p, share, w.refuseBehind(ctx, tx, p, head)
}

// refuseBehind refuses a publish that builds on another version than the head, when that head holds
// something the text does not.
func (w *publishing) refuseBehind(ctx context.Context, tx pgx.Tx, p Page, head int) error {
	if !w.isBehind(head) {
		return nil
	}
	var err error
	if w.BaseVersion, err = agreedVersion(ctx, tx, p.ID, w.BaseVersion, w.Snapshot); err != nil {
		return err
	}
	if !w.isBehind(head) {
		return nil
	}
	return checkOnlyAutomaticSince(ctx, tx, p, w.PublishInput)
}

// publishVersion writes the version of a publish, and ends what waited for it: the rounds of
// approval of the text before and the schedule.
func (s *Service) publishVersion(ctx context.Context, tx pgx.Tx, p Page, w *publishing) (Page, error) {
	if err := s.requireApprovedUnlessControlled(ctx, tx, p, w.title, w.asked); err != nil {
		return Page{}, err
	}
	if w.SetStage {
		if err := s.applyStage(ctx, tx, w.caller, p, w.StageText, w.StageColor); err != nil {
			return Page{}, err
		}
	}
	out, err := s.appendVersion(ctx, tx, w.caller, p, newVersion{Title: w.title, Doc: w.doc, Author: w.caller.UserID, Summary: w.summary, Silent: w.Silent})
	if err != nil {
		return out, err
	}
	if err := endRoundsOnPublish(ctx, tx, p.ID, out.CurrentVersion, w.title, w.asked); err != nil {
		return out, err
	}
	if w.SharedDraft {
		if err := w.agreeWithDraft(ctx, tx, p, out.CurrentVersion); err != nil {
			return out, err
		}
	}
	return out, endSchedule(ctx, tx, w.caller, p.ID)
}

// refuseFirstButton holds the first rule button of a page back while a node of the previous release
// runs: that node refuses a text with one, so nobody could save the page through it (spec 121,
// D198). A page that has one already is in that state, and holding its writer back would not help.
func (s *Service) refuseFirstButton(ctx context.Context, tx pgx.Tx, p Page, doc document.Node) error {
	if !document.HasRuleButton(doc) {
		return nil
	}
	held := s.features.RefuseFormatWhileOlderReleaseRunsIn(ctx, tx)
	if _, refused := apperr.As(held); !refused || p.CurrentVersion == 0 {
		return held
	}
	_, before, err := headDocument(ctx, tx, p)
	if err != nil {
		return err
	}
	if document.HasRuleButton(before) {
		return nil
	}
	return held
}

// agreeWithDraft records that the shared draft and the version just made of it agree.
func (w *publishing) agreeWithDraft(ctx context.Context, tx pgx.Tx, p Page, number int) error {
	if err := rememberDraftVersion(ctx, tx, p.ID, number, w.Snapshot); err != nil || !p.Live {
		return err
	}
	// The title of the shared draft is now the one a later rename is measured against.
	_, err := tx.Exec(ctx, "UPDATE live_documents SET published_title = $2 WHERE page_id = $1", p.ID, w.title)
	return err
}

// checkOnlyAutomaticSince refuses a publish that builds on an older version, unless it is the
// shared draft of a live document and every version since was made from that draft by itself:
// nobody else's work can be lost then, and the editor never learns the numbers of those versions.
func checkOnlyAutomaticSince(ctx context.Context, tx pgx.Tx, p Page, in PublishInput) error {
	// A base the page does not have is no base at all.
	if p.Live && in.SharedDraft && in.BaseVersion <= p.CurrentVersion {
		var other bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM page_versions WHERE page_id = $1 AND number > $2 AND NOT automatic)`,
			p.ID, in.BaseVersion).Scan(&other)
		if err != nil || !other {
			return err
		}
	}
	return apperr.Conflict("version_conflict", "Someone else published this page while you were editing.")
}

func currentDocument(ctx context.Context, tx pgx.Tx, p Page) (document.Node, error) {
	var raw []byte
	err := tx.QueryRow(ctx, "SELECT document FROM page_versions WHERE page_id = $1 AND number = $2", p.ID, p.CurrentVersion).Scan(&raw)
	if err != nil {
		return document.Node{}, err
	}
	return document.Parse(raw)
}

// headDocument is the title and text an author's change builds on: the head, which on a
// controlled page can be newer than what readers see. Only routes that need edit use it.
func headDocument(ctx context.Context, tx pgx.Tx, p Page) (string, document.Node, error) {
	head, err := headVersion(ctx, tx, p)
	if err != nil {
		return "", document.Node{}, err
	}
	var raw []byte
	var title string
	err = tx.QueryRow(ctx, "SELECT title, document FROM page_versions WHERE page_id = $1 AND number = $2", p.ID, head).Scan(&title, &raw)
	if err != nil {
		return "", document.Node{}, err
	}
	doc, err := document.Parse(raw)
	return title, doc, err
}

// Rename changes the title. It creates a version, so history shows who did it.
func (s *Service) Rename(ctx context.Context, c identity.Caller, id uuid.UUID, title string) (Page, error) {
	title, err := cleanTitle(title)
	if err != nil {
		return Page{}, err
	}
	var out Page
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.lockPageFor(ctx, tx, c, id, permissions.PageEdit)
		if err != nil {
			return err
		}
		if p.CurrentVersion == 0 {
			// Not published yet: there is no version to add to.
			out, err = scanPage(tx.QueryRow(ctx, "UPDATE pages SET title = $2, updated_at = now() WHERE id = $1 RETURNING "+pageColumns, id, title))
			if err != nil {
				return err
			}
			return record(ctx, tx, c, "page.renamed", out, nil)
		}
		_, doc, err := headDocument(ctx, tx, p)
		if err != nil {
			return err
		}
		if out, err = s.appendVersion(ctx, tx, c, p, newVersion{Title: title, Doc: doc, Author: c.UserID, TitleOnly: true}); err != nil {
			return err
		}
		if out.working {
			return nil // the new title waits for review, and page.working_published records it
		}
		return record(ctx, tx, c, "page.renamed", out, map[string]any{"previous_title": p.Title})
	})
	return out, err
}

// Version is one entry of the history.
type Version struct {
	Number       int       `json:"number"`
	Title        string    `json:"title"`
	AuthorID     uuid.UUID `json:"author_id"`
	AuthorName   string    `json:"author_name"`
	Summary      string    `json:"summary"`
	RestoredFrom *int      `json:"restored_from"`
	CreatedAt    time.Time `json:"created_at"`
	// Imported says the author and date came from elsewhere, so nobody here vouches for them.
	Imported bool            `json:"imported"`
	Document json.RawMessage `json:"document,omitempty"`
	// Removed marks a version an administrator took out, whose number stays.
	Removed bool `json:"removed"`
	// Signatures are the signatures of this version, with their marks (DOC-740).
	Signatures []SignatureView `json:"signatures,omitempty"`
}

const versionColumns = `v.number, v.title, v.author_id, COALESCE(u.display_name, ''), v.summary, v.restored_from, v.created_at, v.imported`

// Versions lists the history of a page, newest first.
func (s *Service) Versions(ctx context.Context, c identity.Caller, id uuid.UUID) ([]Version, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {
		return nil, err
	}
	history, err := s.historyOf(ctx, c, id)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT "+versionColumns+` FROM page_versions v
		LEFT JOIN users u ON u.id = v.author_id WHERE v.page_id = $1 AND ($2 = 0 OR v.number = $2) AND ($3 = 0 OR v.number <= $3) ORDER BY v.number DESC LIMIT 1000`, id, history.only, history.upTo)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Version, error) {
		var v Version
		err := r.Scan(&v.Number, &v.Title, &v.AuthorID, &v.AuthorName, &v.Summary, &v.RestoredFrom, &v.CreatedAt, &v.Imported)
		return v, err
	})
	if err != nil {
		return nil, err
	}
	removed, err := s.pool.Query(ctx, "SELECT number, removed_at FROM removed_versions WHERE page_id = $1 AND $2 = 0 AND ($3 = 0 OR number <= $3)", id, history.only, history.upTo)
	if err != nil {
		return nil, err
	}
	gone, err := pgx.CollectRows(removed, func(r pgx.CollectableRow) (Version, error) {
		v := Version{Removed: true}
		err := r.Scan(&v.Number, &v.CreatedAt)
		return v, err
	})
	if err != nil {
		return nil, err
	}
	if err := attachSignatures(ctx, s.pool, id, out); err != nil {
		return nil, err
	}
	out = append(out, gone...)
	slices.SortFunc(out, func(a, b Version) int { return b.Number - a.Number })
	if out == nil {
		out = []Version{}
	}
	return out, nil
}

// attachSignatures adds to each version of a history the signatures it has, in one query.
func attachSignatures(ctx context.Context, q db.Querier, pageID uuid.UUID, list []Version) error {
	numbers := make([]int, len(list))
	for i, v := range list {
		numbers[i] = v.Number
	}
	signed, err := signaturesOf(ctx, q, pageID, numbers)
	if err != nil {
		return err
	}
	for _, sv := range signed {
		for i := range list {
			if list[i].Number == sv.Version {
				list[i].Signatures = append(list[i].Signatures, sv)
			}
		}
	}
	return nil
}

func (s *Service) version(ctx context.Context, c identity.Caller, id uuid.UUID, number int) (Version, error) {
	var v Version
	history, err := s.historyOf(ctx, c, id)
	if err != nil {
		return v, err
	}
	if !history.shows(number) {
		return v, apperr.NotFound()
	}
	err = s.pool.QueryRow(ctx, "SELECT "+versionColumns+`, v.document FROM page_versions v
		LEFT JOIN users u ON u.id = v.author_id WHERE v.page_id = $1 AND v.number = $2`, id, number).
		Scan(&v.Number, &v.Title, &v.AuthorID, &v.AuthorName, &v.Summary, &v.RestoredFrom, &v.CreatedAt, &v.Imported, &v.Document)
	if errors.Is(err, pgx.ErrNoRows) {
		var removed bool
		if err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM removed_versions WHERE page_id = $1 AND number = $2)", id, number).Scan(&removed); err != nil {
			return v, err
		}
		if removed {
			return v, apperr.Conflict("version_removed", "An administrator removed this version.")
		}
		return v, apperr.NotFound()
	}
	return v, err
}

// RemoveVersion takes one version out, for a leaked secret. The route requires
// administrator. Versions are immutable, so this deletes the row and leaves a
// marker: the number stays, and the audit log keeps who, when and why (PAG-096).
func (s *Service) RemoveVersion(ctx context.Context, c identity.Caller, id uuid.UUID, number int, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > 500 {
		return apperr.Invalid("Give a reason of at most 500 characters.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := lockPage(ctx, tx, id)
		if err != nil {
			return err
		}
		head, err := headVersion(ctx, tx, p)
		if err != nil {
			return err
		}
		if number == p.CurrentVersion || number == head {
			return apperr.Conflict("current_version", "The current version cannot be removed. Publish a new one first.")
		}
		if err := signedVersionGuard(ctx, tx, id, number); err != nil {
			return err
		}
		var raw []byte
		err = tx.QueryRow(ctx, "DELETE FROM page_versions WHERE page_id = $1 AND number = $2 RETURNING document", id, number).Scan(&raw)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO removed_versions (page_id, number, removed_by, reason) VALUES ($1, $2, $3, $4)", id, number, c.UserID, reason); err != nil {
			return err
		}
		removed, err := document.Parse(raw)
		if err != nil {
			return err
		}
		current, err := currentDocument(ctx, tx, p)
		if err != nil {
			return err
		}
		if err := proposals.BlankDecided(ctx, tx, id); err != nil {
			return err
		}
		// A quote copies words from the page, so they would outlive the version (SEC-407).
		if err := comments.BlankQuotes(ctx, tx, c, id, removed, current); err != nil {
			return err
		}
		return record(ctx, tx, c, "page.version_removed", p, map[string]any{"version": number, "reason": reason})
	})
}

// GetVersion returns one version with its content.
func (s *Service) GetVersion(ctx context.Context, c identity.Caller, id uuid.UUID, number int) (Version, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {
		return Version{}, err
	}
	v, err := s.version(ctx, c, id, number)
	if err != nil {
		return v, err
	}
	v.Document, err = s.withNames(ctx, v.Document)
	return v, err
}

// Comparison is the difference between two versions.
type Comparison struct {
	From   Version              `json:"from"`
	To     Version              `json:"to"`
	Blocks []document.DiffBlock `json:"blocks"`
}

// Compare shows what changed between two versions.
func (s *Service) Compare(ctx context.Context, c identity.Caller, id uuid.UUID, from, to int) (Comparison, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {
		return Comparison{}, err
	}
	a, err := s.version(ctx, c, id, from)
	if err != nil {
		return Comparison{}, err
	}
	b, err := s.version(ctx, c, id, to)
	if err != nil {
		return Comparison{}, err
	}
	da, err := s.readable(ctx, a.Document)
	if err != nil {
		return Comparison{}, err
	}
	db, err := s.readable(ctx, b.Document)
	if err != nil {
		return Comparison{}, err
	}
	a.Document, b.Document = nil, nil
	return Comparison{From: a, To: b, Blocks: document.Compare(da, db)}, nil
}

// VersionsForMail reads two versions of a page. It checks no access: the caller has
// just done that for the person the mail goes to. Found is false when one of them is
// gone, which happens when a version was removed.
func VersionsForMail(ctx context.Context, q db.Querier, pageID uuid.UUID, from, to int) (before, after document.Node, found bool, err error) {
	read := func(number int) (document.Node, bool, error) {
		var raw []byte
		err := q.QueryRow(ctx, "SELECT document FROM page_versions WHERE page_id = $1 AND number = $2", pageID, number).Scan(&raw)
		if errors.Is(err, pgx.ErrNoRows) {
			return document.Node{}, false, nil
		}
		if err != nil {
			return document.Node{}, false, err
		}
		n, err := document.Parse(raw)
		return n, err == nil, err
	}
	if before, found, err = read(from); !found || err != nil {
		return before, after, false, err
	}
	after, found, err = read(to)
	return before, after, found, err
}

// RestoreVersion publishes a new version with the content of an old one.
func (s *Service) RestoreVersion(ctx context.Context, c identity.Caller, id uuid.UUID, number int) (Page, error) {
	var out Page
	kind, err := s.kindToRestore(ctx, c, id)
	if err != nil {
		return out, err
	}
	if kind == KindWhiteboard {
		return s.restoreBoard(ctx, c, id, number)
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.lockPageFor(ctx, tx, c, id, permissions.PageEdit)
		if err != nil {
			return err
		}
		var raw []byte
		var title string
		err = tx.QueryRow(ctx, "SELECT title, document FROM page_versions WHERE page_id = $1 AND number = $2", id, number).Scan(&title, &raw)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		doc, err := document.Parse(raw)
		if err != nil {
			return err
		}
		if out, err = s.appendVersion(ctx, tx, c, p, newVersion{Title: title, Doc: doc, Author: c.UserID, RestoredFrom: &number}); err != nil {
			return err
		}
		if out.working {
			return nil // a restore is a change that waits for review (DOC-312)
		}
		return record(ctx, tx, c, "page.version_restored", out, map[string]any{"restored_from": number})
	})
	return out, err
}

// kindToRestore tells who may edit a page what kind it is. A kind never changes to or from a
// whiteboard, so for that question it needs no lock.
func (s *Service) kindToRestore(ctx context.Context, c identity.Caller, id uuid.UUID) (string, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
		return "", err
	}
	p, err := load(ctx, s.pool, id)
	return p.Kind, err
}

// lockTickable locks a page for someone who may tick its tasks from outside its editor. A tick from
// outside would not reach the shared draft of a live document, so there it is refused (D78).
func (s *Service) lockTickable(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID) (Page, error) {
	p, err := s.lockPageFor(ctx, tx, c, pageID, permissions.PageEdit)
	if err == nil && p.Live && p.Kind == KindPage {
		err = apperr.Conflict("live_document", "Tick a task of a live document in its editor.")
	}
	return p, err
}

// SetTaskDone ticks a task. The document is the truth, so a tick publishes a silent
// version: it is a change, and it is not news (spec 010, D8).
func (s *Service) SetTaskDone(ctx context.Context, c identity.Caller, taskID uuid.UUID, done bool) (Page, error) {
	pageID, err := tasks.PageOf(ctx, s.pool, taskID)
	if err != nil {
		return Page{}, err
	}
	var out Page
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.lockTickable(ctx, tx, c, pageID)
		if err != nil {
			return err
		}
		title, doc, err := headDocument(ctx, tx, p)
		if err != nil {
			return err
		}
		tick := func(n *document.Node) bool { return document.SetTaskDone(n, taskID, done) }
		if !tick(&doc) {
			return apperr.NotFound()
		}
		out, err = s.appendVersion(ctx, tx, c, p, newVersion{Title: title, Doc: doc, Author: c.UserID, Silent: true})
		if err != nil {
			return err
		}
		if err := s.followTick(ctx, tx, c, out, tick); err != nil || out.working {
			return err
		}
		return recordTick(ctx, tx, c, out, taskID, done)
	})
	return out, err
}

func recordTick(ctx context.Context, tx pgx.Tx, c identity.Caller, made Page, taskID uuid.UUID, done bool) error {
	action := "task.reopened"
	if done {
		action = "task.done"
	}
	return recordEvent(ctx, tx, c, action, made, map[string]any{"task_id": taskID}, map[string]any{"task_id": taskID})
}
