// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// maxListedHeld is how many files in quarantine the administration lists, the newest first.
const maxListedHeld = 200

// Held is a file in quarantine as the administration lists it (spec 111, D12). It holds what
// the audit log already shows an administrator about an upload, and nothing of the page.
type Held struct {
	ID           uuid.UUID `json:"id"`
	AttachmentID uuid.UUID `json:"attachment_id"`
	Filename     string    `json:"filename"`
	// Version is the first version of the file that holds this stored object.
	Version    int       `json:"version"`
	SpaceID    uuid.UUID `json:"space_id"`
	SpaceName  string    `json:"space_name"`
	UploadedBy uuid.UUID `json:"uploaded_by"`
	// UploaderName is empty for a person who has been removed.
	UploaderName string     `json:"uploader_name"`
	State        string     `json:"state"`
	Finding      string     `json:"finding"`
	Problem      string     `json:"problem"`
	Attempts     int        `json:"attempts"`
	QueuedAt     time.Time  `json:"queued_at"`
	ScannedAt    *time.Time `json:"scanned_at"`
	// Trashed says the file is in the trash of its space.
	Trashed bool `json:"trashed"`
}

// QuarantineCounts are how many files wait and how many were rejected, of all of them.
type QuarantineCounts struct {
	Pending  int `json:"pending"`
	Rejected int `json:"rejected"`
	// Stuck is how many of those that wait have waited longer than stuckAfter.
	Stuck int `json:"stuck"`
}

// stuckAfter is how long a file may wait before the administration counts it as needing
// attention: a working scanner takes seconds.
const stuckAfter = 15 * time.Minute

// Quarantined lists the files in quarantine, for callers that have checked that the person is
// an administrator.
func (s *Service) Quarantined(ctx context.Context) ([]Held, error) {
	rows, err := s.pool.Query(ctx, `SELECT q.id, q.attachment_id, a.filename, v.number, a.space_id, sp.name, v.uploaded_by,
			COALESCE(u.display_name, ''), q.state, q.finding, q.problem, q.attempts, q.queued_at, q.scanned_at, a.status = 'trashed'
		FROM file_quarantine q
		JOIN attachments a ON a.id = q.attachment_id
		JOIN LATERAL (SELECT number, uploaded_by FROM attachment_versions
			WHERE attachment_id = q.attachment_id AND object_key = q.object_key ORDER BY number LIMIT 1) v ON true
		JOIN spaces sp ON sp.id = a.space_id
		LEFT JOIN users u ON u.id = v.uploaded_by
		ORDER BY q.queued_at DESC, q.id LIMIT $1`, maxListedHeld)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Held, error) {
		var h Held
		err := r.Scan(&h.ID, &h.AttachmentID, &h.Filename, &h.Version, &h.SpaceID, &h.SpaceName, &h.UploadedBy,
			&h.UploaderName, &h.State, &h.Finding, &h.Problem, &h.Attempts, &h.QueuedAt, &h.ScannedAt, &h.Trashed)
		return h, err
	})
	if out == nil {
		out = []Held{}
	}
	return out, err
}

// CountQuarantined counts the files in quarantine.
func (s *Service) CountQuarantined(ctx context.Context) (QuarantineCounts, error) {
	var n QuarantineCounts
	err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state = $1), count(*) FILTER (WHERE state = $2),
			count(*) FILTER (WHERE state = $1 AND queued_at < now() - make_interval(secs => $3))
		FROM file_quarantine`, QuarantinePending, QuarantineRejected, stuckAfter.Seconds()).Scan(&n.Pending, &n.Rejected, &n.Stuck)
	return n, err
}

// ScanAgain puts a file in quarantine back in line for the scanner, now, whether it waits or
// was rejected: after the scanner was repaired, or got new signatures that no longer find what
// it found (D13). Nothing lets a file out but a scanner that passes it. For callers that have
// checked that the person is an administrator.
func (s *Service) ScanAgain(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var attachmentID uuid.UUID
		var before string
		// The tries keep counting: a scan that is still running was claimed at the count it saw,
		// so its verdict, which settle guards with that count, cannot land on this new request.
		err := tx.QueryRow(ctx, `UPDATE file_quarantine q SET state = $2, finding = '', problem = '',
				next_try_at = now(), scanned_at = NULL
			FROM file_quarantine old WHERE old.id = q.id AND q.id = $1
			RETURNING q.attachment_id, old.state`, id, QuarantinePending).Scan(&attachmentID, &before)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		return recordRequest(ctx, tx, c, attachmentID, before)
	})
}

func recordRequest(ctx context.Context, tx pgx.Tx, c identity.Caller, attachmentID uuid.UUID, before string) error {
	a, err := namedFile(ctx, tx, attachmentID)
	if err != nil {
		return err
	}
	return record(ctx, tx, c, "attachment.scan_requested", a, map[string]any{"was": before})
}
