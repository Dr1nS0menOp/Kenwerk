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
	"github.com/kenwerk/kenwerk/internal/collab"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// A live document is a page that needs no publishing (spec 127, wave CR3). It is a page with the
// flag live, not a kind of its own, so every rule about who sees, edits, finds or exports a page
// holds for it (D75). People write in the shared draft; the worker makes a version of it.

// KindLive is how a request names a live document. It is stored as a page with the flag live.
const KindLive = "live"

const (
	// liveQuiet is how long after the last change a version is made, and liveLongest the most
	// that passes while writing goes on.
	liveQuiet   = 2 * time.Minute
	liveLongest = 15 * time.Minute
)

// Why no version is made of text that waits (D77, D78). The empty reason is that nothing holds it.
const (
	PauseWriter     = "writer"      // who wrote last may not edit the page now
	PauseControlled = "controlled"  // document control, a space of a publishing pair, or an approval rule
	PauseChanged    = "changed"     // the page changed outside the shared draft
	PauseRefused    = "refused"     // the text does not pass the gate of a version
	PauseStale      = "stale_draft" // the shared draft was stored by a release that does not say who wrote
	PauseService    = "service"     // the editing service is not installed
)

// LiveInfo is what a live document shows beyond a page.
type LiveInfo struct {
	// AutomaticAt is when the version readers see was last made by itself; nil before the first.
	AutomaticAt *time.Time `json:"automatic_at"`
	// Paused says why no version is made of the newest text. Only people who may edit see it.
	Paused string `json:"paused,omitempty"`
}

// liveCanRun says whether versions can be made by themselves on this installation.
func (s *Service) liveCanRun() bool { return s.sharedDrafts != nil && s.sharedDrafts.Installed() }

func errLiveNeedsService() error {
	return apperr.Conflict("live_needs_service", "A live document needs editing together, which is not installed.")
}

func errLiveControlled() error {
	return apperr.Conflict("live_controlled", "A page under document control, or in a space that publishes to another, cannot be a live document.")
}

// liveBlocked says whether a page, or a space when page is nil, is where nothing may publish by
// itself: the space follows a workflow or is half of a publishing pair, or the page follows one.
func liveBlocked(ctx context.Context, q db.Querier, spaceID uuid.UUID, page *uuid.UUID) (bool, error) {
	var blocked bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM space_workflows WHERE space_id = $1)
		OR EXISTS (SELECT 1 FROM spaces WHERE id = $1 AND pair_role IS NOT NULL)
		OR EXISTS (SELECT 1 FROM page_control WHERE page_id = $2)`, spaceID, page).Scan(&blocked)
	return blocked, err
}

// LiveOffered reports whether a live document can be made in a space: editing together is
// installed and no document control governs the space. Without the service it asks nothing.
func (s *Service) LiveOffered(ctx context.Context, spaceID uuid.UUID) (bool, error) {
	if !s.liveCanRun() {
		return false, nil
	}
	blocked, err := liveBlocked(ctx, s.pool, spaceID, nil)
	return !blocked, err
}

// checkLiveAllowed refuses a live document where it cannot be, before anything is written.
func (s *Service) checkLiveAllowed(ctx context.Context, q db.Querier, spaceID uuid.UUID, page *uuid.UUID) error {
	if !s.liveCanRun() {
		return errLiveNeedsService()
	}
	blocked, err := liveBlocked(ctx, q, spaceID, page)
	if err != nil {
		return err
	}
	if blocked {
		return errLiveControlled()
	}
	return nil
}

// startLive marks a page that was just added as a live document and publishes it empty, so the
// people who may edit can join it at once (D81). It runs after the page was settled, so a
// workflow of a branch above it refuses the whole creation.
func (s *Service) startLive(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page) (Page, error) {
	if err := s.checkLiveAllowed(ctx, tx, p.SpaceID, &p.ID); err != nil {
		return p, err
	}
	if _, err := tx.Exec(ctx, "UPDATE pages SET live = true WHERE id = $1", p.ID); err != nil {
		return p, err
	}
	p.Live = true
	out, err := s.appendVersion(ctx, tx, c, p, newVersion{Title: p.Title, Doc: document.Empty(), Author: c.UserID})
	if err != nil {
		return p, err
	}
	return out, agreeLive(ctx, tx, p.ID, liveAgreement{title: p.Title, version: out.CurrentVersion})
}

// liveAgreement is what a live document and its shared draft agree on.
type liveAgreement struct {
	title    string
	version  int
	storedAt *time.Time
}

// agreeLive records that the page and its shared draft agree now, and that nothing waits.
func agreeLive(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, a liveAgreement) error {
	_, err := tx.Exec(ctx, `INSERT INTO live_documents (page_id, published_title, agreed_version, stored_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (page_id) DO UPDATE SET published_title = EXCLUDED.published_title, agreed_version = EXCLUDED.agreed_version,
			stored_at = EXCLUDED.stored_at, writer_id = NULL, due_at = NULL, pending_since = NULL, paused = ''`,
		pageID, a.title, a.version, a.storedAt)
	return err
}

// NoteLiveStore is called in the transaction that stores the shared draft of a live document. It
// sets when the next version is due: two minutes after this change, and never later than fifteen
// minutes after the first change that waits. writer is uuid.Nil when the service named nobody.
func (s *Service) NoteLiveStore(ctx context.Context, tx pgx.Tx, pageID, writer uuid.UUID) error {
	var named *uuid.UUID
	if writer != uuid.Nil {
		named = &writer
	}
	_, err := tx.Exec(ctx, `INSERT INTO live_documents (page_id, writer_id, stored_at, pending_since, due_at)
		VALUES ($1, $2, now(), now(), now() + make_interval(secs => $3))
		ON CONFLICT (page_id) DO UPDATE SET writer_id = COALESCE(EXCLUDED.writer_id, live_documents.writer_id), stored_at = now(),
			pending_since = COALESCE(live_documents.pending_since, now()),
			due_at = LEAST(EXCLUDED.due_at, COALESCE(live_documents.pending_since, now()) + make_interval(secs => $4))`,
		pageID, named, liveQuiet.Seconds(), liveLongest.Seconds())
	return err
}

// publishable is what a version of a shared draft would hold: the title and text that pass the
// gate, without any suggestion that nobody accepted (spec 105, D52).
func publishable(title string, raw json.RawMessage) (string, document.Node, error) {
	doc, err := document.NormalizeWorking(raw)
	if err != nil {
		return "", doc, err
	}
	if doc, err = document.ForPublish(doc); err != nil {
		return "", doc, err
	}
	title, err = cleanTitle(title)
	return title, doc, err
}

// sameAsCurrent says whether a title and text are those of the version readers see. The ids
// of tasks are left out, which a shared draft may not carry.
func sameAsCurrent(ctx context.Context, tx pgx.Tx, p Page, title string, doc document.Node) (bool, document.Node, error) {
	head, err := currentDocument(ctx, tx, p)
	if err != nil {
		return false, head, err
	}
	if title != p.Title {
		return false, head, nil
	}
	a, err := document.TextKey(head)
	if err != nil {
		return false, head, err
	}
	b, err := document.TextKey(doc)
	return a == b, head, err
}

// MakeLive turns a published page into a live document. When its shared draft holds text readers
// do not have, that text is published once, and only when the caller says so (D81): without
// publishDraft the answer is publish_needed and nothing changes.
func (s *Service) MakeLive(ctx context.Context, c identity.Caller, id uuid.UUID, publishDraft bool) (Page, error) {
	var out Page
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequirePage(ctx, tx, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
			return err
		}
		p, err := lockPage(ctx, tx, id)
		if err != nil {
			return err
		}
		if p.Live && p.Kind == KindPage {
			out = p
			return nil
		}
		out, err = s.becomeLive(ctx, tx, c, p, publishDraft)
		return err
	})
	return out, err
}

// becomeLive turns a locked page that is not live yet into a live document.
func (s *Service) becomeLive(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, publishDraft bool) (Page, error) {
	if err := s.checkMayBecomeLive(ctx, tx, p); err != nil {
		return p, err
	}
	agreed := liveAgreement{title: p.Title, version: p.CurrentVersion}
	draft, found, err := s.sharedDrafts.LockDraft(ctx, tx, p.ID)
	if err != nil {
		return p, err
	}
	if found {
		if p, agreed, err = s.publishDraftOnce(ctx, tx, c, p, draft, publishDraft); err != nil {
			return p, err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE pages SET live = true, updated_at = now() WHERE id = $1", p.ID); err != nil {
		return p, err
	}
	p.Live = true
	if err := agreeLive(ctx, tx, p.ID, agreed); err != nil {
		return p, err
	}
	return p, record(ctx, tx, c, "page.kind_changed", p, map[string]any{"from": KindPage, "to": KindLive})
}

func (s *Service) checkMayBecomeLive(ctx context.Context, tx pgx.Tx, p Page) error {
	if p.Kind != KindPage {
		return apperr.Conflict("not_a_page", "Only a page can become a live document.")
	}
	if p.CurrentVersion == 0 {
		return apperr.Conflict("publish_first", "Publish the page first.")
	}
	if err := s.checkLiveAllowed(ctx, tx, p.SpaceID, &p.ID); err != nil {
		return err
	}
	scheduled, err := scheduleOf(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	if scheduled != nil {
		return apperr.Conflict("scheduled", "Cancel the scheduled publish first.")
	}
	return nil
}

// publishDraftOnce publishes the shared draft of a page that becomes live, when it differs from
// what readers see, and answers what the page and the draft then agree on.
func (s *Service) publishDraftOnce(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, draft collab.SharedDraft, confirmed bool) (Page, liveAgreement, error) {
	agreed := liveAgreement{title: p.Title, version: p.CurrentVersion, storedAt: &draft.StoredAt}
	if draft.Document == nil {
		return p, agreed, apperr.Conflict("shared_draft_unknown", "The shared draft of this page has not been stored since the update.")
	}
	if draft.Title == "" {
		draft.Title = p.Title
	}
	title, doc, err := publishable(draft.Title, draft.Document)
	if err != nil {
		return p, agreed, err
	}
	agreed.title = title
	same, head, err := sameAsCurrent(ctx, tx, p, title, doc)
	if err != nil || same {
		return p, agreed, err
	}
	if !confirmed {
		return p, agreed, apperr.Conflict("publish_needed", "The shared draft holds text that readers do not have. Publishing it is part of turning the page into a live document.")
	}
	document.CarryTaskIDs(head, &doc)
	if err := s.requireApprovedUnlessControlled(ctx, tx, p, title, doc); err != nil {
		return p, agreed, err
	}
	out, err := s.appendVersion(ctx, tx, c, p, newVersion{Title: title, Doc: doc, Author: c.UserID})
	if err != nil {
		return p, agreed, err
	}
	agreed.version = out.CurrentVersion
	if err := s.sharedDrafts.PublishedIn(ctx, tx, c, p.ID, out.CurrentVersion); err != nil {
		return p, agreed, err
	}
	return out, agreed, endRoundsOnPublish(ctx, tx, p.ID, out.CurrentVersion, title, doc)
}

// leaveLive changes the kind of a live document, which can only go back to being a page.
func (s *Service) leaveLive(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, kind string) (Page, error) {
	if kind != KindPage {
		return p, apperr.Conflict("live_document", "Turn the live document into a page first.")
	}
	return s.stopLive(ctx, tx, c, p)
}

// stopLive turns a live document back into a page. Its last version stays what readers see, the
// shared draft goes on as an ordinary one, and a digest that waits goes out now.
func (s *Service) stopLive(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page) (Page, error) {
	if _, err := tx.Exec(ctx, "UPDATE pages SET live = false, updated_at = now() WHERE id = $1", p.ID); err != nil {
		return p, err
	}
	if _, err := tx.Exec(ctx, `UPDATE live_documents SET due_at = NULL, pending_since = NULL, paused = '',
		digest_due = CASE WHEN digest_due IS NOT NULL THEN now() END WHERE page_id = $1`, p.ID); err != nil {
		return p, err
	}
	p.Live = false
	return p, record(ctx, tx, c, "page.kind_changed", p, map[string]any{"from": KindLive, "to": KindPage})
}

// liveInfo reads what the reading view of a live document shows. It is asked for live documents
// only, so an ordinary page costs nothing more.
func (s *Service) liveInfo(ctx context.Context, p Page, mayEdit bool) (*LiveInfo, error) {
	info := &LiveInfo{}
	var paused string
	err := s.pool.QueryRow(ctx, `SELECT
			(SELECT created_at FROM page_versions WHERE page_id = $1 AND number = $2 AND automatic),
			COALESCE((SELECT paused FROM live_documents WHERE page_id = $1), '')`, p.ID, p.CurrentVersion).
		Scan(&info.AutomaticAt, &paused)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if !s.liveCanRun() {
		paused = PauseService
	}
	if mayEdit {
		info.Paused = paused
	}
	return info, nil
}
