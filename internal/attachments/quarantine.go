// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// The states of a file in quarantine (spec 111). A file that passed the scanner has no state:
// it leaves the quarantine.
const (
	QuarantinePending  = "pending"
	QuarantineRejected = "rejected"
)

// gatedStore is the store as this package reads files from it: a stored object that waits for
// the virus scanner, or that the scanner rejected, is never opened (spec 111, D5). Every way of
// reading a file of a page goes through it: a download, an image in a page, a version, a zip,
// an export, a public site, a preview, a template. Only the scanner and a copy that carries the
// quarantine along read past it, through Service.raw.
type gatedStore struct {
	storage.Store
	pool *pgxpool.Pool
}

// Open refuses an object in quarantine, then opens it.
func (g gatedStore) Open(ctx context.Context, key string) (io.ReadSeekCloser, error) {
	var state string
	err := g.pool.QueryRow(ctx, "SELECT state FROM file_quarantine WHERE object_key = $1", key).Scan(&state)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return g.Store.Open(ctx, key)
	case err != nil:
		return nil, err
	case state == QuarantineRejected:
		return nil, errRejected()
	}
	return nil, errBeingScanned()
}

// errBeingScanned and errRejected answer a read of a file in quarantine. They are "not found",
// so every exporter that leaves out a missing file leaves this one out too, and each says why.
func errBeingScanned() error {
	return &apperr.Error{Kind: apperr.KindNotFound, Code: "file_being_scanned",
		Message: "This file is being checked for viruses. It opens once the check has passed."}
}

func errRejected() error {
	return &apperr.Error{Kind: apperr.KindNotFound, Code: "file_rejected",
		Message: "The virus scanner rejected this file. It cannot be opened."}
}

// scanningOn reports whether new files wait for the scanner: the experimental part is on. A
// scanner that is not configured or not answering changes nothing here (spec 111, D7): files
// then wait, and the administration says why.
func scanningOn(ctx context.Context, q db.Querier) (bool, error) {
	v, err := features.ExperimentalIn(ctx, q)
	if err != nil {
		return false, err
	}
	return slices.Contains(v.On, features.ExperimentalVirusScanner), nil
}

// quarantineNew puts a stored object that just became a version in quarantine, inside the
// transaction that adds it, when files wait for the scanner.
func quarantineNew(ctx context.Context, tx pgx.Tx, attachmentID uuid.UUID, key string) error {
	on, err := scanningOn(ctx, tx)
	if err != nil || !on {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO file_quarantine (id, object_key, attachment_id, state) VALUES ($1, $2, $3, $4)`,
		ids.New(), key, attachmentID, QuarantinePending)
	return err
}

// carryQuarantine gives a copy the state of what it was copied from, inside the transaction
// that adds the copy: a copy of a file that waits waits too and is scanned itself, and a copy
// of a rejected file is rejected (spec 111, D9).
func carryQuarantine(ctx context.Context, tx pgx.Tx, fromKey, toKey string, attachmentID uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO file_quarantine (id, object_key, attachment_id, state, finding, scanned_at)
		SELECT $1, $2, $3, state, finding, scanned_at FROM file_quarantine WHERE object_key = $4`,
		ids.New(), toKey, attachmentID, fromKey)
	return err
}

// namedFile reads what the audit log names a file by, also for a file in the trash.
func namedFile(ctx context.Context, q db.Querier, id uuid.UUID) (Attachment, error) {
	a := Attachment{ID: id}
	err := q.QueryRow(ctx, "SELECT page_id, space_id, filename FROM attachments WHERE id = $1", id).Scan(&a.PageID, &a.SpaceID, &a.Filename)
	return a, err
}

// forgetQuarantine drops the state of a stored object that no version of its file holds any
// more, inside the transaction that removed the last such version.
func forgetQuarantine(ctx context.Context, tx pgx.Tx, attachmentID uuid.UUID, key string) error {
	_, err := tx.Exec(ctx, `DELETE FROM file_quarantine WHERE object_key = $1
		AND NOT EXISTS (SELECT 1 FROM attachment_versions WHERE attachment_id = $2 AND object_key = $1)`, key, attachmentID)
	return err
}
