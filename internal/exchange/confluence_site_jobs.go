// SPDX-License-Identifier: Apache-2.0

package exchange

// What the jobs module tells the import about a job that writes a space read from a site. A worker
// that stops, such as at an upgrade, does not end such a write: it goes on by itself with the token
// it has, a few times, and then asks for one again.

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/jobs"
)

// settleSiteWrite is told of a write that a stopped worker left, or that failed. While its token is
// there, it goes on in a fresh job up to maxResumes times; any other ends as a write of a backup
// does, with its token wiped. A run that its job ended itself is left as it is.
func (s *Service) settleSiteWrite(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
	run, found, err := s.lockOwnedRun(ctx, tx, j, importRunning)
	if err != nil || !found {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE import_connections SET resumes = resumes + 1 WHERE id = $1 AND for_write AND resumes < $2`, run.ID, maxResumes)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return s.settleCarryOut(ctx, tx, j)
	}
	next, err := s.jobs.EnqueueIn(ctx, tx, JobKindSiteWrite, importPayload{RunID: run.ID}, callerOf(run.createdBy, j), resumeRest)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE import_runs SET job_id = $2 WHERE id = $1`, run.ID, next)
	return err
}

// retrySiteWrite refuses to put a failed job that wrote a site back in the queue when its run is
// over, or goes on in another job (spec 119, D49).
func (s *Service) retrySiteWrite(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
	var in importPayload
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return nil
	}
	if locked, err := lockRun(ctx, tx, in.RunID, forWrite); err != nil || !locked {
		return err
	}
	running, goesOn, err := runOfRetriedJob(ctx, tx, in.RunID, importRunning, JobKindSiteWrite, j.ID)
	if err != nil {
		return err
	}
	if !running || goesOn {
		return apperr.Conflict("site_write_over", "This import is over, or goes on in another job, so this job is not put back.")
	}
	_, err = tx.Exec(ctx, `UPDATE import_runs SET job_id = $2 WHERE id = $1`, in.RunID, j.ID)
	return err
}
