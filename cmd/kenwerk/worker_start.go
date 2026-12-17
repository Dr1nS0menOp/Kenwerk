// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/backups"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/worker"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// openPatiently connects to url, trying again every openRetry until ctx ends: at the start of a
// machine the worker may come up before the database.
func openPatiently(ctx context.Context, url string, log *slog.Logger) (*pgxpool.Pool, error) {
	for {
		pool, err := db.Open(ctx, url)
		if err == nil {
			return pool, nil
		}
		log.Warn("the database cannot be reached yet; trying again", "error", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(openRetry):
		}
	}
}

// startWorker reads the settings and connects. done closes what it opened.
func startWorker(ctx context.Context, witnessOut io.Writer) (*workerDuties, func(), error) {
	cfg, general, err := config.Inspect(os.LookupEnv)
	if err != nil {
		return nil, nil, err
	}
	setup, err := readWorkerSetup(cfg, general, os.LookupEnv, pathExists)
	if err != nil {
		return nil, nil, err
	}
	migs, err := db.Migrations()
	if err != nil {
		return nil, nil, err
	}
	level := new(slog.LevelVar)
	level.Set(cfg.LogLevel)
	d := &workerDuties{cfg: cfg, setup: setup, id: uuid.New(), migs: migs, level: level, configured: cfg.LogLevel,
		taskKinds: worktask.ReleaseKinds(),
		log:       app.NewLogger(level), witness: slog.New(slog.NewJSONHandler(witnessOut, nil))}
	if d.app, err = openPatiently(ctx, cfg.DatabaseURL, d.log); err != nil {
		return nil, nil, err
	}
	done := d.app.Close
	d.ownerURL, err = ownerURL(cfg)
	switch {
	case errors.Is(err, errNoOwner):
		d.log.Warn("this worker holds no owner of the tables: it cannot migrate, back up or restore", "error", err)
	case err != nil:
		done()
		return nil, nil, err
	default:
		if d.owner, err = openPatiently(ctx, d.ownerURL, d.log); err != nil {
			done()
			return nil, nil, err
		}
		done = func() { d.owner.Close(); d.app.Close() }
	}
	d.backups = backups.NewService(d.app, settings.NewService(d.app, nil), nil, "")
	d.backuper = d.newBackuper()
	return d, done, nil
}

// newBackuper wires the backup to the console: it reports there, notes the backup for the
// checks before an upgrade, and reads the held floor from the worker's own file.
func (d *workerDuties) newBackuper() *worker.Backuper {
	address, _ := passwordApart(d.ownerURL)
	return &worker.Backuper{Folders: d.setup.folders, Runner: worker.ExecRunner{Hide: address}, OwnerURL: d.ownerURL,
		SplitPassword: passwordApart, Now: time.Now, Log: d.log,
		Note: func(ctx context.Context) error { return app.NoteBackup(ctx, d.app) },
		Report: func(ctx context.Context, r worker.Result) error {
			message := ""
			if !r.OK {
				message = "failed while " + r.Step
			}
			return d.backups.ReportRun(ctx, backups.Report{Name: r.Name, Reason: r.Reason, StartedAt: r.Started,
				OK: r.OK, SizeBytes: r.SizeBytes, Message: message})
		},
		HeldFloor: func() (int, error) { return backups.HeldKeep(d.setup.folders.Held) },
		Platform:  d.setup.platform,
	}
}

// cmdWorkerRun runs the worker's rounds until it is asked to stop, then leaves its row and
// exits 0 (spec 118, D20). The lines an operator acts on go to stdout at every level.
func cmdWorkerRun(ctx context.Context, stdout io.Writer) error {
	d, done, err := startWorker(ctx, stdout)
	if err != nil {
		return err
	}
	defer done()
	d.log.Info("the worker runs: backing up on the console's schedule, or on its own while the console cannot answer",
		"interval", d.setup.interval.String(), "keep", d.setup.keep, "platform", d.setup.platform, "worker", d.id.String())
	loop := &worker.Loop{Duties: d, Log: d.log, Say: func(line string) { d.witness.Info(line) },
		Interval: d.setup.interval, Keep: d.setup.keep, Now: time.Now}
	loop.Run(ctx)
	if d.owner != nil {
		leaveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := worker.Leave(leaveCtx, d.owner, d.id); err != nil && !worker.IsMissingTable(err) {
			return fmt.Errorf("the worker stopped but could not remove its row: %w", err)
		}
	}
	d.log.Info("the worker stopped")
	return nil
}

// cmdWorkerOnce makes one backup and exits with its result: `docker compose run --rm backup
// once`.
func cmdWorkerOnce(ctx context.Context, stdout io.Writer) error {
	d, done, err := startWorker(ctx, stdout)
	if err != nil {
		return err
	}
	defer done()
	return d.backupOnce(ctx)
}

// backupOnce makes one backup by hand. A backup that was made and noted but could not be reported to
// the console is a backup, and it is what an upgrade waits for, so it ends well; the log has said
// that the console was not told.
func (d *workerDuties) backupOnce(ctx context.Context) error {
	err := d.Backup(ctx, backups.ReasonManual, d.setup.keep)
	if errors.Is(err, worker.ErrNotReported) {
		return nil
	}
	return err
}
