// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// lockLife is how long a lock holds unless the engine takes it again.
	lockLife = 30 * time.Minute
	// maxLockBytes is the longest lock the protocol knows.
	maxLockBytes = 1024
)

// ErrBadLock means a call about a lock names none, or one that is no lock.
var ErrBadLock = errors.New("officedocs: the lock is missing or not valid")

// LockConflict means the file is held under another lock than the call names. Held is empty when no
// lock holds.
type LockConflict struct{ Held string }

func (*LockConflict) Error() string { return "officedocs: the file is held under another lock" }

// validLock takes what the protocol allows: printable ASCII, so a lock can go back in a header as it
// came.
func validLock(value string) bool {
	if value == "" || len(value) > maxLockBytes {
		return false
	}
	for i := range len(value) {
		if value[i] < ' ' || value[i] > '~' {
			return false
		}
	}
	return true
}

// Each change of a lock is one statement that holds its own condition, so two calls at once cannot
// both find the file free. The condition on file_id refuses a session that was ended meanwhile.
const (
	takeLockSQL = `UPDATE office_sessions SET lock_value = $3, lock_expires_at = now() + make_interval(secs => $4)
		WHERE attachment_id = $1 AND file_id = $2 AND (lock_value IS NULL OR lock_expires_at <= now() OR lock_value = $3)`
	refreshLockSQL = `UPDATE office_sessions SET lock_expires_at = now() + make_interval(secs => $4)
		WHERE attachment_id = $1 AND file_id = $2 AND lock_value = $3 AND lock_expires_at > now()`
	replaceLockSQL = `UPDATE office_sessions SET lock_value = $3, lock_expires_at = now() + make_interval(secs => $4)
		WHERE attachment_id = $1 AND file_id = $2 AND lock_value = $5 AND lock_expires_at > now()`
	releaseLockSQL = `UPDATE office_sessions SET lock_value = NULL, lock_expires_at = NULL
		WHERE attachment_id = $1 AND file_id = $2 AND lock_value = $3 AND lock_expires_at > now()`
	readLockSQL = `SELECT CASE WHEN lock_expires_at > now() THEN lock_value ELSE '' END FROM office_sessions
		WHERE attachment_id = $1 AND file_id = $2`
)

// Lock takes the file, or holds it longer when it is held under the same lock: the engine refreshes a
// lock by taking it again, with the token of whoever it picks (D28).
func (s *Service) Lock(ctx context.Context, call *Call, value string) error {
	return s.changeLock(ctx, call, takeLockSQL, value, value, lockLife.Seconds())
}

// RefreshLock holds the file longer under a lock that holds now.
func (s *Service) RefreshLock(ctx context.Context, call *Call, value string) error {
	return s.changeLock(ctx, call, refreshLockSQL, value, value, lockLife.Seconds())
}

// Unlock lets the file go.
func (s *Service) Unlock(ctx context.Context, call *Call, value string) error {
	return s.changeLock(ctx, call, releaseLockSQL, value, value)
}

// Relock replaces the lock old, which holds now, by value.
func (s *Service) Relock(ctx context.Context, call *Call, old, value string) error {
	if !validLock(old) {
		return ErrBadLock
	}
	return s.changeLock(ctx, call, replaceLockSQL, value, value, lockLife.Seconds(), old)
}

// changeLock runs one of the statements above for a call that may edit. value is the lock the call
// names, and args follow the file in the statement.
func (s *Service) changeLock(ctx context.Context, call *Call, change, value string, args ...any) error {
	if !validLock(value) {
		return ErrBadLock
	}
	if err := s.requireEdit(ctx, s.pool, call, call.file.PageID); err != nil {
		return s.noteRefusal(ctx, call.asRefused(), err)
	}
	tag, err := s.pool.Exec(ctx, change, append([]any{call.token.attachmentID, call.token.fileID}, args...)...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	held, err := s.CurrentLock(ctx, call)
	if err != nil {
		return err
	}
	return &LockConflict{Held: held}
}

// CurrentLock is the lock the file is held under, or empty.
func (s *Service) CurrentLock(ctx context.Context, call *Call) (string, error) {
	var held *string
	err := s.pool.QueryRow(ctx, readLockSQL, call.token.attachmentID, call.token.fileID).Scan(&held)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", s.noteRefusal(ctx, call.asRefused(), refused(http.StatusUnauthorized, reasonItemEnded))
	}
	if err != nil || held == nil {
		return "", err
	}
	return *held, nil
}
