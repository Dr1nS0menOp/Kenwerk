// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// The pictures inside a whiteboard's drawing (spec 128, 6.5). While the virus scanner is on, each
// is also stored as a hidden file of the board, which the scanner reads as it reads any file.

const (
	// statusHidden is a file that no list, search or export shows: they all ask for active files.
	statusHidden = "hidden"
	// maxScannedPictures is how many different pictures a board holds while the scanner is on.
	maxScannedPictures = 200
	// rememberedPictures is how many pictures a board no longer shows stay known, so undoing a
	// change does not send its picture to the scanner again.
	rememberedPictures = 20
)

// ErrPicturesNotStored means a save holds a picture that has no hidden file, because the scanner
// was turned on or another save forgot the picture in between. The save starts again.
var ErrPicturesNotStored = errors.New("attachments: a picture of the board is not stored yet")

// NewBoardPictures are the pictures of a save whose bytes are in storage, but on no board yet.
type NewBoardPictures struct{ files []storedPicture }

type storedPicture struct {
	name string
	incoming
}

// keys are the stored objects, for the removal after a save that failed.
func (n NewBoardPictures) keys() []string {
	keys := make([]string, 0, len(n.files))
	for _, f := range n.files {
		keys = append(keys, f.key)
	}
	return keys
}

// pictureName is the name of the hidden file of a picture. A file someone uploads never has it:
// no name of theirs keeps a slash.
func pictureName(hash string) string { return "board/" + hash }

// StoreBoardPictures stores the bytes of the pictures this board has not seen, before the
// transaction of the save. Without the scanner it stores nothing. The caller passes the answer to
// AddBoardPictures, or to DropBoardPictures when the save fails.
func (s *Service) StoreBoardPictures(ctx context.Context, pageID uuid.UUID, pictures []document.BoardPicture) (NewBoardPictures, error) {
	var out NewBoardPictures
	if len(pictures) == 0 {
		return out, nil
	}
	on, err := scanningOn(ctx, s.pool)
	if err != nil || !on {
		return out, err
	}
	if len(pictures) > maxScannedPictures {
		return out, apperr.Invalid(fmt.Sprintf("A board holds at most %d different pictures.", maxScannedPictures))
	}
	states, err := BoardPictureStates(ctx, s.pool, pageID, hashesOf(pictures))
	if err != nil {
		return out, err
	}
	for _, p := range pictures {
		if _, seen := states[p.Hash]; seen {
			continue
		}
		key := "attachments/" + ids.New().String()
		obj, err := s.store.Put(ctx, key, bytes.NewReader(p.Data), int64(len(p.Data)))
		if err != nil {
			return NewBoardPictures{}, errors.Join(err, s.DropBoardPictures(ctx, out))
		}
		out.files = append(out.files, storedPicture{name: pictureName(p.Hash),
			incoming: incoming{key: key, contentType: p.Type, size: obj.Size, sha256: obj.SHA256}})
	}
	return out, nil
}

// DropBoardPictures queues the removal of the stored bytes of a save that failed.
func (s *Service) DropBoardPictures(ctx context.Context, stored NewBoardPictures) error {
	if len(stored.files) == 0 {
		return nil
	}
	return storage.QueueRolledBack(ctx, s.pool, stored.keys())
}

// BoardOf names the board whose pictures are stored.
type BoardOf struct{ PageID, SpaceID uuid.UUID }

// AddBoardPictures makes hidden files of the stored pictures and puts them in quarantine, in the
// transaction of the save, which holds the page. Then it forgets the pictures the board no longer
// shows. It answers the state of each picture that readers may not see yet, by its hash.
func (s *Service) AddBoardPictures(ctx context.Context, tx pgx.Tx, c identity.Caller, board BoardOf, stored NewBoardPictures, shown []document.BoardPicture) (map[string]string, error) {
	on, err := scanningOn(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, f := range stored.files {
		if err := s.addHidden(ctx, tx, c, board, f); err != nil {
			return nil, err
		}
	}
	hashes := hashesOf(shown)
	states, err := BoardPictureStates(ctx, tx, board.PageID, hashes)
	if err != nil {
		return nil, err
	}
	held := map[string]string{}
	for _, hash := range hashes {
		state, known := states[hash]
		if !known && on {
			return nil, ErrPicturesNotStored
		}
		if state != "" {
			held[hash] = state
		}
	}
	return held, forgetPictures(ctx, tx, board.PageID, hashes)
}

// addHidden adds one hidden file. Another save may have added the same picture since its bytes
// were stored; those bytes are then not needed.
func (s *Service) addHidden(ctx context.Context, tx pgx.Tx, c identity.Caller, board BoardOf, f storedPicture) error {
	id := ids.New()
	added, err := tx.Exec(ctx, `INSERT INTO attachments (id, origin_instance_id, space_id, page_id, filename, status, hidden, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, true, $7) ON CONFLICT (page_id, filename) WHERE status = 'hidden' DO NOTHING`,
		id, s.instanceID, board.SpaceID, board.PageID, f.name, statusHidden, c.UserID)
	if err != nil {
		return err
	}
	if added.RowsAffected() == 0 {
		return storage.QueueDeletion(ctx, tx, f.key)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO attachment_versions (id, attachment_id, number, object_key, sha256, size, content_type, uploaded_by)
		VALUES ($1, $2, 1, $3, $4, $5, $6, $7)`, ids.New(), id, f.key, f.sha256, f.size, f.contentType, c.UserID); err != nil {
		return err
	}
	return quarantineNew(ctx, tx, id, f.key)
}

// forgetPictures removes the hidden files of pictures the board no longer shows, but for the
// newest few.
func forgetPictures(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, shown []string) error {
	// The versions go with their file, but this one statement still sees them.
	rows, err := tx.Query(ctx, `WITH forgotten AS (
			DELETE FROM attachments WHERE id IN (
				SELECT id FROM attachments WHERE page_id = $1 AND status = 'hidden' AND NOT (filename = ANY ($2))
				ORDER BY created_at DESC, id DESC OFFSET $3) RETURNING id
		)
		SELECT object_key FROM attachment_versions WHERE attachment_id IN (SELECT id FROM forgotten)`, pageID, pictureNames(shown), rememberedPictures)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := storage.QueueDeletion(ctx, tx, key); err != nil {
			return err
		}
	}
	return nil
}

// BoardPictureStates answers, by its hash, what is known of pictures of a board: empty for one that
// passed, or QuarantinePending or QuarantineRejected. A picture the board has not seen is not in
// the answer.
func BoardPictureStates(ctx context.Context, q db.Querier, pageID uuid.UUID, hashes []string) (map[string]string, error) {
	out := map[string]string{}
	if len(hashes) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT a.filename, COALESCE(q.state, '') FROM attachments a
		JOIN attachment_versions v ON v.attachment_id = a.id AND v.number = a.current_version
		LEFT JOIN file_quarantine q ON q.object_key = v.object_key
		WHERE a.page_id = $1 AND a.status = 'hidden' AND a.filename = ANY ($2)`, pageID, pictureNames(hashes))
	if err != nil {
		return nil, err
	}
	var name, state string
	_, err = pgx.ForEachRow(rows, []any{&name, &state}, func() error {
		out[name[len(pictureName("")):]] = state
		return nil
	})
	return out, err
}

// HeldPicturesSQL finds the pictures that the latest save of a working copy w waits for and that the
// scanner still holds, for a query over many boards.
const HeldPicturesSQL = `SELECT 1 FROM jsonb_to_recordset(w.latest_waits_for) AS waiting(picture text)
	LEFT JOIN attachments a ON a.page_id = w.page_id AND a.status = 'hidden' AND a.filename = 'board/' || waiting.picture
	LEFT JOIN attachment_versions v ON v.attachment_id = a.id AND v.number = a.current_version
	LEFT JOIN file_quarantine q ON q.object_key = v.object_key
	WHERE a.id IS NULL OR q.object_key IS NOT NULL`

func hashesOf(pictures []document.BoardPicture) []string {
	out := make([]string, 0, len(pictures))
	for _, p := range pictures {
		out = append(out, p.Hash)
	}
	return out
}

func pictureNames(hashes []string) []string {
	out := make([]string, 0, len(hashes))
	for _, hash := range hashes {
		out = append(out, pictureName(hash))
	}
	return out
}
