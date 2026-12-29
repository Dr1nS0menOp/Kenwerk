// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// The settling of an import job that did not end well: one a stopped worker left running, one that
// was cut short, or one that failed (spec 119, D49). The jobs module calls it in the transaction that
// fails the job, so the run never stays reading or running, with its upload, after its job is gone.
// A job whose run moved on, or that is not the run's job, changes nothing, so the end a handler wrote
// itself stays.

// Reasons a run settled this way gives in its report.
const (
	stoppedCarryOut  = "The import stopped before it ended. Start it again to go on where it stopped."
	stoppedSiteWrite = "The import stopped before it ended. Give a token and start it again to go on where it stopped."
	stoppedRead      = "The file was not read to its end, so the upload was removed. Upload it again."
	stoppedImport    = "The import stopped before it ended, so the upload was removed. Upload it again."
)

// errJobStopped is the cause of an end that a settled job is given: the job did not end by itself.
var errJobStopped = errors.New("exchange: the job of the import did not end")

// settleCarryOut ends the run of carry-out job j as failed. An import from Confluence keeps its
// upload, so it can go on where it stopped (D8) until the clean-up takes it; any other import cannot
// go on, so its upload goes at once.
func (s *Service) settleCarryOut(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
	run, found, err := s.lockOwnedRun(ctx, tx, j, importRunning)
	if err != nil || !found {
		return err
	}
	result := run.Report
	end := endsCarryOut(importFailed, errJobStopped)
	result.Reason = stoppedImport
	switch {
	case run.Source == SourceSite:
		result.Reason = stoppedSiteWrite
	case run.Kind == KindConfluence:
		result.Reason = stoppedCarryOut
	default:
		end = end.withoutUpload()
	}
	return s.settleEnd(ctx, tx, j, run, &result, end)
}

// settleRead ends the run of read job j: a count goes back to the report it had, as a count that
// failed does (D45), and a first read ends failed without its upload, which nothing can carry out.
func (s *Service) settleRead(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
	run, found, err := s.lockOwnedRun(ctx, tx, j, importReading)
	if err != nil || !found {
		return err
	}
	if isRecount(run) {
		return s.settleEnd(ctx, tx, j, run, earlierReport(run), endsRead(importReady, errJobStopped))
	}
	result := emptyResult()
	result.Reason = stoppedRead
	return s.settleEnd(ctx, tx, j, run, result, endsRead(importFailed, errJobStopped).withoutUpload())
}

// lockOwnedRun locks the run of job j in tx when it is in state and j owns it, and reads it. found is
// false when there is no such run: the run moved on, or another job has it.
func (s *Service) lockOwnedRun(ctx context.Context, tx pgx.Tx, j jobs.Job, state string) (ImportRun, bool, error) {
	var in importPayload
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return ImportRun{}, false, fmt.Errorf("exchange: read the job of an import: %w", err)
	}
	if locked, err := lockRun(ctx, tx, in.RunID, forWrite); err != nil || !locked {
		return ImportRun{}, false, err
	}
	run, err := scanImport(tx.QueryRow(ctx, `SELECT `+importColumns+` FROM import_runs WHERE id = $1 AND state = $2 AND `+ownedBy("$3"),
		in.RunID, state, j.ID))
	if apperr.IsNotFound(err) {
		return ImportRun{}, false, nil
	}
	return run, err == nil, err
}

// settleEnd writes the end of a settled run in tx and, when the upload goes with it, removes the upload
// before the transaction commits, as the clean-up of uploads does: a removal that fails leaves the run
// and the job as they were, for the next try.
func (s *Service) settleEnd(ctx context.Context, tx pgx.Tx, j jobs.Job, run ImportRun, result *ImportResult, end importEnd) error {
	ended, err := s.writeEnd(ctx, tx, j, run, result, end)
	if err != nil || !ended || !end.dropUpload || run.objectKey == "" {
		return err
	}
	if err := s.store.Delete(ctx, run.objectKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
		return fmt.Errorf("exchange: remove the upload of import %s: %w", run.ID, err)
	}
	return nil
}
