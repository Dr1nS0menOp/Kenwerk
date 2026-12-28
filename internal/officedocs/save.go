// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// ErrChanged means the file changed since the engine read it. The engine asks its people what to do.
var ErrChanged = errors.New("officedocs: the file changed outside the engine")

// SaveRequest is a changed file as the engine sends it.
type SaveRequest struct {
	Body io.Reader
	// Lock is the lock the engine says it holds.
	Lock string
	// LoadedStamp is the Stamp of the version the engine read. The engine leaves it out after a
	// person chose to overwrite what changed meanwhile.
	LoadedStamp string
	Cause       SaveCause
}

// Saved is the version a save made.
type Saved struct {
	Version  int
	StoredAt time.Time
}

// Save makes the body the newest version of the file of a call: a new one, or the one its session is
// still working on (D50). Storing a large body takes long, and the token, the login, the right, the
// lock or the file may change meanwhile, so what decided before the body was read is decided again in
// the transaction that stores the version.
func (s *Service) Save(ctx context.Context, call *Call, in SaveRequest) (Saved, error) {
	if err := s.allowSave(ctx, s.pool, call, in, call.file); err != nil {
		return Saved{}, s.noteRefusal(ctx, call.asRefused(), err)
	}
	body, err := notEmpty(in.Body)
	if err != nil {
		return Saved{}, s.noteRefusal(ctx, call.asRefused(), err)
	}
	added, err := s.files.AddVersionWhen(ctx, call.caller, call.token.attachmentID, body, s.saveHooks(call, in))
	if attachments.IsMoved(err) {
		// To the engine a conflict is about the lock or about a change from outside. This is neither, and the
		// same save can go well later, as one can that finds no place.
		return Saved{}, apperr.Busy("The document is moving to another space.")
	}
	if err != nil {
		return Saved{}, s.noteRefusal(ctx, call.asRefused(), err)
	}
	return Saved{Version: added.Version, StoredAt: added.StoredAt}, nil
}

// saveHooks is what goes with a save in the transaction that stores it.
func (s *Service) saveHooks(call *Call, in SaveRequest) attachments.VersionHooks {
	return attachments.VersionHooks{
		Allow: func(ctx context.Context, tx pgx.Tx, current attachments.StoredVersion) error {
			return s.allowSave(ctx, tx, call, in, current)
		},
		Place: func(ctx context.Context, tx pgx.Tx, current attachments.StoredVersion) (attachments.Place, error) {
			return s.placeOf(ctx, tx, call, current)
		},
		Added: func(ctx context.Context, tx pgx.Tx, added attachments.StoredVersion) error {
			if err := noteVersion(ctx, tx, call, added, in.Cause); err != nil {
				return err
			}
			if err := pages.OfficeFileChanged(ctx, tx, call.caller, added.PageID); err != nil {
				return err
			}
			_, err := audit.Record(ctx, tx, call.caller.Event("office.file_saved", "attachment", added.ID.String(), added.SpaceID.String(),
				map[string]any{"page_id": added.PageID, "version": added.Version, "size": added.Size}))
			return err
		},
	}
}

// notEmpty refuses a body without a byte before anything is stored. No office file is empty, so an
// engine that sends one lost the document, and a version of it would hide what people had.
func notEmpty(body io.Reader) (io.Reader, error) {
	r := bufio.NewReader(body)
	if _, err := r.Peek(1); errors.Is(err, io.EOF) {
		return nil, refused(http.StatusBadRequest, reasonEmptyFile)
	} else if err != nil {
		return nil, err
	}
	return r, nil
}

// allowSave decides whether a save may go on, through q. Inside a transaction its answer holds until
// that transaction ends.
func (s *Service) allowSave(ctx context.Context, q db.Querier, call *Call, in SaveRequest, current attachments.StoredVersion) error {
	held, err := s.holdSession(ctx, q, call)
	if err != nil {
		return err
	}
	if err := s.requireEdit(ctx, q, call, current.PageID); err != nil {
		return err
	}
	return in.conflictWith(held, Stamp(current.StoredAt))
}

const (
	holdSessionSQL = `SELECT file_id, CASE WHEN lock_expires_at > now() THEN lock_value ELSE '' END FROM office_sessions
		WHERE attachment_id = $1 FOR UPDATE`
	stillOpenSQL = `SELECT EXISTS (SELECT 1 FROM office_tokens WHERE id = $1 AND expires_at > now())`
)

// holdSession keeps the session of the file and the login of the person as they are until the
// transaction of q ends, and gives the lock that holds. It refuses when either has ended.
func (s *Service) holdSession(ctx context.Context, q db.Querier, call *Call) (string, error) {
	var fileID uuid.UUID
	var held *string
	err := q.QueryRow(ctx, holdSessionSQL, call.token.attachmentID).Scan(&fileID, &held)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && fileID != call.token.fileID) {
		return "", refused(http.StatusUnauthorized, reasonItemEnded)
	}
	if err != nil {
		return "", err
	}
	var open bool
	if err := q.QueryRow(ctx, stillOpenSQL, call.token.id).Scan(&open); err != nil {
		return "", err
	}
	if !open {
		return "", refused(http.StatusUnauthorized, reasonExpiredToken)
	}
	if _, err := s.identity.HoldSession(ctx, q, call.token.sessionID, call.token.userID); errors.Is(err, identity.ErrNoSession) {
		return "", refused(http.StatusUnauthorized, reasonLoginEnded)
	} else if err != nil {
		return "", err
	}
	if held == nil {
		return "", nil
	}
	return *held, nil
}

// conflictWith compares what the engine says with what holds. A lock that ran out while the engine
// was cut off is no conflict by itself: the stamp then proves that nothing changed, and refusing the
// save would lose what people typed. Without a stamp the engine must hold the lock (D35).
func (in SaveRequest) conflictWith(held, current string) error {
	if held != "" && in.Lock != held {
		return &LockConflict{Held: held}
	}
	if in.LoadedStamp == "" && held != "" {
		return nil
	}
	if in.LoadedStamp != current {
		return ErrChanged
	}
	return nil
}

// EndSession cuts everyone off from a file that is open in the engine, for someone who may decide who
// reaches its page (D9). The file gets a new name in the engine: every token made before is refused
// from now on, whatever the engine still holds in memory can no longer be saved, and nobody can join
// it. Whoever still has the right opens the file again and gets the last saved version (D32).
func (s *Service) EndSession(ctx context.Context, c identity.Caller, attachmentID uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		file, err := s.files.Newest(ctx, tx, attachmentID)
		if err != nil {
			return err
		}
		if err := s.perms.RequirePage(ctx, tx, c.UserID, file.PageID, permissions.RestrictionManage, uuid.Nil); err != nil {
			return err
		}
		return endSessionOf(ctx, tx, c, file)
	})
}

// endSessionOf ends the session of a file and records it; without a session there is nothing to do.
func endSessionOf(ctx context.Context, tx pgx.Tx, c identity.Caller, file attachments.StoredVersion) error {
	ended, err := renameSession(ctx, tx, file.ID)
	if err != nil || !ended {
		return err
	}
	_, err = audit.Record(ctx, tx, c.Event("office.session_ended", "attachment", file.ID.String(), file.SpaceID.String(),
		map[string]any{"page_id": file.PageID}))
	return err
}
