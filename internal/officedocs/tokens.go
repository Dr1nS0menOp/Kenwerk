// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
)

const (
	tokenBytes = 32
	// tokenLife is the longest a token lives; it never outlives the login that made it.
	tokenLife = 8 * time.Hour
	// openTokensPerPerson keeps forgotten tabs from holding tokens for ever.
	openTokensPerPerson = 5
	// closingGrace is how long a token still works after its person left. The engine saves a few
	// seconds after the last person leaves, with that person's token, and tries again when the save
	// fails: ending the token at once would lose what they typed (D34).
	closingGrace = 2 * time.Minute
	// expiredTokensKept is how long an expired token stays known, so a late call is recorded with its
	// person and the reason.
	expiredTokensKept = time.Hour
	// sessionsKept is past the life of every token, so nothing can still use the session of a file
	// that nobody opened for this long.
	sessionsKept = tokenLife + time.Hour
)

// tokenLength is the length of a token as text; anything else is no token of Kenwerk.
var tokenLength = base64.RawURLEncoding.EncodedLen(tokenBytes)

// token is a row of office_tokens as a call finds it.
type token struct {
	id           uuid.UUID
	userID       uuid.UUID
	sessionID    uuid.UUID
	attachmentID uuid.UUID
	// fileID is the name the file had in the engine when the token was made.
	fileID uuid.UUID
	// viewedVersion is the older version the token was made to view, or zero for the file as it is.
	viewedVersion int
	// tabID is the tab of the browser it was made for, or uuid.Nil when the browser named none.
	tabID   uuid.UUID
	mode    Mode
	expired bool
	// ended says the file has another name in the engine now: its session was ended.
	ended bool
	// closing says its person left the file: the engine may still save with it, nobody opens with it.
	closing bool
}

// fileName is what the engine calls the file of the token. Everyone on the file as it is shares one
// name, which puts them in one session. An older version has a name of its own, or its reader would
// join that session.
func (t token) fileName() string {
	if t.viewedVersion == 0 {
		return t.fileID.String()
	}
	return fmt.Sprintf("%s-v%d", t.fileID, t.viewedVersion)
}

func hashOf(raw string) []byte {
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

// OpenRequest names what a person opens. Version is an older version to view, or zero for the file
// as it is. Tab is a random id the browser keeps for each tab: opening the file again there replaces
// the token of that tab (D53).
type OpenRequest struct {
	AttachmentID uuid.UUID
	Version      int
	Tab          uuid.UUID
}

// Opened is what the browser needs to show the engine's page: its path and query on the engine, and
// the form fields to post into it. The fields hold the token, which is told only here.
type Opened struct {
	FramePage string
	Fields    map[string]string
	Mode      Mode
	ExpiresAt time.Time
	// Version is the version that was opened.
	Version int
	// RejectedVersion is the newest version when the virus scanner rejected it and an older one opened
	// in its place, else 0 (D54).
	RejectedVersion int
}

// Open makes a token for a login and a file: to edit for someone who may edit, else to view. Only a
// login in the browser gets one, never an API token (D11).
func (s *Service) Open(ctx context.Context, p identity.Principal, meta identity.RequestMeta, in OpenRequest) (Opened, error) {
	engine, ok := s.engine()
	if !ok || p.ViaToken || p.SessionID == uuid.Nil || p.NeedsSecondFactor {
		return Opened{}, apperr.NotFound()
	}
	c := identity.CallerFor(p, meta)
	file, rejected, err := s.versionToOpen(ctx, c, in)
	if err != nil {
		return Opened{}, err
	}
	if rejected != 0 {
		in.Version = file.Version
	}
	mode, err := s.modeFor(ctx, p.User.ID, file, in)
	if err != nil {
		return Opened{}, err
	}
	raw, err := newToken()
	if err != nil {
		return Opened{}, err
	}
	o := opening{engine: engine, caller: c, file: file, raw: raw, token: token{id: ids.New(), userID: p.User.ID, sessionID: p.SessionID,
		attachmentID: file.ID, viewedVersion: in.Version, tabID: in.Tab, mode: mode}}
	var opened Opened
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		opened, err = s.record(ctx, tx, o)
		return err
	})
	if err != nil {
		return Opened{}, err
	}
	opened.RejectedVersion = rejected
	return opened, nil
}

// OpenItem is Open for an office item. A version it names must be an older one or the newest.
func (s *Service) OpenItem(ctx context.Context, p identity.Principal, meta identity.RequestMeta, pageID uuid.UUID, in OpenRequest) (Opened, error) {
	item, err := s.pages.OfficeItem(ctx, identity.CallerFor(p, meta), pageID)
	if err != nil {
		return Opened{}, err
	}
	in.AttachmentID = item.AttachmentID
	return s.Open(ctx, p, meta, in)
}

// versionToOpen finds the version a person opens, which is never one in quarantine. When the virus
// scanner rejected the newest, the file as it is now means the newest clean version, and rejected is
// the number of the one it stands in for (D54).
func (s *Service) versionToOpen(ctx context.Context, c identity.Caller, in OpenRequest) (file attachments.StoredVersion, rejected int, err error) {
	newest, err := s.files.VersionFor(ctx, c, in.AttachmentID, in.Version)
	if err != nil {
		return newest, 0, err
	}
	refusal := attachments.RequireOutOfQuarantine(newest)
	if in.Version != 0 || newest.Quarantine != attachments.QuarantineRejected {
		return newest, 0, refusal
	}
	number, err := s.files.NewestCleanVersion(ctx, s.pool, in.AttachmentID)
	if err != nil {
		return newest, 0, err
	}
	if number == newestCleanVersion {
		return newest, 0, refusal
	}
	file, err = s.files.VersionFor(ctx, c, in.AttachmentID, number)
	return file, newest.Version, err
}

// opening is a token about to be stored, with what goes with it.
type opening struct {
	engine Engine
	caller identity.Caller
	file   attachments.StoredVersion
	raw    string
	token  token
}

// record stores the token and its audit event, and finds the page of the engine for it. A file the
// engine has no page for leaves no token.
func (s *Service) record(ctx context.Context, tx pgx.Tx, o opening) (Opened, error) {
	expires, err := s.storeToken(ctx, tx, &o.token, o.raw)
	if err != nil {
		return Opened{}, err
	}
	page, err := o.engine.FramePage(FrameRequest{Extension: extensionOf(o.file.Filename), Mode: o.token.mode, File: o.token.fileName()})
	if err != nil {
		return Opened{}, err
	}
	_, err = audit.Record(ctx, tx, o.caller.Event("office.session_opened", "attachment", o.file.ID.String(), o.file.SpaceID.String(),
		map[string]any{"page_id": o.file.PageID, "mode": o.token.mode, "version": o.file.Version}))
	return Opened{FramePage: page, Fields: o.engine.OpenToken(o.raw, expires), Mode: o.token.mode, ExpiresAt: expires, Version: o.file.Version}, err
}

func newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func extensionOf(filename string) string {
	return strings.TrimPrefix(strings.ToLower(path.Ext(filename)), ".")
}

func (s *Service) modeFor(ctx context.Context, userID uuid.UUID, file attachments.StoredVersion, in OpenRequest) (Mode, error) {
	if in.Version != 0 {
		return ModeView, nil
	}
	allowed, err := s.mayEdit(ctx, s.pool, userID, file.PageID)
	if err != nil || !allowed {
		return ModeView, err
	}
	return ModeEdit, nil
}

const (
	// joinSessionSQL gives the name of the file in the engine. A file keeps its name until its session is
	// ended or forgotten, also when nobody has it open. The row stays held until the token is in.
	joinSessionSQL = `INSERT INTO office_sessions (attachment_id, file_id) VALUES ($1, $2)
		ON CONFLICT (attachment_id) DO UPDATE SET opened_at = now() RETURNING file_id`
	// dropLeftLockSQL lets the lock go when nobody is left who could release it: the engine does that with
	// a token to edit whose login still is, also in the time a token has after its person left. It is a
	// statement of its own, after the row is held, so it sees the token of whoever joined just before.
	dropLeftLockSQL = `UPDATE office_sessions SET lock_value = NULL, lock_expires_at = NULL
		WHERE attachment_id = $1 AND lock_value IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM office_tokens t JOIN sessions s ON s.id = t.session_id
			WHERE t.attachment_id = $1 AND t.file_id = $2 AND t.mode = 'edit' AND t.expires_at > now())`
	insertTokenSQL = `INSERT INTO office_tokens (id, token_hash, user_id, session_id, attachment_id, file_id, viewed_version, mode, expires_at, tab_id)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, 0), $8, $9, $10)`
	// closeInTabSQL lets go of what the tab had before: loading the page again must not count as one more
	// open file (D53). The engine still saves with the old token for a while, as after a person leaves.
	closeInTabSQL = `UPDATE office_tokens SET closing = true, expires_at = LEAST(expires_at, now() + make_interval(secs => $5))
		WHERE user_id = $1 AND session_id = $2 AND attachment_id = $3 AND tab_id = $4 AND NOT closing AND expires_at > now()`
	closeOldestSQL = `UPDATE office_tokens SET closing = true, expires_at = LEAST(expires_at, now() + make_interval(secs => $3))
		WHERE id IN (SELECT id FROM office_tokens WHERE user_id = $1 AND NOT closing AND expires_at > now()
			ORDER BY created_at DESC, id DESC OFFSET $2)`
)

// storeToken puts a token in the session of its file, fills in the name the file has there, and
// closes the oldest tokens past the limit of the person.
func (s *Service) storeToken(ctx context.Context, tx pgx.Tx, t *token, raw string) (time.Time, error) {
	expires, err := s.identity.HoldSession(ctx, tx, t.sessionID, t.userID)
	if errors.Is(err, identity.ErrNoSession) {
		return time.Time{}, apperr.NotFound()
	}
	if err != nil {
		return time.Time{}, err
	}
	if limit := time.Now().Add(tokenLife); limit.Before(expires) {
		expires = limit
	}
	if err := tx.QueryRow(ctx, joinSessionSQL, t.attachmentID, ids.New()).Scan(&t.fileID); err != nil {
		return time.Time{}, err
	}
	for _, statement := range []string{dropLeftLockSQL, finishLeftSQL} {
		if _, err := tx.Exec(ctx, statement, t.attachmentID, t.fileID); err != nil {
			return time.Time{}, err
		}
	}
	tab := uuid.NullUUID{UUID: t.tabID, Valid: t.tabID != uuid.Nil}
	if _, err := tx.Exec(ctx, closeInTabSQL, t.userID, t.sessionID, t.attachmentID, tab, closingGrace.Seconds()); err != nil {
		return time.Time{}, err
	}
	if _, err := tx.Exec(ctx, insertTokenSQL, t.id, hashOf(raw), t.userID, t.sessionID, t.attachmentID, t.fileID, t.viewedVersion, t.mode, expires,
		tab); err != nil {
		return time.Time{}, err
	}
	_, err = tx.Exec(ctx, closeOldestSQL, t.userID, openTokensPerPerson, closingGrace.Seconds())
	return expires, err
}

// Close ends one token of a person who leaves the file, after the engine's last save. It takes the
// token itself, because the same person may have the file open in another tab.
func (s *Service) Close(ctx context.Context, p identity.Principal, raw string) error {
	_, err := s.pool.Exec(ctx, `UPDATE office_tokens SET closing = true, expires_at = LEAST(expires_at, now() + make_interval(secs => $3))
		WHERE token_hash = $1 AND user_id = $2`, hashOf(raw), p.User.ID, closingGrace.Seconds())
	return err
}

// CloseItem is Close for an office item the person may still view. Without that right their token is
// refused already.
func (s *Service) CloseItem(ctx context.Context, p identity.Principal, meta identity.RequestMeta, pageID uuid.UUID, raw string) error {
	if _, err := s.pages.OfficeItem(ctx, identity.CallerFor(p, meta), pageID); err != nil {
		return err
	}
	return s.Close(ctx, p, raw)
}

const lookUpSQL = `SELECT t.id, t.user_id, t.session_id, t.attachment_id, t.file_id, COALESCE(t.viewed_version, 0), t.mode,
		t.expires_at <= now(), s.file_id IS DISTINCT FROM t.file_id, t.closing
	FROM office_tokens t LEFT JOIN office_sessions s ON s.attachment_id = t.attachment_id WHERE t.token_hash = $1`

// findToken looks a token up; false means Kenwerk never made it, or has forgotten it.
func (s *Service) findToken(ctx context.Context, raw string) (token, bool, error) {
	if len(raw) != tokenLength {
		return token{}, false, nil
	}
	var t token
	err := s.pool.QueryRow(ctx, lookUpSQL, hashOf(raw)).Scan(&t.id, &t.userID, &t.sessionID, &t.attachmentID, &t.fileID, &t.viewedVersion,
		&t.mode, &t.expired, &t.ended, &t.closing)
	if errors.Is(err, pgx.ErrNoRows) {
		return token{}, false, nil
	}
	return t, err == nil, err
}

// renameSession gives a file another name in the engine and lets its lock go; false means nobody has
// the file open. Its tokens stop counting towards the limit of their people.
func renameSession(ctx context.Context, tx pgx.Tx, attachmentID uuid.UUID) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE office_sessions SET file_id = $2, lock_value = NULL, lock_expires_at = NULL
		WHERE attachment_id = $1`, attachmentID, ids.New())
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	_, err = tx.Exec(ctx, "UPDATE office_tokens SET closing = true WHERE attachment_id = $1 AND NOT closing", attachmentID)
	return true, err
}

// CountOpen is how many documents people have open now.
func (s *Service) CountOpen(ctx context.Context) (int, error) {
	var open int
	err := s.pool.QueryRow(ctx, "SELECT count(DISTINCT attachment_id) FROM office_tokens WHERE NOT closing AND expires_at > now()").Scan(&open)
	return open, err
}

// Purge forgets tokens that expired, and the sessions of files nobody has open any more.
func (s *Service) Purge(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM office_tokens WHERE expires_at < now() - make_interval(secs => $1)", expiredTokensKept.Seconds()); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, "DELETE FROM office_sessions WHERE opened_at < now() - make_interval(secs => $1)", sessionsKept.Seconds())
	return err
}
