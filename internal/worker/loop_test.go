// SPDX-License-Identifier: Apache-2.0

package worker_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/worker"
)

// duties records the order of a round's steps; each step fails when it is in fail.
type duties struct {
	did     []string
	fail    map[string]bool
	ready   bool
	order   worker.Order
	dbNow   time.Time
	dueIn   time.Duration
	backups []string
	// refuseUntilBackup makes Migrate refuse, as the check before an upgrade does, until a
	// backup was made.
	refuseUntilBackup bool
	// backupsMade counts the backups that succeeded.
	backupsMade int
	// hang names the duties that wait for their context to end.
	hang map[string]bool
	// notReported makes a backup succeed but come back as one the console was not told of.
	notReported bool
	// refuseAlways makes Migrate refuse for want of a backup also after one was made and noted.
	refuseAlways bool
	// taskDone makes the tasks step say it did a task.
	taskDone bool
}

func (d *duties) step(name string) error {
	d.did = append(d.did, name)
	if d.fail[name] {
		return errors.New(name + " failed")
	}
	return nil
}

func (d *duties) Migrate(context.Context) error {
	if err := d.step("migrate"); err != nil {
		return err
	}
	if d.refuseAlways || (d.refuseUntilBackup && d.backupsMade == 0) {
		return fmt.Errorf("%w: the last backup is too old", worker.ErrBackupBeforeUpgrade)
	}
	return nil
}

// hangs says a duty that waits for its context to end, as a query behind a lock does.
func (d *duties) hangs(ctx context.Context, name string) error {
	if !d.hang[name] {
		return nil
	}
	<-ctx.Done()
	return fmt.Errorf("%s: %w", name, ctx.Err())
}

func (d *duties) Checkpoint(ctx context.Context) error {
	if err := d.hangs(ctx, "checkpoint"); err != nil {
		return err
	}
	return d.step("checkpoint")
}
func (d *duties) CheckEvents(context.Context) error {
	return d.step("events")
}

func (d *duties) SchemaReady(context.Context) (bool, error) {
	return d.ready, d.step("ready")
}

func (d *duties) Beat(context.Context) (time.Time, error) {
	if err := d.step("beat"); err != nil {
		return time.Time{}, err
	}
	return d.dbNow, nil
}

func (d *duties) Next(ctx context.Context) (worker.Order, error) {
	if err := d.hangs(ctx, "next"); err != nil {
		return worker.Order{}, err
	}
	return d.order, d.step("next")
}

func (d *duties) Backup(ctx context.Context, reason string, keep int) error {
	d.backups = append(d.backups, reason)
	if err := d.hangs(ctx, "backup"); err != nil {
		return err
	}
	if err := d.step("backup"); err != nil {
		return err
	}
	d.backupsMade++
	if d.notReported {
		return fmt.Errorf("%w: the console did not answer", worker.ErrNotReported)
	}
	return nil
}

func (d *duties) Restore(_ context.Context, id, backup string) error {
	return d.step("restore " + id + " " + backup)
}

func (d *duties) DueIn(context.Context) (time.Duration, error) { return d.dueIn, d.step("due") }

func (d *duties) Tasks(ctx context.Context) (bool, error) {
	if err := d.hangs(ctx, "tasks"); err != nil {
		return false, err
	}
	if err := d.step("tasks"); err != nil {
		return d.taskDone, err
	}
	return d.taskDone, nil
}

func (d *duties) CleanTasks(context.Context) error { return d.step("clean-tasks") }

func loop(d *duties) (*worker.Loop, *bytes.Buffer, *[]string) {
	var log bytes.Buffer
	said := &[]string{}
	clock := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	return &worker.Loop{Duties: d, Log: slog.New(slog.NewTextHandler(&log, nil)),
		Say: func(line string) { *said = append(*said, line) }, Interval: 4 * time.Hour, Keep: 42,
		Now: func() time.Time { return clock }}, &log, said
}

// A failed step is logged and the round goes on: a migration that waits for a backup must not
// stop the backup that it waits for (spec 070).
func TestAFailedDutyDoesNotStopTheRound(t *testing.T) {
	d := &duties{ready: true, fail: map[string]bool{"migrate": true, "checkpoint": true, "beat": true},
		order: worker.Order{Kind: worker.OrderBackup, Reason: "schedule", Keep: 42}}
	l, log, _ := loop(d)
	if wait := l.Round(context.Background()); wait != 0 {
		t.Fatalf("a round with a backup waits %s before the next", wait)
	}
	if len(d.backups) != 1 {
		t.Fatalf("the backup did not run after failed steps: %v", d.did)
	}
	for _, said := range []string{"the migrations did not run", "no audit checkpoint", "could not tell the console"} {
		if !strings.Contains(log.String(), said) {
			t.Errorf("the log does not say %q", said)
		}
	}
	// Without the database's time, the events check waits for a round that has it.
	if strings.Contains(strings.Join(d.did, " "), "events") {
		t.Fatal("the events check ran without the database's time")
	}
}

// Before Kenwerk made its tables, the worker only migrates and waits.
func TestBeforeTheTablesTheWorkerOnlyMigrates(t *testing.T) {
	d := &duties{ready: false, dbNow: time.Now()}
	l, _, _ := loop(d)
	if wait := l.Round(context.Background()); wait != worker.RoundAtMost {
		t.Fatalf("waits %s", wait)
	}
	if got := strings.Join(d.did, " "); got != "migrate ready" {
		t.Fatalf("steps before the tables: %s", got)
	}
}

// One round migrates, signs, writes its row, asks and acts, in that order; the events check
// comes after the backup (CSL-420, CSL-912).
func TestARoundDoesItsDutiesInOrder(t *testing.T) {
	d := &duties{ready: true, dbNow: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC),
		order: worker.Order{Kind: worker.OrderBackup, Reason: "request", Keep: 7}}
	l, _, _ := loop(d)
	l.Round(context.Background())
	if got := strings.Join(d.did, " "); got != "migrate ready checkpoint beat next backup events tasks clean-tasks" {
		t.Fatalf("the steps of a round: %s", got)
	}
	d.did, d.order = nil, worker.Order{Kind: worker.OrderRestore, RestoreID: "r1", Backup: "kenwerk-20261206T090000Z"}
	if wait := l.Round(context.Background()); wait != 0 {
		t.Fatalf("after a restore the next round waits %s", wait)
	}
	if got := strings.Join(d.did, " "); got != "migrate ready checkpoint beat next restore r1 kenwerk-20261206T090000Z tasks" {
		t.Fatalf("a restore round: %s", got)
	}
}

// The code a person types into the console goes to the log, and the next round follows at once.
func TestACodeIsSaidAndTheNextRoundFollows(t *testing.T) {
	d := &duties{ready: true, dbNow: time.Now(), order: worker.Order{Kind: worker.OrderSay, Line: "To restore x, enter this code"}}
	l, _, said := loop(d)
	if wait := l.Round(context.Background()); wait != 0 {
		t.Fatalf("waits %s after a code", wait)
	}
	if len(*said) != 1 || (*said)[0] != "To restore x, enter this code" {
		t.Fatalf("said: %v", *said)
	}
	d.order = worker.Order{Kind: worker.OrderWait, Wait: 3 * time.Hour}
	if wait := l.Round(context.Background()); wait != worker.RoundAtMost {
		t.Fatalf("a round waits %s, more than a minute", wait)
	}
	d.order = worker.Order{Kind: worker.OrderWait, Wait: 20 * time.Second}
	if wait := l.Round(context.Background()); wait != 20*time.Second {
		t.Fatalf("a round waits %s, not what the console said", wait)
	}
}

// The events check runs once an hour by the database's clock, whatever the worker's clock says
// (CSL-591, CSL-905).
func TestTheEventsCheckRunsHourly(t *testing.T) {
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	d := &duties{ready: true, dbNow: start, order: worker.Order{Kind: worker.OrderWait, Wait: time.Minute}}
	l, _, _ := loop(d)
	count := func() int { return strings.Count(strings.Join(d.did, " "), "events") }
	l.Round(context.Background())
	if count() != 1 {
		t.Fatal("the first round did not check the event log")
	}
	for _, at := range []time.Duration{time.Minute, 59 * time.Minute} {
		d.dbNow = start.Add(at)
		l.Round(context.Background())
	}
	if count() != 1 {
		t.Fatalf("checked %d times within the hour", count())
	}
	d.dbNow = start.Add(time.Hour)
	l.Round(context.Background())
	if count() != 2 {
		t.Fatal("the check did not run after an hour")
	}
}

// A task that was done is followed by the next round at once; with nothing to do the round waits
// as the console said; and a step that failed does not make the rounds follow without a pause.
func TestATaskIsFollowedByTheNextRoundAtOnce(t *testing.T) {
	d := &duties{ready: true, dbNow: time.Now(), taskDone: true, order: worker.Order{Kind: worker.OrderWait, Wait: 30 * time.Second}}
	l, _, _ := loop(d)
	if wait := l.Round(context.Background()); wait != 0 {
		t.Fatalf("a round that did a task waits %s", wait)
	}
	d.taskDone = false
	if wait := l.Round(context.Background()); wait != 30*time.Second {
		t.Fatalf("a round with no task waits %s, not what the console said", wait)
	}
	d.taskDone, d.fail = true, map[string]bool{"tasks": true}
	l2, log, _ := loop(d)
	if wait := l2.Round(context.Background()); wait != 30*time.Second {
		t.Fatalf("a round whose task step failed waits %s: it would try again without a pause", wait)
	}
	if !strings.Contains(log.String(), "tasks of the console could not be done") {
		t.Fatalf("the log does not say the task step failed: %s", log.String())
	}
}

// A task step that hangs is cut short at its limit, and the rounds after it go on.
func TestATaskStepThatHangsDoesNotEndTheRounds(t *testing.T) {
	d := &duties{ready: true, hang: map[string]bool{"tasks": true}, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderBackup, Reason: "schedule", Keep: 42}}
	l, _, _ := loop(d)
	l.TaskLimit = 50 * time.Millisecond
	roundEnds(t, l)
	if len(d.backups) != 1 {
		t.Fatalf("the backup before the task step did not run: %v", d.did)
	}
}

// The old tasks are removed once a day by the database's clock, and again the next round when the
// removal failed.
func TestTheOldTasksAreRemovedOnceADay(t *testing.T) {
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	d := &duties{ready: true, dbNow: start, order: worker.Order{Kind: worker.OrderWait, Wait: time.Minute}}
	l, _, _ := loop(d)
	count := func() int { return strings.Count(strings.Join(d.did, " "), "clean-tasks") }
	for _, at := range []time.Duration{0, time.Hour, 23*time.Hour + 59*time.Minute} {
		d.dbNow = start.Add(at)
		l.Round(context.Background())
	}
	if count() != 1 {
		t.Fatalf("removed %d times within the day", count())
	}
	d.dbNow, d.fail = start.Add(24*time.Hour), map[string]bool{"clean-tasks": true}
	l.Round(context.Background())
	d.dbNow, d.fail = start.Add(24*time.Hour+time.Minute), nil
	l.Round(context.Background())
	if count() != 3 {
		t.Fatalf("a failed removal was not tried again the next round: %d tries", count())
	}
}

// When the console cannot answer, the worker backs up on its own interval, from the newest
// backup in its folder; a failed backup waits a whole interval, and nothing is backed up while
// one is not due.
func TestWithoutTheConsoleTheWorkerBacksUpOnItsOwnInterval(t *testing.T) {
	d := &duties{ready: true, fail: map[string]bool{"next": true}, dueIn: 90 * time.Second}
	l, _, _ := loop(d)
	if wait := l.Round(context.Background()); wait != worker.RoundAtMost || len(d.backups) != 0 {
		t.Fatalf("backed up before it was due: %v, waits %s", d.backups, wait)
	}
	d.dueIn = 30 * time.Second
	if wait := l.Round(context.Background()); wait != 30*time.Second {
		t.Fatalf("waits %s, not until it is due", wait)
	}
	d.dueIn, d.fail["backup"] = 0, true
	l.Round(context.Background())
	if len(d.backups) != 1 || d.backups[0] != "schedule" {
		t.Fatalf("no backup on the worker's own interval: %v", d.backups)
	}
	d.fail["backup"] = false
	if wait := l.Round(context.Background()); wait != worker.RoundAtMost || len(d.backups) != 1 {
		t.Fatalf("a failed backup was tried again before its interval: %v, waits %s", d.backups, wait)
	}
}

// The number the console last chose to keep also holds for a backup on the worker's own
// interval, as it did in the shell.
func TestTheConsolesKeepHoldsWhileTheConsoleCannotAnswer(t *testing.T) {
	d := &duties{ready: true, order: worker.Order{Kind: worker.OrderWait, Wait: time.Minute, Keep: 7}}
	l, _, _ := loop(d)
	l.Round(context.Background())
	if l.Keep != 7 {
		t.Fatalf("the worker keeps %d, the console said 7", l.Keep)
	}
	d.order = worker.Order{Kind: worker.OrderWait, Wait: time.Minute}
	l.Round(context.Background())
	if l.Keep != 7 {
		t.Fatalf("an answer without a keep changed it to %d", l.Keep)
	}
}

// The check before an upgrade refuses a database whose newest backup is too old, and the console
// may say "wait" all the while (a long interval of its own, or a failed run it counts). The
// worker then makes the backup the upgrade waits for, of the database as it is, and migrates in
// the same round: neither waited for the other before.
func TestAnUpgradeThatWaitsForABackupGetsOneFromTheWorkerAtOnce(t *testing.T) {
	d := &duties{ready: true, refuseUntilBackup: true, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderWait, Wait: 3 * time.Hour}}
	l, log, _ := loop(d)
	l.Round(context.Background())
	if len(d.backups) != 1 || d.backups[0] != "schedule" {
		t.Fatalf("the backups of the round: %v", d.backups)
	}
	if got := strings.Join(d.did, " "); !strings.HasPrefix(got, "migrate backup migrate ready") {
		t.Fatalf("the round did not back up and then migrate: %s", got)
	}
	if strings.Contains(log.String(), "did not run") {
		t.Fatalf("the migration is reported as failed after it went on: %s", log.String())
	}
}

// A backup for an upgrade that was made and noted but not reported is a backup: the upgrade goes on
// with it in the same round, and the log does not call it a failure.
func TestAnUpgradeBackupTheConsoleWasNotToldOfLetsTheUpgradeGoOn(t *testing.T) {
	d := &duties{ready: true, refuseUntilBackup: true, notReported: true, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderWait, Wait: 3 * time.Hour}}
	l, log, _ := loop(d)
	l.Round(context.Background())
	if got := strings.Join(d.did, " "); !strings.HasPrefix(got, "migrate backup migrate ready") {
		t.Fatalf("the round did not back up and then migrate: %s", got)
	}
	if strings.Contains(log.String(), "the backup before the upgrade failed") || strings.Contains(log.String(), "did not run") {
		t.Fatalf("a backup that was made is reported as a failure: %s", log.String())
	}
}

// The backup an upgrade waited for counts too: when the console was not told of it and says "now" in
// the same round, no second backup follows.
func TestAnUpgradeBackupTheConsoleWasNotToldOfIsNotFollowedByAnotherAtTheConsolesOrder(t *testing.T) {
	d := &duties{ready: true, refuseUntilBackup: true, notReported: true, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderBackup, Reason: "schedule", Keep: 42}}
	l, _, _ := loop(d)
	l.Round(context.Background())
	if len(d.backups) != 1 {
		t.Fatalf("the round made %d backups: %v", len(d.backups), d.backups)
	}
}

// The hold is for the console's scheduled orders only. An administrator's "back up now" has been
// claimed by the console when the worker asks, and the console says "being made" until it is
// reported: dropping it would leave that false for hours.
func TestABackupAnAdministratorAskedForIsMadeDuringTheHoldAfterABackupNobodyWasToldOf(t *testing.T) {
	d := &duties{ready: true, notReported: true, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderBackup, Reason: "schedule", Keep: 42}}
	l, _, _ := loop(d)
	clock := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	l.Now = func() time.Time { return clock }
	l.Round(context.Background())
	d.order = worker.Order{Kind: worker.OrderBackup, Reason: "request", Keep: 42}
	clock = clock.Add(time.Second)
	l.Round(context.Background())
	if len(d.backups) != 2 || d.backups[1] != "request" {
		t.Fatalf("the request made during the hold was dropped: %v", d.backups)
	}
}

// An interval shorter than a round does not shorten the wait: the console is asked again every
// round, and a wait of seconds would be no wait.
func TestTheWaitAfterABackupNobodyWasToldOfIsNeverShorterThanARound(t *testing.T) {
	d := &duties{ready: true, notReported: true, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderBackup, Reason: "schedule", Keep: 42}}
	l, _, _ := loop(d)
	l.Interval = 10 * time.Second
	clock := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	l.Now = func() time.Time { return clock }
	l.Round(context.Background())
	clock = clock.Add(worker.RoundAtMost - time.Second)
	l.Round(context.Background())
	if len(d.backups) != 1 {
		t.Fatalf("a second backup after less than a round: %v", d.backups)
	}
	clock = clock.Add(2 * time.Second)
	l.Round(context.Background())
	if len(d.backups) != 2 {
		t.Fatalf("no backup after the round: %v", d.backups)
	}
}

// While the console cannot answer, a backup it was not told of is no failure either: the worker's
// own interval counts from the backup in its folder, which is there.
func TestABackupOnTheWorkersOwnIntervalThatCouldNotBeReportedIsNoFailure(t *testing.T) {
	d := &duties{ready: true, notReported: true, fail: map[string]bool{"next": true}}
	l, log, _ := loop(d)
	l.Round(context.Background())
	if len(d.backups) != 1 {
		t.Fatalf("backups: %v", d.backups)
	}
	if strings.Contains(log.String(), "the backup failed") {
		t.Fatalf("a backup that was made is reported as a failure: %s", log.String())
	}
}

// A backup that fails is not tried again every minute: each try dumps the database and tells the
// administrators. It is tried again after the worker's interval, as a failed scheduled backup is.
func TestAFailedBackupBeforeAnUpgradeWaitsAWholeInterval(t *testing.T) {
	d := &duties{ready: true, refuseUntilBackup: true, fail: map[string]bool{"backup": true}, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderWait, Wait: time.Hour}}
	l, log, _ := loop(d)
	clock := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	l.Now = func() time.Time { return clock }
	l.Round(context.Background())
	l.Round(context.Background())
	if len(d.backups) != 1 {
		t.Fatalf("the backup was tried %d times within the interval", len(d.backups))
	}
	if !strings.Contains(log.String(), "the backup before the upgrade failed") {
		t.Fatalf("the failure is not in the log: %s", log.String())
	}
	clock = clock.Add(l.Interval + time.Second)
	d.fail["backup"] = false
	l.Round(context.Background())
	if len(d.backups) != 2 || d.backupsMade != 1 {
		t.Fatalf("after the interval: %v, %d made", d.backups, d.backupsMade)
	}
}

// A backup that was made and the console was not told of (the console's table lacks a column of a
// newer release, say) leaves the console saying "now" at the next round, and the worker would dump
// the database again at once, round after round, while the pruning to the newest few wore away the
// history. The worker waits a whole interval, and says why.
func TestABackupTheConsoleWasNotToldOfIsNotMadeAgainAtOnce(t *testing.T) {
	d := &duties{ready: true, notReported: true, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderBackup, Reason: "schedule", Keep: 42}}
	l, log, _ := loop(d)
	clock := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	l.Now = func() time.Time { return clock }
	if wait := l.Round(context.Background()); wait != worker.RoundAtMost {
		t.Fatalf("the round after a backup nobody was told of waits %s, not a round", wait)
	}
	l.Round(context.Background())
	if len(d.backups) != 1 {
		t.Fatalf("the backup was made %d times within the interval", len(d.backups))
	}
	if !strings.Contains(log.String(), "the console was not told") {
		t.Fatalf("the log does not say why: %s", log.String())
	}
	clock = clock.Add(l.Interval + time.Second)
	l.Round(context.Background())
	if len(d.backups) != 2 {
		t.Fatalf("after the interval: %v", d.backups)
	}
}

// The backup that an upgrade waits for is made once per interval also when the check still
// refuses after it was made and noted: the check then looks at another database than the worker
// notes in, or its age is shorter than a backup can be. Backing up every minute would help
// nobody and fill the folder.
func TestAnUpgradeThatStillWaitsAfterItsBackupBacksUpOnlyOncePerInterval(t *testing.T) {
	d := &duties{ready: true, refuseAlways: true, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderWait, Wait: time.Hour}}
	l, log, _ := loop(d)
	clock := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	l.Now = func() time.Time { return clock }
	l.Round(context.Background())
	l.Round(context.Background())
	if len(d.backups) != 1 {
		t.Fatalf("the backup was made %d times within the interval", len(d.backups))
	}
	var said bool
	for _, line := range strings.Split(log.String(), "\n") {
		said = said || (strings.Contains(line, "level=ERROR") && strings.Contains(line, "does not see the noted backup"))
	}
	if !said {
		t.Fatalf("the log does not say, as an error, that the check does not see the backup: %s", log.String())
	}
	clock = clock.Add(l.Interval + time.Second)
	l.Round(context.Background())
	if len(d.backups) != 2 {
		t.Fatalf("after the interval: %v", d.backups)
	}
}

// Only the refusal for want of a backup makes one. Another failure of the migration, such as a
// full disk or a broken migration, is no reason to dump the database.
func TestAnotherFailedMigrationMakesNoBackup(t *testing.T) {
	d := &duties{ready: true, fail: map[string]bool{"migrate": true}, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderWait, Wait: time.Hour}}
	l, _, _ := loop(d)
	l.Round(context.Background())
	if len(d.backups) != 0 {
		t.Fatalf("a failed migration made backups: %v", d.backups)
	}
}

// roundEnds runs a round and fails when it does not end soon: a duty that waits without a limit
// would end every schedule after it for good.
func roundEnds(t *testing.T, l *worker.Loop) {
	t.Helper()
	done := make(chan struct{})
	go func() { l.Round(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the round did not end: a duty without a limit holds every backup after it")
	}
}

// A quick duty that waits, such as a checkpoint behind the lock of the audit chain or a query on
// a connection that went silent, is cut short, and the backup of the round still happens.
func TestAQuickDutyThatHangsDoesNotHoldTheBackup(t *testing.T) {
	for _, hung := range []string{"checkpoint", "next"} {
		d := &duties{ready: true, hang: map[string]bool{hung: true}, dbNow: time.Now(),
			order: worker.Order{Kind: worker.OrderBackup, Reason: "schedule", Keep: 42}}
		l, log, _ := loop(d)
		l.DutyLimit = 50 * time.Millisecond
		roundEnds(t, l)
		if len(d.backups) != 1 {
			t.Errorf("with %s hanging: %d backups, want 1 (steps %v)", hung, len(d.backups), d.did)
		}
		// A console that does not answer is said only at debug level, by design.
		if hung == "checkpoint" && !strings.Contains(log.String(), "deadline exceeded") {
			t.Errorf("with %s hanging, the log does not say why: %s", hung, log.String())
		}
	}
}

// A backup whose tool hangs ends at its limit, so the schedule goes on.
func TestABackupThatHangsEndsAtItsLimit(t *testing.T) {
	d := &duties{ready: true, hang: map[string]bool{"backup": true}, dbNow: time.Now(),
		order: worker.Order{Kind: worker.OrderBackup, Reason: "schedule", Keep: 42}}
	l, log, _ := loop(d)
	l.BackupLimit = 50 * time.Millisecond
	roundEnds(t, l)
	if !strings.Contains(log.String(), "the backup failed") {
		t.Fatalf("the log does not say the backup failed: %s", log.String())
	}
}

// Run ends when its context does.
func TestRunEndsWithItsContext(t *testing.T) {
	d := &duties{ready: false}
	l, _, _ := loop(d)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not end with its context")
	}
}
