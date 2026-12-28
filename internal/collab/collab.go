// SPDX-License-Identifier: Apache-2.0

// Package collab is the side of editing together that stays in the application (spec
// 015, part 5). The service moves changes between browsers and has no business logic:
// it asks here who may connect, and every state it stores passes the gate here.
package collab

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
)

const recheckTimeout = 5 * time.Second

// Options say where the service is. An empty URL means it is not installed, and every
// page keeps its private drafts (ARC-120).
type Options struct {
	URL   string
	Token string
	// Keyring signs the tickets that let a browser into the service.
	Keyring *keys.Keyring
	// InstanceID is written on the rows of the proposals index, as on every content row.
	InstanceID uuid.UUID
	// Parts says whether suggest mode is on (spec 105).
	Parts *features.Service
	// LiveStored is told, inside the transaction of a store, that the shared draft of a live
	// document changed, and who wrote last (spec 127).
	LiveStored func(ctx context.Context, tx pgx.Tx, pageID, writer uuid.UUID) error
	// Unpublished says whether the text people shared before the service was there holds words that
	// are in no version of the page (spec 105, D121).
	Unpublished func(ctx context.Context, q db.Querier, pageID uuid.UUID, shared proposals.SharedText) (bool, error)
	// CredentialLive says whether the credential of a request still works, and holds it until tx ends.
	CredentialLive func(ctx context.Context, tx pgx.Tx, via *audit.Via) (bool, error)
}

// Service answers the collab service.
type Service struct {
	pool     db.Pool
	perms    *permissions.Service
	identity *identity.Service
	options  Options
	client   *http.Client
	// drafts reads and replaces shared drafts. Each request has a time limit of its own.
	drafts *http.Client
}

// NewService creates the service.
func NewService(pool db.Pool, perms *permissions.Service, id *identity.Service, o Options) *Service {
	return &Service{pool: pool, perms: perms, identity: id, options: o, client: &http.Client{Timeout: recheckTimeout}, drafts: &http.Client{}}
}

// Installed says whether editing together is on for this instance.
func (s *Service) Installed() bool { return s.options.URL != "" && s.options.Token != "" }

// URL is the address of the service, for the proxy.
func (s *Service) URL() string { return s.options.URL }

// TrustsToken compares in constant time: this token opens every document.
func (s *Service) TrustsToken(token string) bool {
	return s.Installed() && subtle.ConstantTimeCompare([]byte(token), []byte(s.options.Token)) == 1
}

// Person is who the service may let in. Ticket is the one to ask with next time.
type Person struct {
	Allowed bool      `json:"allowed"`
	UserID  uuid.UUID `json:"user_id"`
	Name    string    `json:"name"`
	Ticket  string    `json:"ticket,omitempty"`
}

// Ticket lets a session onto the socket of one page, for a short while. Only a session of
// a person who may edit the page gets one; a token or a session still waiting for its
// second factor does not (spec 067). A browser that does not state the format level of
// proposals gets none where it could destroy one (spec 105, section 4.8).
func (s *Service) Ticket(ctx context.Context, p identity.Principal, pageID uuid.UUID, level int) (string, error) {
	if p.ViaToken || p.SessionID == uuid.Nil || p.NeedsSecondFactor {
		return "", apperr.NotFound()
	}
	person, err := s.Authorize(ctx, p, pageID)
	if err != nil {
		return "", err
	}
	if !person.Allowed {
		return "", apperr.NotFound()
	}
	if err := s.requireFormat(ctx, pageID, level); err != nil {
		return "", err
	}
	return sealTicket(s.options.Keyring, ticket{SessionID: p.SessionID, UserID: p.User.ID, PageID: pageID,
		Expires: time.Now().Add(ticketLifetime), Level: level})
}

// requireFormat refuses a browser below the format level of proposals where it could destroy one.
func (s *Service) requireFormat(ctx context.Context, pageID uuid.UUID, level int) error {
	allowed, err := s.formatAllows(ctx, pageID, level)
	if err != nil {
		return err
	}
	if !allowed {
		return document.ReloadNeeded()
	}
	return nil
}

// formatAllows says no to a browser below the format level of proposals for a page whose
// working text holds one, whatever the switch says, and for every page while suggest mode is on:
// an older browser would turn every proposal into plain text, or take its words away, for
// everyone (spec 105, section 4.8, D37).
func (s *Service) formatAllows(ctx context.Context, pageID uuid.UUID, level int) (bool, error) {
	if level >= document.FormatLevelProposals {
		return true, nil
	}
	on, err := s.suggestModeOn(ctx)
	if err != nil || on {
		return false, err
	}
	open, err := proposals.HasOpen(ctx, s.pool, pageID)
	return !open, err
}

// suggestModeOn reads the switch of suggest mode. Without the features service it is off.
func (s *Service) suggestModeOn(ctx context.Context) (bool, error) {
	if s.options.Parts == nil {
		return false, nil
	}
	return s.options.Parts.ExperimentalOn(ctx, s.pool, features.ExperimentalSuggestMode)
}

// Recheck decides again for the holder of a ticket, and renews the ticket on a yes. It
// reads the session without counting as activity, so an open editor does not keep a
// session alive. Every doubt is a no.
func (s *Service) Recheck(ctx context.Context, raw string, pageID uuid.UUID) (Person, error) {
	t, p, ok, err := s.holderOf(ctx, raw, pageID)
	if err != nil || !ok {
		return Person{}, err
	}
	// A socket opened before suggest mode was turned on ends here, before a proposal can exist.
	if allowed, err := s.formatAllows(ctx, pageID, t.Level); err != nil || !allowed {
		return Person{}, err
	}
	person, err := s.Authorize(ctx, p, pageID)
	if err != nil || !person.Allowed {
		return Person{}, err
	}
	t.Expires = time.Now().Add(ticketLifetime)
	if person.Ticket, err = sealTicket(s.options.Keyring, t); err != nil {
		return Person{}, err
	}
	return person, nil
}

// holderOf opens a ticket for this page and reads the session behind it without counting
// as activity. ok is false for a ticket or session that does not hold up.
func (s *Service) holderOf(ctx context.Context, raw string, pageID uuid.UUID) (ticket, identity.Principal, bool, error) {
	t, err := openTicket(s.options.Keyring, raw, time.Now())
	if errors.Is(err, errBadTicket) || (err == nil && t.PageID != pageID) {
		return ticket{}, identity.Principal{}, false, nil
	}
	if err != nil {
		return ticket{}, identity.Principal{}, false, err
	}
	p, err := s.identity.PeekSessionByID(ctx, t.SessionID)
	if errors.Is(err, identity.ErrNoSession) {
		return ticket{}, identity.Principal{}, false, nil
	}
	if err != nil {
		return ticket{}, identity.Principal{}, false, err
	}
	if p.User.ID != t.UserID || p.NeedsSecondFactor {
		return ticket{}, identity.Principal{}, false, nil
	}
	return t, p, true, nil
}

// Authorize decides about a session and a page. Edit is needed: a person with view
// rights only cannot connect. Every doubt is a no.
func (s *Service) Authorize(ctx context.Context, p identity.Principal, pageID uuid.UUID) (Person, error) {
	d, err := s.perms.CheckPage(ctx, s.pool, p.User.ID, pageID, permissions.PageEdit, uuid.Nil)
	if err != nil || !d.Allowed {
		return Person{}, err
	}
	return Person{Allowed: true, UserID: p.User.ID, Name: p.User.DisplayName}, nil
}

// Info is what the editor needs to know before it opens.
type Info struct {
	Enabled bool      `json:"enabled"`
	UserID  uuid.UUID `json:"user_id"`
	Name    string    `json:"name"`
}

// For says whether this person edits this page together with others. Loading the editor of a
// shared draft needs the format level of proposals where a proposal could be (spec 105, 4.8).
func (s *Service) For(ctx context.Context, p identity.Principal, pageID uuid.UUID, level int) (Info, error) {
	if err := s.perms.RequirePage(ctx, s.pool, p.User.ID, pageID, permissions.ActionPageView, uuid.Nil); err != nil {
		return Info{}, err
	}
	if !s.Installed() {
		return Info{}, nil
	}
	person, err := s.Authorize(ctx, p, pageID)
	if err != nil {
		return Info{}, err
	}
	if person.Allowed {
		if err := s.requireFormat(ctx, pageID, level); err != nil {
			return Info{}, err
		}
	}
	return Info{Enabled: person.Allowed, UserID: person.UserID, Name: person.Name}, nil
}

// State reads the shared document. Nil means none exists yet, and the first browser fills it.
//
// It also answers nil for a shared document that only repeats a version, on a page whose
// proposals were shared while the service was not installed: the browser then fills it from
// those (spec 105, section 2.12). A shared document with words of its own, or of a newer version than
// theirs, is never put aside; the editor offers the shared proposals beside it instead.
func (s *Service) State(ctx context.Context, pageID uuid.UUID) ([]byte, error) {
	var state []byte
	var ownWords bool
	var base int
	err := s.pool.QueryRow(ctx, "SELECT c.state, "+standingOfDraft, pageID).Scan(&state, &ownWords, &base)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil || ownWords {
		return state, err
	}
	shared, err := s.sharedBefore(ctx, pageID, base)
	if err != nil {
		return nil, err
	}
	if shared.Document != nil {
		return nil, nil
	}
	return state, nil
}

// standingOfDraft selects whether a shared document has words of its own, and the version it noted.
const standingOfDraft = `v.number IS NULL, COALESCE(c.base_version, 0) FROM collab_documents c
	LEFT JOIN page_versions v ON v.page_id = c.page_id AND v.number = c.base_version AND v.title = c.title AND v.document = c.document
	WHERE c.page_id = $1`

// sharedBefore gives the proposals people shared while the service was not installed, when they come
// before a shared document that only repeats version base. Its document is nil when they do not.
func (s *Service) sharedBefore(ctx context.Context, pageID uuid.UUID, base int) (proposals.SharedText, error) {
	on, err := s.suggestModeOn(ctx)
	if err != nil || !on {
		return proposals.SharedText{}, err
	}
	shared, err := proposals.ReadShared(ctx, s.pool, pageID)
	if err != nil {
		return proposals.SharedText{}, err
	}
	if shared.Document != nil && shared.BaseVersion >= base {
		return shared, nil
	}
	return proposals.SharedText{}, nil
}

// TextNow is the stored text people work on through the service: the shared document, or the proposals
// people shared before the service was there, which the next browser fills it from. Its document
// is nil when there is neither.
func (s *Service) TextNow(ctx context.Context, pageID uuid.UUID) (proposals.SharedText, error) {
	var draft proposals.SharedText
	var ownWords bool
	var base int
	err := s.pool.QueryRow(ctx, "SELECT c.title, c.document, c.updated_at, "+standingOfDraft, pageID).
		Scan(&draft.Title, &draft.Document, &draft.StoredAt, &ownWords, &base)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return proposals.SharedText{}, err
	}
	draft.BaseVersion = base
	if ownWords {
		return draft, nil
	}
	shared, err := s.sharedBefore(ctx, pageID, base)
	if err != nil || shared.Document == nil {
		return draft, err
	}
	text, err := s.openOnly(ctx, pageID, shared)
	if err != nil {
		return proposals.SharedText{}, err
	}
	shared.Document, err = document.Marshal(text)
	return shared, err
}

// StoredState reads the shared document also when State leaves it out: the server decides in the
// document that is stored, whoever fills it next (spec 105, section 4.9). Nil means none is stored.
func (s *Service) StoredState(ctx context.Context, pageID uuid.UUID) ([]byte, error) {
	var state []byte
	err := s.pool.QueryRow(ctx, "SELECT state FROM collab_documents WHERE page_id = $1", pageID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return state, err
}

// Stored is what the service sends after people typed.
type Stored struct {
	State    []byte          `json:"state"`
	Title    string          `json:"title"`
	Document json.RawMessage `json:"document"`
	Authors  []uuid.UUID     `json:"authors"`
	// Base is what the shared draft noted as the version it agrees with (spec 106). Any client in
	// the draft can write it, so it is read as a version only when it is one (D4).
	Base json.RawMessage `json:"base"`
	// Snapshot is which changes the shared draft holds, empty when the service does not say
	// (spec 106, D15).
	Snapshot []byte `json:"snapshot"`
	// Decision is what the server decided in this text, sealed as it gave it to the service. The store
	// then records the decision with the text, or keeps neither (spec 105, D106).
	Decision string `json:"decision"`
	// Shared is what the shared draft noted as the generation of the shared text it took in. Like Base,
	// any client in the draft can write it.
	Shared json.RawMessage `json:"shared"`
}

// notedVersion reads a noted version or generation: a whole number of zero or more, else 0, which no
// published page and no shared text has, so nothing builds on it by mistake (spec 106, D4).
func notedVersion(raw json.RawMessage) int {
	var v float64
	if json.Unmarshal(raw, &v) != nil || v < 0 || v > math.MaxInt32 || v != math.Trunc(v) {
		return 0
	}
	return int(v)
}

// ErrRefused says a shared document did not pass the gate.
var ErrRefused = errors.New("collab: the document did not pass the gate")

// Store keeps a shared document, if it passes the same gate as a published page: a
// hostile client must not be able to leave something behind (SEC-546). The service
// does not write versions, so this changes no page, and a keystroke is not audited.
// The text and the noted version are kept too, so a scheduled publish can publish the shared
// draft of its moment without the service (spec 106, D8).
//
// The shared draft is working text, so it passes the working gate, and the index of its proposals
// follows it in the same transaction (spec 105, section 4.6): a proposal the index cannot accept
// refuses the store as the gate does.
func (s *Service) Store(ctx context.Context, pageID uuid.UUID, in Stored) error {
	doc, err := document.NormalizeWorking(in.Document)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRefused, err)
	}
	text, err := document.Marshal(doc)
	if err != nil {
		return err
	}
	if err := in.checkSnapshot(); err != nil {
		return err
	}
	if in.Decision != "" {
		return refusedAsText(s.storeDecision(ctx, pageID, in, doc, text))
	}
	if in.Authors == nil {
		in.Authors = []uuid.UUID{}
	}
	on, err := s.suggestModeOn(ctx)
	if err != nil {
		return err
	}
	return refusedAsText(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		live, err := writeShared(ctx, tx, pageID, in, text)
		if err != nil {
			return err
		}
		if err := s.tellLiveStored(ctx, tx, pageID, live, in.Authors); err != nil {
			return err
		}
		shared, err := s.lockSharedBefore(ctx, tx, pageID, in)
		if err != nil {
			return err
		}
		return proposals.FollowTogether(ctx, tx, proposals.Store{PageID: pageID, InstanceID: s.options.InstanceID,
			Found: document.Proposals(doc), Editors: in.Authors, PartOn: on, MayEdit: s.mayEdit(s.pool, pageID),
			Accepted: func(ctx context.Context, tx pgx.Tx) error { return nameAcceptedLate(ctx, tx, pageID) }}, shared)
	}))
}

// checkSnapshot refuses a snapshot that is none. An empty one counts as left out.
func (in *Stored) checkSnapshot() error {
	if len(in.Snapshot) == 0 {
		in.Snapshot = nil
		return nil
	}
	if err := CheckSnapshot(in.Snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrRefused, err)
	}
	return nil
}

// lockSharedBefore holds the text people shared before the service was there, with what the stored draft
// has of it. Every store takes this lock before those of the proposals.
func (s *Service) lockSharedBefore(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, in Stored) (proposals.SharedBefore, error) {
	shared, err := proposals.LockShared(ctx, tx, pageID)
	return proposals.SharedBefore{SharedText: shared, Taken: notedVersion(in.Shared), Unpublished: s.options.Unpublished}, err
}

// refusedAsText answers a text whose proposals the index cannot accept as one the gate refuses.
func refusedAsText(err error) error {
	if errors.Is(err, proposals.ErrRefused) {
		return fmt.Errorf("%w: %v", ErrRefused, err)
	}
	return err
}

// writeShared writes the shared draft of a page and says whether the page is a live document. It
// asks after the write: a store that waited for a conversion must see its result.
func writeShared(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, in Stored, document []byte) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO collab_documents (page_id, state, title, authors, document, base_version, snapshot, snapshot_at)
		SELECT id, $2, $3, $4, $5, $6, $7, now() FROM pages WHERE id = $1
		ON CONFLICT (page_id) DO UPDATE SET state = EXCLUDED.state, title = EXCLUDED.title, updated_at = now(),
			document = EXCLUDED.document, base_version = EXCLUDED.base_version,
			snapshot = EXCLUDED.snapshot, snapshot_at = EXCLUDED.snapshot_at,
			authors = COALESCE((SELECT array_agg(DISTINCT a) FROM unnest(collab_documents.authors || EXCLUDED.authors) AS a), '{}')`,
		pageID, in.State, in.Title, in.Authors, document, notedVersion(in.Base), in.Snapshot)
	if db.IsForeignKeyViolation(err) {
		return false, apperr.NotFound() // the page was purged while this waited
	}
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, apperr.NotFound()
	}
	var live bool
	err = tx.QueryRow(ctx, "SELECT live FROM pages WHERE id = $1", pageID).Scan(&live)
	return live, err
}

// tellLiveStored tells the pages of a change to a live document and who wrote last: the service
// names who wrote since its last store, the latest writer last (spec 127, D76).
func (s *Service) tellLiveStored(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, live bool, authors []uuid.UUID) error {
	if !live || s.options.LiveStored == nil {
		return nil
	}
	writer := uuid.Nil
	if len(authors) > 0 {
		writer = authors[len(authors)-1]
	}
	return s.options.LiveStored(ctx, tx, pageID, writer)
}

// mayEdit says whether a person may edit a page now, for binding the author of a proposal.
func (s *Service) mayEdit(q db.Querier, pageID uuid.UUID) func(ctx context.Context, userID uuid.UUID) (bool, error) {
	return func(ctx context.Context, userID uuid.UUID) (bool, error) {
		d, err := s.perms.CheckPage(ctx, q, userID, pageID, permissions.PageEdit, uuid.Nil)
		return d.Allowed, err
	}
}

// Published names everyone who took part in a version, and starts counting anew
// (COL-092). The person who published took part, also without typing, and so did everyone whose
// proposal was accepted since a version last named its people, also when they typed in an earlier cycle
// (spec 105, section 2.8).
func (s *Service) Published(ctx context.Context, c identity.Caller, pageID uuid.UUID, version int) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return s.PublishedIn(ctx, tx, c, pageID, version)
	})
}

// unnamedAuthors are the authors of the accepted proposals that a version holds and no version before it
// named. A version that names nobody is passed over: a new title, a ticked task or a script made it
// without looking at the text people work on, so it holds none of those words (spec 105, D124).
func unnamedAuthors(ctx context.Context, q db.Querier, pageID uuid.UUID, version int) ([]uuid.UUID, error) {
	var named int
	err := q.QueryRow(ctx, "SELECT COALESCE(max(number), 0) FROM page_version_authors WHERE page_id = $1 AND number < $2", pageID, version).Scan(&named)
	if err != nil {
		return nil, err
	}
	return proposals.AcceptedAuthors(ctx, q, pageID, proposals.VersionRange{After: named, Upto: version})
}

// NameAccepted names, in the transaction of the publish, the person who published and the authors of
// the proposals the version accepted, on a page nobody edits through the service (section 2.8).
func (s *Service) NameAccepted(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID, version int) error {
	accepted, err := unnamedAuthors(ctx, tx, pageID, version)
	if err != nil || len(accepted) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO page_version_authors (page_id, number, user_id)
		SELECT $1, $2, a FROM unnest(array_append($4::uuid[], $3::uuid)) AS a ON CONFLICT DO NOTHING`, pageID, version, c.UserID, accepted)
	return err
}

// NameAuthors names the people who took part in a version, in the transaction that makes it.
func NameAuthors(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, version int, people []uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO page_version_authors (page_id, number, user_id)
		SELECT $1, $2, a FROM unnest($3::uuid[]) AS a ON CONFLICT DO NOTHING`, pageID, version, people)
	return err
}

// nameAcceptedLate names, on the newest version that names its people, the authors of proposals that
// were accepted before it and became final after it: a publish can come before the store that sees the
// proposal leave. A version made meanwhile, whose people are named next, names them itself.
func nameAcceptedLate(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) error {
	var version *int
	err := tx.QueryRow(ctx, "SELECT max(number) FROM page_version_authors WHERE page_id = $1", pageID).Scan(&version)
	if err != nil || version == nil {
		return err
	}
	accepted, err := unnamedAuthors(ctx, tx, pageID, *version)
	if err != nil || len(accepted) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO page_version_authors (page_id, number, user_id)
		SELECT $1, $2, a FROM unnest($3::uuid[]) AS a ON CONFLICT DO NOTHING`, pageID, *version, accepted)
	return err
}

// LeftBehind is the text people last typed together on a page, when the service is no longer installed
// and it holds proposals, or the words of accepted ones that nobody published. The next person starts from it, as they would have with the
// service, and the first share takes it over (spec 105, section 2.12). Its generation is the time
// it was stored, so a text stored later never passes for this one.
func (s *Service) LeftBehind(ctx context.Context, q db.Querier, pageID uuid.UUID) (proposals.SharedText, bool, error) {
	var t proposals.SharedText
	if s.Installed() {
		return t, false, nil
	}
	open, err := proposals.HasOpen(ctx, q, pageID)
	if err != nil {
		return t, false, err
	}
	if !open {
		accepted, err := unnamedAuthors(ctx, q, pageID, math.MaxInt32)
		if err != nil || len(accepted) == 0 {
			return t, false, err
		}
	}
	err = q.QueryRow(ctx, `SELECT title, document, COALESCE(base_version, 0), (extract(epoch FROM updated_at) * 1000)::bigint, updated_at
		FROM collab_documents WHERE page_id = $1 AND document IS NOT NULL`, pageID).Scan(&t.Title, &t.Document, &t.BaseVersion, &t.Generation, &t.StoredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return proposals.SharedText{}, false, nil
	}
	if err != nil {
		return proposals.SharedText{}, false, err
	}
	held, err := t.Proposals()
	return t, err == nil && (!open || len(held) > 0), err
}

// TakeOver removes the text LeftBehind gave, once a person who started from it, or was told of it,
// has put another in its place. Kept, it would bring decided proposals back with the service.
func (s *Service) TakeOver(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) error {
	_, err := tx.Exec(ctx, "DELETE FROM collab_documents WHERE page_id = $1", pageID)
	return err
}

// PublishedIn is Published inside the caller's transaction.
func (s *Service) PublishedIn(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID, version int) error {
	// A store under way may be making an acceptance final, and does not see this version yet. Holding
	// the shared draft first waits for it, so the acceptance counts here.
	if _, err := tx.Exec(ctx, "SELECT 1 FROM collab_documents WHERE page_id = $1 FOR UPDATE", pageID); err != nil {
		return err
	}
	accepted, err := unnamedAuthors(ctx, tx, pageID, version)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO page_version_authors (page_id, number, user_id)
		SELECT $1, $2, a FROM unnest(
			COALESCE((SELECT authors FROM collab_documents WHERE page_id = $1), '{}') || $3::uuid || $4::uuid[]) AS a
		ON CONFLICT DO NOTHING`, pageID, version, c.UserID, accepted); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE collab_documents SET authors = '{}' WHERE page_id = $1", pageID)
	return err
}

// HoldForPurge keeps every store of some pages out until tx ends, for a purge of those pages. A page without
// a shared draft gets an empty one, which goes with the page: a first store holds no row that a lock could
// find, but it cannot write the same one.
func HoldForPurge(ctx context.Context, tx pgx.Tx, pageIDs []uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO collab_documents (page_id, state) SELECT unnest($1::uuid[]), ''::bytea
		ON CONFLICT (page_id) DO UPDATE SET title = collab_documents.title`, pageIDs)
	return err
}

// LockDraft reads the shared draft of a page and holds it until tx ends, so no store changes it
// while a version is made of it. ok is false when the page has none.
func (s *Service) LockDraft(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) (SharedDraft, bool, error) {
	var d SharedDraft
	var base *int
	err := tx.QueryRow(ctx, "SELECT title, document, base_version, "+snapshotOfText+`, updated_at, authors FROM collab_documents
		WHERE page_id = $1 FOR UPDATE`, pageID).Scan(&d.Title, &d.Document, &base, &d.Snapshot, &d.StoredAt, &d.Authors)
	if errors.Is(err, pgx.ErrNoRows) {
		return SharedDraft{}, false, nil
	}
	if err != nil {
		return SharedDraft{}, false, err
	}
	if base != nil {
		d.Base = *base
	}
	return d, true, nil
}

// snapshotOfText selects the snapshot stored with the text. A node of the previous release stores a
// newer text and leaves the snapshot of the one before, which then says nothing of it.
const snapshotOfText = "CASE WHEN snapshot_at = updated_at THEN snapshot END"

// SharedDraft is the text people type together on a page, as the service last stored it.
type SharedDraft struct {
	Title string
	// Document is nil for a shared draft stored before spec 106 kept its text (D9).
	Document json.RawMessage
	// Base is the version the shared draft noted, 0 when it noted none (D4).
	Base int
	// Snapshot is which changes the text holds, nil when that is not known (spec 106, D15).
	Snapshot []byte
	// StoredAt and Authors are read by LockDraft only: when it was stored, and who typed since
	// the last version of it.
	StoredAt time.Time
	Authors  []uuid.UUID
}

// SharedDraft reads the shared draft of a page. ok is false when the page has none, or when the
// service is not installed, so every page keeps its private drafts (ARC-120).
func (s *Service) SharedDraft(ctx context.Context, pageID uuid.UUID) (SharedDraft, bool, error) {
	if !s.Installed() {
		return SharedDraft{}, false, nil
	}
	var d SharedDraft
	var base *int
	err := s.pool.QueryRow(ctx, "SELECT title, document, base_version, "+snapshotOfText+" FROM collab_documents WHERE page_id = $1", pageID).
		Scan(&d.Title, &d.Document, &base, &d.Snapshot)
	if errors.Is(err, pgx.ErrNoRows) {
		return SharedDraft{}, false, nil
	}
	if err != nil {
		return SharedDraft{}, false, err
	}
	if base != nil {
		d.Base = *base
	}
	return d, true, nil
}

// Authors lists who took part in the versions of a page, for someone who can see it.
func (s *Service) Authors(ctx context.Context, c identity.Caller, pageID uuid.UUID) (map[int][]string, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.ActionPageView, uuid.Nil); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT a.number, COALESCE(u.display_name, '') FROM page_version_authors a
		LEFT JOIN users u ON u.id = a.user_id WHERE a.page_id = $1 ORDER BY a.number, 2`, pageID)
	if err != nil {
		return nil, err
	}
	out := map[int][]string{}
	var number int
	var name string
	_, err = pgx.ForEachRow(rows, []any{&number, &name}, func() error {
		out[number] = append(out[number], name)
		return nil
	})
	return out, err
}

// accessEvents change who may edit, as do all events of the permissions module, so
// connections are checked again at once (SEC-542). A workflow set on a page or a space
// changes what readers may receive, so it is checked again too (DOC-332).
var accessEvents = map[string]bool{"group.member_removed": true, "group.deleted": true, "user.disabled": true, "user.expired": true,
	"user.anonymised": true, "page.trashed": true, "page.archived": true, "space.archived": true, "space.trashed": true,
	"page.workflow_set": true, "space.workflow_set": true}

func changesAccess(eventType string) bool {
	return accessEvents[eventType] || strings.HasPrefix(eventType, "permission.") || strings.HasPrefix(eventType, "restriction.")
}

// changesParts says whether an event changed the experimental parts. Turning suggest mode on
// ends every socket of a browser that does not know proposals, before a proposal can exist
// (spec 105, section 4.8).
func changesParts(m outbox.Message) bool {
	if m.Type != "settings.updated" {
		return false
	}
	var payload struct {
		Key string `json:"key"`
	}
	return json.Unmarshal(m.Payload, &payload) == nil && payload.Key == features.ExperimentalKey
}

// Handle is the consumer of the event stream. A failed call is returned, so the
// stream delivers again: an access that ended must not wait for the next minute.
func (s *Service) Handle(ctx context.Context, data []byte) error {
	var m outbox.Message
	if err := json.Unmarshal(data, &m); err != nil {
		// A message that cannot be read never will be: redelivery would only repeat it.
		return nil
	}
	if !s.Installed() || !(changesAccess(m.Type) || changesParts(m)) {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.options.URL+"/recheck", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.options.Token)
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("collab: recheck answered %d", resp.StatusCode)
	}
	return nil
}
