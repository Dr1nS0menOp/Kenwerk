// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The lock of a whiteboard: one person edits at a time (spec 128, 7.2 and 7.3).
//
// Every operation on a board opens one transaction and locks the row of its page first, then
// whiteboard_locks, then whiteboard_working, then the hidden files of the page, then what a version
// writes. It locks no other page, no space and no trash item (D72). Times of a lease are those of
// the statement, clock_timestamp(): a transaction that waited for the page began long before (D74).

const (
	// boardLease is how long a lock lasts after it was taken, renewed or used for a save.
	boardLease      = 90 * time.Second
	boardTokenBytes = 32
)

// WhiteboardHolder is who edits a board.
type WhiteboardHolder struct {
	Holder      Person     `json:"holder"`
	TakenAt     time.Time  `json:"taken_at"`
	LastSavedAt *time.Time `json:"last_saved_at"`
}

// WhiteboardSession is what the person who takes the lock gets, told once: the token that every
// save needs, and the board as it was last saved, also when that save still waits for a picture.
type WhiteboardSession struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	Version   int       `json:"version"`
	// SavedAt is what the answer to the latest save gave as its time, whoever saved, or empty when
	// no save is known. Someone who takes a lock again compares the two to learn whether the board
	// changed meanwhile (spec 128, D103).
	SavedAt  *time.Time       `json:"saved_at"`
	Diagram  string           `json:"diagram"`
	Pictures []WaitingPicture `json:"pictures"`
}

// WhiteboardLease is the answer to a renewal. Pictures are those the latest save waits for.
type WhiteboardLease struct {
	ExpiresAt time.Time        `json:"expires_at"`
	Pictures  []WaitingPicture `json:"pictures"`
}

// takeMode says what a person who takes the lock does with someone who holds it.
type takeMode int

const (
	takeWhenFree takeMode = iota
	takeOver
)

// TakeWhiteboard gives the lock of a board nobody edits.
func (s *Service) TakeWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID) (WhiteboardSession, error) {
	return s.takeBoard(ctx, c, id, takeWhenFree)
}

// TakeOverWhiteboard gives the lock also when someone holds it, whose session ends with a version
// (D41).
func (s *Service) TakeOverWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID) (WhiteboardSession, error) {
	return s.takeBoard(ctx, c, id, takeOver)
}

func (s *Service) takeBoard(ctx context.Context, c identity.Caller, id uuid.UUID, mode takeMode) (WhiteboardSession, error) {
	var out WhiteboardSession
	token, err := newBoardToken()
	if err != nil {
		return out, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := s.openBoard(ctx, tx, c, id)
		if err != nil {
			return err
		}
		held, isHeld, err := heldBy(ctx, tx, id)
		if err != nil {
			return err
		}
		if isHeld && mode == takeWhenFree {
			return errBoardInUse(held)
		}
		if p, err = s.endBoardSession(ctx, tx, c, p); err != nil {
			return err
		}
		if isHeld {
			if err := recordAudit(ctx, tx, c, "whiteboard.lock_taken_over", "page", id, p.SpaceID,
				map[string]any{"title": p.Title, "from": held.Holder.ID, "to": c.UserID}); err != nil {
				return err
			}
		}
		out, err = startBoardSession(ctx, tx, c, p, token)
		return err
	})
	if err != nil {
		return WhiteboardSession{}, err
	}
	return out, nil
}

// startBoardSession writes the lock and reads what its holder starts from.
func startBoardSession(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, token string) (WhiteboardSession, error) {
	out := WhiteboardSession{Token: token, Version: p.CurrentVersion}
	if err := tx.QueryRow(ctx, `INSERT INTO whiteboard_locks (page_id, user_id, token_hash, taken_at, expires_at)
		VALUES ($1, $2, $3, clock_timestamp(), clock_timestamp() + make_interval(secs => $4)) RETURNING expires_at`,
		p.ID, c.UserID, hashOfBoardToken(token), boardLease.Seconds()).Scan(&out.ExpiresAt); err != nil {
		return out, err
	}
	latest, err := latestBoard(ctx, tx, p.ID)
	if err != nil {
		return out, err
	}
	out.Diagram, out.SavedAt = latest.drawing, latest.savedAt
	out.Pictures, err = settlePictures(ctx, tx, p.ID)
	return out, err
}

// RenewWhiteboard keeps a lock for another lease.
func (s *Service) RenewWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID, token string) (WhiteboardLease, error) {
	var out WhiteboardLease
	err := s.asHolder(ctx, c, id, token, func(tx pgx.Tx, _ Page, expires time.Time) error {
		var err error
		out.ExpiresAt = expires
		out.Pictures, err = settlePictures(ctx, tx, id)
		return err
	})
	if err != nil {
		return WhiteboardLease{}, err
	}
	return out, nil
}

// ReleaseWhiteboard ends a session, and answers the version of the board after it. The token is
// all it needs: who lost the right to edit or to see the board may still let go.
func (s *Service) ReleaseWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID, token string) (int, error) {
	if err := s.features.RequireExperimental(ctx, s.pool, features.ExperimentalWhiteboards); err != nil {
		return 0, err
	}
	version := 0
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := lockPage(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, holds, err := extendLease(ctx, tx, c, id, token); err != nil {
			return err
		} else if !holds {
			return s.refuseRelease(ctx, tx, c, id)
		}
		p, err = s.endBoardSession(ctx, tx, c, p)
		version = p.CurrentVersion
		return err
	})
	return version, err
}

// refuseRelease tells who may see the board why their token lets go of nothing: the answer names
// who holds it.
func (s *Service) refuseRelease(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID) error {
	if err := s.perms.RequirePage(ctx, tx, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {
		return err
	}
	return lostBoard(ctx, tx, id)
}

// asHolder runs fn for the person who holds the lock with this token and may still edit the board.
// One who may not any more loses the lock here, and their session gets its version (D76): that is
// written, and the refusal answered.
func (s *Service) asHolder(ctx context.Context, c identity.Caller, id uuid.UUID, token string, fn func(tx pgx.Tx, p Page, expires time.Time) error) error {
	var refused error
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := lockPage(ctx, tx, id)
		if err != nil {
			return err
		}
		expires, holds, err := extendLease(ctx, tx, c, id, token)
		if err != nil {
			return err
		}
		refused = s.mayEditBoard(ctx, tx, c, p)
		if _, expected := apperr.As(refused); refused != nil && !expected {
			return refused
		}
		switch {
		case refused != nil && holds:
			_, err := s.endBoardSession(ctx, tx, c, p)
			return err
		case refused != nil:
			return refused
		case !holds:
			return lostBoard(ctx, tx, id)
		}
		return fn(tx, p, expires)
	})
	if err != nil {
		return err
	}
	return refused
}

// openBoard locks the page of a board and then asks whether the caller may change it: what the
// page was before the lock says nothing any more (D73).
func (s *Service) openBoard(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID) (Page, error) {
	p, err := lockPage(ctx, tx, id)
	if err != nil {
		return Page{}, err
	}
	return p, s.mayEditBoard(ctx, tx, c, p)
}

// mayEditBoard asks for the part, the right to edit and the kind.
func (s *Service) mayEditBoard(ctx context.Context, q db.Querier, c identity.Caller, p Page) error {
	if err := s.features.RequireExperimental(ctx, q, features.ExperimentalWhiteboards); err != nil {
		return err
	}
	if err := s.perms.RequirePage(ctx, q, c.UserID, p.ID, permissions.PageEdit, uuid.Nil); err != nil {
		return err
	}
	if p.Kind != KindWhiteboard {
		return apperr.NotFound()
	}
	return nil
}

// MayChangeWhiteboard refuses who has no business changing a board, before anything of the call is
// read. The holder of the lock gets through without the right to edit: letting go needs only the
// token, and the session of who lost the right ends in the call itself (D76). Every change asks
// again under the lock of the page.
func (s *Service) MayChangeWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	refused := s.mayReplaceBoard(ctx, c, id)
	if _, expected := apperr.As(refused); !expected {
		return refused
	}
	held, isHeld, err := heldBy(ctx, s.pool, id)
	if err != nil {
		return err
	}
	if isHeld && held.Holder.ID == c.UserID {
		return nil
	}
	return refused
}

// extendLease renews the lock when the token is that of its holder and the lease still runs.
func extendLease(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID, token string) (time.Time, bool, error) {
	var expires time.Time
	err := tx.QueryRow(ctx, `UPDATE whiteboard_locks SET expires_at = clock_timestamp() + make_interval(secs => $4)
		WHERE page_id = $1 AND user_id = $2 AND token_hash = $3 AND expires_at > clock_timestamp() RETURNING expires_at`,
		id, c.UserID, hashOfBoardToken(token), boardLease.Seconds()).Scan(&expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return expires, false, nil
	}
	return expires, err == nil, err
}

// heldBy says who holds a board now. A lease that ran out holds nothing.
func heldBy(ctx context.Context, q db.Querier, id uuid.UUID) (WhiteboardHolder, bool, error) {
	var h WhiteboardHolder
	err := q.QueryRow(ctx, `SELECT user_id, taken_at, last_save_at FROM whiteboard_locks
		WHERE page_id = $1 AND expires_at > clock_timestamp()`, id).Scan(&h.Holder.ID, &h.TakenAt, &h.LastSavedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, false, nil
	}
	if err != nil {
		return h, false, err
	}
	names, err := identity.DisplayNames(ctx, q, []uuid.UUID{h.Holder.ID})
	h.Holder.Name = names[h.Holder.ID]
	return h, err == nil, err
}

func errBoardInUse(h WhiteboardHolder) error {
	return boardConflict("whiteboard_in_use", "Someone else is editing this whiteboard.", h)
}

// lostBoard tells a person whose token does not hold the board any more why.
func lostBoard(ctx context.Context, q db.Querier, id uuid.UUID) error {
	h, held, err := heldBy(ctx, q, id)
	if err != nil {
		return err
	}
	if !held {
		return apperr.Conflict("lock_expired", "You are no longer editing this whiteboard. Start editing again.")
	}
	return boardConflict("taken_over", "Someone else is editing this whiteboard now.", h)
}

func boardConflict(code, message string, h WhiteboardHolder) error {
	return &apperr.Error{Kind: apperr.KindConflict, Code: code, Message: message,
		Details: map[string]any{"holder": h.Holder, "taken_at": h.TakenAt, "last_saved_at": h.LastSavedAt}}
}

func newBoardToken() (string, error) {
	raw := make([]byte, boardTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashOfBoardToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
