// SPDX-License-Identifier: Apache-2.0

package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// The move of stored files into the cascade of spec 112 (D15): one run of at most a minute
// every five minutes, at most 32 MiB of stored files a second, so a large store moves over days
// without taking the disk from the people using it.
const (
	cascadeRunBudget      = time.Minute
	cascadeEvery          = 5 * time.Minute
	cascadeBytesPerSecond = 32 << 20
)

// cascadeWritten says whether new files go in the cascade: from the switch of spec 112 on, when
// no node that cannot read it runs any more (D8, D15).
func cascadeWritten(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	switched, _, err := audit.Switched(ctx, pool)
	return switched, err
}

// encryptionState is what the encrypted store asks the installation.
func encryptionState(pool *pgxpool.Pool) storage.EncryptionState {
	return storage.EncryptionState{
		EveryFileEncrypted: func(ctx context.Context) (bool, error) { return storageAllEncrypted(ctx, pool) },
		WriteCascade:       func(ctx context.Context) (bool, error) { return cascadeWritten(ctx, pool) },
	}
}

// moveFilesToCascade is the job of D15.
func (a *App) moveFilesToCascade(ctx context.Context) error {
	return a.moveFilesToCascadeWithin(ctx, cascadeRunBudget)
}

// cascadeRun is one run of the move: where it is and what it did.
type cascadeRun struct {
	cursor  string
	seen    int64
	moved   int64
	skipped int64
	bytes   int64
	started time.Time
	// fromStart is true for a run that begins a pass at the first file.
	fromStart bool
}

// pace waits so the run moves at most cascadeBytesPerSecond.
func (r *cascadeRun) pace(ctx context.Context) error {
	due := time.Duration(float64(r.bytes) / cascadeBytesPerSecond * float64(time.Second))
	wait := due - time.Since(r.started)
	if wait <= 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}

// moveFilesToCascadeWithin is one run with its own budget. Like the encryption job it goes on
// from where the last run stopped, in name order, and always moves at least one file. A pass
// from the first file that moved nothing and skipped nothing records that every file is in the
// cascade, and the job stops for good.
func (a *App) moveFilesToCascadeWithin(ctx context.Context, budget time.Duration) error {
	written, err := cascadeWritten(ctx, a.pool)
	if err != nil || !written {
		return err
	}
	run, done, err := a.startCascadeRun(ctx)
	if err != nil || done {
		return err
	}
	listed, err := a.encrypted.List(ctx)
	if err != nil {
		return err
	}
	slices.SortFunc(listed, func(x, y storage.Listed) int { return cmp.Compare(x.Key, y.Key) })
	finished, err := a.moveListed(ctx, &run, listed, run.started.Add(budget))
	if err != nil || !finished {
		return err
	}
	return a.finishCascadePass(ctx, run, len(listed))
}

// startCascadeRun reads where the last run stopped. done is true once every file was found in
// the cascade.
func (a *App) startCascadeRun(ctx context.Context) (cascadeRun, bool, error) {
	run := cascadeRun{started: time.Now()}
	var allAt *time.Time
	if err := a.pool.QueryRow(ctx, "SELECT cascade_cursor, cascade_seen, cascade_all_at FROM storage_state").
		Scan(&run.cursor, &run.seen, &allAt); err != nil {
		return run, false, fmt.Errorf("app: cascade cursor: %v", err)
	}
	run.fromStart = run.cursor == ""
	if run.fromStart {
		run.seen = 0
	}
	return run, allAt != nil, nil
}

// moveListed moves the files after the cursor until the deadline, and says whether the pass got
// to the end. When the time is up it records where it stopped.
func (a *App) moveListed(ctx context.Context, run *cascadeRun, listed []storage.Listed, deadline time.Time) (bool, error) {
	for _, f := range listed {
		if f.Key <= run.cursor {
			continue
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if run.seen > 0 && run.moved+run.skipped > 0 && time.Now().After(deadline) {
			return false, a.saveCascadeProgress(ctx, *run, int64(len(listed)))
		}
		run.cursor = f.Key
		run.seen++
		if err := a.moveOneFile(ctx, run, f); err != nil {
			return false, err
		}
	}
	return true, nil
}

// finishCascadePass records a pass that got to the end. A pass from the first file that moved
// and skipped nothing records that every file is in the cascade.
func (a *App) finishCascadePass(ctx context.Context, run cascadeRun, files int) error {
	run.cursor = ""
	if err := a.saveCascadeProgress(ctx, run, int64(files)); err != nil {
		return err
	}
	if !run.fromStart || run.moved > 0 || run.skipped > 0 {
		if run.skipped > 0 {
			a.log.Warn("stored files that do not open stay out of the cascade; run kenwerk keys check", "files", run.skipped)
		}
		return nil // the next pass, from the first file, confirms that nothing is left
	}
	if _, err := a.pool.Exec(ctx, "UPDATE storage_state SET cascade_all_at = now() WHERE cascade_all_at IS NULL"); err != nil {
		return fmt.Errorf("app: record the cascade: %v", err)
	}
	return audit.RecordStandalone(ctx, a.pool, audit.Event{ActorType: audit.ActorSystem, ActorID: "worker",
		Action: "storage.cascade_all", ObjectType: "storage", Result: audit.ResultSuccess,
		Details: map[string]any{"files": files}})
}

// moveOneFile moves one file into the cascade, at the pace of the run. A file that does not
// open is left as it is and counted, for "kenwerk keys check" to name.
func (a *App) moveOneFile(ctx context.Context, run *cascadeRun, f storage.Listed) error {
	moved, err := a.encrypted.MoveToCascade(ctx, f.Key)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		return nil // deleted while this pass ran
	case errors.Is(err, storage.ErrUnreadable), errors.Is(err, storage.ErrNotEncrypted), errors.Is(err, keys.ErrNoKey):
		run.skipped++
		return nil
	case err != nil:
		return fmt.Errorf("app: move %s into the cascade: %w", f.Key, err)
	case !moved:
		return nil
	}
	run.moved++
	run.bytes += f.Size
	return run.pace(ctx)
}

// saveCascadeProgress records where the move stopped and how far the pass got.
func (a *App) saveCascadeProgress(ctx context.Context, run cascadeRun, total int64) error {
	_, err := a.pool.Exec(ctx, `UPDATE storage_state SET cascade_cursor = $1, cascade_seen = $2, cascade_total = $3,
		cascade_moved = cascade_moved + $4`, run.cursor, run.seen, total, run.moved)
	if err != nil {
		return fmt.Errorf("app: save the cascade progress: %v", err)
	}
	return nil
}
