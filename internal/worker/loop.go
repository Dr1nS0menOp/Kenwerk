// SPDX-License-Identifier: Apache-2.0

package worker

import (
	"context"
	"log/slog"
	"time"
)

// The loop of the worker (CSL-420): every round, at most a minute apart and at once after a
// backup or a restore, it migrates, signs a checkpoint, writes its row, asks the console what to
// do and does it, and once an hour checks the event log. It replaces the loop of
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
}

const (
	// RoundAtMost is the longest a round waits for the next (spec 070: a request from the
	// console is picked up within a minute).
	RoundAtMost = time.Minute
	// EventsCheckEvery is how often the worker checks the event log (CSL-591).
	EventsCheckEvery = time.Hour
)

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

	retryAt  time.Time
	eventsAt time.Time
}

// Round does one round and says how long to wait before the next.
func (l *Loop) Round(ctx context.Context) time.Duration {
	if err := l.Duties.Migrate(ctx); err != nil {
		l.Log.Warn("the migrations did not run; the server shows why on its page. Trying again within a minute", "error", err)
	}
	ready, err := l.Duties.SchemaReady(ctx)
	switch {
	case err != nil:
		l.Log.Warn("the database could not be reached; trying again within a minute", "error", err)
		return RoundAtMost
	case !ready:
		l.Log.Info("waiting for the tables of Kenwerk before the first backup")
		return RoundAtMost
	}
	if err := l.Duties.Checkpoint(ctx); err != nil {
		l.Log.Warn("no audit checkpoint was signed this round", "error", err)
	}
	now, err := l.Duties.Beat(ctx)
	if err != nil {
		l.Log.Warn("this worker could not tell the console what it is and can do", "error", err)
	}
	wait := l.act(ctx)
	// After the backup step: a backup always comes first in a round (CSL-912).
	if !now.IsZero() && (l.eventsAt.IsZero() || now.Sub(l.eventsAt) >= EventsCheckEvery) {
		l.eventsAt = now
		if err := l.Duties.CheckEvents(ctx); err != nil {
			l.Log.Warn("the event log could not be checked", "error", err)
		}
	}
	return wait
}

// act asks the console what to do and does it.
func (l *Loop) act(ctx context.Context) time.Duration {
	order, err := l.Duties.Next(ctx)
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
		// A failed backup is recorded, mailed and shown by the console, and tried again on
		// schedule.
		if err := l.Duties.Backup(ctx, order.Reason, order.Keep); err != nil {
			l.Log.Warn("the backup failed", "error", err)
		}
		return 0
	}
	return min(max(order.Wait, 0), RoundAtMost)
}

// onOwnInterval backs up when the worker's own interval has passed since the newest backup in
// its folder, as the shell did while the console could not answer; a failed backup waits a
// whole interval.
func (l *Loop) onOwnInterval(ctx context.Context) time.Duration {
	now := l.Now()
	if now.Before(l.retryAt) {
		return min(l.retryAt.Sub(now), RoundAtMost)
	}
	due, err := l.Duties.DueIn(ctx)
	if err != nil {
		l.Log.Warn("the backup folder could not be read", "error", err)
		return RoundAtMost
	}
	if due > 0 {
		return min(due, RoundAtMost)
	}
	if err := l.Duties.Backup(ctx, "schedule", l.Keep); err != nil {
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
