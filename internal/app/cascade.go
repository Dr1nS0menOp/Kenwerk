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

// noteCascadeSwitch lets k seal every secret in both layers once the installation switched (D16).
// Once it did, the database is not asked again: the switch is never undone.
func noteCascadeSwitch(ctx context.Context, pool *pgxpool.Pool, k *keys.Keyring) error {
	if k.SealsInCascade() {
		return nil
	}
	switched, err := cascadeWritten(ctx, pool)
	if err != nil || !switched {
		return err
	}
	k.SealInCascadeFromNowOn()
	return nil
}

// watchCascadeSwitch runs on every node, since every node seals secrets: it asks once a
// heartbeat until the installation switched, and then stops.
func (a *App) watchCascadeSwitch(ctx context.Context) {
	for {
		if err := noteCascadeSwitch(ctx, a.pool, a.keyring); err != nil && ctx.Err() == nil {
			a.log.Warn("asking whether secrets go in both layers failed", "error", err)
		}
		if a.keyring.SealsInCascade() {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(heartbeatEvery):
		}
	}
}

// encryptionState is what the encrypted store asks the installation.
func encryptionState(pool *pgxpool.Pool) storage.EncryptionState {
	return storage.EncryptionState{
		EveryFileEncrypted: func(ctx context.Context) (bool, error) { return storageAllEncrypted(ctx, pool) },
		WriteCascade:       func(ctx context.Context) (bool, error) { return cascadeWritten(ctx, pool) },
	}
}

// moveToCascade is the job of D15 and D16.
func (a *App) moveToCascade(ctx context.Context) error {
	return a.moveToCascadeWithin(ctx, cascadeRunBudget)
}

// moveSecretsToCascade seals every secret of one layer again in both (D16). Unlike the files it
// looks at every secret on every run and never stops for good: a node learns of the switch up
// to a heartbeat late, and may write a secret in one layer meanwhile. Secrets are few and small,
// so a pass is cheap. A value of another key is left to `kenwerk key reseal`, so two nodes
// that hold different keys while a key is replaced never seal the same value back and forth.
func (a *App) moveSecretsToCascade(ctx context.Context, budget time.Duration) error {
	if err := noteCascadeSwitch(ctx, a.pool, a.keyring); err != nil {
		return err
	}
	r := resealer{pool: a.pool, keyring: a.keyring, deadline: time.Now().Add(budget),
		outOfDate: func(sealed []byte) bool { return !keys.Cascaded(sealed) }}
	for _, c := range sealedColumns {
		if err := r.column(ctx, c); err != nil {
			return err
		}
		if r.stop() {
			return a.addSecretsMoved(ctx, r.rep.Values)
		}
	}
	if r.rep.Skipped > 0 {
		a.log.Warn("secrets that do not open stay in one layer; run kenwerk key check", "secrets", r.rep.Skipped)
	}
	return a.finishSecretsPass(ctx, r.rep)
}

// addSecretsMoved records secrets a run moved before its time was up.
func (a *App) addSecretsMoved(ctx context.Context, moved int) error {
	if _, err := a.pool.Exec(ctx, "UPDATE storage_state SET secrets_moved = secrets_moved + $1", moved); err != nil {
		return fmt.Errorf("app: save the progress of secrets: %v", err)
	}
	return nil
}

// finishSecretsPass records a pass that looked at every secret.
func (a *App) finishSecretsPass(ctx context.Context, rep ResealReport) error {
	if _, err := a.pool.Exec(ctx, `UPDATE storage_state SET secrets_moved = secrets_moved + $1, secrets_left = $2,
		secrets_checked_at = now()`, rep.Values, rep.Skipped); err != nil {
		return fmt.Errorf("app: save the progress of secrets: %v", err)
	}
	return nil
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

// moveToCascadeWithin is one run with its own budget, for the secrets and then for the files.
// Like the encryption job the files go on from where the last run stopped, in name order, and
// a run always moves at least one file. A pass from the first file that moved nothing and
// skipped nothing records that every file is in the cascade, and the files are done for good.
func (a *App) moveToCascadeWithin(ctx context.Context, budget time.Duration) error {
	written, err := cascadeWritten(ctx, a.pool)
	if err != nil || !written {
		return err
	}
	if err := a.moveSecretsToCascade(ctx, budget); err != nil {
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
			a.log.Warn("stored files that do not open stay out of the cascade; run kenwerk key check", "files", run.skipped)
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
// open is left as it is and counted, for "kenwerk key check" to name.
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
