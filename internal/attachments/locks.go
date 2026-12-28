// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// Whoever adds or changes a file takes its locks in one order: the spaces, the file, the pages by id, and
// only then the names, the versions and the search rows it writes. The purge of a space or a page and the
// move of a page take them in this order too, so no two of them wait for each other.

// errMoved ends a change whose page or file went to another place while the change waited for its locks:
// it holds the space of the old place, not that of the new one.
var errMoved = apperr.Conflict("page_moved", "This page just moved to another space. Try again.")

// IsMoved reports whether a change was given up because its page or file kept moving.
func IsMoved(err error) bool { return errors.Is(err, errMoved) }

// movedFrom is errMoved with the space that the change held.
type movedFrom struct{ space uuid.UUID }

func (m movedFrom) Error() string {
	return "the change held the space " + m.space.String() + ": " + errMoved.Error()
}

func (m movedFrom) Unwrap() error { return errMoved }

// maxPlaces is how often a change starts again because its page or file moved, before it is refused.
const maxPlaces = 3

// inPlace runs a change in a transaction, and again when it ends with errMoved.
func (s *Service) inPlace(ctx context.Context, change func(tx pgx.Tx) error) error {
	var err error
	for range maxPlaces {
		if err = pgx.BeginFunc(ctx, s.pool, change); !errors.Is(err, errMoved) {
			return err
		}
	}
	return err
}

// HoldSpace keeps a space from being purged until tx ends, and answers NotFound for one that is gone.
type HoldSpace func(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID) error

// HoldSpacesWith connects the spaces module. Like SetContentChanges it is set once while the application is
// wired: spaces is made after attachments, so it cannot be passed in.
func (s *Service) HoldSpacesWith(hold HoldSpace) { s.holdKey = hold }

// holdSpace takes the lock that a new row takes on its space anyway, but before the pages.
func (s *Service) holdSpace(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID) error {
	return s.holdKey(ctx, tx, spaceID)
}

// byID compares ids as the database orders them.
func byID(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }

// holdSpacesOfMove is holdSpace for both spaces of a file that moves, and takes a turn at a new one that has
// a limit. It is done with one space before it takes the next, by id, as whoever links two spaces is.
func (s *Service) holdSpacesOfMove(ctx context.Context, tx pgx.Tx, from, to uuid.UUID) error {
	list := []uuid.UUID{from, to}
	slices.SortFunc(list, byID)
	for _, id := range list {
		if id == to && from != to {
			if err := lockRoom(ctx, tx, id); err != nil {
				return err
			}
		}
		if err := s.holdSpace(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// holdPageIn locks a page until tx ends, and refuses one that is not in the space it was seen in.
func (s *Service) holdPageIn(ctx context.Context, tx pgx.Tx, pageID, spaceID uuid.UUID) error {
	now, err := s.holdPage(ctx, tx, pageID)
	if err != nil {
		return err
	}
	if now != spaceID {
		return errMoved
	}
	return nil
}

// holdFile locks a file with its space and its page until tx ends, and reads it.
func (s *Service) holdFile(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Attachment, error) {
	seen, err := get(ctx, tx, id)
	if err != nil {
		return Attachment{}, err
	}
	return s.holdSeen(ctx, tx, seen)
}

// holdSpaceOfFileSQL gives the space of a file, held when it has a limit.
const holdSpaceOfFileSQL = `WITH held AS (SELECT id FROM spaces WHERE id = (SELECT space_id FROM attachments WHERE id = $1)
		AND storage_limit_mib > 0 FOR NO KEY UPDATE)
	SELECT a.space_id, (SELECT count(*) FROM held) FROM attachments a WHERE a.id = $1`

// holdToGrow locks a file with its space and its page until tx ends, as holdFile does, and takes a turn at a
// space with a limit, for a change that needs room there. It reads no more than the locks need: the caller
// reads the file once it is held.
func (s *Service) holdToGrow(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var space uuid.UUID
	var held int
	if err := tx.QueryRow(ctx, holdSpaceOfFileSQL, id).Scan(&space, &held); errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound()
	} else if err != nil {
		return err
	}
	if err := s.holdSpace(ctx, tx, space); err != nil {
		return err
	}
	page, err := lockFile(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := s.holdPageIn(ctx, tx, page, space); errors.Is(err, errMoved) {
		return movedFrom{space}
	} else if err != nil {
		return err
	}
	return nil
}

func (s *Service) holdSeen(ctx context.Context, tx pgx.Tx, seen Attachment) (Attachment, error) {
	if err := s.holdSpace(ctx, tx, seen.SpaceID); err != nil {
		return Attachment{}, err
	}
	a, err := getHeld(ctx, tx, seen.ID)
	if err != nil {
		return Attachment{}, err
	}
	return a, s.holdPageIn(ctx, tx, a.PageID, seen.SpaceID)
}

// holdToDelete locks a file with its space until tx ends, and reads it. It leaves the page alone: a delete does
// not write it, and a move of the page or the file waits for the file. So a file that kept the space its page
// had left can be deleted too.
func (s *Service) holdToDelete(ctx context.Context, tx pgx.Tx, seen Attachment) (Attachment, error) {
	if err := s.holdSpace(ctx, tx, seen.SpaceID); err != nil {
		return Attachment{}, err
	}
	a, err := getHeld(ctx, tx, seen.ID)
	if err != nil {
		return Attachment{}, err
	}
	if a.SpaceID != seen.SpaceID {
		return Attachment{}, errMoved
	}
	return a, nil
}

// holdMove locks what the move of a file to another page writes, and gives the file as it is then and the
// space of the target.
func (s *Service) holdMove(ctx context.Context, tx pgx.Tx, seen Attachment, target uuid.UUID) (Attachment, uuid.UUID, error) {
	spaceID, err := s.pageSpace(ctx, tx, target)
	if err != nil {
		return Attachment{}, uuid.Nil, err
	}
	if err := s.holdSpacesOfMove(ctx, tx, seen.SpaceID, spaceID); err != nil {
		return Attachment{}, uuid.Nil, err
	}
	a, err := getHeld(ctx, tx, seen.ID)
	if err != nil {
		return Attachment{}, uuid.Nil, err
	}
	return a, spaceID, s.holdPagesIn(ctx, tx, pageIn{a.PageID, seen.SpaceID}, pageIn{target, spaceID})
}

// pageIn is a page with the space it was seen in.
type pageIn struct{ page, space uuid.UUID }

// holdPagesIn is holdPageIn for several pages, in the order of their ids.
func (s *Service) holdPagesIn(ctx context.Context, tx pgx.Tx, list ...pageIn) error {
	slices.SortFunc(list, func(a, b pageIn) int { return byID(a.page, b.page) })
	for _, p := range list {
		if err := s.holdPageIn(ctx, tx, p.page, p.space); err != nil {
			return err
		}
	}
	return nil
}

// lockFiles locks files with their spaces until tx ends, in the order in which a purge of their page takes
// them.
func (s *Service) lockFiles(ctx context.Context, tx pgx.Tx, list []uuid.UUID) error {
	rows, err := tx.Query(ctx, "SELECT DISTINCT space_id FROM attachments WHERE id = ANY($1) ORDER BY space_id", list)
	if err != nil {
		return err
	}
	spaces, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range spaces {
		// The files of a space that is gone went with it, and are skipped later like any that is not there.
		if err := s.holdSpace(ctx, tx, id); err != nil && !apperr.IsNotFound(err) {
			return err
		}
	}
	_, err = tx.Exec(ctx, "SELECT 1 FROM attachments WHERE id = ANY($1) ORDER BY id FOR NO KEY UPDATE", list)
	return err
}
