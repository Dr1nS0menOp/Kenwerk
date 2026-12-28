// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/collab"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

const (
	// maxLivePerRun bounds one run of the publish task, which runs every 30 seconds.
	maxLivePerRun = 200
	// liveRetry is how long a document waits after its publish failed, so it does not hold up
	// the others.
	liveRetry = 5 * time.Minute
	// liveDigestWait is how long after the first change its digest goes out, so a document
	// sends at most one an hour.
	liveDigestWait = time.Hour
	// maxDigestPeople bounds the people a digest names.
	maxDigestPeople = 20
)

// liveState is the row of a live document that is due.
type liveState struct {
	writer   *uuid.UUID
	storedAt *time.Time
	title    *string
	agreed   int
}

// PublishLive makes a version of every live document whose shared draft is due. It is a periodic
// task. One document is one transaction that holds the lock of its page, so two nodes never make
// the same version, and a node that stops halfway leaves the document due (D76).
func (s *Service) PublishLive(ctx context.Context) error {
	if !s.liveCanRun() {
		return nil
	}
	rows, err := s.pool.Query(ctx, "SELECT page_id FROM live_documents WHERE due_at <= now() ORDER BY due_at LIMIT $1", maxLivePerRun)
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	var failed error
	for _, id := range due {
		if err := s.publishLiveDocument(ctx, id); err != nil {
			failed = errors.Join(failed, err)
			failed = errors.Join(failed, postponeLive(ctx, s.pool, id))
		}
	}
	return failed
}

// postponeLive leaves a document due and tries it again after liveRetry.
func postponeLive(ctx context.Context, q db.Querier, id uuid.UUID) error {
	_, err := q.Exec(ctx, "UPDATE live_documents SET due_at = now() + make_interval(secs => $2) WHERE page_id = $1 AND due_at IS NOT NULL",
		id, liveRetry.Seconds())
	return err
}

func (s *Service) publishLiveDocument(ctx context.Context, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := lockPage(ctx, tx, id)
		if apperr.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		// The shared draft before the live row: the order in which a store takes them.
		draft, found, err := s.sharedDrafts.LockDraft(ctx, tx, id)
		if err != nil {
			return err
		}
		state, due, err := claimLive(ctx, tx, id)
		if err != nil || !due {
			return err // not due: another node did it, or a change moved it
		}
		if !found || !stillPublishes(p) {
			return settleLive(ctx, tx, p, "")
		}
		reason, err := s.liveVersion(ctx, tx, p, draft, state)
		if err != nil {
			return err
		}
		if reason != "" {
			return pauseLive(ctx, tx, p, reason, state.writer)
		}
		return nil
	})
}

// claimLive takes the waiting change of a live document, when it is still due.
func claimLive(ctx context.Context, tx pgx.Tx, id uuid.UUID) (liveState, bool, error) {
	var state liveState
	err := tx.QueryRow(ctx, `SELECT writer_id, stored_at, published_title, agreed_version FROM live_documents
		WHERE page_id = $1 AND due_at <= now() FOR UPDATE`, id).Scan(&state.writer, &state.storedAt, &state.title, &state.agreed)
	if errors.Is(err, pgx.ErrNoRows) {
		return state, false, nil
	}
	return state, err == nil, err
}

// stillPublishes says whether a page is still a live document that readers have. An archived one
// is: nobody may edit it, so its waiting text pauses like that of any lost right (D77).
func stillPublishes(p Page) bool {
	return p.Live && p.Kind == KindPage && p.Status == StatusPublished
}

// settleLive records that nothing waits.
func settleLive(ctx context.Context, tx pgx.Tx, p Page, title string) error {
	_, err := tx.Exec(ctx, `UPDATE live_documents SET due_at = NULL, pending_since = NULL, paused = '',
		published_title = COALESCE(NULLIF($2, ''), published_title) WHERE page_id = $1`, p.ID, title)
	return err
}

// pauseLive leaves the text waiting in the shared draft: the next change asks again. The audit log
// says it once for each reason.
func pauseLive(ctx context.Context, tx pgx.Tx, p Page, reason string, writer *uuid.UUID) error {
	var before string
	err := tx.QueryRow(ctx, `UPDATE live_documents l SET due_at = NULL, paused = $2
		FROM (SELECT paused FROM live_documents WHERE page_id = $1) old WHERE l.page_id = $1 RETURNING old.paused`, p.ID, reason).Scan(&before)
	if err != nil || before == reason {
		return err
	}
	details := map[string]any{"reason": reason}
	if writer != nil {
		details["writer"] = *writer
	}
	return recordAudit(ctx, tx, identity.SystemCaller("live"), "page.live_paused", "page", p.ID, p.SpaceID, details)
}

// checkLiveWriter answers why the shared draft cannot go out under its last writer, or nothing.
// The rights are those of this moment: a person who lost the right, was disabled or was
// anonymised is refused (D77).
func (s *Service) checkLiveWriter(ctx context.Context, tx pgx.Tx, p Page, draft collab.SharedDraft, state liveState) (string, error) {
	if draft.Document == nil || state.storedAt == nil || !state.storedAt.Equal(draft.StoredAt) {
		return PauseStale, nil
	}
	if state.writer == nil {
		return PauseWriter, nil
	}
	err := s.perms.RequirePage(ctx, tx, *state.writer, p.ID, permissions.PageEdit, uuid.Nil)
	if _, refused := apperr.As(err); refused {
		return PauseWriter, nil
	}
	return "", err
}

// checkLivePage answers why nothing may publish this page by itself now, or nothing: it came
// under document control (D79), or it got a version the shared draft never had (D78).
func checkLivePage(ctx context.Context, tx pgx.Tx, p Page, since int) (string, error) {
	blocked, err := liveBlocked(ctx, tx, p.SpaceID, &p.ID)
	if err != nil || blocked {
		return PauseControlled, err
	}
	changed, err := changedOutsideDraft(ctx, tx, p.ID, since)
	if err != nil || changed {
		return PauseChanged, err
	}
	return "", nil
}

// liveVersion makes the next version of a live document from its shared draft, with the rights
// its last writer has at this moment, or answers why it does not. The reason is never an error:
// whatever cannot be published now waits for the next change.
func (s *Service) liveVersion(ctx context.Context, tx pgx.Tx, p Page, draft collab.SharedDraft, state liveState) (string, error) {
	if reason, err := s.checkLiveWriter(ctx, tx, p, draft, state); err != nil || reason != "" {
		return reason, err
	}
	agreed, err := agreedVersion(ctx, tx, p.ID, max(notedBase(p, draft.Base), state.agreed), draft.Snapshot)
	if err != nil {
		return "", err
	}
	if reason, err := checkLivePage(ctx, tx, p, agreed); err != nil || reason != "" {
		return reason, err
	}
	writer := identity.Caller{UserID: *state.writer}
	title, doc, err := publishable(liveTitle(p, draft, state), draft.Document)
	if _, refused := apperr.As(err); refused {
		return PauseRefused, nil
	}
	if err != nil {
		return "", err
	}
	same, head, err := sameAsCurrent(ctx, tx, p, title, doc)
	if err != nil {
		return "", err
	}
	if same {
		return "", settleLive(ctx, tx, p, draft.Title)
	}
	document.CarryTaskIDs(head, &doc)
	return s.writeLiveVersion(ctx, tx, writer, p, draft, title, doc)
}

// liveTitle is the title of the next version. A rename leaves the title of the shared draft as it
// was, so the newer name stays.
func liveTitle(p Page, draft collab.SharedDraft, state liveState) string {
	if draft.Title == "" || (state.title != nil && draft.Title == *state.title) {
		return p.Title
	}
	return draft.Title
}

// writeLiveVersion writes the automatic version in a transaction of its own inside tx, so a
// refusal halfway leaves nothing behind.
func (s *Service) writeLiveVersion(ctx context.Context, tx pgx.Tx, writer identity.Caller, p Page, draft collab.SharedDraft, title string, doc document.Node) (string, error) {
	raw, err := document.Marshal(doc)
	if err != nil {
		return "", err
	}
	var mentioned told
	err = pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		if err := s.requireApprovedUnlessControlled(ctx, sp, p, title, raw); err != nil {
			return err
		}
		out, err := s.appendVersion(ctx, sp, writer, p, newVersion{Title: title, Doc: doc, Author: writer.UserID,
			Automatic: true, Silent: true, Told: &mentioned})
		if err != nil {
			return err
		}
		if err := s.madeFromDraft(ctx, sp, writer, out, draft); err != nil {
			return err
		}
		return endRoundsOnPublish(ctx, sp, p.ID, out.CurrentVersion, title, raw)
	})
	if refusal, refused := apperr.As(err); refused {
		// The end of an upgrade is no change of the document, so it stays due (spec 121, D198).
		if refusal.Code == features.CodeOlderReleaseRunning {
			return "", postponeLive(ctx, tx, p.ID)
		}
		return PauseRefused, nil
	}
	if err != nil {
		return "", err
	}
	editors := slices.Concat(draft.Authors, []uuid.UUID{writer.UserID})
	_, err = tx.Exec(ctx, `UPDATE live_documents SET due_at = NULL, pending_since = NULL, paused = '', published_title = $2,
			digest_due = COALESCE(digest_due, now() + make_interval(secs => $3)),
			digest_editors = ARRAY(SELECT DISTINCT x FROM unnest(digest_editors || $4::uuid[]) x LIMIT $7),
			digest_mentions = ARRAY(SELECT DISTINCT x FROM unnest(digest_mentions || $5::uuid[]) x LIMIT $7),
			digest_assigned = ARRAY(SELECT DISTINCT x FROM unnest(digest_assigned || $6::uuid[]) x LIMIT $7)
		WHERE page_id = $1`, p.ID, draft.Title, liveDigestWait.Seconds(), editors,
		slices.Concat(mentioned.mentions, []uuid.UUID{}), slices.Concat(mentioned.assigned, []uuid.UUID{}), maxDigestPeople)
	return "", err
}

// changedOutsideDraft says whether a version after agreed holds text the shared draft never had: one
// that a person or a script made, other than a rename.
func changedOutsideDraft(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, agreed int) (bool, error) {
	var changed bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM page_versions
		WHERE page_id = $1 AND number > $2 AND NOT automatic AND NOT title_only)`, pageID, agreed).Scan(&changed)
	return changed, err
}
