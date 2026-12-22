// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// Who may write and end the read of a site (spec 119, D49, and spec 125): the job the run names, under
// the claim that started it, and nothing of a read that is over stays behind. The site is invented, as
// in confluence_site_import_test.go.

const siteReadJobs = `SELECT count(*) FROM jobs WHERE kind = 'import_read_site' AND status = 'queued'`

// jobOfRun is the job the run names.
func (e *env) jobOfRun(id string) string {
	e.t.Helper()
	return e.scalar(`SELECT coalesce(job_id::text, '') FROM import_runs WHERE id = $1`, id)
}

func (e *env) queuedSiteRead() string {
	e.t.Helper()
	return e.scalar(`SELECT id::text FROM jobs WHERE kind = 'import_read_site' AND status = 'queued'`)
}

// restIsOver lets the queued read of a site be taken now.
func (e *env) restIsOver() {
	e.t.Helper()
	e.sql(`UPDATE jobs SET started_at = now() - interval '1 minute' WHERE kind = 'import_read_site' AND status = 'queued'`)
}

// stopWorkerAt runs the next job and stops its worker when the site is asked for path.
func stopWorkerAt(t *testing.T, e *env, d *importSiteDouble, path string) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	d.setOverride(func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != path {
			return false
		}
		stop()
		<-r.Context().Done()
		return true
	})
	// The error of a stopped job is the point of the call.
	_, _ = e.app.Jobs().RunOnce(ctx)
	d.setOverride(nil)
}

func TestAReadOfASiteAndItsCountAreJobsOfAKindOfTheirOwn(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, job := admin.startRead(d)
	kind := `SELECT kind FROM jobs WHERE id = $1`
	if got := e.scalar(kind, job); got != "import_read_site" {
		t.Fatalf("the read is a job of kind %s, which a node of an earlier release takes for a file", got)
	}
	e.runJobs()
	count := admin.ok("POST", "/api/v1/imports/"+id+"/recount", map[string]any{})["job_id"].(string)
	if got := e.scalar(kind, count); got != "import_read_site" {
		t.Fatalf("the count is a job of kind %s", got)
	}
}

// A long first read is older than a job may run while its next job waits. The clean-up leaves it.
func TestTheCleanUpLeavesAnOldReadOfASiteWhoseJobWaits(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	e.sql(`UPDATE import_runs SET created_at = now() - interval '3 hours'`)
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.runState(id); got != "reading" || e.connectionRows() != 1 {
		t.Fatalf("the clean-up left the run %s: %s", got, e.runReason(id))
	}
}

func TestAWorkerThatStopsWhileTheReportIsMadeKeepsTheReadOfASite(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	// Only the report asks whether the key of the space is free, so the job waits there.
	tx, pid := e.holder()
	if _, err := tx.Exec(context.Background(), `LOCK TABLE spaces IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := inBackground(func() int {
		_, _ = e.app.Jobs().RunOnce(ctx)
		return http.StatusOK
	})
	e.blockedBy(pid)
	stop()
	awaitStatus(t, done, "the stopped job", http.StatusOK)
	if err := tx.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.runState(id); got != "reading" || e.connectionRows() != 1 {
		t.Fatalf("a stop of the worker left the run %s: %s", got, e.runReason(id))
	}
	asked := d.called("/wiki/api/v2/spaces/9001/pages")
	e.restIsOver()
	e.runJobs()
	if got := e.runState(id); got != "ready" {
		t.Fatalf("the read that went on ended %s: %s", got, e.runReason(id))
	}
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got != asked {
		t.Fatalf("the job that went on read the lists again: %d calls, then %d", asked, got)
	}
}

// A snapshot of a read that did not get to its end is not the space, whoever asks for a report of it.
func TestAReportIsNotMadeFromASnapshotThatIsNotDone(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	stopWorkerAt(t, e, d, "/wiki/api/v2/spaces/9001/blogposts")
	// The run stands as one whose report is counted again.
	e.sql(`UPDATE import_runs SET report = '{"kind":"confluence","confluence":{}}' WHERE id = $1`, id)
	e.restIsOver()
	e.runJobs()
	warnings := e.scalar(`SELECT coalesce(report->>'warnings', '') FROM import_runs WHERE id = $1`, id)
	if e.runState(id) != "ready" || !strings.Contains(warnings, "could not be counted again") {
		t.Fatalf("a half read was counted: %s %s", e.runState(id), warnings)
	}
}

func TestAJobThatLostTheRunOfASiteSendsNoFurtherCall(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	var run atomic.Value
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/spaces/9001/pages" {
			return false
		}
		e.takeRunFromItsJob(run.Load().(string))
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	})
	id, job := admin.startRead(d)
	run.Store(id)
	if !e.runOneJob() {
		t.Fatal("there was no job to read")
	}
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got != 1 {
		t.Fatalf("a job that lost the run called the site %d times", got)
	}
	if got := e.scalar(`SELECT status FROM jobs WHERE id = $1`, job); got != "done" {
		t.Fatalf("the job that lost the run ended as %s", got)
	}
}

func TestARunOfASiteNamesTheJobThatReadsIt(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, job := admin.startRead(d)
	if got := e.jobOfRun(id); got != job {
		t.Fatalf("at the start the run names %q, not its job %s", got, job)
	}
	e.sql(`UPDATE jobs SET status = 'running', started_at = now() - interval '3 minutes', heartbeat_at = now() - interval '3 minutes'
		WHERE id = $1`, job)
	e.failStaleJobs()
	if next, got := e.queuedSiteRead(), e.jobOfRun(id); got != next {
		t.Fatalf("after a stop the run names %s, not the job %s that goes on", got, next)
	}
}

func TestRemovingAConnectionQueuesTheRemovalOfTheSnapshot(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	admin.want(http.StatusNoContent, "DELETE", siteConnectionsRoute+"/"+id, nil)
	if n := e.count(`SELECT count(*) FROM storage_deletions WHERE object_key = $1`, "imports/"+id); n != 1 {
		t.Fatalf("%d removals of the snapshot are queued", n)
	}
	if got := e.scalar(`SELECT object_key FROM import_runs WHERE id = $1`, id); got != "" {
		t.Fatalf("the run still points at %q", got)
	}
}

// The clean-up takes a failed run only while it has an upload, so the end by a removal clears who the
// accounts of the space were itself (spec 119, D21).
func TestRemovingAConnectionForgetsWhoTheAccountsWere(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, _ := admin.startRead(d)
	e.sql(`UPDATE import_runs SET people_map = '{"people":{"acct-a":"x"}}',
		report = '{"confluence":{"accounts":[{"id":"acct-a"}],"groups":[{"name":"readers"}]}}' WHERE id = $1`, id)
	admin.want(http.StatusNoContent, "DELETE", siteConnectionsRoute+"/"+id, nil)
	if n := e.count(`SELECT count(*) FROM import_runs WHERE id = $1 AND people_map = '{}'
		AND NOT report->'confluence' ?| array['accounts', 'groups']`, id); n != 1 {
		t.Fatalf("the run that ended keeps who the accounts were: %s", e.scalar(`SELECT people_map::text || report::text FROM import_runs WHERE id = $1`, id))
	}
}

// waitForLockWaits waits until n statements of the database of this test wait for a lock.
func (e *env) waitForLockWaits(n int) {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if e.count(`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("fewer than %d statements waited for a lock", n)
}

// Two failed jobs of one run, put back at the same moment, would read with one token at the same time.
func TestTwoRetriesOfAReadAtTheSameTimeQueueOneJob(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, first := admin.startRead(d)
	second := uuid.NewString()
	e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by, finished_at)
		SELECT $2, kind, 'failed', payload, created_by, now() FROM jobs WHERE id = $1`, first, second)
	e.sql(`UPDATE jobs SET status = 'failed', finished_at = now() WHERE id = $1`, first)
	tx, _ := e.holder()
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	retry := func(job string) <-chan int {
		return inBackground(func() int { return e.statusOf(admin, "POST", "/api/v1/admin/jobs/"+job+"/retry", "") })
	}
	a, b := retry(first), retry(second)
	e.waitForLockWaits(2)
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	answers := []int{<-a, <-b}
	slices.Sort(answers)
	if answers[0]/100 != 2 || answers[1] != http.StatusConflict {
		t.Fatalf("the two retries answered %v", answers)
	}
	if n := e.count(siteReadJobs); n != 1 {
		t.Fatalf("%d jobs are queued to read with one token", n)
	}
	if queued, named := e.queuedSiteRead(), e.jobOfRun(id); queued != named {
		t.Fatalf("the run names %s, not the job %s that was put back", named, queued)
	}
}

// The run names the job that was put back, so that job may write it and no other.
func TestAReadPutBackIsTheJobTheRunNames(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id, first := admin.startRead(d)
	second := uuid.NewString()
	e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by, finished_at)
		SELECT $2, kind, 'failed', payload, created_by, now() FROM jobs WHERE id = $1`, first, second)
	e.sql(`UPDATE jobs SET status = 'failed', finished_at = now() WHERE id = $1`, first)
	if status, out := admin.do("POST", "/api/v1/admin/jobs/"+second+"/retry", nil); status/100 != 2 {
		t.Fatalf("retry: %d %s", status, out)
	}
	if got := e.jobOfRun(id); got != second {
		t.Fatalf("the run names %s, not the job %s that was put back", got, second)
	}
}

// watchedStore tells a test about the writes and removals of the objects of imports. A removal under a
// context that is over fails, as with a store on the network.
type watchedStore struct {
	storage.Store
	put    func()
	remove func(key string)
}

func (w watchedStore) Put(ctx context.Context, key string, r io.Reader, maxBytes int64) (storage.Object, error) {
	o, err := w.Store.Put(ctx, key, r, maxBytes)
	if w.put != nil && strings.HasPrefix(key, "imports/") {
		w.put()
	}
	return o, err
}

func (w watchedStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.remove != nil && strings.HasPrefix(key, "imports/") {
		w.remove(key)
	}
	return w.Store.Delete(ctx, key)
}

func (e *env) watchImportObjects(w *watchedStore) {
	e.app.Exchange().WrapStore(func(s storage.Store) storage.Store {
		w.Store = s
		return *w
	})
}

// objectIsStored says whether the object of an import is there.
func (e *env) objectIsStored(w *watchedStore, id string) bool {
	e.t.Helper()
	src, err := w.Store.Open(context.Background(), "imports/"+id)
	if err != nil {
		return false
	}
	_ = src.Close()
	return true
}

// Another start of the same connection writes its snapshot under the same key once it has the lock, so
// a start that failed takes its own away before it lets the lock go.
func TestAFailedStartTakesItsSnapshotAwayWhileItHoldsTheLock(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	var free []bool
	w := &watchedStore{remove: func(string) {
		var got bool
		tx, _ := e.holder()
		if err := tx.QueryRow(context.Background(), `SELECT pg_try_advisory_xact_lock(hashtext('kenwerk-site-import'))`).Scan(&got); err != nil {
			e.t.Error(err)
		}
		_ = tx.Rollback(context.Background())
		free = append(free, got)
	}}
	e.watchImportObjects(w)
	id := admin.connect(d)
	e.sql(`CREATE FUNCTION fail_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'failing on purpose'; END $$`)
	e.sql(`CREATE TRIGGER fail_insert BEFORE INSERT ON import_runs FOR EACH ROW EXECUTE FUNCTION fail_insert()`)
	admin.want(http.StatusInternalServerError, "POST", siteConnectionsRoute+"/"+id+"/imports", map[string]any{"space_id": importSiteSpaceID})
	if len(free) != 1 || free[0] {
		t.Fatalf("the snapshot of a failed start was removed with the lock free: %v", free)
	}
	if e.objectIsStored(w, id) {
		t.Fatal("a failed start left its snapshot")
	}
}

// A client that goes away while its read is started leaves a run with its snapshot, or neither.
func TestAStartWhoseClientWentAwayLeavesNoSnapshotWithoutARun(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := admin.connect(d)
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	w := &watchedStore{put: leave}
	e.watchImportObjects(w)
	_, _ = e.app.Exchange().StartSiteImport(ctx, identity.Caller{UserID: uuid.MustParse(admin.id)}, uuid.MustParse(id), importSiteSpaceID)
	runs := e.count(`SELECT count(*) FROM import_runs WHERE id = $1`, id)
	if stored := e.objectIsStored(w, id); stored != (runs == 1) {
		t.Fatalf("%d runs, a snapshot stored: %v", runs, stored)
	}
}

// The job that takes over the rest is one of the same kind, so it is settled, cancelled and put back as
// the read of a site is, and no node of an earlier release takes it.
func TestAHandOverOfASiteReadQueuesAJobOfTheKindOfASite(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	e.app.Exchange().SetHandOverAfter(time.Nanosecond)
	id, first := admin.startRead(d)
	if !e.runOneJob() {
		t.Fatal("there was no job to read")
	}
	if n := e.count(`SELECT count(*) FROM jobs WHERE kind = 'import_read'`); n != 0 {
		t.Fatalf("the hand-over queued %d jobs of the kind of a file", n)
	}
	if next, named := e.queuedSiteRead(), e.jobOfRun(id); next == first || next != named {
		t.Fatalf("the run names %s, the job that waits is %s", named, next)
	}
	// A read that hands over after every step still comes to its end, and reads no list twice.
	for range 40 {
		if e.runState(id) != "reading" || !e.runOneJob() {
			break
		}
	}
	if got := e.runState(id); got != "ready" {
		t.Fatalf("the read that was handed over is %s: %s", got, e.runReason(id))
	}
	if got := d.called("/wiki/api/v2/spaces/9001/pages"); got != 2 {
		t.Fatalf("the two parts of the list of pages were asked for %d times", got)
	}
}

func TestAHandOverOfASiteReadAfterAnotherJobTookTheRunQueuesNothing(t *testing.T) {
	ctx := context.Background()
	e, admin, d, _ := importSiteEnv(t)
	e.app.Exchange().SetHandOverAfter(time.Nanosecond)
	id, job := admin.startRead(d)
	// The snapshot of the hand-over is saved first; the job is held from then on.
	held, jobPID := e.holder()
	w := &watchedStore{put: func() {
		if _, err := held.Exec(ctx, `SELECT 1 FROM jobs WHERE id = $1 FOR UPDATE`, job); err != nil {
			t.Error(err)
		}
	}}
	e.watchImportObjects(w)
	next := e.runNextJob()
	e.waitsFor(jobPID, "FOR SHARE")
	e.takeRunOver(held, id, admin)
	awaitStatus(t, next, "the job", http.StatusOK)
	if n := e.count(siteReadJobs); n != 0 {
		t.Fatalf("a hand-over after another job took the run queued %d jobs", n)
	}
	if n := e.count(`SELECT count(*) FROM import_runs r JOIN jobs j ON j.id = r.job_id WHERE r.id = $1 AND j.kind = 'fx22_other'`, id); n != 1 {
		t.Fatal("a hand-over after another job took the run named a job of its own")
	}
}

func TestAHandOverOfASiteReadWhoseClaimWasTakenOverQueuesNothing(t *testing.T) {
	ctx := context.Background()
	e, admin, d, _ := importSiteEnv(t)
	e.app.Exchange().SetHandOverAfter(time.Nanosecond)
	id, job := admin.startRead(d)
	held, jobPID := e.holder()
	w := &watchedStore{put: func() {
		if _, err := held.Exec(ctx, `SELECT 1 FROM jobs WHERE id = $1 FOR UPDATE`, job); err != nil {
			t.Error(err)
		}
	}}
	e.watchImportObjects(w)
	next := e.runNextJob()
	e.waitsFor(jobPID, "FOR SHARE")
	if _, err := held.Exec(ctx, `UPDATE jobs SET started_at = started_at - interval '1 second', heartbeat_at = now() WHERE id = $1`, job); err != nil {
		t.Fatal(err)
	}
	if err := held.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, next, "the job", http.StatusOK)
	if n := e.count(siteReadJobs); n != 0 {
		t.Fatalf("a hand-over whose claim was taken over queued %d jobs", n)
	}
	if got := e.jobOfRun(id); got != job {
		t.Fatalf("a hand-over whose claim was taken over named %s", got)
	}
}
