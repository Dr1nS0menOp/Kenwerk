// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// Spec 104, D9: the Welcome space and the record of it are made together, and a failure halfway
// leaves neither.

// breakInserts makes every insert or update of table that matches condition fail on purpose, the
// way a failure halfway through the making would. The returned function ends it.
func (e *env) breakInserts(table, condition string) (repair func()) {
	e.t.Helper()
	ctx := context.Background()
	for _, statement := range []string{
		`CREATE FUNCTION broken_on_purpose() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'broken on purpose'; END $$`,
		`CREATE TRIGGER broken_on_purpose BEFORE INSERT OR UPDATE ON ` + table + ` FOR EACH ROW WHEN (` + condition + `) EXECUTE FUNCTION broken_on_purpose()`,
	} {
		if _, err := e.app.Pool().Exec(ctx, statement); err != nil {
			e.t.Fatal(err)
		}
	}
	return func() {
		e.t.Helper()
		for _, statement := range []string{`DROP TRIGGER broken_on_purpose ON ` + table, `DROP FUNCTION broken_on_purpose()`} {
			if _, err := e.app.Pool().Exec(ctx, statement); err != nil {
				e.t.Fatal(err)
			}
		}
	}
}

// exampleLeftNothing says whether nothing of a failed making is left: no space, no example
// person, no page of a space, and no record of the space.
func (e *env) exampleLeftNothing() bool {
	e.t.Helper()
	return e.spaceCount() == 0 && len(e.examplePeople()) == 0 &&
		e.count("SELECT count(*) FROM pages WHERE kind <> 'template'") == 0 &&
		e.count("SELECT count(*) FROM settings WHERE key = 'example_space_made'") == 0
}

func TestTheRecordOfTheExampleSpaceIsWrittenWithTheSpaceOrNotAtAll(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	repair := e.breakInserts("settings", "NEW.key = 'example_space_made'")
	admin.want(http.StatusInternalServerError, "POST", "/api/v1/admin/example-space", nil)
	if !e.exampleLeftNothing() {
		t.Fatal("the record could not be written, so the space and its people must not exist either")
	}
	repair()
	admin.ok("POST", "/api/v1/admin/example-space", nil)
	if state := admin.ok("GET", "/api/v1/admin/example-space", nil); state["space"] == nil || state["made_at"] == nil || state["people"].(float64) != 4 {
		t.Fatalf("after the repair the space is made and recorded: %v", state)
	}
}

func TestAFailureWhileTheExampleIsFilledTakesWhatWasMadeAway(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	repair := e.breakInserts("comments", "true")
	admin.want(http.StatusInternalServerError, "POST", "/api/v1/admin/example-space", nil)
	if !e.exampleLeftNothing() {
		t.Fatal("the pages were made but not the comments; the whole of it must be gone")
	}
	if state := admin.ok("GET", "/api/v1/admin/example-space", nil); state["space"] != nil || state["made_at"] != nil || state["people"].(float64) != 0 {
		t.Fatalf("the administration shows no example space: %v", state)
	}
	repair()
	admin.ok("POST", "/api/v1/admin/example-space", nil)
	if e.spaceCount() != 1 || len(e.examplePeople()) != 4 {
		t.Fatal("it can be made again, with nothing of the first attempt in the way")
	}
}

func TestAFailedMakingKeepsTheRecordOfAnEarlierRemoval(t *testing.T) {
	e, admin := exampleSpace(t)
	admin.ok("DELETE", "/api/v1/admin/example-space", nil)
	removed := admin.ok("GET", "/api/v1/admin/example-space", nil)["removed_at"]
	if removed == nil {
		t.Fatal("the removal is recorded")
	}
	e.breakInserts("comments", "true")
	admin.want(http.StatusInternalServerError, "POST", "/api/v1/admin/example-space", nil)
	state := admin.ok("GET", "/api/v1/admin/example-space", nil)
	if state["space"] != nil || state["removed_at"] != removed || state["people"].(float64) != 0 {
		t.Fatalf("the state is what it was before the failed attempt: %v", state)
	}
}

func TestAFailureBeforeAnythingWasMadeIsTriedAgainByTheWorker(t *testing.T) {
	e := newEnvWith(t, withExample)
	e.user("admin@example.com", identity.AllGlobalPermissions...)
	repair := e.breakInserts("settings", "NEW.key = 'example_space_made'")
	e.tick()
	if !e.exampleLeftNothing() || e.count("SELECT count(*) FROM settings WHERE key = 'example_space_offered'") != 0 {
		t.Fatal("nothing was made and nothing was decided, so the worker must try again")
	}
	repair()
	e.tickAgain()
	if e.spaceCount() != 1 {
		t.Fatal("the worker makes the space at its next turn")
	}
}

// slowInserts makes every insert into table wait, so a making that fills the example takes longer
// than the time a test gives it.
func (e *env) slowInserts(table string, seconds float64) {
	e.t.Helper()
	ctx := context.Background()
	for _, statement := range []string{
		fmt.Sprintf(`CREATE FUNCTION slow_on_purpose() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(%v); RETURN NEW; END $$`, seconds),
		`CREATE TRIGGER slow_on_purpose BEFORE INSERT ON ` + table + ` FOR EACH ROW EXECUTE FUNCTION slow_on_purpose()`,
	} {
		if _, err := e.app.Pool().Exec(ctx, statement); err != nil {
			e.t.Fatal(err)
		}
	}
}

// A worker that is stopped while it makes the example space cuts the making off. What was made is
// taken away, and nothing is decided, so the next start makes the space (spec 104, D9).
func TestAMakingThatTheWorkerStopsIsTriedAgainAtTheNextStart(t *testing.T) {
	e := newEnvWith(t, withExample)
	e.user("admin@example.com", identity.AllGlobalPermissions...)
	e.slowInserts("comments", 0.5)
	ctx, stop := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer stop()
	for _, task := range e.app.PeriodicTasks() {
		if task.Name == "example-space" {
			if err := task.Run(ctx); err == nil {
				t.Fatal("the making was cut off, so the task reports it")
			}
		}
	}
	if !e.exampleLeftNothing() || e.count("SELECT count(*) FROM settings WHERE key = 'example_space_offered'") != 0 {
		t.Fatal("what was made is taken away, and nothing is decided")
	}
	if _, err := e.app.Pool().Exec(context.Background(), "DROP TRIGGER slow_on_purpose ON comments"); err != nil {
		t.Fatal(err)
	}
	e.tickAgain()
	if e.spaceCount() != 1 {
		t.Fatal("the next start makes the space")
	}
}

func TestAFailureWhileTheExampleIsFilledIsNotTriedAgainByTheWorker(t *testing.T) {
	e := newEnvWith(t, withExample)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	repair := e.breakInserts("comments", "true")
	e.tick()
	if !e.exampleLeftNothing() {
		t.Fatal("what was made halfway must be taken away")
	}
	repair()
	e.tickAgain()
	if e.spaceCount() != 0 {
		t.Fatal("a making that failed halfway is decided: the worker does not repeat 300 calls every ten seconds")
	}
	if state := admin.ok("GET", "/api/v1/admin/example-space", nil); state["decided"] != true {
		t.Fatalf("the administration says it was decided: %v", state)
	}
	admin.ok("POST", "/api/v1/admin/example-space", nil)
	if e.spaceCount() != 1 {
		t.Fatal("an administrator can still add it by hand")
	}
}
