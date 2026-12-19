// SPDX-License-Identifier: Apache-2.0

package worker

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/kenwerk/kenwerk/internal/backups"
)

// The loop of the worker (CSL-420): every round, at most a minute apart and at once after a
// backup or a restore, it migrates, signs a checkpoint, writes its row, asks the console what to
// do and does it, and once an hour checks the event log; after that it does the oldest task the
// console holds, and once a day removes the old ones (spec 118, CS2b). It replaces the loop of
// deploy/backup/backup-service.sh; pg_dump, tar and gpg stay outside tools its duties call.

// OrderKind is what the console asks of the worker this round.
type OrderKind int

const (
	// OrderWait asks again after Wait.
	OrderWait OrderKind = iota
	// OrderBackup makes a backup now, for Reason, then keeps the newest Keep.
	OrderBackup
	// OrderRestore restores Backup over the installation, as restore RestoreID (spec 059).
	OrderRestore
	// OrderSay writes Line to the log at every level: a code a person types into the console.
	OrderSay
)

// Order is the console's answer to "what now?", as `kenwerk backup next` prints it.
type Order struct {
	Kind      OrderKind
	Wait      time.Duration
	Reason    string
	Keep      int
	RestoreID string
	Backup    string
	Line      string
}

// Duties are the steps of a round. The real ones live in cmd/kenwerk, beside the commands that
// run each step alone; the loop only orders them and survives their failures.
type Duties interface {
	// Migrate applies the migrations of this release, and contract migrations after their grace.
	Migrate(ctx context.Context) error
	// SchemaReady says whether Kenwerk's tables exist, so a backup can be noted.
	SchemaReady(ctx context.Context) (bool, error)
	// Checkpoint signs the head of the audit chain when it is due; nothing without a key.
	Checkpoint(ctx context.Context) error
	// Beat writes the worker's row and follows the log level for a while; it returns the
	// database's time.
	Beat(ctx context.Context) (time.Time, error)
	// Next asks the console what to do now.
	Next(ctx context.Context) (Order, error)
	// Backup makes one backup for reason and keeps the newest keep.
	Backup(ctx context.Context, reason string, keep int) error
	// Restore carries out a restore the console asked for and the code confirmed.
	Restore(ctx context.Context, id, backup string) error
	// CheckEvents runs the ledger rules of the event log and notes the result.
	CheckEvents(ctx context.Context) error
	// DueIn is how long until a backup is due by the worker's own interval, from the newest
	// backup in its folder; zero when one is due now.
	DueIn(ctx context.Context) (time.Duration, error)
	// Tasks does what the oldest open task of the console asks, if this worker can, and says
	// whether it did anything: then the next round follows at once (spec 118, CS2b).
	Tasks(ctx context.Context) (bool, error)
	// CleanTasks removes the tasks that ended long ago.
	CleanTasks(ctx context.Context) error
}

const (
	// RoundAtMost is the longest a round waits for the next (spec 070: a request from the
	// console is picked up within a minute).
	RoundAtMost = time.Minute
	// EventsCheckEvery is how often the worker checks the event log (CSL-591).
	EventsCheckEvery = time.Hour
	// DutyAtMost is the longest a quick duty of a round may take: a query that waits for a lock
	// or for a connection that went silent would else hold every round after it, and with the
	// rounds the backups, for good.
	DutyAtMost = 5 * time.Minute
	// BackupAtMost is the longest one backup may run. A dump or a pack that hangs, such as a
	// pg_dump that waits for a lock, would else end the schedule for good: the loop does the
	// next round only when the backup returns. No installation Kenwerk is sized for (one node)
	// takes half a day to back up.
	BackupAtMost = 12 * time.Hour
	// TaskAtMost is the longest one step of the tasks may take, as long as a backup may: the limit
	// of each kind of task is shorter, and this one only ends a step that hangs.
	TaskAtMost = BackupAtMost
	// TasksCleanEvery is how often the worker removes the tasks that ended long ago.
	TasksCleanEvery = 24 * time.Hour
)

// ErrBackupBeforeUpgrade is what Duties.Migrate returns, wrapped, when the check before an upgrade
// refuses only because the newest backup noted is too old or missing. The loop answers by making
// that backup itself and migrating again in the same round, since a console that says "wait" (an
// interval of its own that is longer than the check allows, or a run that failed after it began)
// would else leave the migration and the backup waiting for each other.
var ErrBackupBeforeUpgrade = errors.New("the upgrade waits for a recent backup")

// Loop runs the rounds.
type Loop struct {
	Duties Duties
	// Log is the worker's log at its level; Say writes a line at every level (CSL-574).
	Log *slog.Logger
	Say func(line string)
	// Interval and Keep are the worker's own schedule, used while the console cannot answer.
	Interval time.Duration
	Keep     int
	// Now is the worker's own clock, used only for the retry of a failed backup while the
	// console cannot answer: then there is no database clock to ask.
	Now func() time.Time
	// DutyLimit, BackupLimit and TaskLimit replace DutyAtMost, BackupAtMost and TaskAtMost when
	// set; the tests set them.
	DutyLimit, BackupLimit, TaskLimit time.Duration

	retryAt  time.Time
	eventsAt time.Time
	// tasksCleanedAt is when the old tasks were last removed, by the database's clock.
	tasksCleanedAt time.Time
	// unreportedUntil is when the console's order for a backup is followed again after a backup
	// that the console was not told of.
	unreportedUntil time.Time
	// upgradeBackupRetryAt is when a backup that an upgrade waits for may be tried again after it
	// failed.
	upgradeBackupRetryAt time.Time
}

// dutyLimit is how long a quick duty may take.
func (l *Loop) dutyLimit() time.Duration { return cmp.Or(l.DutyLimit, DutyAtMost) }

// within runs a duty that answers with a value, for at most limit.
func within[T any](ctx context.Context, limit time.Duration, duty func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return duty(ctx)
}

// bounded runs a duty that answers only with an error, for at most limit.
func bounded(ctx context.Context, limit time.Duration, duty func(context.Context) error) error {
	_, err := within(ctx, limit, func(ctx context.Context) (struct{}, error) { return struct{}{}, duty(ctx) })
	return err
}

// Round does one round and says how long to wait before the next.
func (l *Loop) Round(ctx context.Context) time.Duration {
	if err := l.migrate(ctx); err != nil {
		l.Log.Warn("the migrations did not run; the server shows why on its page. Trying again within a minute", "error", err)
	}
	ready, err := within(ctx, l.dutyLimit(), l.Duties.SchemaReady)
	switch {
	case err != nil:
		l.Log.Warn("the database could not be reached; trying again within a minute", "error", err)
		return RoundAtMost
	case !ready:
		l.Log.Info("waiting for the tables of Kenwerk before the first backup")
		return RoundAtMost
	}
	if err := bounded(ctx, l.dutyLimit(), l.Duties.Checkpoint); err != nil {
		l.Log.Warn("no audit checkpoint was signed this round", "error", err)
	}
	now, err := within(ctx, l.dutyLimit(), l.Duties.Beat)
	if err != nil {
		l.Log.Warn("this worker could not tell the console what it is and can do", "error", err)
	}
	wait := l.act(ctx)
	// After the backup step: a backup always comes first in a round (CSL-912).
	l.checkEvents(ctx, now)
	// After the backup and the events check: a task that runs long holds neither back.
	if l.tasks(ctx) {
		wait = 0
	}
	l.cleanTasks(ctx, now)
	return wait
}

// checkEvents checks the event log once an hour by the database's clock.
func (l *Loop) checkEvents(ctx context.Context, now time.Time) {
	if now.IsZero() || (!l.eventsAt.IsZero() && now.Sub(l.eventsAt) < EventsCheckEvery) {
		return
	}
	l.eventsAt = now
	if err := bounded(ctx, EventsCheckEvery, l.Duties.CheckEvents); err != nil {
		l.Log.Warn("the event log could not be checked", "error", err)
	}
}

// tasks does the oldest open task and says whether the next round should follow at once. A step
// that failed does not: it would else be tried again without a pause, round after round.
func (l *Loop) tasks(ctx context.Context) bool {
	did, err := within(ctx, cmp.Or(l.TaskLimit, TaskAtMost), l.Duties.Tasks)
	if err != nil {
		l.Log.Warn("the tasks of the console could not be done this round", "error", err)
		return false
	}
	return did
}

// cleanTasks removes the old tasks once a day by the database's clock, and tries again the next
// round when it failed.
func (l *Loop) cleanTasks(ctx context.Context, now time.Time) {
	if now.IsZero() || (!l.tasksCleanedAt.IsZero() && now.Sub(l.tasksCleanedAt) < TasksCleanEvery) {
		return
	}
	if err := bounded(ctx, l.dutyLimit(), l.Duties.CleanTasks); err != nil {
		l.Log.Warn("the old tasks could not be removed", "error", err)
		return
	}
	l.tasksCleanedAt = now
}

// migrate runs the migrations of the round. When the check before an upgrade refuses only for
// want of a recent backup, it makes that backup, of the database as it is, and migrates again:
// the console decides when a scheduled backup is due, and knows nothing of what an upgrade
// needs. A failed backup is tried again after the worker's interval, not every round, because each
// try dumps the database and the console mails its administrators about it.
func (l *Loop) migrate(ctx context.Context) error {
	err := l.Duties.Migrate(ctx)
	if !errors.Is(err, ErrBackupBeforeUpgrade) {
		return err
	}
	now := l.Now()
	if now.Before(l.upgradeBackupRetryAt) {
		return err
	}
	l.Log.Info("the upgrade waits for a recent backup: making one of the database as it is, and migrating after it", "reason", err)
	backupErr := l.backup(ctx, "schedule", l.Keep)
	// After any backup, not only a failed one: when the check still refuses a backup that was made
	// and noted, another one would be made every round for nothing.
	l.upgradeBackupRetryAt = now.Add(l.waitAfterBackup())
	if !l.holdOrdersAfterUnreported(now, backupErr) && backupErr != nil {
		l.Log.Warn("the backup before the upgrade failed; the next try is after the interval",
			"interval", l.Interval.String(), "error", backupErr)
		return err
	}
	err = l.Duties.Migrate(ctx)
	if errors.Is(err, ErrBackupBeforeUpgrade) {
		l.Log.Error("the check before the upgrade does not see the noted backup: check that the worker and the "+
			"server use the same database, and that KENWERK_UPGRADE_BACKUP_MAX_AGE is not shorter than a backup takes",
			"next_try", l.waitAfterBackup().String(), "reason", err)
	}
	return err
}

// waitAfterBackup is how long a duty that depends on a backup waits before it makes another: a
// whole interval, and never less than a round.
func (l *Loop) waitAfterBackup() time.Duration { return max(l.Interval, RoundAtMost) }

// backup makes one backup to its end. A backup that began is finished also when the worker is
// asked to stop: one cut short helps nobody (spec 118, D20). BackupAtMost ends one that hangs.
func (l *Loop) backup(ctx context.Context, reason string, keep int) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cmp.Or(l.BackupLimit, BackupAtMost))
	defer cancel()
	return l.Duties.Backup(ctx, reason, keep)
}

// act asks the console what to do and does it.
func (l *Loop) act(ctx context.Context) time.Duration {
	order, err := within(ctx, l.dutyLimit(), l.Duties.Next)
	if err != nil {
		l.Log.Debug("the console did not answer; backing up on this worker's own interval", "error", err)
		return l.onOwnInterval(ctx)
	}
	// The console's keep also holds for a backup on the worker's own interval, while the
	// console cannot answer, as it did in the shell.
	if order.Keep > 0 {
		l.Keep = order.Keep
	}
	// A backup or a restore that began is finished, also when the worker is asked to stop: one
	// cut short helps nobody, and a restore cut short leaves every node waiting (spec 118, D20).
	// The platform's own time limit still ends it.
	ctx = context.WithoutCancel(ctx)
	switch order.Kind {
	case OrderRestore:
		if err := l.Duties.Restore(ctx, order.RestoreID, order.Backup); err != nil {
			l.Log.Error("the restore did not finish", "backup", order.Backup, "error", err)
		}
		return 0
	case OrderSay:
		l.Say(order.Line)
		return 0
	case OrderBackup:
		return l.backupAsked(ctx, order)
	}
	return min(max(order.Wait, 0), RoundAtMost)
}

// backupAsked makes the backup the console asked for. A failed backup is recorded, mailed and
// shown by the console, and tried again on schedule. A backup that was made but not reported is
// not: the console does not know of it and would say "now" again at once, round after round, and
// every one would dump the database while the pruning wore away the older backups. So the worker
// waits a whole interval, a round at a time, and says why. The wait is for scheduled orders only: an
// administrator's request is already claimed, and the console shows it as being made until a
// backup is reported for it.
func (l *Loop) backupAsked(ctx context.Context, order Order) time.Duration {
	now := l.Now()
	if order.Reason != backups.ReasonRequest && now.Before(l.unreportedUntil) {
		return min(l.unreportedUntil.Sub(now), RoundAtMost)
	}
	err := l.backup(ctx, order.Reason, order.Keep)
	switch {
	case l.holdOrdersAfterUnreported(now, err):
		return RoundAtMost
	case err != nil:
		l.Log.Warn("the backup failed", "error", err)
	}
	return 0
}

// holdOrdersAfterUnreported says whether err is a backup that was made but not reported, and when
// it is, holds the console's orders for a backup for a whole interval and says why. The backup of an
// upgrade counts as well: the console cannot know of it either, and would ask for another at once.
func (l *Loop) holdOrdersAfterUnreported(now time.Time, err error) bool {
	if !errors.Is(err, ErrNotReported) {
		return false
	}
	l.unreportedUntil = now.Add(l.waitAfterBackup())
	l.Log.Warn("a backup was made but the console was not told: no other backup is made for its orders before the interval has passed",
		"interval", l.waitAfterBackup().String(), "error", err)
	return true
}

// onOwnInterval backs up when the worker's own interval has passed since the newest backup in
// its folder, as the shell did while the console could not answer; a failed backup waits a
// whole interval.
func (l *Loop) onOwnInterval(ctx context.Context) time.Duration {
	now := l.Now()
	if now.Before(l.retryAt) {
		return min(l.retryAt.Sub(now), RoundAtMost)
	}
	due, err := within(ctx, l.dutyLimit(), l.Duties.DueIn)
	if err != nil {
		l.Log.Warn("the backup folder could not be read", "error", err)
		return RoundAtMost
	}
	if due > 0 {
		return min(due, RoundAtMost)
	}
	// A backup the console was not told of is no failure here: the console cannot answer anyway,
	// and the folder shows the backup to the next DueIn.
	if err := l.backup(ctx, "schedule", l.Keep); err != nil && !errors.Is(err, ErrNotReported) {
		l.Log.Warn("the backup failed; the next try is after the interval", "interval", l.Interval.String(), "error", err)
		l.retryAt = now.Add(l.Interval)
	}
	return 0
}

// Run does rounds until ctx ends.
func (l *Loop) Run(ctx context.Context) {
	for {
		wait := l.Round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
