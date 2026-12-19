// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/backups"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/events"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/version"
	"github.com/kenwerk/kenwerk/internal/worker"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// `kenwerk worker run` is the worker of spec 075 in Go (spec 118): the loop of
// deploy/backup/backup-service.sh, with the duties below. The loop itself, its order and its
// failures live in internal/worker; this file wires the steps that need packages the worker
// package must not import.

// The worker's own settings, beside those of every process (spec 118, D9 and D13). The
// defaults are the paths of the backup service of compose.yaml.
const (
	settingBackupInterval = "BACKUP_INTERVAL"
	settingBackupKeep     = "BACKUP_KEEP"
	settingBackupDir      = "BACKUP_DIR"
	settingBackupKeyFile  = "BACKUP_KEY_FILE"
	settingSecretsDir     = "BACKUP_SECRETS_DIR"

	defaultBackupInterval = "4h"
	defaultBackupKeep     = "42"
	defaultBackupDir      = "/backups"
	defaultSecretsDir     = "/secrets"
	// heldFileName sits in the backup folder, which the server never reaches (spec 076).
	heldFileName = ".kenwerk-held.json"
	// openRetry is how long the worker waits before it tries the database again at its start.
	openRetry = 5 * time.Second
)

// workerSetup is what the worker reads once, at its start.
type workerSetup struct {
	interval time.Duration
	keep     int
	folders  worker.Folders
	platform string
	// settings are those of every process and the worker's own, secrets as (set).
	settings []worker.Setting
}

// parseInterval reads 90, 30s, 15m, 4h or 1d, as the shell did; a bare number is seconds.
func parseInterval(s string) (time.Duration, error) {
	units := map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour}
	unit, digits := time.Second, s
	if n := len(s); n > 0 {
		if u, ok := units[s[n-1]]; ok {
			unit, digits = u, s[:n-1]
		}
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n <= 0 || digits[0] == '+' {
		return 0, fmt.Errorf("KENWERK_%s must look like 4h, 30m or 1d, not %q", settingBackupInterval, s)
	}
	return time.Duration(n) * unit, nil
}

// readWorkerSetup reads the worker's own settings from lookup, beside cfg and the settings of
// every process. exists says whether a path exists, to find the platform.
func readWorkerSetup(cfg config.Config, general []config.Setting, lookup config.LookupFunc,
	exists func(string) bool) (workerSetup, error) {
	var s workerSetup
	for _, g := range general {
		s.settings = append(s.settings, worker.Setting{Name: g.Name, Value: g.Value, Source: g.Source})
	}
	own := func(name, fallback string) string {
		if v, ok := lookup("KENWERK_" + name); ok && v != "" {
			s.settings = append(s.settings, worker.Setting{Name: name, Value: v, Source: "environment"})
			return v
		}
		s.settings = append(s.settings, worker.Setting{Name: name, Value: fallback, Source: "default"})
		return fallback
	}
	var err error
	if s.interval, err = parseInterval(own(settingBackupInterval, defaultBackupInterval)); err != nil {
		return s, err
	}
	keep := own(settingBackupKeep, defaultBackupKeep)
	if s.keep, err = strconv.Atoi(keep); err != nil || s.keep <= 0 {
		return s, fmt.Errorf("KENWERK_%s must be a whole number above 0, not %q", settingBackupKeep, keep)
	}
	target := own(settingBackupDir, defaultBackupDir)
	s.folders = worker.Folders{Target: target, Key: own(settingBackupKeyFile, defaultBackupKey),
		Secrets: own(settingSecretsDir, defaultSecretsDir), Data: cfg.DataDir, MasterKey: cfg.KeyFile(),
		Held: filepath.Join(target, heldFileName), GnuPG: filepath.Join(os.TempDir(), "gnupg-worker")}
	if s.platform, err = worker.DetectPlatform(lookup, exists); err != nil {
		return s, err
	}
	source := "detected"
	if v, ok := lookup(worker.EnvPlatform); ok && v != "" {
		source = "environment"
	}
	s.settings = append(s.settings, worker.Setting{Name: "WORKER_PLATFORM", Value: s.platform, Source: source})
	return s, nil
}

// pathExists says whether path exists.
func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// workerDuties are the real steps of a round.
type workerDuties struct {
	cfg   config.Config
	setup workerSetup
	id    uuid.UUID
	migs  []db.Migration
	// app is the application role; owner the owner of the tables, nil when this process holds
	// none, and ownerURL its address.
	app      *pgxpool.Pool
	owner    *pgxpool.Pool
	ownerURL string
	backups  *backups.Service
	backuper *worker.Backuper
	// level is the level the log runs at; configured the one the worker was started with.
	level      *slog.LevelVar
	configured slog.Level
	log        *slog.Logger
	// witness writes the lines an operator acts on, whatever the level (spec 118, D10).
	witness      *slog.Logger
	settingsSent bool
	// taskKinds are the kinds of task this worker can run: those of the release, and in tests their own.
	taskKinds worktask.Kinds
	// tasks is the worker's half of the tasks, made again when the backup key changes (taskWorker);
	// tasksKey is the fingerprint of the key it was made for.
	tasks    *worktask.Worker
	tasksKey string
	// lockWait is how long a round waits for the migration lock; zero is worker.RoundAtMost. Tests set it.
	lockWait time.Duration
	// setupLimit is how long the steps of a round before the migration lock may take; zero is
	// worker.DutyAtMost. Tests set it.
	setupLimit time.Duration
}

var _ worker.Duties = (*workerDuties)(nil)

// setupAtMost is how long taking a connection and reading the state of the database may take before
// a round waits for the migration lock: as long as any other quick duty of the round.
func (d *workerDuties) setupAtMost() time.Duration { return cmp.Or(d.setupLimit, worker.DutyAtMost) }

// Migrate applies the migrations of this release as the owner, and contract migrations after
// their grace. A worker without the owner leaves them to the process that holds it. An upgrade
// that is refused for want of a recent backup, and for nothing else, comes back as
// worker.ErrBackupBeforeUpgrade, so the loop makes that backup.
func (d *workerDuties) Migrate(ctx context.Context) error {
	if d.owner == nil {
		return nil
	}
	o, err := tendOptions(d.cfg, d.log)
	if err != nil {
		return err
	}
	// A round never waits for the lock longer than a round lasts: the backup of the round comes after.
	o.LockWait = cmp.Or(d.lockWait, worker.RoundAtMost)
	o.SetupAtMost = d.setupAtMost()
	rep, err := app.TendSchema(ctx, d.owner, d.migs, o)
	if err != nil {
		return waitingForABackup(err)
	}
	if rep.Expand > 0 || rep.Contract > 0 {
		d.log.Info("applied migrations", "migrations", rep.Expand, "contract_migrations", rep.Contract)
	}
	return nil
}

// waitingForABackup marks the refusal of an upgrade whose only problem is the age of the newest
// backup with worker.ErrBackupBeforeUpgrade. Any other error, or a refusal with another
// problem beside it, comes back as it is: a full disk is no reason to dump the database.
func waitingForABackup(err error) error {
	var refused *app.UpgradeRefused
	if errors.As(err, &refused) && slices.Equal(refused.Kinds(), []app.ProblemKind{app.ProblemBackup}) {
		return fmt.Errorf("%w: %w", worker.ErrBackupBeforeUpgrade, err)
	}
	return err
}

// SchemaReady says whether Kenwerk made its tables, so a backup can be noted.
func (d *workerDuties) SchemaReady(ctx context.Context) (bool, error) {
	var ready bool
	err := d.app.QueryRow(ctx, "SELECT to_regclass('audit_events') IS NOT NULL").Scan(&ready)
	return ready, err
}

// keyWritten says whether the server wrote master.key. It writes the key, and the folders of its
// files, only once the worker has migrated, so a backup made before then would lack them and its
// restore would leave the server no folder it can write (spec 120, D8).
func (d *workerDuties) keyWritten() (bool, error) {
	_, err := os.Stat(d.cfg.KeyFile())
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	}
	return false, fmt.Errorf("the server's master.key cannot be read: %w", err)
}

// Checkpoint signs the head of the audit chain when it is due; nothing without the key or the
// owner.
func (d *workerDuties) Checkpoint(ctx context.Context) error {
	if d.owner == nil || worker.KeyFingerprint(d.setup.folders.Key) == "" {
		return nil
	}
	backupKey, err := keys.LoadWorker(d.setup.folders.Key)
	if err != nil {
		return err
	}
	return signCheckpoint(ctx, d.cfg, d.owner, backupKey, d.witness)
}

// report is what the worker says about itself this round.
func (d *workerDuties) report() worker.Report {
	f := d.setup.folders
	problem := worker.SetupProblem(f, d.setup.platform)
	holds := worker.Holdings{Owner: d.owner != nil, Key: problem == "", MasterKeyElsewhere: !masterKeyInDataFolder(d.cfg)}
	r := worker.Report{ID: d.id, Platform: d.setup.platform, Version: version.Version,
		MaxMigration: d.migs[len(d.migs)-1].Version, LogLevel: settings.LevelName(d.level.Level()),
		KeyFingerprint: worker.KeyFingerprint(f.Key), Capabilities: d.capabilities(holds),
		Targets: worker.LocalTarget(f.Target), Problem: problem}
	if d.owner == nil {
		r.Problem = "this worker holds no owner of the tables, so it cannot migrate, back up or restore"
	}
	if !d.settingsSent {
		r.Settings = d.setup.settings
	}
	return r
}

// capabilities are what the worker can do: its duties, and a task:<kind> for each kind of task it
// can run, which the console reads to refuse a request no worker could carry out.
func (d *workerDuties) capabilities(holds worker.Holdings) []string {
	out := worker.CapabilitiesOf(holds)
	if d.owner == nil {
		return out
	}
	out = append(out, d.taskWorker().Capabilities(holds.Key)...)
	slices.Sort(out)
	return out
}

// taskWorker is the worker's half of the tasks. It is made again when the backup key is another
// one, or has appeared since the start, because the code and the seal of a task come from it.
func (d *workerDuties) taskWorker() *worktask.Worker {
	fingerprint := worker.KeyFingerprint(d.setup.folders.Key)
	if d.tasks == nil || d.tasksKey != fingerprint {
		d.tasks = worktask.NewWorker(d.owner, d.taskKinds, d.id, workerGate(d.setup.folders.Key, io.Discard),
			func(line string) { d.witness.Info(line) }, d.log)
		d.tasksKey = fingerprint
	}
	return d.tasks
}

// Tasks does the oldest open task the console holds, as the owner; a worker without the owner
// leaves the tasks to one that has it.
func (d *workerDuties) Tasks(ctx context.Context) (bool, error) {
	if d.owner == nil {
		return false, nil
	}
	return d.taskWorker().Round(ctx)
}

// CleanTasks removes the tasks that ended long ago.
func (d *workerDuties) CleanTasks(ctx context.Context) error {
	if d.owner == nil {
		return nil
	}
	removed, err := d.taskWorker().Clean(ctx)
	if removed > 0 {
		d.log.Info("removed the tasks that ended long ago", "tasks", removed)
	}
	return err
}

// Beat writes the worker's row as the owner, follows the log level for a while, and returns
// the database's time. While the migration that makes the row's table waits, the worker goes on
// without its row (spec 118, rolling upgrades).
func (d *workerDuties) Beat(ctx context.Context) (time.Time, error) {
	var now time.Time
	var err error
	if d.owner != nil {
		now, err = worker.Beat(ctx, d.owner, d.report())
	}
	switch {
	case err == nil && d.owner != nil:
		d.settingsSent = true
	case err != nil && !worker.IsMissingTable(err):
		return time.Time{}, err
	}
	if now.IsZero() {
		if err := d.app.QueryRow(ctx, "SELECT now()").Scan(&now); err != nil {
			return time.Time{}, err
		}
	}
	return now, d.followLogLevel(ctx, now)
}

// followLogLevel sets the level the log for a while asks of this worker, or the configured one
// when none holds here now (spec 118, D11).
func (d *workerDuties) followLogLevel(ctx context.Context, now time.Time) error {
	rt, err := settings.ReadRuntime(ctx, d.app)
	if err != nil {
		return err
	}
	level, ok := rt.Log.LevelFor(d.id.String(), now)
	if !ok {
		level = d.configured
	}
	if level != d.level.Level() {
		d.level.Set(level)
		d.witness.Info("the worker logs at another level now", "log_level", settings.LevelName(level))
	}
	return nil
}

// Next asks the console what to do now.
func (d *workerDuties) Next(ctx context.Context) (worker.Order, error) {
	// Until the server wrote master.key the console is not asked, so a backup it wants waits
	// and is not recorded as failed; the worker still migrates, signs and reports.
	if written, err := d.keyWritten(); err != nil || !written {
		if err == nil {
			// Said every round: a worker that never finds the key, because the server's data folder is
			// not the one it reads, would else go without a backup for ever and without a word.
			d.log.Info("no backup is made until the server has written its master.key", "file", d.cfg.KeyFile())
		}
		return worker.Order{Kind: worker.OrderWait, Wait: worker.RoundAtMost}, err
	}
	f := d.setup.folders
	a, err := askNext(ctx, d.backups, d.app, workerGate(f.Key, io.Discard), f.Held, backups.Defaults{
		Interval: d.setup.interval, Keep: d.setup.keep, KeyFingerprint: worker.KeyFingerprint(f.Key)})
	if err != nil {
		return worker.Order{}, err
	}
	return a.order(), nil
}

// Backup makes one backup for reason and keeps the newest keep.
func (d *workerDuties) Backup(ctx context.Context, reason string, keep int) error {
	if d.ownerURL == "" {
		return errNoOwner
	}
	_, err := d.backuper.Attempt(ctx, reason, keep, true)
	return err
}

// Restore carries out a restore the console asked for (spec 059): the restore checks the
// backup and stops every node, the worker makes the safety backup, and the restore runs and
// checks. Each step writes down where it is, so the console and the waiting page say it.
func (d *workerDuties) Restore(ctx context.Context, id, backup string) error {
	request, err := uuid.Parse(id)
	if err != nil {
		return fmt.Errorf("the console handed an odd restore: %v", err)
	}
	f := d.setup.folders
	r, done, err := openRunner(ctx, restoreFlags{dir: &f.Target, key: &f.Key}, d.log)
	if err != nil {
		return err
	}
	defer done()
	d.log.Info("restoring a backup over the installation, as the console asked", "backup", backup)
	if err := r.Prepare(ctx, request); err != nil {
		return fmt.Errorf("the restore did not begin; nothing was changed: %w", err)
	}
	// A restore keeps every backup until it is done: the one it restores may be the oldest.
	safety, err := d.backuper.Attempt(ctx, backups.ReasonRequest, 0, false)
	if err = failedSafetyBackup(err); err != nil {
		step := "failed while making the safety backup"
		var stepErr *worker.StepError
		if errors.As(err, &stepErr) {
			step = "failed while " + stepErr.Step
		}
		if aerr := r.Abort(ctx, request, step); aerr != nil {
			return errors.Join(err, fmt.Errorf("could not tell the console that the restore ended: %w", aerr))
		}
		return err
	}
	if err := r.Run(ctx, request, safety); err != nil {
		return fmt.Errorf("the restore stopped and every node waits; the way back is in the console's restore "+
			"section and in docs/operations/backup-restore.md: %w", err)
	}
	d.log.Info("restored", "backup", backup, "safety_backup", safety)
	return nil
}

// failedSafetyBackup is err unless the safety backup was made and only the report to the console
// failed: that backup is whole, and the restore goes on with it, as it did before the loop learned
// to tell the two apart.
func failedSafetyBackup(err error) error {
	if errors.Is(err, worker.ErrNotReported) {
		return nil
	}
	return err
}

// CheckEvents runs the ledger rules of the event log and notes the result in the worker's row;
// a breach is also written at level error (spec 118, D12).
func (d *workerDuties) CheckEvents(ctx context.Context) error {
	breach, err := events.Check(ctx, d.app)
	if err != nil {
		return err
	}
	text := ""
	if breach != nil {
		text = breach.String()
		d.log.Error("the event log breaks one of its rules: run kenwerk events check (docs/operations/monitoring.md)",
			"rule", breach.Rule, "detail", breach.Detail)
	}
	if d.owner == nil {
		return nil
	}
	if err := worker.RecordEventsCheck(ctx, d.owner, d.id, text); err != nil && !worker.IsMissingTable(err) {
		return err
	}
	return nil
}

// DueIn is how long until a backup is due by the worker's own interval.
func (d *workerDuties) DueIn(context.Context) (time.Duration, error) {
	if written, err := d.keyWritten(); err != nil || !written {
		return worker.RoundAtMost, err
	}
	return worker.DueIn(d.setup.folders.Target, d.setup.interval, time.Now())
}
