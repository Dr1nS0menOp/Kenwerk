// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/collab"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
)

const (
	maxDuePerRun      = 100
	defaultDraftDays  = 365
	maxDraftDays      = 3650
	draftWarningDays  = 14
	recentEditMinutes = 10
)

// Scheduled says when a page will be published by itself.
type Scheduled struct {
	At     time.Time `json:"at"`
	Silent bool      `json:"silent"`
}

func scheduleOf(ctx context.Context, q db.Querier, pageID uuid.UUID) (*Scheduled, error) {
	var v Scheduled
	err := q.QueryRow(ctx, "SELECT publish_at, silent FROM scheduled_publications WHERE page_id = $1", pageID).Scan(&v.At, &v.Silent)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// Schedule publishes the person's draft at a later moment. Editing goes on: the
// draft of that moment is what goes out (PAG-026). A text that would be refused at the due
// moment for the proposals of others is refused at once, while the person can still act; the
// due moment checks again.
func (s *Service) Schedule(ctx context.Context, c identity.Caller, id uuid.UUID, at time.Time, silent bool) error {
	if !at.After(time.Now()) {
		return apperr.Invalid("A page is scheduled for a moment in the future.")
	}
	text, err := s.textAsScheduled(ctx, c, id)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.lockPageFor(ctx, tx, c, id, permissions.PageEdit)
		if err != nil {
			return err
		}
		if p.Live && p.Kind == KindPage {
			return apperr.Conflict("live_document", "A live document publishes itself.")
		}
		if err := s.refuseStaleSchedule(ctx, tx, c, p, text); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO scheduled_publications (page_id, user_id, publish_at, silent, via) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (page_id) DO UPDATE SET user_id = EXCLUDED.user_id, publish_at = EXCLUDED.publish_at, silent = EXCLUDED.silent,
				via = EXCLUDED.via`,
			id, c.UserID, at, silent, c.Meta.Via); err != nil {
			return err
		}
		return record(ctx, tx, c, "page.scheduled", p, map[string]any{"at": at})
	})
}

// textAsScheduled is what would go out if the schedule were due now. It is read before the
// transaction of Schedule, which then holds one connection only, and only for someone who may
// edit the page. A text that cannot be read as it is now is left to the due moment.
func (s *Service) textAsScheduled(ctx context.Context, c identity.Caller, id uuid.UUID) (scheduledText, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
		return scheduledText{}, err
	}
	text, err := s.textToPublish(ctx, duePublication{page: id, user: c.UserID})
	if _, refused := apperr.As(err); refused {
		return scheduledText{}, nil
	}
	return text, err
}

// refuseStaleSchedule refuses a schedule whose text leaves out proposals of others, or holds
// some that were decided since, as publishing it now would.
func (s *Service) refuseStaleSchedule(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, text scheduledText) error {
	if text.proposals == nil {
		return nil
	}
	w, err := startPublishing(c, p.ID, PublishInput{Title: text.title, Document: text.doc, BaseVersion: text.base,
		Proposals: text.proposals})
	if err != nil {
		return err
	}
	share, err := s.openSharing(ctx, tx, w)
	if err != nil {
		return err
	}
	head, err := headVersion(ctx, tx, p)
	if err != nil {
		return err
	}
	err = share.refuseStale(ctx, tx, head != w.BaseVersion)
	if refusal, ok := apperr.As(err); ok && refusal.Code == codeProposalsConflict {
		refusal.Message = "This cannot be scheduled: your text leaves out proposals of others, or holds some that were " +
			"decided since. Choose Publish without a date to see them."
	}
	return err
}

// Unschedule cancels a scheduled publication.
func (s *Service) Unschedule(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.lockPageFor(ctx, tx, c, id, permissions.PageEdit)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM scheduled_publications WHERE page_id = $1", id)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return record(ctx, tx, c, "page.unscheduled", p, nil)
	})
}

type duePublication struct {
	page   uuid.UUID
	user   uuid.UUID
	silent bool
	// via is the app or token the schedule was made with; nil when it was made in the browser.
	via *audit.Via
}

// caller is the person who asked for the schedule, with the app or token they asked with.
func (due duePublication) caller() identity.Caller {
	return identity.Caller{UserID: due.user, Meta: identity.RequestMeta{Via: due.via}}
}

// SharedDrafts is the side of editing together that a scheduled publish and a live document need
// (spec 106, D8; spec 127): the shared draft of the moment, and naming the people who typed it
// in the version. The forms that take a transaction hold the draft until it ends.
type SharedDrafts interface {
	// Installed says whether people edit together, so no page has a shared text of its own (spec 105).
	Installed() bool
	SharedDraft(ctx context.Context, pageID uuid.UUID) (collab.SharedDraft, bool, error)
	LockDraft(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) (collab.SharedDraft, bool, error)
	Published(ctx context.Context, c identity.Caller, pageID uuid.UUID, version int) error
	// TextNow is the stored text people work on, which a decision by the server changes.
	TextNow(ctx context.Context, pageID uuid.UUID) (proposals.SharedText, error)
	// LeftBehind and TakeOver are the text the service left when it was taken away.
	LeftBehind(ctx context.Context, q db.Querier, pageID uuid.UUID) (proposals.SharedText, bool, error)
	TakeOver(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) error
	// NameAccepted names the people whose accepted proposals a version holds.
	NameAccepted(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID, version int) error
	PublishedIn(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID, version int) error
}

// SetSharedDrafts connects editing together. It is set once while the application is put
// together; without it every page publishes its private drafts.
func (s *Service) SetSharedDrafts(sd SharedDrafts) { s.sharedDrafts = sd }

// Why a scheduled publish did not go out, as page.schedule_failed tells it (spec 106, D10).
const (
	scheduleChangedSince = "version_conflict"
	scheduleRefused      = "refused"
	schedulePublished    = "published"
)

// scheduledText is what a due schedule publishes, and the version that text agrees with.
type scheduledText struct {
	title  string
	doc    json.RawMessage
	base   int
	shared bool
	// snapshot is which changes a shared draft holds.
	snapshot []byte
	// draft is the private draft the text was read from, so a newer one does not go with the publish.
	draft DraftClaim
	// proposals is what a private draft knows of the shared proposals; nil when it knows nothing.
	proposals *ShareInput
}

// textToPublish is the text of the due moment (PAG-026): the shared draft when people edit the
// page together (spec 105, 2.8), else the person's draft, else the head. Each comes with the
// version it agrees with, so a version made since is never replaced (spec 106, D7).
func (s *Service) textToPublish(ctx context.Context, due duePublication) (scheduledText, error) {
	p, err := load(ctx, s.pool, due.page)
	if err != nil {
		return scheduledText{}, err
	}
	if s.sharedDrafts != nil {
		shared, ok, err := s.sharedDrafts.SharedDraft(ctx, due.page)
		if err != nil {
			return scheduledText{}, err
		}
		if ok {
			return sharedText(p, shared)
		}
	}
	var title string
	var doc json.RawMessage
	var base int
	var generation *int
	var decisions []byte
	var revision *uuid.UUID
	err = s.pool.QueryRow(ctx, "SELECT title, document, base_version, proposal_generation, proposal_decisions, revision FROM drafts WHERE page_id = $1 AND user_id = $2",
		due.page, due.user).Scan(&title, &doc, &base, &generation, &decisions, &revision)
	if err == nil {
		if title == "" {
			title = p.Title
		}
		share, err := s.scheduledShare(ctx, generation, decisions)
		return scheduledText{title: title, doc: doc, base: base, draft: claimOf(revision), proposals: share}, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return scheduledText{}, err
	}
	head, err := headVersion(ctx, s.pool, p)
	if err != nil || head == 0 {
		return scheduledText{title: p.Title, doc: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`), draft: claimOf(nil)}, err
	}
	err = s.pool.QueryRow(ctx, "SELECT title, document FROM page_versions WHERE page_id = $1 AND number = $2", due.page, head).Scan(&title, &doc)
	return scheduledText{title: title, doc: doc, base: head, draft: claimOf(nil)}, err
}

// sharedText is the shared draft as a scheduled publish takes it. A shared draft whose text the
// API never kept is not published: falling back to another text would publish the wrong words
// (spec 106, D9).
func sharedText(p Page, shared collab.SharedDraft) (scheduledText, error) {
	if shared.Document == nil {
		return scheduledText{}, apperr.Conflict("shared_draft_unknown", "The shared draft of this page has not been stored since the update.")
	}
	title := shared.Title
	if title == "" {
		title = p.Title
	}
	return scheduledText{title: title, doc: shared.Document, base: shared.Base, shared: true, snapshot: shared.Snapshot,
		// Of a page nobody published yet, the private draft is what the shared one was filled from.
		draft: DraftClaim{Leave: p.CurrentVersion > 0}}, nil
}

func (s *Service) publishDue(ctx context.Context, due duePublication) error {
	text, err := s.textToPublish(ctx, due)
	var made Page
	if err == nil {
		// Under the rights of this moment, as the person who asked for it, and never over a
		// version made since (spec 106, D7).
		made, err = s.Publish(ctx, due.caller(), due.page, PublishInput{Title: text.title, Document: text.doc,
			BaseVersion: text.base, Silent: due.silent, Proposals: text.proposals, SharedDraft: text.shared, Snapshot: text.snapshot, Draft: text.draft})
	}
	if err == nil {
		if text.shared {
			return s.sharedDrafts.Published(ctx, due.caller(), due.page, made.CurrentVersion)
		}
		return nil
	}
	refusal, ok := apperr.As(err)
	if !ok {
		return err
	}
	if refusal.Code == codeDraftChanged {
		return nil // a save came in between: the schedule stays due, and the next run takes that text
	}
	failure := scheduleRefused
	if refusal.Code == "version_conflict" || refusal.Code == codeProposalsConflict {
		failure = scheduleChangedSince
	}
	// Refused: it stops here, the draft stays, and the person is told why.
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM scheduled_publications WHERE page_id = $1", due.page); err != nil {
			return err
		}
		_, err := outbox.Enqueue(ctx, tx, "page.schedule_failed", map[string]any{"page_id": due.page, "user_id": due.user, "failure": failure})
		return err
	})
}

// endSchedule ends the schedule of a page that was just published, as spec 011 says. Someone
// else's publish tells the person who scheduled it, who would otherwise find nothing at the due
// time (spec 106, D11).
func endSchedule(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID) error {
	var scheduledBy uuid.UUID
	err := tx.QueryRow(ctx, "DELETE FROM scheduled_publications WHERE page_id = $1 RETURNING user_id", pageID).Scan(&scheduledBy)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && scheduledBy == c.UserID) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, "page.schedule_failed", map[string]any{"page_id": pageID, "user_id": scheduledBy,
		"actor_id": c.UserID, "failure": schedulePublished})
	return err
}

// PublishDue publishes what was scheduled for now. Each page stands on its own, so
// one failure does not stop the rest.
func (s *Service) PublishDue(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT page_id, user_id, silent, via FROM scheduled_publications
		WHERE publish_at <= now() ORDER BY publish_at LIMIT $1`, maxDuePerRun)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (duePublication, error) {
		var d duePublication
		err := r.Scan(&d.page, &d.user, &d.silent, &d.via)
		return d, err
	})
	if err != nil {
		return err
	}
	var failed error
	for _, due := range list {
		if err := s.publishDue(ctx, due); err != nil {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

// ExpireDrafts warns about old drafts and removes them after the warning. A
// draft is private, so this is an event for the person and not an audit entry. A draft goes
// only when it was warned about and the weeks of the warning have passed, however the
// retention changed since: saving it again clears the warning.
func (s *Service) ExpireDrafts(ctx context.Context) error {
	days := defaultDraftDays
	if err := s.settings.Read(ctx, draftRetentionKey, &days); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM drafts WHERE updated_at < now() - make_interval(days => $1)
			AND warned_at IS NOT NULL AND warned_at < now() - make_interval(days => $2)`, days, draftWarningDays); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE drafts SET warned_at = now()
			WHERE warned_at IS NULL AND updated_at < now() - make_interval(days => $1)
			RETURNING page_id, user_id`, days-draftWarningDays)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (map[string]any, error) {
			var page, user uuid.UUID
			err := r.Scan(&page, &user)
			return map[string]any{"page_id": page, "user_id": user}, err
		})
		if err != nil {
			return err
		}
		for _, warned := range list {
			if _, err := outbox.Enqueue(ctx, tx, "page.draft_expiring", warned); err != nil {
				return err
			}
		}
		return nil
	})
}

const draftRetentionKey = "draft_retention_days"

// OtherEditor is someone who saved a draft of a page a moment ago.
type OtherEditor struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

// OtherEditors warns about people working on the same page (PAG-034).
func (s *Service) OtherEditors(ctx context.Context, c identity.Caller, id uuid.UUID) ([]OtherEditor, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT COALESCE(u.display_name, ''), d.updated_at FROM drafts d
		LEFT JOIN users u ON u.id = d.user_id
		WHERE d.page_id = $1 AND d.user_id <> $2 AND d.updated_at > now() - make_interval(mins => $3)
		ORDER BY d.updated_at DESC`, id, c.UserID, recentEditMinutes)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[OtherEditor])
	if out == nil {
		out = []OtherEditor{}
	}
	return out, err
}

// SameTitle finds a page with this title in a space, for the warning in the editor
// (PAG-008). It only answers with a page the person can see.
func (s *Service) SameTitle(ctx context.Context, c identity.Caller, spaceID, except uuid.UUID, title string) (*PageRef, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+refColumns+` FROM pages p `+refJoins("$5")+`
		WHERE p.space_id = $2 AND lower(p.title) = lower($3) AND p.id <> $4 AND p.status = 'published'
		ORDER BY p.id LIMIT 1`, c.UserID, spaceID, title, except, permissions.CredentialSpaces(ctx))
	list, err := collectRefs(rows, err)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}
