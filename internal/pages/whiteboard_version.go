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
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/collab"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Versions of a whiteboard: one for each editing session (spec 128, section 8).

const (
	// boardSessionMax is how long the saves of one session go into one version.
	boardSessionMax = 30 * time.Minute
	// boardSeriesQuiet is how long after the last write through the API its version is made.
	boardSeriesQuiet = 5 * time.Minute
	// maxBoardsPerSweep bounds one run of the sweep, which runs every 30 seconds.
	maxBoardsPerSweep = 200
	// boardRetry is how long a board waits after its sweep failed, so it holds up no other.
	boardRetry = 5 * time.Minute
)

// boardSession is the editing a version of a board was made of.
type boardSession struct{ started, ended time.Time }

// start and end are empty for a version that no session made.
func (b *boardSession) start() *time.Time {
	if b == nil {
		return nil
	}
	return &b.started
}

func (b *boardSession) end() *time.Time {
	if b == nil {
		return nil
	}
	return &b.ended
}

// endBoardSession ends whatever session a board has: what is saved and clean becomes a version, and
// the lock goes. The transaction holds the page, so running it twice makes one version (D83).
func (s *Service) endBoardSession(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page) (Page, error) {
	if _, err := tx.Exec(ctx, "DELETE FROM whiteboard_locks WHERE page_id = $1", p.ID); err != nil {
		return p, err
	}
	if _, err := settlePictures(ctx, tx, p.ID); err != nil {
		return p, err
	}
	return s.versionOfSaves(ctx, tx, c, p)
}

// endLapsedSession ends the session of a lock whose lease ran out, if there is one.
func (s *Service) endLapsedSession(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page) (Page, error) {
	var lapsed bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM whiteboard_locks WHERE page_id = $1 AND expires_at <= clock_timestamp())", p.ID).Scan(&lapsed)
	if err != nil || !lapsed {
		return p, err
	}
	return s.endBoardSession(ctx, tx, c, p)
}

// readersDrawingSQL is the drawing readers see of a working copy w, or NULL when that is the
// current version.
const readersDrawingSQL = `CASE WHEN NOT w.changed THEN NULL WHEN w.latest_waits_for = '[]' THEN w.latest_drawing ELSE w.clean_drawing END`

// cleanSave is what the saves of a session came to, as far as readers may see it.
type cleanSave struct {
	drawing string
	author  uuid.UUID
	people  []uuid.UUID
	session boardSession
}

// readCleanSave answers the clean save that no version holds yet, or nil when there is none.
func readCleanSave(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*cleanSave, error) {
	var drawing *string
	var author *uuid.UUID
	var ended *time.Time
	var out cleanSave
	err := tx.QueryRow(ctx, `SELECT `+readersDrawingSQL+`,
			CASE WHEN w.latest_waits_for = '[]' THEN w.latest_saved_by ELSE w.clean_saved_by END,
			CASE WHEN w.latest_waits_for = '[]' THEN w.latest_saved_at ELSE w.clean_saved_at END, w.session_started_at, w.contributors
		FROM whiteboard_working w WHERE w.page_id = $1 AND w.changed`, id).Scan(&drawing, &author, &ended, &out.session.started, &out.people)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil || drawing == nil {
		return nil, err
	}
	out.drawing, out.author, out.session.ended = *drawing, *author, *ended
	return &out, nil
}

// versionOfSaves makes a version of the clean save, when it differs from the current version. The
// save passed the gate when it was stored.
func (s *Service) versionOfSaves(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page) (Page, error) {
	takes, err := takesVersions(ctx, tx, p)
	if err != nil || !takes {
		return p, err
	}
	save, err := readCleanSave(ctx, tx, p.ID)
	if err != nil || save == nil {
		return p, err
	}
	same, err := isCurrentDrawing(ctx, tx, p, save.drawing)
	if err != nil {
		return p, err
	}
	if !same {
		if p, err = s.appendCleanSave(ctx, tx, c, p, *save); err != nil {
			return p, err
		}
	}
	return p, settleSaves(ctx, tx, p)
}

// appendCleanSave makes the version of a session. It is that of who drew it, also when someone
// else's takeover makes it.
func (s *Service) appendCleanSave(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, save cleanSave) (Page, error) {
	if c.UserID != save.author {
		c = identity.Caller{UserID: save.author}
	}
	p, err := s.appendVersion(ctx, tx, c, p, newVersion{Title: p.Title, Doc: document.StoredBoard(save.drawing), Author: save.author, Session: &save.session})
	if err != nil {
		return p, err
	}
	return p, collab.NameAuthors(ctx, tx, p.ID, p.CurrentVersion, slices.Concat(save.people, []uuid.UUID{save.author}))
}

// takesVersions says whether a board can get a version now. Making one publishes the page, so one
// in the trash, the archive or a space that is not active gets none: its saves wait until it is
// back (D87).
func takesVersions(ctx context.Context, tx pgx.Tx, p Page) (bool, error) {
	if p.Kind != KindWhiteboard || p.Status != StatusPublished || p.ArchivedAt != nil {
		return false, nil
	}
	var active bool
	err := tx.QueryRow(ctx, "SELECT "+inActiveSpaceSQL+" FROM pages p WHERE p.id = $1", p.ID).Scan(&active)
	return active, err
}

// inActiveSpaceSQL says whether the space of a page p is in use.
const inActiveSpaceSQL = `EXISTS (SELECT 1 FROM spaces sp WHERE sp.id = p.space_id AND sp.status = 'active')`

func isCurrentDrawing(ctx context.Context, tx pgx.Tx, p Page, drawing string) (bool, error) {
	doc, err := currentDocument(ctx, tx, p)
	if err != nil {
		return false, err
	}
	current, ok := document.BoardXML(doc)
	return ok && current == drawing, nil
}

// settleSaves notes that a version holds the clean save. A save that still waits for a picture
// stays, as the start of what comes next; otherwise the working copy lets go of its text and keeps
// only who saved last, and when (D80).
func settleSaves(ctx context.Context, tx pgx.Tx, p Page) error {
	_, err := tx.Exec(ctx, `UPDATE whiteboard_working SET clean_drawing = NULL, retry_at = NULL, base_version = $2,
			changed = latest_waits_for <> '[]',
			latest_drawing = CASE WHEN latest_waits_for = '[]' THEN '' ELSE latest_drawing END,
			session_started_at = CASE WHEN latest_waits_for = '[]' THEN NULL ELSE latest_saved_at END,
			contributors = CASE WHEN latest_waits_for = '[]' THEN '{}' ELSE ARRAY[latest_saved_by] END
		WHERE page_id = $1`, p.ID, p.CurrentVersion)
	return err
}

// dueBoardsSQL finds the boards the sweep has work for: a lease that ran out, a save whose pictures
// all passed, and saves that are due as a version. A board that waits for a picture and has nothing
// clean is not due, or boards with a rejected picture would fill every run.
const dueBoardsSQL = `SELECT p.id FROM pages p
		LEFT JOIN whiteboard_locks l ON l.page_id = p.id
		LEFT JOIN whiteboard_working w ON w.page_id = p.id
	WHERE p.id IN (SELECT page_id FROM whiteboard_locks WHERE expires_at <= now() UNION SELECT page_id FROM whiteboard_working WHERE changed)
		AND (w.retry_at IS NULL OR w.retry_at <= now())
		AND (l.expires_at <= now() OR (p.status = 'published' AND p.archived_at IS NULL AND ` + inActiveSpaceSQL + ` AND (
			(w.latest_waits_for <> '[]' AND NOT EXISTS (` + attachments.HeldPicturesSQL + `))
			OR ((w.latest_waits_for = '[]' OR w.clean_drawing IS NOT NULL) AND (w.session_started_at <= now() - make_interval(secs => $1)
				OR (l.page_id IS NULL AND w.latest_saved_at <= now() - make_interval(secs => $2)))))))
	ORDER BY LEAST(l.expires_at, w.session_started_at), p.id LIMIT $3`

// SweepWhiteboards ends the sessions whose lease ran out, lets saves whose pictures passed reach
// readers, and makes the versions that are due. It is a periodic task; each board is a transaction
// of its own that holds its page, so two nodes never make the same version (D86).
func (s *Service) SweepWhiteboards(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, dueBoardsSQL, boardSessionMax.Seconds(), boardSeriesQuiet.Seconds(), maxBoardsPerSweep)
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	var failed error
	for _, id := range due {
		if err := s.sweepBoard(ctx, id); err != nil {
			failed = errors.Join(failed, err)
			if _, err := s.pool.Exec(ctx, "UPDATE whiteboard_working SET retry_at = now() + make_interval(secs => $2) WHERE page_id = $1",
				id, boardRetry.Seconds()); err != nil {
				failed = errors.Join(failed, err)
			}
		}
	}
	return failed
}

// sweepBoard looks at one board again under the lock of its page: what the list said may have
// changed since.
func (s *Service) sweepBoard(ctx context.Context, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := lockPage(ctx, tx, id)
		if apperr.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		system := identity.SystemCaller("whiteboards")
		if p, err = s.endLapsedSession(ctx, tx, system, p); err != nil {
			return err
		}
		if _, err := settlePictures(ctx, tx, id); err != nil {
			return err
		}
		var due bool
		err = tx.QueryRow(ctx, `SELECT w.session_started_at <= clock_timestamp() - make_interval(secs => $2)
				OR (l.page_id IS NULL AND w.latest_saved_at <= clock_timestamp() - make_interval(secs => $3))
			FROM whiteboard_working w LEFT JOIN whiteboard_locks l ON l.page_id = w.page_id
			WHERE w.page_id = $1 AND w.changed`, id, boardSessionMax.Seconds(), boardSeriesQuiet.Seconds()).Scan(&due)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || !due {
			return err
		}
		_, err = s.versionOfSaves(ctx, tx, system, p)
		return err
	})
}

// restoreBoard makes an older version of a board the current one, while nobody holds the lock (D88).
// The caller asked for the right to edit, which is asked again under the lock. The version passes
// the gate again: an earlier release may have stored it.
func (s *Service) restoreBoard(ctx context.Context, c identity.Caller, id uuid.UUID, number int) (Page, error) {
	old, err := s.version(ctx, c, id, number)
	if err != nil {
		return Page{}, err
	}
	drawing, ok, err := storedDrawing(old.Document)
	if err != nil {
		return Page{}, err
	}
	if !ok {
		return Page{}, apperr.NotFound()
	}
	board, err := document.ReadBoard(drawing)
	if err != nil {
		return Page{}, err
	}
	var out Page
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		out, err = s.restoreBoardIn(ctx, tx, c, boardRestore{id: id, number: number, title: old.Title, board: board})
		return err
	})
	return out, err
}

type boardRestore struct {
	id     uuid.UUID
	number int
	title  string
	board  document.Board
}

func (s *Service) restoreBoardIn(ctx context.Context, tx pgx.Tx, c identity.Caller, in boardRestore) (Page, error) {
	p, err := lockPage(ctx, tx, in.id)
	if err != nil {
		return p, err
	}
	if err := s.perms.RequirePage(ctx, tx, c.UserID, in.id, permissions.PageEdit, uuid.Nil); err != nil {
		return p, err
	}
	if err := refuseWhileHeld(ctx, tx, in.id); err != nil {
		return p, err
	}
	if err := mayComeBack(ctx, tx, in); err != nil {
		return p, err
	}
	if p, err = s.endBoardSession(ctx, tx, c, p); err != nil {
		return p, err
	}
	p, err = s.appendVersion(ctx, tx, c, p, newVersion{Title: in.title, Doc: document.StoredBoard(in.board.Drawing), Author: c.UserID, RestoredFrom: &in.number})
	if err != nil {
		return p, err
	}
	// What was saved after the version is in the version before this one, or waited for a picture.
	if _, err := tx.Exec(ctx, `UPDATE whiteboard_working SET latest_waits_for = '[]', clean_saved_by = NULL, clean_saved_at = NULL,
		latest_saved_by = $2, latest_saved_at = clock_timestamp(), save_number = save_number + 1 WHERE page_id = $1`, p.ID, c.UserID); err != nil {
		return p, err
	}
	if err := settleSaves(ctx, tx, p); err != nil {
		return p, err
	}
	return p, record(ctx, tx, c, "page.version_restored", p, map[string]any{"restored_from": in.number})
}

// mayComeBack refuses a version that is gone, or that readers may not see. An administrator may
// have removed it since it was read, to be rid of what it holds.
func mayComeBack(ctx context.Context, tx pgx.Tx, in boardRestore) error {
	var there bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM page_versions WHERE page_id = $1 AND number = $2)", in.id, in.number).Scan(&there); err != nil {
		return err
	}
	if !there {
		return apperr.NotFound()
	}
	return refuseHeldPictures(ctx, tx, in)
}

// refuseHeldPictures keeps a version away from readers while the scanner holds one of its pictures
// on this board (D96).
func refuseHeldPictures(ctx context.Context, tx pgx.Tx, in boardRestore) error {
	hashes := make([]string, 0, len(in.board.Pictures))
	for _, picture := range in.board.Pictures {
		hashes = append(hashes, picture.Hash)
	}
	states, err := attachments.BoardPictureStates(ctx, tx, in.id, hashes)
	if err != nil {
		return err
	}
	for _, state := range states {
		if state != "" {
			return apperr.Conflict("pictures_held", "A picture of this version is being checked for viruses, or was rejected.")
		}
	}
	return nil
}

// readersDocument is the text of an item as readers see it: for a board its clean save, for
// anything else the current version.
func readersDocument(ctx context.Context, tx pgx.Tx, p Page) (document.Node, error) {
	if p.Kind == KindWhiteboard {
		var drawing *string
		err := tx.QueryRow(ctx, "SELECT "+readersDrawingSQL+" FROM whiteboard_working w WHERE w.page_id = $1", p.ID).Scan(&drawing)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return document.Node{}, err
		}
		if drawing != nil {
			return document.StoredBoard(*drawing), nil
		}
	}
	return currentDocument(ctx, tx, p)
}
