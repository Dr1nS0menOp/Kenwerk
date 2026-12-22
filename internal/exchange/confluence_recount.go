// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// countFailed is what the report says when it could not be made again and the earlier one stays.
const countFailed = "The report could not be counted again, so the earlier report stays."

// RecountReport reads the backup of an import again, with the choices stored for it, so that the
// report says how many pages stay closed to the administrator before the run (spec 119, D45). The
// run goes back to reading while the worker does it, which also keeps the choices from changing
// under it, and ends ready as before. Only an administrator who made the import may ask, and only
// a run that is ready, because any other has a run of its own that the report would disturb.
func (s *Service) RecountReport(ctx context.Context, c identity.Caller, id uuid.UUID) (ImportRun, error) {
	if err := s.requireAdministrator(ctx, c); err != nil {
		return ImportRun{}, err
	}
	var run ImportRun
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		locked, err := scanImport(tx.QueryRow(ctx, `SELECT `+importColumns+` FROM import_runs WHERE id = $1 AND created_by = $2 FOR UPDATE`, id, c.UserID))
		if err != nil {
			return err
		}
		live, err := s.jobs.LiveForRun(ctx, tx, readJobKind(locked), id)
		if err != nil {
			return err
		}
		if !countable(locked, live) {
			return apperr.Conflict("import_not_ready", "This report cannot be counted again now.")
		}
		run, err = s.startRecount(ctx, tx, c, locked)
		return err
	})
	return run, err
}

// countable says whether a run may have its report made again: an import from Confluence whose
// upload is still there and whose report was made once, that is ready, or that is reading for a
// count whose job is gone and that nothing else would ever end (D45).
func countable(run ImportRun, readJobIsLive bool) bool {
	stuck := run.State == importReading && !readJobIsLive
	return run.Kind == KindConfluence && (run.State == importReady || stuck) && run.objectKey != "" && run.Report.Confluence != nil
}

// startRecount sends the run back to reading and queues the job, in the transaction that holds
// the row.
func (s *Service) startRecount(ctx context.Context, tx pgx.Tx, c identity.Caller, run ImportRun) (ImportRun, error) {
	var err error
	if run.JobID, err = s.jobs.Enqueue(ctx, tx, readJobKind(run), importPayload{RunID: run.ID}, c.UserID); err != nil {
		return run, err
	}
	// The count's job is the one that may write the run now (D49).
	if _, err := tx.Exec(ctx, `UPDATE import_runs SET state = $2, job_id = $3 WHERE id = $1`, run.ID, importReading, run.JobID); err != nil {
		return run, err
	}
	if _, err := audit.Record(ctx, tx, c.Event("import.recount", "import", run.ID.String(), "", map[string]any{"import": run.ID, "job": run.JobID})); err != nil {
		return run, err
	}
	if _, err := outbox.Enqueue(ctx, tx, "import.recount", map[string]any{"import_id": run.ID}); err != nil {
		return run, err
	}
	run.State = importReading
	return run, nil
}

// readJobKind is the kind of job that reads the backup or the snapshot of a run.
func readJobKind(run ImportRun) string {
	if run.Source == SourceSite {
		return JobKindSiteRead
	}
	return JobKindImportRead
}

// isRecount says whether a job reads a backup that was read before. The first read of a run has
// no report yet.
func isRecount(run ImportRun) bool { return run.Report.Confluence != nil }

// keepReport ends a count that failed: the run is ready again with the report it had, the
// accounts it listed and its upload, none of which a failure of a second read may cost. The
// failure is a warning on the report and the error of the job.
func (s *Service) keepReport(ctx context.Context, j jobs.Job, run ImportRun, cause error) error {
	_, err := s.endImport(ctx, j, run, earlierReport(run), endsRead(importReady, cause))
	return err
}

// earlierReport is the report a run had before a count that failed, with a warning that says so.
func earlierReport(run ImportRun) *ImportResult {
	earlier := run.Report
	if len(earlier.Warnings) < maxWarnings && !slices.Contains(earlier.Warnings, countFailed) {
		earlier.Warnings = append(earlier.Warnings[:len(earlier.Warnings):len(earlier.Warnings)], countFailed)
	}
	return &earlier
}
