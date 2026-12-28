// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"context"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// refuseOfficeItem keeps the general routes for files away from an office item (spec 126, D48). Its
// file changes through the item, which holds the session, the lock and the words for search. Ask it
// after the right: its answer tells what the page is.
func refuseOfficeItem(ctx context.Context, q db.Querier, pageID uuid.UUID) error {
	var isItem bool
	err := q.QueryRow(ctx, "SELECT kind = 'office' FROM pages WHERE id = $1", pageID).Scan(&isItem)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound()
	}
	if err != nil {
		return err
	}
	if isItem {
		return apperr.Conflict("office_item", "This is the file of an office document. Change it in the document itself.")
	}
	return nil
}

// copiedVersionSQL is the version of a file that a copy of its page takes: the newest, and of an
// office item the newest that the virus scanner did not reject (spec 126, D56).
const copiedVersionSQL = `CASE WHEN EXISTS (SELECT 1 FROM pages p WHERE p.id = a.page_id AND p.kind = 'office')
	THEN COALESCE((SELECT max(n.number) FROM attachment_versions n LEFT JOIN file_quarantine q ON q.object_key = n.object_key
		WHERE n.attachment_id = a.id AND q.state IS DISTINCT FROM 'rejected'), a.current_version)
	ELSE a.current_version END`

// ReceivedFile is a stored file that no page holds yet. Whoever receives one either puts it on a page
// or discards it.
type ReceivedFile struct {
	name string
	in   incoming
}

// Name is the name the file has on a page.
func (f ReceivedFile) Name() string { return f.name }

// Receive stores a file for a space, within its limits and without a blocked type.
func (s *Service) Receive(ctx context.Context, spaceID uuid.UUID, filename string, body io.Reader) (ReceivedFile, error) {
	name, err := cleanFilename(filename)
	if err != nil {
		return ReceivedFile{}, err
	}
	in, err := s.receive(ctx, spaceID, []string{name}, body)
	return ReceivedFile{name: name, in: in}, err
}

// FileCheck decides whether the content of a file will do; an error refuses it.
type FileCheck func(file io.ReaderAt, size int64) error

// CheckReceived asks check about a received file. No virus scanner has seen the file yet, so a check
// must be safe on any content.
func (s *Service) CheckReceived(ctx context.Context, f ReceivedFile, check FileCheck) error {
	return s.checkIncoming(ctx, f.in, check)
}

func (s *Service) checkIncoming(ctx context.Context, in incoming, check FileCheck) error {
	if check == nil {
		return nil
	}
	file, err := s.store.Open(ctx, in.key)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }() // only read from
	return check(ReaderAtOf(file), in.size)
}

// ReaderAtOf reads a stored file at any place, for one reader at a time.
func ReaderAtOf(file io.ReadSeeker) io.ReaderAt { return seekingReaderAt{file} }

type seekingReaderAt struct{ file io.ReadSeeker }

func (r seekingReaderAt) ReadAt(p []byte, offset int64) (int, error) {
	if _, err := r.file.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.ReadFull(r.file, p)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return n, io.EOF
	}
	return n, err
}

// QuarantineStates gives the state of each version of a file that is in quarantine, by number. The
// caller has decided that the person may view the file.
func (s *Service) QuarantineStates(ctx context.Context, q db.Querier, id uuid.UUID) (map[int]string, error) {
	rows, err := q.Query(ctx, `SELECT v.number, h.state FROM attachment_versions v JOIN file_quarantine h ON h.object_key = v.object_key
		WHERE v.attachment_id = $1`, id)
	if err != nil {
		return nil, err
	}
	out := map[int]string{}
	var number int
	var state string
	_, err = pgx.ForEachRow(rows, []any{&number, &state}, func() error {
		out[number] = state
		return nil
	})
	return out, err
}

// Discard removes a received file that ended up on no page.
func (s *Service) Discard(ctx context.Context, f ReceivedFile) error {
	return storage.QueueRolledBack(ctx, s.pool, []string{f.in.key})
}

// AddReceived puts a received file on a page as a file of its own, inside tx. The caller has decided
// that the person may.
func (s *Service) AddReceived(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID, f ReceivedFile) (uuid.UUID, error) {
	spaceID, err := s.pageSpace(ctx, tx, pageID)
	if err != nil {
		return uuid.Nil, err
	}
	if err := requireRoom(ctx, tx, spaceID, f.in.size); err != nil {
		return uuid.Nil, err
	}
	a := Attachment{ID: ids.New(), PageID: pageID, SpaceID: spaceID, Filename: f.name, Version: 1}
	if _, err := tx.Exec(ctx, `INSERT INTO attachments (id, origin_instance_id, space_id, page_id, filename, status, created_by)
		VALUES ($1, $2, $3, $4, $5, 'active', $6)`, a.ID, s.instanceID, spaceID, pageID, f.name, c.UserID); err != nil {
		return uuid.Nil, err
	}
	return a.ID, s.addVersion(ctx, tx, c, a, f.in)
}

// NewestCleanVersion is the number of the newest version of a file that is not in quarantine, or 0
// when it has none. The caller has decided that the person may view the file.
func (s *Service) NewestCleanVersion(ctx context.Context, q db.Querier, id uuid.UUID) (int, error) {
	var number int
	err := q.QueryRow(ctx, `SELECT COALESCE(max(v.number), 0) FROM attachment_versions v
		WHERE v.attachment_id = $1 AND NOT EXISTS (SELECT 1 FROM file_quarantine q WHERE q.object_key = v.object_key)`, id).Scan(&number)
	return number, err
}

// MakeCurrentWhen is MakeCurrent for a module with checks of its own. It takes a clean version only,
// so a restore never brings back what the virus scanner holds.
func (s *Service) MakeCurrentWhen(ctx context.Context, c identity.Caller, id uuid.UUID, number int, hooks VersionHooks) (StoredVersion, error) {
	var added StoredVersion
	err := s.writeWhereItIs(ctx, func(tx pgx.Tx) error {
		current, err := s.holdForWrite(ctx, tx, id, hooks)
		if err != nil {
			return err
		}
		if err := s.perms.RequirePage(ctx, tx, c.UserID, current.PageID, permissions.AttachmentAdd, uuid.Nil); err != nil {
			return err
		}
		chosen, err := versionAt(ctx, tx, id, number)
		if err != nil {
			return err
		}
		if err := RequireOutOfQuarantine(chosen); err != nil {
			return err
		}
		if err := s.makeCurrentIn(ctx, tx, c, current.Attachment, number); err != nil {
			return err
		}
		if added, err = versionAt(ctx, tx, id, newestVersion); err != nil {
			return err
		}
		return hooks.Added(ctx, tx, added)
	})
	return added, err
}

// errMovedMeanwhile ends a transaction that held the space a file was in before it moved.
var errMovedMeanwhile = errors.New("attachments: the file moved to another space while the write waited")

// writeWhereItIs runs a write that starts with holdForWrite, and runs it again when the file moved to
// another space in between. Every new round takes another move, so it ends.
func (s *Service) writeWhereItIs(ctx context.Context, write func(tx pgx.Tx) error) error {
	for {
		if err := pgx.BeginFunc(ctx, s.pool, write); !errors.Is(err, errMovedMeanwhile) {
			return err
		}
	}
}

// holdSpaceOfFileSQL gives the space of a file, held when it has a limit.
const holdSpaceOfFileSQL = `WITH held AS (SELECT id FROM spaces WHERE id = (SELECT space_id FROM attachments WHERE id = $1)
		AND storage_limit_mib > 0 FOR NO KEY UPDATE)
	SELECT a.space_id, (SELECT count(*) FROM held) FROM attachments a WHERE a.id = $1`

// holdForWrite takes the locks of a write to one file in the order every write takes them: the space
// when it has a limit, what the module holds, then the file (spec 126, D52). It gives the version
// that is current then, after the module allowed the write. A file that moved while the locks were
// taken gives errMovedMeanwhile: the write must hold its new space, and only before the other locks.
func (s *Service) holdForWrite(ctx context.Context, tx pgx.Tx, id uuid.UUID, hooks VersionHooks) (StoredVersion, error) {
	var space uuid.UUID
	var held int
	if err := tx.QueryRow(ctx, holdSpaceOfFileSQL, id).Scan(&space, &held); errors.Is(err, pgx.ErrNoRows) {
		return StoredVersion{}, apperr.NotFound()
	} else if err != nil {
		return StoredVersion{}, err
	}
	if hooks.Hold != nil {
		if err := hooks.Hold(ctx, tx); err != nil {
			return StoredVersion{}, err
		}
	}
	if _, err := tx.Exec(ctx, lockFileSQL, id); err != nil {
		return StoredVersion{}, err
	}
	current, err := versionAt(ctx, tx, id, newestVersion)
	if err != nil {
		return StoredVersion{}, err
	}
	if current.SpaceID != space {
		return StoredVersion{}, errMovedMeanwhile
	}
	return current, hooks.Allow(ctx, tx, current)
}

// MayReplace says whether a write may take the place of a version instead of adding one after it. The
// caller holds the file. What the virus scanner passed stays, because it may reject the new bytes, and
// what it rejected stays, or its finding would vanish. A verdict that is being written is waited for.
func (s *Service) MayReplace(ctx context.Context, tx pgx.Tx, v StoredVersion) (bool, error) {
	var state string
	err := tx.QueryRow(ctx, "SELECT state FROM file_quarantine WHERE object_key = $1 FOR UPDATE", v.key).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		scanned, err := scanningOn(ctx, tx)
		return !scanned, err
	}
	return state == QuarantinePending, err
}

// replaceNewest puts a received file in the place of the newest version, which keeps its number. The
// time of the version always moves on, because the office engine compares it to see a change (D35).
func (s *Service) replaceNewest(ctx context.Context, tx pgx.Tx, c identity.Caller, newest StoredVersion, in incoming) error {
	if _, err := s.changeable(ctx, tx, c, newest.ID); err != nil {
		return err
	}
	// A smaller file is taken in a space that is over its limit: it makes room.
	if more := in.size - newest.Size; more > 0 {
		if err := requireRoom(ctx, tx, newest.SpaceID, more); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE attachment_versions SET object_key = $3, sha256 = $4, size = $5, content_type = $6, uploaded_by = $7,
			created_at = GREATEST(now(), created_at + interval '1 microsecond')
		WHERE attachment_id = $1 AND number = $2`, newest.ID, newest.Version, in.key, in.sha256, in.size, in.contentType, c.UserID); err != nil {
		return err
	}
	if err := forgetObject(ctx, tx, newest.ID, newest.key); err != nil {
		return err
	}
	if err := quarantineNew(ctx, tx, newest.ID, in.key); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE attachments SET updated_at = now() WHERE id = $1", newest.ID)
	return err
}
