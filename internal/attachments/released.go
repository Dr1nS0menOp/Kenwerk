// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
)

// ReleaseCopy says which file of a draft page goes onto a twin page (spec 073, PUB-320).
type ReleaseCopy struct {
	// From is the file of the draft space.
	From uuid.UUID
	// Copy is the copy a release made of it before, or nil the first time.
	Copy *uuid.UUID
	// TwinPage and SpaceID are the twin and the published space.
	TwinPage, SpaceID uuid.UUID
	// Pin is the version and name the released version of a controlled page pinned the file
	// at; nil copies the file as it is now.
	Pin *ReleasePin
}

// ReleasePin is a file as a version of a controlled page pinned it (spec 064, DOC-510).
type ReleasePin struct {
	Version  int
	Filename string
}

// ReleasePinsOf reads the files a version of a page pinned, by id; empty when that version
// pins nothing. A release of an approved version copies these, never a newer version an
// author uploaded for a change still in review (spec 073, PUB-700).
func ReleasePinsOf(ctx context.Context, q db.Querier, pageID uuid.UUID, version int) (map[uuid.UUID]ReleasePin, error) {
	rows, err := q.Query(ctx, `SELECT x.id, x.version, x.filename FROM attachment_pins p,
			unnest(p.attachment_ids, p.versions, p.filenames) AS x(id, version, filename)
		WHERE p.page_id = $1 AND p.page_version = $2`, pageID, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]ReleasePin{}
	for rows.Next() {
		var id uuid.UUID
		var p ReleasePin
		if err := rows.Scan(&id, &p.Version, &p.Filename); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

// PageVersion names one version of one page.
type PageVersion struct {
	PageID  uuid.UUID
	Version int
}

// ReleasePinsOfMany is ReleasePinsOf for many versions in one statement (spec 122).
func ReleasePinsOfMany(ctx context.Context, q db.Querier, list []PageVersion) (map[PageVersion]map[uuid.UUID]ReleasePin, error) {
	out := map[PageVersion]map[uuid.UUID]ReleasePin{}
	pageIDs := make([]uuid.UUID, 0, len(list))
	versions := make([]int, 0, len(list))
	for _, v := range list {
		out[v] = map[uuid.UUID]ReleasePin{}
		pageIDs, versions = append(pageIDs, v.PageID), append(versions, v.Version)
	}
	if len(list) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT p.page_id, p.page_version, x.id, x.version, x.filename
		FROM unnest($1::uuid[], $2::int[]) AS w(page_id, page_version)
		JOIN attachment_pins p ON p.page_id = w.page_id AND p.page_version = w.page_version,
			unnest(p.attachment_ids, p.versions, p.filenames) AS x(id, version, filename)`, pageIDs, versions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var at PageVersion
		var id uuid.UUID
		var p ReleasePin
		if err := rows.Scan(&at.PageID, &at.Version, &id, &p.Version, &p.Filename); err != nil {
			return nil, err
		}
		out[at][id] = p
	}
	return out, rows.Err()
}

// VersionDocument is a version of a page with its document, for RecordUseMany.
type VersionDocument struct {
	PageVersion
	Doc document.Node
}

// RecordUseMany is RecordUse for many versions in one statement (spec 122).
func RecordUseMany(ctx context.Context, tx pgx.Tx, list []VersionDocument) error {
	var files, pageIDs []uuid.UUID
	var versions []int
	for _, v := range list {
		for _, id := range document.FilesShown(v.Doc) {
			files, pageIDs, versions = append(files, id), append(pageIDs, v.PageID), append(versions, v.Version)
		}
	}
	if len(files) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO attachment_refs (attachment_id, page_id, version)
		SELECT * FROM unnest($1::uuid[], $2::uuid[], $3::int[]) ON CONFLICT DO NOTHING`, files, pageIDs, versions)
	return err
}

// ReleaseSource is the version of a draft file a release would copy.
type ReleaseSource struct {
	Version int
	Size    int64
	SpaceID uuid.UUID
}

// SourcesForRelease reads the current version and size of the active files among list, by
// id. A file that is gone or in the trash is left out.
func SourcesForRelease(ctx context.Context, q db.Querier, list []uuid.UUID) (map[uuid.UUID]ReleaseSource, error) {
	rows, err := q.Query(ctx, `SELECT a.id, a.current_version, v.size, a.space_id `+selectFrom+`
		WHERE a.id = ANY($1) AND a.status = 'active'`, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]ReleaseSource{}
	for rows.Next() {
		var id uuid.UUID
		var src ReleaseSource
		if err := rows.Scan(&id, &src.Version, &src.Size, &src.SpaceID); err != nil {
			return nil, err
		}
		out[id] = src
	}
	return out, rows.Err()
}

// CountInSpace counts the files of a space that are not in the trash.
func CountInSpace(ctx context.Context, q db.Querier, spaceID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM attachments WHERE space_id = $1 AND status = 'active'`, spaceID).Scan(&n)
	return n, err
}

// CopyForRelease stores the current version of a draft file, or the version a controlled page
// pinned it at, as a separate file of the twin,
// so purging in the draft can never take a reader's file away, and a reader's download can
// never return a draft file (PUB-320, PUB-624). The first time the twin gets a new file with
// only that version, and a comment on the file goes with it (PUB-321); after that, the earlier
// copy gets it as its next version, so links to the copy stay. Old versions are never copied.
// It counts against the published space's room (PUB-1419). The caller has checked the rights
// and marked its transaction as a release; it returns the copy and the version it holds.
func (s *Service) CopyForRelease(ctx context.Context, tx pgx.Tx, c identity.Caller, in ReleaseCopy) (uuid.UUID, int, error) {
	var filename, comment, key, contentType string
	var version int
	var size int64
	pinned, pinnedName := 0, ""
	if in.Pin != nil {
		pinned, pinnedName = in.Pin.Version, in.Pin.Filename
	}
	err := tx.QueryRow(ctx, `SELECT COALESCE(NULLIF($3, ''), a.filename), a.comment, v.number, v.object_key, v.content_type, v.size
		FROM attachments a JOIN attachment_versions v ON v.attachment_id = a.id
			AND v.number = COALESCE(NULLIF($2, 0), a.current_version)
		WHERE a.id = $1 AND a.status = 'active'`, in.From, pinned, pinnedName).Scan(&filename, &comment, &version, &key, &contentType, &size)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, 0, apperr.NotFound()
	}
	if err != nil {
		return uuid.Nil, 0, err
	}
	if err := requireRoom(ctx, tx, in.SpaceID, size); err != nil {
		return uuid.Nil, 0, err
	}
	// Past the gate: the copy carries the quarantine of its source along, below.
	f, err := s.raw.Open(ctx, key)
	if err != nil {
		return uuid.Nil, 0, fmt.Errorf("attachments: open a file to release: %w", err)
	}
	newKey := "attachments/" + ids.New().String()
	limit := int64(1) << 42 // stored once already; the upload limit does not apply again
	obj, err := s.store.Put(ctx, newKey, f, limit)
	_ = f.Close()
	if err != nil {
		return uuid.Nil, 0, fmt.Errorf("attachments: store a released copy: %w", err)
	}
	id, number := ids.New(), 1
	if in.Copy == nil {
		_, err = tx.Exec(ctx, `INSERT INTO attachments (id, origin_instance_id, space_id, page_id, filename, status, created_by, comment)
			VALUES ($1, $2, $3, $4, $5, 'active', $6, $7)`, id, s.instanceID, in.SpaceID, in.TwinPage, filename, c.UserID, comment)
	} else {
		id = *in.Copy
		err = tx.QueryRow(ctx, `UPDATE attachments SET current_version = current_version + 1, filename = $2, comment = $3,
			status = 'active', trash_item_id = NULL, updated_at = now() WHERE id = $1 RETURNING current_version`, id, filename, comment).Scan(&number)
	}
	if db.IsUniqueViolation(err) {
		return uuid.Nil, 0, apperr.Conflict("file_name_taken", "Two files of this page have the same name. Rename one in the draft space and release again.")
	}
	if err != nil {
		return uuid.Nil, 0, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO attachment_versions (id, attachment_id, number, object_key, sha256, size, content_type, uploaded_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, ids.New(), id, number, newKey, obj.SHA256, obj.Size, contentType, c.UserID); err != nil {
		return uuid.Nil, 0, err
	}
	if err := carryQuarantine(ctx, tx, key, newKey, id); err != nil {
		return uuid.Nil, 0, err
	}
	if err := s.reindexNames(ctx, tx, in.TwinPage); err != nil {
		return uuid.Nil, 0, err
	}
	// The published space's audit names the copy and its page only (PUB-901, PUB-923).
	if _, err := audit.Record(ctx, tx, c.Event("attachment.released", "attachment", id.String(), in.SpaceID.String(),
		map[string]any{"page_id": in.TwinPage, "version": number, "size": obj.Size})); err != nil {
		return uuid.Nil, 0, err
	}
	return id, version, nil
}

// TrashForRelease sends a copy that the released document no longer shows to the published
// space's trash (PUB-320). The caller has checked the rights and marked its transaction.
func (s *Service) TrashForRelease(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID) error {
	a, err := getHeld(ctx, tx, id)
	if apperr.IsNotFound(err) {
		return nil // already gone, by hand in an ended pair or by the trash
	}
	if err != nil {
		return err
	}
	retention, err := s.settings.TrashRetentionIn(ctx, tx)
	if err != nil {
		return err
	}
	return s.trashOne(ctx, tx, c, a, retention)
}
