// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Saves of a whiteboard to its working copy, by the holder of the lock and through the API
// (spec 128, 7.4 and 12).

const (
	// pictureTries is how often a save starts again because a picture turned out not to be stored.
	pictureTries = 3
	// changeTries is how often elements are added again because the board changed meanwhile.
	changeTries = 5
)

// WaitingPicture is a picture that keeps a save from readers. Picture is the SHA-256 of its bytes,
// State what the virus scanner said so far, and Shapes the shapes that show it.
type WaitingPicture struct {
	Picture string   `json:"picture"`
	State   string   `json:"state,omitempty"`
	Shapes  []string `json:"shapes"`
}

// WhiteboardSave is the answer to a save. Readers get it at once unless pictures are named.
type WhiteboardSave struct {
	SavedAt  time.Time        `json:"saved_at"`
	Pictures []WaitingPicture `json:"pictures"`
}

// HolderSave is a save of the person who holds the lock. Number rises with every save of a session
// and starts above zero.
type HolderSave struct {
	Token   string
	Number  int64
	Drawing string
}

// SaveWhiteboard stores a save of the person who holds the lock.
func (s *Service) SaveWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID, in HolderSave) (WhiteboardSave, error) {
	// Asked before the gate too: who cannot save costs no reading of a large drawing.
	if err := s.mayReplaceBoard(ctx, c, id); err != nil {
		// Asked again under the lock, where the session of someone who lost the right ends (D76).
		return WhiteboardSave{}, s.asHolder(ctx, c, id, in.Token, func(pgx.Tx, Page, time.Time) error { return err })
	}
	if in.Number < 1 {
		return WhiteboardSave{}, apperr.Invalid("A save needs its number: 1 for the first of a session, and a higher one for each after it.")
	}
	if err := holdsBoard(ctx, s.pool, c, id, in.Token); err != nil {
		return WhiteboardSave{}, err
	}
	board, err := document.ReadBoard(in.Drawing)
	if err != nil {
		return WhiteboardSave{}, err
	}
	var out WhiteboardSave
	err = s.withPictures(ctx, id, board, func(stored attachments.NewBoardPictures) error {
		return s.asHolder(ctx, c, id, in.Token, func(tx pgx.Tx, p Page, _ time.Time) error {
			var err error
			if out, err = s.storeSave(ctx, tx, c, p, boardSave{board: board, stored: stored}); err != nil {
				return err
			}
			return numberSave(ctx, tx, id, in.Number, out.SavedAt)
		})
	})
	if err != nil {
		return WhiteboardSave{}, err
	}
	return out, nil
}

// numberSave notes a save with the lock of its session, and refuses one that a newer save of the
// session overtook on its way; the transaction then takes the stored save back (D97).
func numberSave(ctx context.Context, tx pgx.Tx, id uuid.UUID, number int64, at time.Time) error {
	noted, err := tx.Exec(ctx, "UPDATE whiteboard_locks SET last_save_number = $2, last_save_at = $3 WHERE page_id = $1 AND last_save_number < $2", id, number, at)
	if err != nil || noted.RowsAffected() > 0 {
		return err
	}
	var last int64
	if err := tx.QueryRow(ctx, "SELECT last_save_number FROM whiteboard_locks WHERE page_id = $1", id).Scan(&last); err != nil {
		return err
	}
	return &apperr.Error{Kind: apperr.KindConflict, Code: "save_outdated", Message: "A newer save of this whiteboard is already stored.",
		Details: map[string]any{"last_number": last}}
}

// holdsBoard refuses a token that holds nothing, without a lock on anything. The save asks again.
func holdsBoard(ctx context.Context, q db.Querier, c identity.Caller, id uuid.UUID, token string) error {
	var holds bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM whiteboard_locks
		WHERE page_id = $1 AND user_id = $2 AND token_hash = $3 AND expires_at > clock_timestamp())`,
		id, c.UserID, hashOfBoardToken(token)).Scan(&holds); err != nil {
		return err
	}
	if !holds {
		return lostBoard(ctx, q, id)
	}
	return nil
}

func (s *Service) mayReplaceBoard(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	p, err := load(ctx, s.pool, id)
	if err != nil {
		return err
	}
	return s.mayEditBoard(ctx, s.pool, c, p)
}

// ReplaceWhiteboard stores a whole drawing without a session, while nobody edits (D44).
func (s *Service) ReplaceWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID, drawing string) (WhiteboardSave, error) {
	if err := s.boardIsFree(ctx, c, id); err != nil {
		return WhiteboardSave{}, err
	}
	board, err := document.ReadBoard(drawing)
	if err != nil {
		return WhiteboardSave{}, err
	}
	return s.writeFreeBoard(ctx, c, id, board, nil)
}

// AddedElements is the answer to elements that were added: their ids, in order.
type AddedElements struct {
	IDs []string `json:"ids"`
	WhiteboardSave
}

// AddToWhiteboard puts elements of the simple form on the first page of a board nobody edits. The
// new drawing is made and read by the gate without holding the board, so it starts again when the
// board changed meanwhile (D89).
func (s *Service) AddToWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID, elements []document.BoardElement) (AddedElements, error) {
	for range changeTries {
		if err := s.boardIsFree(ctx, c, id); err != nil {
			return AddedElements{}, err
		}
		latest, err := latestBoard(ctx, s.pool, id)
		if err != nil {
			return AddedElements{}, err
		}
		drawing, made, err := document.AddBoardElements(latest.drawing, elements)
		if err != nil {
			return AddedElements{}, err
		}
		board, err := document.ReadBoard(drawing)
		if err != nil {
			return AddedElements{}, err
		}
		saved, err := s.writeFreeBoard(ctx, c, id, board, &latest.state)
		if errors.Is(err, errBoardChanged) {
			continue
		}
		if err != nil {
			return AddedElements{}, err
		}
		return AddedElements{IDs: made, WhiteboardSave: saved}, nil
	}
	return AddedElements{}, errBoardBusy()
}

func errBoardBusy() error {
	return apperr.Busy("This whiteboard is changing right now. Try again in a moment.")
}

// boardIsFree answers early what writeFreeBoard decides: may the caller write, and does nobody edit.
func (s *Service) boardIsFree(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	if err := s.mayReplaceBoard(ctx, c, id); err != nil {
		return err
	}
	return refuseWhileHeld(ctx, s.pool, id)
}

func refuseWhileHeld(ctx context.Context, q db.Querier, id uuid.UUID) error {
	held, isHeld, err := heldBy(ctx, q, id)
	if err != nil {
		return err
	}
	if isHeld {
		return errBoardInUse(held)
	}
	return nil
}

// errBoardChanged means a board is not the one a change was made for.
var errBoardChanged = errors.New("pages: the whiteboard changed meanwhile")

// writeFreeBoard stores a drawing while nobody holds the lock. The row of the page holds the board
// for the length of the transaction. With base it stores only over the state it was made from.
func (s *Service) writeFreeBoard(ctx context.Context, c identity.Caller, id uuid.UUID, board document.Board, base *boardState) (WhiteboardSave, error) {
	var out WhiteboardSave
	err := s.withPictures(ctx, id, board, func(stored attachments.NewBoardPictures) error {
		return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			p, err := s.openFreeBoard(ctx, tx, c, id, base)
			if err != nil {
				return err
			}
			out, err = s.storeSave(ctx, tx, c, p, boardSave{board: board, stored: stored, inSeries: true})
			return err
		})
	})
	if err != nil {
		return WhiteboardSave{}, err
	}
	return out, nil
}

// openFreeBoard locks a board that nobody edits, and gives what a write would replace its version.
// The state is compared before that, as making a version changes it but not the drawing.
func (s *Service) openFreeBoard(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID, base *boardState) (Page, error) {
	p, err := s.openBoard(ctx, tx, c, id)
	if err != nil {
		return p, err
	}
	if err := refuseWhileHeld(ctx, tx, id); err != nil {
		return p, err
	}
	if base != nil {
		now, err := latestBoard(ctx, tx, id)
		if err != nil {
			return p, err
		}
		if now.state != *base {
			return p, errBoardChanged
		}
	}
	return s.keepEarlierWork(ctx, tx, c, p)
}

// keepEarlierWork makes a version of what the write of the caller does not join: all that a session
// left, whoever it was of, the writes of another person, and a save that waited for a picture. Only
// the writes of one person through the API go together. A save that still waits can have no version
// yet, so nothing may replace it (D89).
func (s *Service) keepEarlierWork(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page) (Page, error) {
	var closes bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM whiteboard_locks WHERE page_id = $1)
			OR EXISTS (SELECT 1 FROM whiteboard_working WHERE page_id = $1 AND changed
				AND (NOT in_series OR latest_waits_for <> '[]' OR latest_saved_by <> $2))`,
		p.ID, c.UserID).Scan(&closes); err != nil || !closes {
		return p, err
	}
	p, err := s.endBoardSession(ctx, tx, c, p)
	if err != nil {
		return p, err
	}
	return p, refuseWaitingSave(ctx, tx, p.ID)
}

// refuseWaitingSave keeps the latest save of a board from being replaced by someone who has not
// seen it, while a picture keeps it out of every version.
func refuseWaitingSave(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	waits, err := settlePictures(ctx, tx, id)
	if err != nil {
		return err
	}
	if len(waits) == 0 {
		return nil
	}
	message := "The latest save of this whiteboard holds a picture that is being checked for viruses, or was rejected."
	// Waiting ends by itself; a rejected picture stays until someone who sees the board leaves it out.
	if slices.ContainsFunc(waits, func(w WaitingPicture) bool { return w.State == attachments.QuarantineRejected }) {
		message += " Someone has to take the lock and save the whiteboard without the rejected picture first."
	}
	return errPicturesHeld(message)
}

func errPicturesHeld(message string) error { return apperr.Conflict("pictures_held", message) }

// withPictures stores the bytes of the new pictures of a drawing, runs save, and queues them for
// removal when it fails. It starts again when a picture was not stored after all (D93).
func (s *Service) withPictures(ctx context.Context, id uuid.UUID, board document.Board, save func(attachments.NewBoardPictures) error) error {
	for range pictureTries {
		stored, err := s.attachments.StoreBoardPictures(ctx, id, board.Pictures)
		if err != nil {
			return err
		}
		err = save(stored)
		if err == nil {
			return nil
		}
		if dropped := s.attachments.DropBoardPictures(ctx, stored); dropped != nil {
			return errors.Join(err, dropped)
		}
		if !errors.Is(err, attachments.ErrPicturesNotStored) {
			return err
		}
	}
	return errBoardBusy()
}

// boardSave is a drawing that passed the gate, with its new pictures in storage.
type boardSave struct {
	board  document.Board
	stored attachments.NewBoardPictures
	// inSeries is a write without a session, which the next one of the same person may join.
	inSeries bool
}

// storeSaveSQL makes a save the latest one. A save that waits for a picture first keeps the clean
// save before it for readers; one that waits for nothing is the clean save itself (D79).
const storeSaveSQL = `INSERT INTO whiteboard_working AS w (page_id, latest_drawing, latest_saved_by, latest_saved_at, latest_waits_for,
		base_version, changed, session_started_at, contributors, save_number, in_series)
	VALUES ($1, $2, $3, clock_timestamp(), $4, $5, true, clock_timestamp(), ARRAY[$3::uuid], 1, $6)
	ON CONFLICT (page_id) DO UPDATE SET
		clean_drawing = CASE WHEN EXCLUDED.latest_waits_for = '[]' THEN NULL
			WHEN w.latest_waits_for <> '[]' THEN w.clean_drawing WHEN w.changed THEN w.latest_drawing END,
		clean_saved_by = CASE WHEN EXCLUDED.latest_waits_for = '[]' THEN NULL
			WHEN w.latest_waits_for <> '[]' THEN w.clean_saved_by ELSE w.latest_saved_by END,
		clean_saved_at = CASE WHEN EXCLUDED.latest_waits_for = '[]' THEN NULL
			WHEN w.latest_waits_for <> '[]' THEN w.clean_saved_at ELSE w.latest_saved_at END,
		latest_drawing = EXCLUDED.latest_drawing, latest_saved_by = EXCLUDED.latest_saved_by,
		latest_saved_at = EXCLUDED.latest_saved_at, latest_waits_for = EXCLUDED.latest_waits_for,
		base_version = CASE WHEN w.changed THEN w.base_version ELSE EXCLUDED.base_version END,
		session_started_at = CASE WHEN w.changed THEN w.session_started_at ELSE EXCLUDED.session_started_at END,
		contributors = CASE WHEN NOT w.changed THEN EXCLUDED.contributors
			WHEN $3 = ANY (w.contributors) THEN w.contributors ELSE w.contributors || $3::uuid END,
		changed = true, in_series = EXCLUDED.in_series, save_number = w.save_number + 1, retry_at = NULL
	RETURNING latest_saved_at`

// storeSave writes a save to the working copy of a board whose page the transaction holds.
func (s *Service) storeSave(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, save boardSave) (WhiteboardSave, error) {
	held, err := s.attachments.AddBoardPictures(ctx, tx, c, attachments.BoardOf{PageID: p.ID, SpaceID: p.SpaceID}, save.stored, save.board.Pictures)
	if err != nil {
		return WhiteboardSave{}, err
	}
	waits := []WaitingPicture{}
	for _, picture := range save.board.Pictures {
		if _, isHeld := held[picture.Hash]; isHeld {
			waits = append(waits, WaitingPicture{Picture: picture.Hash, Shapes: slices.Concat([]string{}, picture.Shapes)})
		}
	}
	raw, err := json.Marshal(waits)
	if err != nil {
		return WhiteboardSave{}, err
	}
	out := WhiteboardSave{Pictures: waits}
	if err := tx.QueryRow(ctx, storeSaveSQL, p.ID, save.board.Drawing, c.UserID, raw, p.CurrentVersion, save.inSeries).Scan(&out.SavedAt); err != nil {
		return WhiteboardSave{}, err
	}
	for i := range out.Pictures {
		out.Pictures[i].State = held[out.Pictures[i].Picture]
	}
	return out, nil
}

// startDrawnBoard publishes a new board whose drawing holds pictures. While the scanner holds one of
// them the board starts empty, and the drawing is its first save (D95).
func (s *Service) startDrawnBoard(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, save boardSave) (Page, error) {
	held, err := s.attachments.AddBoardPictures(ctx, tx, c, attachments.BoardOf{PageID: p.ID, SpaceID: p.SpaceID}, save.stored, save.board.Pictures)
	if err != nil {
		return p, err
	}
	doc := document.StoredBoard(save.board.Drawing)
	if len(held) > 0 {
		doc = document.EmptyBoard()
	}
	p, err = s.appendVersion(ctx, tx, c, p, newVersion{Title: p.Title, Doc: doc, Author: c.UserID})
	if err != nil || len(held) == 0 {
		return p, err
	}
	// The pictures are files of the board by now, so nothing is stored a second time.
	_, err = s.storeSave(ctx, tx, c, p, boardSave{board: save.board})
	return p, err
}

// boardState tells one state of a board from every other.
type boardState struct {
	version    int
	saveNumber int64
}

// latestOfBoard is the board as it was last saved, whatever readers see.
type latestOfBoard struct {
	drawing string
	state   boardState
	// savedAt is the time of the latest save, which stays when a version is made of it.
	savedAt *time.Time
}

func latestBoard(ctx context.Context, q db.Querier, id uuid.UUID) (latestOfBoard, error) {
	var out latestOfBoard
	var saved *string
	var raw []byte
	err := q.QueryRow(ctx, `SELECT p.current_version, COALESCE(w.save_number, 0), w.latest_saved_at, CASE WHEN w.changed THEN w.latest_drawing END,
			CASE WHEN w.changed THEN NULL ELSE v.document END
		FROM pages p JOIN page_versions v ON v.page_id = p.id AND v.number = p.current_version
		LEFT JOIN whiteboard_working w ON w.page_id = p.id WHERE p.id = $1`, id).
		Scan(&out.state.version, &out.state.saveNumber, &out.savedAt, &saved, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, apperr.NotFound()
	}
	if err != nil {
		return out, err
	}
	if saved != nil {
		out.drawing = *saved
		return out, nil
	}
	drawing, ok, err := storedDrawing(raw)
	if err == nil && !ok {
		err = apperr.NotFound()
	}
	out.drawing = drawing
	return out, err
}

// settlePictures reads what the scanner said of the pictures the latest save waits for. When all of
// them passed, that save becomes the one readers see. It answers those that still keep it back.
func settlePictures(ctx context.Context, tx pgx.Tx, id uuid.UUID) ([]WaitingPicture, error) {
	waits := []WaitingPicture{}
	var raw []byte
	err := tx.QueryRow(ctx, "SELECT latest_waits_for FROM whiteboard_working WHERE page_id = $1", id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return waits, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &waits); err != nil || len(waits) == 0 {
		return waits, err
	}
	hashes := make([]string, 0, len(waits))
	for _, w := range waits {
		hashes = append(hashes, w.Picture)
	}
	states, err := attachments.BoardPictureStates(ctx, tx, id, hashes)
	if err != nil {
		return nil, err
	}
	held := stillWaiting(waits, states)
	if len(held) > 0 {
		return held, nil
	}
	_, err = tx.Exec(ctx, `UPDATE whiteboard_working SET latest_waits_for = '[]', clean_drawing = NULL, clean_saved_by = NULL,
		clean_saved_at = NULL WHERE page_id = $1`, id)
	return held, err
}

// stillWaiting answers the pictures that did not pass, each with what the scanner said of it.
func stillWaiting(waits []WaitingPicture, states map[string]string) []WaitingPicture {
	held := []WaitingPicture{}
	for _, w := range waits {
		state, known := states[w.Picture]
		if known && state == "" {
			continue
		}
		// A picture without its file was never read by the scanner, so it waits.
		if w.State = state; !known {
			w.State = attachments.QuarantinePending
		}
		held = append(held, w)
	}
	return held
}
