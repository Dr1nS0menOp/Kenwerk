// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// StoredVersion is one version of a file as it is stored, for a module that hands the file to an
// office engine and takes the changed one back (spec 126).
type StoredVersion struct {
	Attachment
	// StoredAt is when this version was stored. Renaming or moving the file leaves it alone, so two
	// equal times mean the same bytes.
	StoredAt time.Time
	// PreviousStoredAt is when the version before this one was stored; nil for the first.
	PreviousStoredAt *time.Time
	key              string
}

// newestVersion asks versionAt for the current version, whatever its number.
const newestVersion = 0

const versionAtSQL = `SELECT a.id, a.page_id, a.space_id, a.filename, v.number, v.size, v.content_type, a.created_by, a.updated_at,
		encode(v.sha256, 'hex'), COALESCE(q.state, ''), v.object_key, v.created_at,
		(SELECT p.created_at FROM attachment_versions p WHERE p.attachment_id = v.attachment_id AND p.number = v.number - 1)
	FROM attachments a
	JOIN attachment_versions v ON v.attachment_id = a.id AND v.number = CASE WHEN $2 = 0 THEN a.current_version ELSE $2 END
	LEFT JOIN file_quarantine q ON q.object_key = v.object_key
	WHERE a.id = $1 AND a.status = 'active'`

func versionAt(ctx context.Context, q db.Querier, id uuid.UUID, number int) (StoredVersion, error) {
	var v StoredVersion
	err := q.QueryRow(ctx, versionAtSQL, id, number).Scan(&v.ID, &v.PageID, &v.SpaceID, &v.Filename, &v.Version, &v.Size, &v.ContentType,
		&v.CreatedBy, &v.UpdatedAt, &v.SHA256, &v.Quarantine, &v.key, &v.StoredAt, &v.PreviousStoredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, apperr.NotFound()
	}
	v.Inline, v.Office = IsInline(v.ContentType), IsOffice(v.Filename)
	return v, err
}

// Newest finds the current version of a file without a check, for callers that check themselves.
func (s *Service) Newest(ctx context.Context, q db.Querier, id uuid.UUID) (StoredVersion, error) {
	return versionAt(ctx, q, id, newestVersion)
}

// VersionFor finds a version of a file for someone who may view its page; number 0 is the file as it
// is now. A reader of a controlled page has the approved version of a file and no other, so they get
// that one by its number, and the file as it is now is not found for them (DOC-510).
func (s *Service) VersionFor(ctx context.Context, c identity.Caller, id uuid.UUID, number int) (StoredVersion, error) {
	a, pinnedVersion, err := s.viewablePinned(ctx, c, id)
	if err != nil {
		return StoredVersion{}, err
	}
	if pinnedVersion && number != a.Version {
		return StoredVersion{}, apperr.NotFound()
	}
	v, err := versionAt(ctx, s.pool, id, number)
	v.Filename = a.Filename
	return v, err
}

// RequireOutOfQuarantine refuses a version that waits for the virus scanner or was rejected by it,
// with the words a download of it gets (spec 111, D5).
func RequireOutOfQuarantine(v StoredVersion) error {
	switch v.Quarantine {
	case "":
		return nil
	case QuarantineRejected:
		return errRejected()
	}
	return errBeingScanned()
}

// OpenStored reads the bytes of a version, for callers that have already checked. A version in
// quarantine is refused whatever v says, because the store asks again.
func (s *Service) OpenStored(ctx context.Context, v StoredVersion) (io.ReadSeekCloser, error) {
	f, err := s.store.Open(ctx, v.key)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, apperr.NotFound()
	}
	return f, err
}

// Place is where a write to a file goes.
type Place string

const (
	// PlaceNew is a version of its own, announced as an upload.
	PlaceNew Place = "new"
	// PlaceSameWork is a version of its own that goes on with work announced before. The module that
	// writes it records it.
	PlaceSameWork Place = "same_work"
	// PlaceOfNewest is the place of the newest version, which keeps its number.
	PlaceOfNewest Place = "newest"
)

// VersionHooks are what a module does inside the transaction that adds a version.
type VersionHooks struct {
	// Check looks at a received file before the transaction starts; nil takes any.
	Check FileCheck
	// Place says where the write goes, seen from the current version; nil is always PlaceNew. It is
	// asked after Allow.
	Place func(ctx context.Context, tx pgx.Tx, current StoredVersion) (Place, error)
	// Allow gets the version that is current while the file is locked, so nothing can come between
	// its answer and the new version. An error ends the write and nothing of it stays.
	Allow func(ctx context.Context, tx pgx.Tx, current StoredVersion) error
	// Added gets the new version, to record it with the change.
	Added func(ctx context.Context, tx pgx.Tx, added StoredVersion) error
}

// AddVersionWhen is AddVersion for a module with checks of its own. The body is stored first, which
// can take long, and the checks run after it.
func (s *Service) AddVersionWhen(ctx context.Context, c identity.Caller, id uuid.UUID, body io.Reader, hooks VersionHooks) (StoredVersion, error) {
	current, err := get(ctx, s.pool, id)
	if err != nil {
		return StoredVersion{}, err
	}
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, current.PageID, permissions.AttachmentAdd, uuid.Nil); err != nil {
		return StoredVersion{}, err
	}
	in, err := s.receive(ctx, current.SpaceID, []string{current.Filename}, body)
	if err != nil {
		return StoredVersion{}, err
	}
	var added StoredVersion
	if err = s.checkIncoming(ctx, in, hooks.Check); err == nil {
		err = s.writeWhereItIs(ctx, id, func(tx pgx.Tx) error {
			added, err = s.addWhenAllowed(ctx, tx, c, id, in, hooks)
			return err
		})
	}
	if err != nil {
		return StoredVersion{}, errors.Join(err, storage.QueueRolledBack(ctx, s.pool, []string{in.key}))
	}
	return added, nil
}

// lockFile makes writers of one file take turns, and gives the page the file is on then. It is a statement of
// its own, so the read after it sees what a write that held the file before has made of it.
func lockFile(ctx context.Context, tx pgx.Tx, id uuid.UUID) (uuid.UUID, error) {
	var page uuid.UUID
	err := tx.QueryRow(ctx, "SELECT page_id FROM attachments WHERE id = $1 FOR NO KEY UPDATE", id).Scan(&page)
	if errors.Is(err, pgx.ErrNoRows) {
		return page, apperr.NotFound()
	}
	return page, err
}

// getHeld locks a file until tx ends and reads it.
func getHeld(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Attachment, error) {
	if _, err := lockFile(ctx, tx, id); err != nil {
		return Attachment{}, err
	}
	return get(ctx, tx, id)
}

func (s *Service) addWhenAllowed(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID, in incoming, hooks VersionHooks) (StoredVersion, error) {
	before, err := s.holdForWrite(ctx, tx, id, hooks)
	if err != nil {
		return StoredVersion{}, err
	}
	place := PlaceNew
	if hooks.Place != nil {
		if place, err = hooks.Place(ctx, tx, before); err != nil {
			return StoredVersion{}, err
		}
	}
	if place == PlaceOfNewest {
		err = s.replaceNewest(ctx, tx, c, before, in)
	} else {
		err = s.addReceived(ctx, tx, c, before.Attachment, in, place)
	}
	if err != nil {
		return StoredVersion{}, err
	}
	added, err := versionAt(ctx, tx, id, newestVersion)
	if err != nil {
		return StoredVersion{}, err
	}
	return added, hooks.Added(ctx, tx, added)
}

// addReceived makes a file in storage the next version of one that exists, and announces it unless it
// goes on with work that was. The caller took that one with holdToGrow, and a is the file as it is since.
func (s *Service) addReceived(ctx context.Context, tx pgx.Tx, c identity.Caller, a Attachment, in incoming, place Place) error {
	if err := s.perms.RequirePage(ctx, tx, c.UserID, a.PageID, permissions.AttachmentAdd, uuid.Nil); err != nil {
		return err
	}
	if err := checkRoom(ctx, tx, a.SpaceID, in.size); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `UPDATE attachments SET current_version = current_version + 1, updated_at = now()
		WHERE id = $1 RETURNING current_version`, a.ID).Scan(&a.Version); err != nil {
		return err
	}
	add := s.addVersion
	if place == PlaceSameWork {
		add = s.addVersionUnannounced
	}
	if err := add(ctx, tx, c, a, in); err != nil {
		return err
	}
	return s.fileChanged(ctx, tx, c, a.PageID, a.ID)
}
