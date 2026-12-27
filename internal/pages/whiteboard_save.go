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

// SaveWhiteboard stores a save of the person who holds the lock.
func (s *Service) SaveWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID, token, drawing string) (WhiteboardSave, error) {
	// Asked before the gate too: who cannot save costs no reading of a large drawing.
	if err := s.mayReplaceBoard(ctx, c, id); err != nil {
		// Asked again under the lock, where the session of someone who lost the right ends (D76).
		return WhiteboardSave{}, s.asHolder(ctx, c, id, token, func(pgx.Tx, Page, time.Time) error { return err })
	}
	if err := holdsBoard(ctx, s.pool, c, id, token); err != nil {
		return WhiteboardSave{}, err
	}
	board, err := document.ReadBoard(drawing)
	if err != nil {
		return WhiteboardSave{}, err
	}
	var out WhiteboardSave
	err = s.withPictures(ctx, id, board, func(stored attachments.NewBoardPictures) error {
		return s.asHolder(ctx, c, id, token, func(tx pgx.Tx, p Page, _ time.Time) error {
			var err error
			if out, err = s.storeSave(ctx, tx, c, p, boardSave{board: board, stored: stored}); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "UPDATE whiteboard_locks SET last_save_at = $2 WHERE page_id = $1", id, out.SavedAt)
			return err
		})
	})
	if err != nil {
		return WhiteboardSave{}, err
	}
	return out, nil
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
			p, err := s.openFreeBoard(ctx, tx, c, id)
			if err != nil {
				return err
			}
			if base != nil {
				now, err := latestBoard(ctx, tx, id)
				if err != nil {
					return err
				}
				if now.state != *base {
					return errBoardChanged
				}
			}
			out, err = s.storeSave(ctx, tx, c, p, boardSave{board: board, stored: stored})
			return err
		})
	})
	if err != nil {
		return WhiteboardSave{}, err
	}
	return out, nil
}

// openFreeBoard locks a board that nobody edits, and closes a session whose lease ran out.
func (s *Service) openFreeBoard(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID) (Page, error) {
	p, err := s.openBoard(ctx, tx, c, id)
	if err != nil {
		return p, err
	}
	if err := refuseWhileHeld(ctx, tx, id); err != nil {
		return p, err
	}
	return s.endLapsedSession(ctx, tx, c, p)
}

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
}

// storeSaveSQL makes a save the latest one. A save that waits for a picture first keeps the clean
// save before it for readers; one that waits for nothing is the clean save itself (D79).
const storeSaveSQL = `INSERT INTO whiteboard_working AS w (page_id, latest_drawing, latest_saved_by, latest_saved_at, latest_waits_for,
		base_version, changed, session_started_at, contributors, save_number)
	VALUES ($1, $2, $3, clock_timestamp(), $4, $5, true, clock_timestamp(), ARRAY[$3::uuid], 1)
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
		changed = true, save_number = w.save_number + 1, retry_at = NULL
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
	if err := tx.QueryRow(ctx, storeSaveSQL, p.ID, save.board.Drawing, c.UserID, raw, p.CurrentVersion).Scan(&out.SavedAt); err != nil {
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
}

func latestBoard(ctx context.Context, q db.Querier, id uuid.UUID) (latestOfBoard, error) {
	var out latestOfBoard
	var saved *string
	var raw []byte
	err := q.QueryRow(ctx, `SELECT p.current_version, COALESCE(w.save_number, 0), CASE WHEN w.changed THEN w.latest_drawing END,
			CASE WHEN w.changed THEN NULL ELSE v.document END
		FROM pages p JOIN page_versions v ON v.page_id = p.id AND v.number = p.current_version
		LEFT JOIN whiteboard_working w ON w.page_id = p.id WHERE p.id = $1`, id).
		Scan(&out.state.version, &out.state.saveNumber, &saved, &raw)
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
