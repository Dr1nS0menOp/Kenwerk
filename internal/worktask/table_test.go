// SPDX-License-Identifier: Apache-2.0

package worktask_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Spec 118, D28: the application role may add a request, enter the code of a task that waits for
// one, and cancel a task that has not begun to run. The trigger of the table holds that rule, so it
// holds when GrantApp of a release before this one grants more.

func insertTask(t *testing.T, pool *pgxpool.Pool, kind, state string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(), `INSERT INTO ops.tasks (id, kind, tier, state, requested_by) VALUES ($1, $2, 1, $3, gen_random_uuid())`, id, kind, state); err != nil {
		t.Fatalf("insert a %s task: %v", state, err)
	}
	return id
}

func refused(t *testing.T, pool *pgxpool.Pool, why, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err == nil {
		t.Errorf("the application role may %s: %s", why, sql)
	}
}

// refusedEach runs every statement as the application role and wants each refused; the map key
// says what the statement tries.
func refusedEach(t *testing.T, pool *pgxpool.Pool, statements map[string]string) {
	t.Helper()
	for what, sql := range statements {
		refused(t, pool, what, sql)
	}
}

// refusedAddedAsAnyStateButRequested wants every insert refused whose state is not requested,
// with finished_at set where the state is one that ends a task, so only the state can be at fault.
func refusedAddedAsAnyStateButRequested(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	endStates := map[string]bool{"done": true, "failed": true, "refused": true, "cancelled": true}
	for _, state := range []string{"awaiting_code", "confirmed", "running", "done", "failed", "refused", "cancelled"} {
		finished := "NULL"
		if endStates[state] {
			finished = "now()"
		}
		if _, err := pool.Exec(context.Background(), `INSERT INTO ops.tasks (id, kind, tier, state, requested_by, finished_at) VALUES ($1, 'probe', 1, $2, gen_random_uuid(), `+finished+`)`,
			uuid.New(), state); err == nil {
			t.Errorf("the application role added a task as %s", state)
		}
	}
}

// requestsTheApplicationRoleMayNotAdd are inserts that fill a column only the worker writes.
var requestsTheApplicationRoleMayNotAdd = map[string]string{
	"add a claimed task":      `INSERT INTO ops.tasks (id, kind, tier, state, requested_by, claimed_by) VALUES (gen_random_uuid(), 'a', 1, 'requested', gen_random_uuid(), gen_random_uuid())`,
	"add a sealed task":       `INSERT INTO ops.tasks (id, kind, tier, state, requested_by, seal) VALUES (gen_random_uuid(), 'b', 1, 'requested', gen_random_uuid(), decode(repeat('ab', 32), 'hex'))`,
	"add a task with a code":  `INSERT INTO ops.tasks (id, kind, tier, state, requested_by, code_entered) VALUES (gen_random_uuid(), 'c', 1, 'requested', gen_random_uuid(), '1234567890')`,
	"add a task with a step":  `INSERT INTO ops.tasks (id, kind, tier, state, requested_by, step) VALUES (gen_random_uuid(), 'd', 1, 'requested', gen_random_uuid(), 'done already')`,
	"add a task with a try":   `INSERT INTO ops.tasks (id, kind, tier, state, requested_by, wrong_codes) VALUES (gen_random_uuid(), 'e', 1, 'requested', gen_random_uuid(), 2)`,
	"add a task with a shown": `INSERT INTO ops.tasks (id, kind, tier, state, requested_by, code_shown_at) VALUES (gen_random_uuid(), 'f', 1, 'requested', gen_random_uuid(), now())`,
}

// changesTheApplicationRoleMayNotMake are changes to an open request that only the worker, as the
// owner of the tables, may make.
var changesTheApplicationRoleMayNotMake = map[string]string{
	"change the params":      `UPDATE ops.tasks SET params = '{"x":1}'`,
	"change the tier":        `UPDATE ops.tasks SET tier = 1`,
	"change the kind":        `UPDATE ops.tasks SET kind = 'other'`,
	"seal a task":            `UPDATE ops.tasks SET seal = decode(repeat('ab', 32), 'hex')`,
	"claim a task":           `UPDATE ops.tasks SET claimed_by = gen_random_uuid()`,
	"write a step":           `UPDATE ops.tasks SET step = 'x'`,
	"confirm a task":         `UPDATE ops.tasks SET state = 'confirmed'`,
	"run a task":             `UPDATE ops.tasks SET state = 'running'`,
	"finish a task":          `UPDATE ops.tasks SET state = 'done'`,
	"fail a task":            `UPDATE ops.tasks SET state = 'failed'`,
	"enter a code at once":   `UPDATE ops.tasks SET code_entered = '1234567890'`,
	"date a code":            `UPDATE ops.tasks SET code_entered_at = now()`,
	"end a task by its time": `UPDATE ops.tasks SET finished_at = now()`,
	"remove a task":          `DELETE FROM ops.tasks`,
	"empty the table":        `TRUNCATE ops.tasks`,
}

func TestTheApplicationRoleMayOnlyAddARequestAndTakeItBack(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	app := testutil.AppPool(t, tdb)
	ctx := context.Background()

	refusedAddedAsAnyStateButRequested(t, app)
	refusedEach(t, app, requestsTheApplicationRoleMayNotAdd)

	id := insertTask(t, app, "probe", "requested")

	refusedEach(t, app, changesTheApplicationRoleMayNotMake)

	// Taking it back is the one change of state it may make, and the database ends the task itself.
	if _, err := app.Exec(ctx, `UPDATE ops.tasks SET state = 'cancelled' WHERE id = $1`, id); err != nil {
		t.Fatalf("cancel a requested task: %v", err)
	}
	var finished bool
	if err := tdb.Pool.QueryRow(ctx, `SELECT finished_at IS NOT NULL FROM ops.tasks WHERE id = $1`, id).Scan(&finished); err != nil || !finished {
		t.Fatalf("a cancelled task ends: %v %v", finished, err)
	}
	refused(t, app, "bring a cancelled task back", `UPDATE ops.tasks SET state = 'requested' WHERE id = $1`, id)
}

// A request names the person who asked and is dated by the database (D41): the application role
// cannot leave the asker out, set a delay of its own, or date a request back to take the place of
// an older one in the queue.
func TestARequestOfTheApplicationRoleNamesItsAskerAndIsDatedByTheDatabase(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	app := testutil.AppPool(t, tdb)
	ctx := context.Background()

	refusedEach(t, app, map[string]string{
		"add a request that names nobody":       `INSERT INTO ops.tasks (id, kind, tier, state) VALUES (gen_random_uuid(), 'a', 1, 'requested')`,
		"add a request with a delay of its own": `INSERT INTO ops.tasks (id, kind, tier, state, requested_by, not_before) VALUES (gen_random_uuid(), 'b', 1, 'requested', gen_random_uuid(), now() + interval '1 day')`,
	})

	id := uuid.New()
	if _, err := app.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state, requested_by, requested_at)
		VALUES ($1, 'probe', 1, 'requested', gen_random_uuid(), now() - interval '1 year')`, id); err != nil {
		t.Fatalf("add a request with a date of its own: %v", err)
	}
	var recent bool
	if err := tdb.Pool.QueryRow(ctx, `SELECT requested_at > now() - interval '1 minute' FROM ops.tasks WHERE id = $1`, id).Scan(&recent); err != nil || !recent {
		t.Fatalf("a request dated by the application role keeps its date: recent %v, %v", recent, err)
	}
}

// A request is dated by the clock of the database at the moment it is added, not by the start of
// its transaction (D44): two requests added in one transaction keep their order.
func TestARequestIsDatedByTheClockAndNotByTheStartOfItsTransaction(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	app := testutil.AppPool(t, tdb)
	ctx := context.Background()
	tx, err := app.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, kind := range []string{"first", "second"} {
		if _, err := tx.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state, requested_by) VALUES (gen_random_uuid(), $1, 1, 'requested', gen_random_uuid())`, kind); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SELECT pg_sleep(0.02)`); err != nil {
			t.Fatal(err)
		}
	}
	var dates int
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT requested_at) FROM ops.tasks`).Scan(&dates); err != nil || dates != 2 {
		t.Fatalf("two requests of one transaction have %d dates, %v", dates, err)
	}
}

// The database dates the code of a task when it is entered, so the worker can tell a code entered
// in time from one that ran out, however late it reads the task (D44). The application role cannot
// write the date itself, and a code taken away takes its date with it.
func TestTheDatabaseDatesACodeWhenItIsEntered(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	app := testutil.AppPool(t, tdb)
	ctx := context.Background()
	id := uuid.New()
	if _, err := tdb.Pool.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state, code_shown_at) VALUES ($1, 'probe', 3, 'awaiting_code', now() - interval '1 hour')`, id); err != nil {
		t.Fatal(err)
	}
	refused(t, app, "write the date of a code itself", `UPDATE ops.tasks SET code_entered = '1234567890', code_entered_at = now() - interval '1 hour' WHERE id = $1`, id)
	if _, err := app.Exec(ctx, `UPDATE ops.tasks SET code_entered = '1234567890' WHERE id = $1`, id); err != nil {
		t.Fatalf("enter a code: %v", err)
	}
	var recent bool
	if err := tdb.Pool.QueryRow(ctx, `SELECT code_entered_at > now() - interval '1 minute' FROM ops.tasks WHERE id = $1`, id).Scan(&recent); err != nil || !recent {
		t.Fatalf("the date of the code entered: recent %v, %v", recent, err)
	}
	if _, err := tdb.Pool.Exec(ctx, `UPDATE ops.tasks SET code_entered = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	var dated bool
	if err := tdb.Pool.QueryRow(ctx, `SELECT code_entered_at IS NOT NULL FROM ops.tasks WHERE id = $1`, id).Scan(&dated); err != nil || dated {
		t.Fatalf("a code taken away keeps its date: %v, %v", dated, err)
	}
}

// The worker, as the owner of the table, adds a request with no asker (the command of the worker,
// CSL-434) and with a delay; the rule is the application role's alone (D41).
func TestTheOwnerMayAddARequestWithNoAskerAndADelay(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	if _, err := tdb.Pool.Exec(context.Background(), `INSERT INTO ops.tasks (id, kind, tier, state, not_before)
		VALUES (gen_random_uuid(), 'probe', 1, 'requested', now() + interval '1 day')`); err != nil {
		t.Fatalf("the owner adds a request: %v", err)
	}
}

// A task can be cancelled before it runs, with a code waiting or confirmed, and never once it runs.
func TestATaskCannotBeCancelledOnceItRuns(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	app := testutil.AppPool(t, tdb)
	ctx := context.Background()
	for _, c := range []struct {
		state  string
		cancel bool
	}{{"requested", true}, {"awaiting_code", true}, {"confirmed", true}, {"running", false}} {
		id := uuid.New()
		if _, err := tdb.Pool.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state) VALUES ($1, 'probe', 1, $2)`, id, c.state); err != nil {
			t.Fatal(err)
		}
		_, err := app.Exec(ctx, `UPDATE ops.tasks SET state = 'cancelled' WHERE id = $1`, id)
		if (err == nil) != c.cancel {
			t.Errorf("cancel a task that is %s: %v, want allowed %v", c.state, err, c.cancel)
		}
		if _, err := tdb.Pool.Exec(ctx, `DELETE FROM ops.tasks WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
}

// A code is entered only while one waits for it.
func TestACodeIsEnteredOnlyWhileOneWaits(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	app := testutil.AppPool(t, tdb)
	ctx := context.Background()
	waiting := uuid.New()
	other := uuid.New()
	for id, state := range map[uuid.UUID]string{waiting: "awaiting_code", other: "requested"} {
		kind := "probe"
		if id == other {
			kind = "adjust"
		}
		if _, err := tdb.Pool.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state) VALUES ($1, $2, 3, $3)`, id, kind, state); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.Exec(ctx, `UPDATE ops.tasks SET code_entered = '1234567890' WHERE id = $1`, waiting); err != nil {
		t.Fatalf("enter a code while one waits: %v", err)
	}
	refused(t, app, "enter a code where none waits", `UPDATE ops.tasks SET code_entered = '1234567890' WHERE id = $1`, other)
}

// GrantApp of the release before this one grants UPDATE and DELETE on every table of ops again each
// time it starts. The trigger must hold the rule whatever the grants say (D28).
func TestTheRuleHoldsWhenAnOlderReleaseGrantsEverything(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	app := testutil.AppPool(t, tdb)
	ctx := context.Background()
	role := ""
	if err := app.QueryRow(ctx, "SELECT current_user").Scan(&role); err != nil {
		t.Fatal(err)
	}
	if _, err := tdb.Pool.Exec(ctx, "GRANT SELECT, INSERT, UPDATE, DELETE, TRUNCATE ON ALL TABLES IN SCHEMA ops TO "+role); err != nil {
		t.Fatal(err)
	}
	insertTask(t, app, "probe", "requested")
	for what, sql := range map[string]string{
		"change the params": `UPDATE ops.tasks SET params = '{"x":1}'`,
		"confirm a task":    `UPDATE ops.tasks SET state = 'confirmed'`,
		"seal a task":       `UPDATE ops.tasks SET seal = decode(repeat('ab', 32), 'hex')`,
		"remove a task":     `DELETE FROM ops.tasks`,
		"empty the table":   `TRUNCATE ops.tasks`,
	} {
		refused(t, app, what, sql)
	}
}

// One task of a kind is open at a time, held by the table itself (CSL-406).
func TestOnlyOneTaskOfAKindIsOpen(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	app := testutil.AppPool(t, tdb)
	insertTask(t, app, "probe", "requested")
	if _, err := app.Exec(context.Background(), `INSERT INTO ops.tasks (id, kind, tier, state, requested_by) VALUES (gen_random_uuid(), 'probe', 1, 'requested', gen_random_uuid())`); err == nil {
		t.Fatal("two tasks of a kind are open")
	}
	insertTask(t, app, "adjust", "requested")
}

// A restore excludes every task and a task excludes a restore, whoever asks and in whichever order
// (CSL-406): a prune during a restore would race it.
func TestARestoreAndATaskExcludeEachOther(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	app := testutil.AppPool(t, tdb)
	ctx := context.Background()
	restoreSQL := `INSERT INTO ops.restores (id, backup_name, requested_by_name, state) VALUES ($1, 'kenwerk-20260101T000000Z', 'someone', 'requested')`

	task := insertTask(t, app, "probe", "requested")
	if _, err := app.Exec(ctx, restoreSQL, uuid.New()); err == nil {
		t.Error("a restore began beside an open task")
	}
	if _, err := tdb.Pool.Exec(ctx, `UPDATE ops.tasks SET state = 'done', finished_at = now() WHERE id = $1`, task); err != nil {
		t.Fatal(err)
	}
	restoreID := uuid.New()
	if _, err := app.Exec(ctx, restoreSQL, restoreID); err != nil {
		t.Fatalf("a restore with no task open: %v", err)
	}
	if _, err := app.Exec(ctx, `INSERT INTO ops.tasks (id, kind, tier, state, requested_by) VALUES (gen_random_uuid(), 'adjust', 1, 'requested', gen_random_uuid())`); err == nil {
		t.Error("a task began beside an open restore")
	}
	if _, err := tdb.Pool.Exec(ctx, `UPDATE ops.restores SET finished_at = now(), state = 'done' WHERE id = $1`, restoreID); err != nil {
		t.Fatal(err)
	}
	insertTask(t, app, "adjust", "requested")
}
