// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The limits of the read of a site and the life of its token (spec 125, SEC-356): how a read ends when
// its job is cancelled, its connection is old, or whoever started it is none any more; and who may
// put a host on the list that the read calls. The site is invented, as in confluence_site_import_test.go.

const siteConnectionsRoute = "/api/v1/admin/confluence-connections"

// startRead connects, chooses the invented space, and returns the id of the run and of its job
// without working the queue off.
func (u *user) startRead(d *importSiteDouble) (id, job string) {
	u.e.t.Helper()
	id = u.connect(d)
	run := u.ok("POST", siteConnectionsRoute+"/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	return id, run["job_id"].(string)
}

func (e *env) runState(id string) string {
	e.t.Helper()
	return e.scalar(`SELECT state FROM import_runs WHERE id = $1`, id)
}

func (e *env) runReason(id string) string {
	e.t.Helper()
	return e.scalar(`SELECT coalesce(report->>'reason', '') FROM import_runs WHERE id = $1`, id)
}

// wantTokenGone fails when a token of the invented site is anywhere.
func (e *env) wantTokenGone() {
	e.t.Helper()
	if n := e.connectionRows(); n != 0 {
		e.t.Fatalf("%d connections hold a token", n)
	}
	if where := e.wherever(syntheticToken); len(where) != 0 {
		e.t.Fatalf("the token is in %v", where)
	}
}

func TestACancelledReadOfASiteWipesItsTokenAtOnceAndEndsFailed(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, job := admin.startRead(d)
	if e.connectionRows() != 1 {
		t.Fatal("the connection was not there before the cancel")
	}
	if status, out := admin.do("POST", "/api/v1/admin/jobs/"+job+"/cancel", nil); status/100 != 2 {
		t.Fatalf("cancel: %d %s", status, out)
	}
	e.wantTokenGone()
	if e.runState(id) != "failed" || !strings.Contains(e.runReason(id), "cancelled") {
		t.Fatalf("the run is %s: %s", e.runState(id), e.runReason(id))
	}
	e.runJobs()
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got != 0 {
		t.Fatalf("a cancelled read read %d lists", got)
	}
}

func TestAFailedReadOfASiteCannotBePutBackWhenItsRunIsOver(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	_, job := admin.startRead(d)
	admin.do("POST", "/api/v1/admin/jobs/"+job+"/cancel", nil)
	out := admin.want(http.StatusConflict, "POST", "/api/v1/admin/jobs/"+job+"/retry", nil)
	if !strings.Contains(out, "site_read_over") {
		t.Fatal(out)
	}
	if got := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read_site' AND status = 'queued'`); got != 0 {
		t.Fatalf("%d jobs are queued to read with a token that is gone", got)
	}
}

func TestAFailedReadThatGoesOnInAnotherJobCannotBePutBackAtTheSameTime(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, job := admin.startRead(d)
	// The worker stops with the job running: the run goes on in a fresh job, and the old one failed.
	e.sql(`UPDATE jobs SET status = 'running', started_at = now() - interval '3 minutes', heartbeat_at = now() - interval '3 minutes'
		WHERE kind = 'import_read_site' AND status = 'queued'`)
	e.failStaleJobs()
	if got := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read_site' AND status = 'queued'`); got != 1 {
		t.Fatalf("%d jobs queued for the rest", got)
	}
	out := admin.want(http.StatusConflict, "POST", "/api/v1/admin/jobs/"+job+"/retry", nil)
	if !strings.Contains(out, "site_read_over") {
		t.Fatal(out)
	}
	if got := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read_site' AND status = 'queued'`); got != 1 || e.runState(id) != "reading" {
		t.Fatalf("%d jobs queued, the run is %s", got, e.runState(id))
	}
}

func TestAReadWhoseConnectionIsOlderThanADayFailsAndWipesTheToken(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	e.sql(`UPDATE import_connections SET created_at = now() - interval '25 hours'`)
	e.runJobs()
	if e.runState(id) != "failed" || !strings.Contains(e.runReason(id), "lived as long as it may") {
		t.Fatalf("the run is %s: %s", e.runState(id), e.runReason(id))
	}
	e.wantTokenGone()
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got != 0 {
		t.Fatalf("a connection that lived too long read %d lists", got)
	}
}

func TestTheCleanUpEndsAReadWhoseConnectionIsOlderThanADayWhateverItsJobDoes(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	e.sql(`UPDATE import_connections SET created_at = now() - interval '25 hours'`)
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.runState(id) != "failed" || !strings.Contains(e.runReason(id), "lived as long as it may") {
		t.Fatalf("the run is %s: %s", e.runState(id), e.runReason(id))
	}
	e.wantTokenGone()
}

// A read that crosses the end of the day of its connection while it goes on stops there: the check of
// the connection is made between the steps of the read, and not only when the read begins. The clock of
// the service moves a day on while the first list is asked for, so the test does not depend on how long
// the read takes or how big the invented space is.
func TestAReadThatCrossesTheEndOfTheDayOfItsConnectionStops(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	var late atomic.Bool
	e.app.Exchange().SetClock(func() time.Time {
		if late.Load() {
			return time.Now().Add(25 * time.Hour)
		}
		return time.Now()
	})
	d.setOverride(func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/wiki/api/v2/spaces/9001/pages" {
			late.Store(true)
		}
		return false
	})
	id, _ := admin.startRead(d)
	e.runJobs()
	if e.runState(id) != "failed" || !strings.Contains(e.runReason(id), "lived as long as it may") {
		t.Fatalf("the run is %s: %s", e.runState(id), e.runReason(id))
	}
	e.wantTokenGone()
}

func TestTheCleanUpWipesTheTokenOfARunThatEndedWhateverEndedIt(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	e.sql(`UPDATE import_runs SET state = 'failed', finished_at = now() WHERE id = $1`, id)
	if e.connectionRows() != 1 {
		t.Fatal("the connection was wiped with the change of the state")
	}
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.wantTokenGone()
}

func TestAConnectionThatIsYoungKeepsItsReadWhenTheCleanUpComes(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	e.sql(`UPDATE import_connections SET created_at = now() - interval '23 hours'`)
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.runState(id) != "reading" || e.connectionRows() != 1 {
		t.Fatalf("the run is %s, %d connections", e.runState(id), e.connectionRows())
	}
}

func TestAReadThatNoJobWaitsForIsClearedAndItsTokenWiped(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	// The job is gone without anything having settled it, and the run is older than a job may run.
	e.sql(`UPDATE jobs SET status = 'failed' WHERE kind = 'import_read_site'`)
	e.sql(`UPDATE import_runs SET created_at = now() - interval '3 hours'`)
	if e.connectionRows() != 1 {
		t.Fatal("the connection was wiped before the clean-up came")
	}
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.runState(id) != "failed" {
		t.Fatalf("the run is %s", e.runState(id))
	}
	e.wantTokenGone()
}

func TestAReadStopsWhenTheAdministratorWhoStartedItIsNoneAnyMore(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	e.sql(`DELETE FROM global_grants WHERE subject_type = 'user' AND subject_id = $1 AND permission = $2`, admin.id, identity.PermAdministrator)
	e.runJobs()
	if e.runState(id) != "failed" || !strings.Contains(e.runReason(id), "not an administrator any more") {
		t.Fatalf("the run is %s: %s", e.runState(id), e.runReason(id))
	}
	e.wantTokenGone()
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got != 0 {
		t.Fatalf("a read of someone who is no administrator any more read %d lists", got)
	}
}

func TestAnyAdministratorMayRemoveAConnectionAndTheAuditSaysWhoseItWas(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	other := e.user("other-admin@example.com", identity.AllGlobalPermissions...)
	id, _ := admin.startRead(d)
	other.want(http.StatusNoContent, "DELETE", siteConnectionsRoute+"/"+id, nil)
	e.wantTokenGone()
	if e.runState(id) != "failed" {
		t.Fatalf("the run is %s", e.runState(id))
	}
	removals, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: "import.connection_removed", Limit: 10})
	if err != nil || len(removals) != 1 || removals[0].ActorID != other.id || removals[0].Details["owner"] != admin.id {
		t.Fatalf("the audit does not say who removed it and whose it was: %+v %v", removals, err)
	}
	other.want(http.StatusNotFound, "DELETE", siteConnectionsRoute+"/"+id, nil)
	member := e.user("member-only@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	member.want(http.StatusForbidden, "DELETE", siteConnectionsRoute+"/"+id, nil)
}

// The connection of someone else is not opened for the person who asks, whatever is in its row: the owner
// is checked first, so a row that does not open is the owner's trouble and not an answer to anyone else.
func TestTheConnectionOfSomeoneElseIsNotOpenedForThePersonWhoAsks(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	other := e.user("other-admin@example.com", identity.AllGlobalPermissions...)
	id := admin.connect(d)
	e.sql(`UPDATE import_connections SET credential = '\x00'`)
	other.want(http.StatusNotFound, "GET", siteConnectionsRoute+"/"+id+"/spaces", nil)
	other.want(http.StatusNotFound, "POST", siteConnectionsRoute+"/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	if status, _ := admin.do("GET", siteConnectionsRoute+"/"+id+"/spaces", nil); status == http.StatusNotFound {
		t.Fatal("the owner of a connection that does not open was told it does not exist")
	}
}

func TestAConnectionThatLivedPastItsDayIsNotOfferedAnyMore(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := admin.connect(d)
	e.sql(`UPDATE import_connections SET created_at = now() - interval '25 hours'`)
	admin.want(http.StatusNotFound, "GET", siteConnectionsRoute+"/"+id+"/spaces", nil)
	admin.want(http.StatusNotFound, "POST", siteConnectionsRoute+"/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
}

func TestASecondStartOfAConnectionKeepsTheSnapshotOfTheReadThatGoesOn(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	out := admin.want(http.StatusConflict, "POST", siteConnectionsRoute+"/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	if !strings.Contains(out, "site_import_started") {
		t.Fatal(out)
	}
	e.runJobs()
	if state := e.runState(id); state != "ready" {
		t.Fatalf("the read that was going on ended %s: %s", state, e.runReason(id))
	}
}

func TestAListThatLoopsEndsTheReadAndWipesTheToken(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/spaces/9001/pages" {
			return false
		}
		_, _ = w.Write([]byte(`{"results":[` + importSitePage("9101", "Home", "", "", 0, 1, "<p>x</p>") +
			`],"_links":{"next":"/wiki/api/v2/spaces/9001/pages?cursor=again&limit=250"}}`))
		return true
	})
	id, _ := admin.startRead(d)
	e.runJobs()
	if e.runState(id) != "failed" || !strings.Contains(e.runReason(id), "was not what was expected") {
		t.Fatalf("the run is %s: %s", e.runState(id), e.runReason(id))
	}
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got > 3 {
		t.Fatalf("a list that loops was asked for %d times", got)
	}
	e.wantTokenGone()
}

// runOneJob works off one job of the queue and says whether there was one.
func (e *env) runOneJob() bool {
	e.t.Helper()
	ran, err := e.app.Jobs().RunOnce(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return ran
}

// alwaysAskForAPause makes the site answer every list of pages with a request to wait.
func alwaysAskForAPause(d *importSiteDouble) {
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/spaces/9001/pages" {
			return false
		}
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	})
}

// runRestedJobsWhileReading lets the queued job of the read take its turn again and again, as if its rest
// were over each time, and says how many runs the read has had in all, counting the one before.
func (e *env) runRestedJobsWhileReading(id string, runsBefore int) int {
	e.t.Helper()
	runs := runsBefore
	for e.runState(id) == "reading" && runs < 20 {
		e.sql(`UPDATE jobs SET started_at = now() - interval '1 minute' WHERE kind = 'import_read_site' AND status = 'queued'`)
		if !e.runOneJob() {
			e.t.Fatal("the rested job was not taken again")
		}
		runs++
	}
	return runs
}

// A site that keeps asking for pauses is given its rest: the job goes back to the queue for half an hour,
// and that does not use up the tries that a stopped worker has (resumes). After a few rests the read ends.
func TestASiteThatKeepsAskingForPausesIsGivenItsRestAndTheReadEndsAfterAFewRests(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	alwaysAskForAPause(d)
	id, _ := admin.startRead(d)
	if !e.runOneJob() {
		t.Fatal("there was no job to read")
	}
	if e.runState(id) != "reading" || e.connectionRows() != 1 {
		t.Fatalf("a read that stopped for the site's pauses ended %s: %s", e.runState(id), e.runReason(id))
	}
	if got := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read_site' AND status = 'queued' AND started_at > now() + interval '20 minutes'`); got != 1 {
		t.Fatalf("%d jobs are queued to take it up again after a long rest", got)
	}
	if e.runOneJob() {
		t.Fatal("the job that rests was taken again at once")
	}
	runs := e.runRestedJobsWhileReading(id, 1)
	if e.runState(id) != "failed" || !strings.Contains(e.runReason(id), "too often") {
		t.Fatalf("the run is %s: %s", e.runState(id), e.runReason(id))
	}
	if runs != 7 {
		t.Fatalf("the read was tried %d times, want the first and six rests", runs)
	}
	e.wantTokenGone()
}

// The tries of a stopped worker and the rests of a site are counted apart: a read that the site rested
// twice still has all its three tries after a stop of the worker.
func TestTheRestsOfASiteDoNotUseUpTheTriesOfAStoppedWorker(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	alwaysAskForAPause(d)
	id, _ := admin.startRead(d)
	for range 2 {
		e.sql(`UPDATE jobs SET started_at = now() - interval '1 minute' WHERE kind = 'import_read_site' AND status = 'queued'`)
		if !e.runOneJob() {
			t.Fatal("there was no job to read")
		}
	}
	if got := e.count(`SELECT resumes FROM import_connections WHERE id = $1`, id); got != 0 {
		t.Fatalf("the rests of the site used up %d tries of the worker", got)
	}
}

// A job that the run does not name any more, because another job that waits has it now, settles nothing
// when a stopped worker leaves it: it does not take the read up again, and does not end it (spec 119, D49).
func TestAJobThatDoesNotOwnTheRunOfASiteLeavesItAlone(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, first := admin.startRead(d)
	second := uuid.NewString()
	e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by, started_at)
		SELECT $2, kind, 'queued', payload, created_by, now() + interval '1 hour' FROM jobs WHERE id = $1`, first, second)
	e.sql(`UPDATE import_runs SET job_id = $2 WHERE id = $1`, id, second)
	e.sql(`UPDATE jobs SET status = 'running', started_at = now() - interval '3 minutes', heartbeat_at = now() - interval '3 minutes'
		WHERE id = $1`, first)
	e.failStaleJobs()
	if got := e.runState(id); got != "reading" {
		t.Fatalf("a job that was left behind ended the run: %s", got)
	}
	if got := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read_site' AND status = 'queued'`); got != 1 {
		t.Fatalf("%d jobs wait to read, want only the one the run names", got)
	}
	if got := e.count(`SELECT resumes FROM import_connections WHERE id = $1`, id); got != 0 {
		t.Fatalf("a job that was left behind used up %d tries of the worker", got)
	}
}

// The tries after a stop of the worker wait a little, so a worker that stops again and again does not
// send the next job at once.
func TestAReadThatAStoppedWorkerLeftIsTakenUpAgainAfterAWhile(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	admin.startRead(d)
	e.sql(`UPDATE jobs SET status = 'running', started_at = now() - interval '3 minutes', heartbeat_at = now() - interval '3 minutes'
		WHERE kind = 'import_read_site' AND status = 'queued'`)
	e.failStaleJobs()
	if got := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read_site' AND status = 'queued' AND started_at > now()`); got != 1 {
		t.Fatalf("%d jobs wait for later", got)
	}
	if e.runOneJob() {
		t.Fatal("the job was taken again at once")
	}
}

// A site that keeps answering with a pause is asked again after each pause, and an administrator removes
// the connection meanwhile: no call is sent with the token after that, however many pauses are left.
func TestAReadThatIsPausedByTheSiteStopsWhenItsConnectionIsRemovedMeanwhile(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	var id string
	var mu sync.Mutex
	asked := 0
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/spaces/9001/pages" {
			return false
		}
		mu.Lock()
		asked++
		removeNow := asked == 3
		mu.Unlock()
		if removeNow {
			admin.want(http.StatusNoContent, "DELETE", siteConnectionsRoute+"/"+id, nil)
		}
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	})
	id, _ = admin.startRead(d)
	e.runJobs()
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got != 3 {
		t.Fatalf("the list was asked for %d times, want 3: the third call was the last one with the token", got)
	}
	if e.runState(id) != "failed" {
		t.Fatalf("the run is %s", e.runState(id))
	}
	e.wantTokenGone()
}

// An administrator who removes a connection takes the lock of its run before that of its connection, as
// every other end of a run does, so the two can never wait for each other.
func TestRemovingAConnectionLocksTheRunBeforeTheConnection(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	ctx := context.Background()
	holder, err := e.app.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := holder.Exec(ctx, `SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		status, _ := admin.do("DELETE", siteConnectionsRoute+"/"+id, nil)
		done <- status
	}()
	select {
	case status := <-done:
		t.Fatalf("the removal went on past a run that was locked: %d", status)
	case <-time.After(700 * time.Millisecond):
	}
	if _, err := holder.Exec(ctx, `SELECT 1 FROM import_connections WHERE id = $1 FOR UPDATE NOWAIT`, id); err != nil {
		t.Fatalf("the removal holds the connection while it waits for the run: %v", err)
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case status := <-done:
		if status != http.StatusNoContent {
			t.Fatalf("the removal answered %d", status)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the removal never went on")
	}
}

// A retry of a read looks at its run with the row locked, so a read that ends at the same moment is not
// put back after it ended.
func TestARetryOfAReadWaitsForTheLockOfItsRun(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, job := admin.startRead(d)
	e.sql(`UPDATE jobs SET status = 'failed', finished_at = now() WHERE kind = 'import_read_site'`)
	ctx := context.Background()
	holder, err := e.app.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := holder.Exec(ctx, `SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		status, _ := admin.do("POST", "/api/v1/admin/jobs/"+job+"/retry", nil)
		done <- status
	}()
	select {
	case status := <-done:
		t.Fatalf("the retry looked at a run that was locked: %d", status)
	case <-time.After(700 * time.Millisecond):
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case status := <-done:
		if status/100 != 2 {
			t.Fatalf("the retry answered %d", status)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the retry never went on")
	}
}

// failChangesOfRun makes every change of the run with this id fail, as a database that is in trouble would.
func (e *env) failChangesOfRun(id string) {
	e.t.Helper()
	e.sql(`CREATE FUNCTION fail_for_run() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.id = '` + id + `' THEN RAISE EXCEPTION 'failing on purpose'; END IF; RETURN NEW; END $$`)
	e.sql(`CREATE TRIGGER fail_for_run BEFORE UPDATE ON import_runs FOR EACH ROW EXECUTE FUNCTION fail_for_run()`)
}

// addSiteRun puts a run with its connection in the database as it would stand, with the age of its
// connection and the state of its run given.
func (e *env) addSiteRun(owner, state, age string) string {
	e.t.Helper()
	id := uuid.NewString()
	e.sql(`INSERT INTO import_runs (id, kind, state, object_key, filename, created_by, source, source_site, created_at)
		VALUES ($1, 'confluence', $2, $5, 'invented (site)', $3, 'site', 'https://invented.example', now() - $4::interval)`, id, state, owner, age, "imports/"+id)
	e.sql(`INSERT INTO import_connections (id, created_by, site, credential, created_at)
		VALUES ($1, $2, 'https://invented.example', '\x00', now() - $3::interval)`, id, owner, age)
	return id
}

// The clean-up goes on with the other runs when it fails for one, and still wipes the tokens of runs
// that ended, and it says that it failed.
func TestTheCleanUpGoesOnWhenItCannotEndOneRead(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	stuck, _ := admin.startRead(d)
	e.sql(`UPDATE import_connections SET created_at = now() - interval '26 hours'`)
	e.sql(`UPDATE import_runs SET created_at = now() - interval '26 hours' WHERE id = $1`, stuck)
	other := e.addSiteRun(admin.id, "reading", "25 hours")
	ended := e.addSiteRun(admin.id, "failed", "1 hour")
	e.failChangesOfRun(stuck)
	err := e.app.Exchange().PurgeImports(context.Background())
	if err == nil {
		t.Fatal("the clean-up said nothing of the run it could not end")
	}
	if e.runState(other) != "failed" || e.count(`SELECT count(*) FROM import_connections WHERE id = $1`, other) != 0 {
		t.Fatalf("the run after the failing one was left: %s", e.runState(other))
	}
	if e.count(`SELECT count(*) FROM import_connections WHERE id = $1`, ended) != 0 {
		t.Fatal("the token of a run that ended was left because another run failed")
	}
	if e.runState(stuck) != "reading" {
		t.Fatalf("the run that could not be changed is %s", e.runState(stuck))
	}
	if strings.Contains(err.Error(), syntheticToken) {
		t.Fatal("the error of the clean-up holds the token")
	}
}

func TestTheHostOfASiteIsOnTheListOnlyWhenTheCheckOfTheSitePassed(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	d.setOverride(func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusUnauthorized)
		return true
	})
	admin.want(http.StatusBadRequest, "POST", siteConnectionsRoute, d.connection(true))
	if n := e.count(`SELECT count(*) FROM outgoing_hosts`); n != 0 || e.auditActions("outward.hosts_changed") != 0 {
		t.Fatalf("a site that refused the token left %d hosts on the list, %d entries", n, e.auditActions("outward.hosts_changed"))
	}
	d.setOverride(nil)
	admin.ok("POST", siteConnectionsRoute, d.connection(true))
	if n := e.count(`SELECT count(*) FROM outgoing_hosts`); n != 1 || e.auditActions("outward.hosts_changed") != 1 {
		t.Fatalf("%d hosts on the list, %d entries", n, e.auditActions("outward.hosts_changed"))
	}
}

// A token never reaches the connection route with a token of the site in its body: a change of
// Administration asks for approval, and a request that waits cannot carry a token. So no token
// puts a host on the list through it (the handler also refuses it, which the unit test of the
// handler holds).
func TestATokenCannotPutAHostOnTheListThroughTheConnectionRoute(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	token := e.tokenWith(admin, []string{identity.ScopeAdminRead, identity.ScopeAdminWrite}, "")
	for _, allow := range []bool{true, false} {
		raw, err := json.Marshal(d.connection(allow))
		if err != nil {
			t.Fatal(err)
		}
		status, out := e.bearer("POST", siteConnectionsRoute, token, string(raw))
		if status != http.StatusBadRequest || !strings.Contains(out, "approval_secret_field") {
			t.Fatalf("a token connected (allow hosts %v): %d %s", allow, status, out)
		}
	}
	if n := e.count(`SELECT count(*) FROM outgoing_hosts`); n != 0 || len(d.calls) != 0 || e.connectionRows() != 0 {
		t.Fatalf("%d hosts, %d calls, %d connections after a refusal", n, len(d.calls), e.connectionRows())
	}
}

func TestTheSwitchOfAnOperatorForPrivateNetworksDoesNotOpenAnyHostOverHttp(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.OutwardAllowPrivate = true })
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	d := newImportSiteDouble(t)
	out := admin.want(http.StatusBadRequest, "POST", siteConnectionsRoute, d.connection(true))
	if !strings.Contains(out, "address of the site") && !strings.Contains(out, "https://") {
		t.Fatalf("%s", out)
	}
	if len(d.calls) != 0 || e.connectionRows() != 0 {
		t.Fatalf("%d calls, %d connections", len(d.calls), e.connectionRows())
	}
}

func TestAnAddressTheInstallationRefusesIsNeverNamedInTheAnswer(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.OutwardAllowLoopbackInTests = true })
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	// The name leads to this machine, which no call of the installation may reach.
	status, out := admin.do("POST", siteConnectionsRoute, map[string]any{"address": "https://localhost", "email": "reader@example.com",
		"token": syntheticToken, "allow_hosts": true})
	if status == http.StatusCreated {
		t.Fatalf("a site on this machine was connected: %s", out)
	}
	for _, leaked := range []string{"127.0.0.1", "::1", "dial", "refused:"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("the answer holds %q: %s", leaked, out)
		}
	}
	if !strings.Contains(out, "does not call that address") {
		t.Fatalf("the answer has no sentence of the installation: %s", out)
	}
	if n := e.count(`SELECT count(*) FROM outgoing_hosts`); n != 0 {
		t.Fatalf("a host that was refused is on the list (%d)", n)
	}
}

// A count of a site read that a stopped worker left goes back to the report it had, as any count does
// (spec 119, D49), so it does not keep every other read of a site waiting.
func TestAnInterruptedCountOfASiteReadGoesBackToItsReport(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := admin.readSite(d)["id"].(string)
	admin.ok("POST", "/api/v1/imports/"+id+"/recount", map[string]any{})
	e.sql(`UPDATE jobs SET status = 'running', started_at = now() - interval '3 minutes', heartbeat_at = now() - interval '3 minutes'
		WHERE kind = 'import_read_site' AND status = 'queued'`)
	e.failStaleJobs()
	if got := e.runState(id); got != "ready" {
		t.Fatalf("the interrupted count left the run %s", got)
	}
	admin.startRead(d)
}

// A count that is cancelled before it began keeps the report and what it was made from, so it can be
// counted again: only a first read ends with its cancel.
func TestACancelledCountOfASiteReadKeepsItsReport(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := admin.readSite(d)["id"].(string)
	job := admin.ok("POST", "/api/v1/imports/"+id+"/recount", map[string]any{})["job_id"].(string)
	if status, out := admin.do("POST", "/api/v1/admin/jobs/"+job+"/cancel", nil); status/100 != 2 {
		t.Fatalf("cancel: %d %s", status, out)
	}
	if got := e.runState(id); got != "ready" {
		t.Fatalf("the cancelled count left the run %s: %s", got, e.runReason(id))
	}
	if got := admin.recount(id); got["state"] != "ready" {
		t.Fatalf("the report cannot be counted again: %+v", got)
	}
}

// takeRunFromItsJob names another job, one that waits, as the job of a run.
func (e *env) takeRunFromItsJob(id string) {
	ctx := context.Background()
	other := uuid.NewString()
	_, err := e.app.Pool().Exec(ctx, `INSERT INTO jobs (id, kind, status, payload, created_by, started_at)
		SELECT $2, kind, 'queued', payload, created_by, now() + interval '1 hour' FROM jobs
		WHERE id = (SELECT job_id FROM import_runs WHERE id = $1)`, id, other)
	if err == nil {
		_, err = e.app.Pool().Exec(ctx, `UPDATE import_runs SET job_id = $2 WHERE id = $1`, id, other)
	}
	if err != nil {
		e.t.Error(err)
	}
}

// loseTheRunAt starts a read whose job loses the run when the site is asked for the list of pages with
// this cursor, and works that job off.
func loseTheRunAt(t *testing.T, cursor string) (e *env, d *importSiteDouble, id string) {
	t.Helper()
	e, admin, d, _ := importSiteEnv(t)
	var run atomic.Value
	d.setOverride(func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/wiki/api/v2/spaces/9001/pages" && r.URL.Query().Get("cursor") == cursor {
			e.takeRunFromItsJob(run.Load().(string))
		}
		return false
	})
	id, _ = admin.startRead(d)
	run.Store(id)
	if !e.runOneJob() {
		t.Fatal("there was no job to read")
	}
	return e, d, id
}

// A job that lost the run writes no progress over the run of another job, and stops there. It loses the
// run while it waits for its row, which is after it last looked whether the read was still wanted. It
// ends as done: the run is someone else's, and nothing failed.
func TestAJobThatLostTheRunOfASiteWritesNoProgress(t *testing.T) {
	e, admin, d, logs := importSiteEnv(t)
	id, job := admin.startRead(d)
	tx, pid := e.holder()
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM import_runs WHERE id = $1 FOR NO KEY UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	next := e.runNextJob()
	e.blockedBy(pid)
	e.takeRunOver(tx, id, admin)
	awaitStatus(t, next, "the job that lost the run", http.StatusOK)
	if got := e.scalar(`SELECT report::text FROM import_runs WHERE id = $1`, id); got != "{}" {
		t.Fatalf("the job that lost the run wrote %s", got)
	}
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got != 1 {
		t.Fatalf("the job went on reading: %d lists of pages", got)
	}
	if got := e.scalar(`SELECT status FROM jobs WHERE id = $1`, job); got != "done" || strings.Contains(logs.String(), "reading a site failed") {
		t.Fatalf("the job that lost the run ended as %s", got)
	}
}

// A job that lost the run writes no snapshot over that of another job, and stops there. It loses the run
// after its progress was written, so the next write is the snapshot at the end of the pages.
func TestAJobThatLostTheRunOfASiteWritesNoSnapshot(t *testing.T) {
	e, d, id := loseTheRunAt(t, "second")
	if got := d.called("/wiki/api/v2/spaces/9001/blogposts"); got != 0 {
		t.Fatalf("the job went on past its snapshot: %d lists of posts", got)
	}
	if got := e.runState(id); got != "reading" {
		t.Fatalf("the job that lost the run ended it: %s", got)
	}
}
