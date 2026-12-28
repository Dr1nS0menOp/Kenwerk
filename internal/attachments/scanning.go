// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/storage"
	"github.com/kenwerk/kenwerk/internal/virusscan"
)

// Scanning is the virus scanner the worker asks (spec 111). Without a Client no scanner is
// configured, and files that wait keep waiting.
type Scanning struct {
	Client *virusscan.Client
	// Limits are what the scanner scans of one file; a file past them is never sent (D18).
	Limits virusscan.Limits
	// TempDir holds a file while it is checked and sent.
	TempDir string
	// Timeout bounds one file: the check, connecting, sending and the verdict.
	Timeout time.Duration
	Log     *slog.Logger
}

// UseScanner sets the scanner. The wiring calls it once, before the worker starts.
func (s *Service) UseScanner(sc Scanning) { s.scanning = sc }

// scannerActor is who the audit log names for a verdict.
const scannerActor = "virus-scanner"

// scanRound bounds one run of the task, far inside the lease of a periodic task, so a long
// queue is worked off in rounds and never by two workers at once.
const scanRound = 4 * time.Minute

// claimMargin is how long past its timeout a claimed file stays claimed, so a worker that
// stopped in the middle of a scan leaves it to the next one.
const claimMargin = time.Minute

// The waits after a try without a verdict: one minute, doubled each time, at most an hour.
const (
	firstRetry = time.Minute
	lastRetry  = time.Hour
)

// releaseBatch is how many waiting files one run releases after the part was turned off.
const releaseBatch = 100

// waiting is a file the worker claimed for a scan.
type waiting struct {
	id       uuid.UUID
	key      string
	attempts int
}

// ScanWaiting is the worker's task (spec 111): it scans the files that wait and are due, one
// at a time, until none is due or the round ends. While the part is off it releases what
// still waits instead, because no file is scanned then (D8). Files a scanner rejected stay
// rejected either way.
func (s *Service) ScanWaiting(ctx context.Context) error {
	on, err := scanningOn(ctx, s.pool)
	if err != nil {
		return err
	}
	if !on {
		return s.releaseUnscanned(ctx)
	}
	if s.scanning.Client == nil {
		return nil
	}
	for end := time.Now().Add(scanRound); time.Now().Before(end); {
		w, found, err := s.claimDue(ctx)
		if err != nil || !found {
			return err
		}
		if err := s.scanOne(ctx, w); err != nil {
			return err
		}
	}
	return nil
}

// claimDue takes the file that has waited longest of those that are due, and marks it
// claimed until its scan can no longer be running.
func (s *Service) claimDue(ctx context.Context) (waiting, bool, error) {
	var w waiting
	err := s.pool.QueryRow(ctx, `UPDATE file_quarantine SET next_try_at = now() + make_interval(secs => $1), attempts = attempts + 1
		WHERE id = (SELECT id FROM file_quarantine WHERE state = $2 AND next_try_at <= now()
			ORDER BY next_try_at, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, object_key, attempts`, (s.scanning.Timeout+claimMargin).Seconds(), QuarantinePending).
		Scan(&w.id, &w.key, &w.attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, false, nil
	}
	return w, err == nil, err
}

// errMissing means the stored object of a waiting file is gone.
var errMissing = errors.New("attachments: the stored file is missing")

func (s *Service) scanOne(ctx context.Context, w waiting) error {
	verdict, err := s.scanStored(ctx, w.key)
	switch {
	case err != nil:
		return s.noteNoVerdict(ctx, w, err)
	case verdict.Clean:
		return s.settle(ctx, w, verdictPassed, "")
	}
	return s.settle(ctx, w, verdictRejected, verdict.Finding)
}

// scanStored checks a stored object against the limits and sends it to the scanner, past the
// gate, within the timeout.
func (s *Service) scanStored(ctx context.Context, key string) (virusscan.Verdict, error) {
	scanCtx, cancel := context.WithTimeout(ctx, s.scanning.Timeout)
	defer cancel()
	f, err := s.raw.Open(scanCtx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return virusscan.Verdict{}, errMissing
	}
	if err != nil {
		return virusscan.Verdict{}, err
	}
	defer func() { _ = f.Close() }() // only read from; nothing is lost
	checked, err := s.scanning.Limits.Inspect(scanCtx, f, s.scanning.TempDir)
	if err != nil {
		return virusscan.Verdict{}, err
	}
	// A copy left behind when removing it fails is taken by the sweep of temporary files.
	defer func() { _ = checked.Close() }()
	return s.scanning.Client.Scan(scanCtx, checked.Reader())
}

// noteNoVerdict keeps the file waiting, says why in words of our own, and sets when it is
// tried again (D7). A file the scanner cannot scan as it is set up is not tried again by itself:
// it waits for an administrator to raise the limits and ask again, or to turn the part off
// (D18). The error itself goes to the log, for the operator.
func (s *Service) noteNoVerdict(ctx context.Context, w waiting, cause error) error {
	problem := problemOf(cause)
	untilAsked := problem == ProblemTooLarge || problem == ProblemCannotInspect
	if s.scanning.Log != nil {
		s.scanning.Log.Warn("virus scanner gave no verdict; the file waits", "quarantine", w.id, "attempt", w.attempts, "problem", problem, "error", cause)
	}
	_, err := s.pool.Exec(ctx, `UPDATE file_quarantine SET problem = $2,
			next_try_at = CASE WHEN $6 THEN 'infinity'::timestamptz ELSE now() + make_interval(secs => $3) END
		WHERE id = $1 AND state = $4 AND attempts = $5`, w.id, problem, retryAfter(w.attempts).Seconds(), QuarantinePending, w.attempts, untilAsked)
	return err
}

// The kinds of try without a verdict, as codes the screen translates (spec 111, D7).
const (
	ProblemMissing     = "missing"
	ProblemTimeout     = "timeout"
	ProblemUnclear     = "unclear"
	ProblemUnreachable = "unreachable"
	ProblemNoVerdict   = "no_verdict"
	// ProblemTooLarge and ProblemCannotInspect are files the scanner cannot scan as it is set
	// up: past its limits, or holding an archive that cannot be read through (D18).
	ProblemTooLarge      = "too_large"
	ProblemCannotInspect = "cannot_inspect"
)

// problemOf says what kind of try gave no verdict, never with an address or the scanner's own
// words.
func problemOf(cause error) string {
	var netErr net.Error
	switch {
	case errors.Is(cause, virusscan.ErrTooLarge):
		return ProblemTooLarge
	case errors.Is(cause, virusscan.ErrCannotInspect):
		return ProblemCannotInspect
	case errors.Is(cause, errMissing):
		return ProblemMissing
	case errors.Is(cause, context.DeadlineExceeded), errors.As(cause, &netErr) && netErr.Timeout():
		return ProblemTimeout
	case errors.Is(cause, virusscan.ErrUnclear):
		return ProblemUnclear
	case errors.As(cause, &netErr):
		return ProblemUnreachable
	}
	return ProblemNoVerdict
}

// retryAfter is the wait after a number of tries without a verdict.
func retryAfter(attempts int) time.Duration {
	wait := firstRetry
	for i := 1; i < attempts && wait < lastRetry; i++ {
		wait *= 2
	}
	return min(wait, lastRetry)
}

// The verdicts that end a wait, each with its audit action.
const (
	verdictPassed   = "attachment.scan_passed"
	verdictRejected = "attachment.scan_rejected"
	verdictSkipped  = "attachment.scan_skipped"
)

// settle records a verdict in one transaction: a file that passed leaves the quarantine, a
// rejected one stays in it for good, with what was found. A file that someone asked to scan
// again in the meantime is left to that new scan.
func (s *Service) settle(ctx context.Context, w waiting, action, finding string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var attachmentID uuid.UUID
		var err error
		if action == verdictPassed {
			err = tx.QueryRow(ctx, `DELETE FROM file_quarantine WHERE id = $1 AND state = $2 AND attempts = $3
				RETURNING attachment_id`, w.id, QuarantinePending, w.attempts).Scan(&attachmentID)
		} else {
			err = tx.QueryRow(ctx, `UPDATE file_quarantine SET state = $4, finding = $5, problem = '', scanned_at = now()
				WHERE id = $1 AND state = $2 AND attempts = $3 RETURNING attachment_id`,
				w.id, QuarantinePending, w.attempts, QuarantineRejected, finding).Scan(&attachmentID)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if action == verdictPassed {
			if err := s.filesLetOut(ctx, tx, []uuid.UUID{attachmentID}); err != nil {
				return err
			}
		}
		return recordVerdict(ctx, tx, attachmentID, action, map[string]any{"finding": finding})
	})
}

// recordVerdict writes the audit event and the outbox event of a verdict, in its transaction.
func recordVerdict(ctx context.Context, tx pgx.Tx, attachmentID uuid.UUID, action string, details map[string]any) error {
	a, err := namedFile(ctx, tx, attachmentID)
	if err != nil {
		return err
	}
	if details["finding"] == "" {
		delete(details, "finding")
	}
	return record(ctx, tx, identity.SystemCaller(scannerActor), action, a, details)
}

// releaseUnscanned lets out the files that still wait while the part is off, a batch per run,
// each with an audit event: with the part off no file is scanned, so these are no different
// from any other (D8).
func (s *Service) releaseUnscanned(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `DELETE FROM file_quarantine WHERE id IN (SELECT id FROM file_quarantine WHERE state = $1
			ORDER BY queued_at, id LIMIT $2 FOR UPDATE SKIP LOCKED) RETURNING attachment_id`, QuarantinePending, releaseBatch)
		if err != nil {
			return err
		}
		released, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		if err := s.filesLetOut(ctx, tx, released); err != nil {
			return err
		}
		for _, id := range released {
			if err := recordVerdict(ctx, tx, id, verdictSkipped, map[string]any{}); err != nil {
				return err
			}
		}
		return nil
	})
}
