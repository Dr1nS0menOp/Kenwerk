// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/publishing"
)

// One run per pair at a time across a hand-over (PUB-452, PUB-1060, spec 122 M5): the fresh job
// of a run may wait for a slot of its node or in the queue for longer than a run may go without
// a sign of life, and its run must still count as going, or another release of the pair could
// come and go meanwhile and the fresh job would write older versions over newer ones.

// handingOverWorld is a pair with six released pages, each changed since, and a run of all of
// them in batches of two that hands over after every batch, started and taken up to its first
// hand-over under the given limits.
type handingOverWorld struct {
	pubWorld
	pages []string
	run   string
}

func newHandingOverWorld(e *env, key string, l publishing.Limits) handingOverWorld {
	e.t.Helper()
	w := handingOverWorld{pubWorld: newPubWorld(e, key)}
	for i := range 6 {
		w.pages = append(w.pages, w.page(w.writer, w.draftHome, fmt.Sprintf("Page %d", i), "edition one"))
	}
	w.wholeSpace("")
	for i, page := range w.pages {
		w.edit(w.writer, page, fmt.Sprintf("Page %d", i), para("edition two"))
	}
	l.HandOverAfter = time.Nanosecond
	e.app.PublishingForTest().SetLimits(l)
	preview := w.previewRun(w.admin, runBody{"scope": "space"})
	w.run = preview["id"].(string)
	w.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+w.draft+"/releases/"+w.run+"/start", map[string]any{})
	runOneJob(e) // the twin step, then the hand-over: every page still waits
	return w
}

// releaseOne releases one page alone, and says with what status and words it was answered.
func (w handingOverWorld) releaseOne(page string) (int, string) {
	w.e.t.Helper()
	status, out := w.admin.do("POST", "/api/v1/pages/"+page+"/release/preview", nil)
	if status != http.StatusOK {
		return status, out
	}
	var preview struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		w.e.t.Fatal(err)
	}
	return w.admin.do("POST", "/api/v1/pages/"+page+"/release", map[string]any{"preview_id": preview.ID})
}

// TestAHandedOverRunKeepsItsTurnWhileItsFreshJobWaits is PUB-452 across a hand-over: while the
// fresh job of a run waits longer than a run may go without a sign of life, the run still shows
// as going, and a release of one page of the pair is refused as during any run.
func TestAHandedOverRunKeepsItsTurnWhileItsFreshJobWaits(t *testing.T) {
	e := newEnv(t)
	w := newHandingOverWorld(e, "HANDKEEP", releaseLimits(false, true))
	l := releaseLimits(false, true)
	l.HandOverAfter, l.StaleAfter = time.Nanosecond, time.Millisecond
	e.app.PublishingForTest().SetLimits(l)
	time.Sleep(20 * time.Millisecond)
	w.edit(w.writer, w.pages[5], "Page 5", para("edition three"))
	if status, out := w.releaseOne(w.pages[5]); status != http.StatusConflict || !strings.Contains(out, "run_going") {
		t.Fatalf("a release of one page while a handed-over run waits for its job: %d %s", status, out)
	}
	if run := w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+w.run, nil); run["status"] != "running" {
		t.Fatalf("a handed-over run whose job waits shows as %v", run["status"])
	}
	e.runJobs()
	if run := w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+w.run, nil); run["status"] != "done" {
		t.Fatalf("the run after its fresh job: %v", run)
	}
}

// TestAHandedOverRunStopsWhenAReleaseCameAndWentWhileItsJobWaited: a fresh job that waited past
// the time a hand-over keeps the turn finds that a release of a page of the pair came and went
// meanwhile, and stops instead of writing the older version it was previewed with over the newer
// one; the run can be resumed.
func TestAHandedOverRunStopsWhenAReleaseCameAndWentWhileItsJobWaited(t *testing.T) {
	e := newEnv(t)
	l := releaseLimits(false, true)
	l.HandOverLife, l.StaleAfter = time.Millisecond, time.Millisecond
	w := newHandingOverWorld(e, "HANDCAME", l)
	time.Sleep(20 * time.Millisecond)
	w.edit(w.writer, w.pages[5], "Page 5", para("edition three"))
	if status, out := w.releaseOne(w.pages[5]); status != http.StatusOK {
		t.Fatalf("a release of one page once the hand-over's time ran out: %d %s", status, out)
	}
	e.runJobs()
	run := w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+w.run, nil)
	if run["status"] != "stopped" || run["stop_reason"] != "failed" {
		t.Fatalf("a handed-over run after a release came and went: %v %v", run["status"], run["stop_reason"])
	}
	if got := w.status(w.admin, w.pages[5])["released_version"]; got != float64(3) {
		t.Fatalf("the twin of the page released meanwhile holds version %v, not 3", got)
	}
}

// TestAFreshJobStepsAsideFromARunItNoLongerHolds: the fresh job of a hand-over carries the run on
// only while the run is running with the heartbeat the hand-over left, and the job knows both
// that heartbeat and the moment of the hand-over; otherwise another job or nobody carries it on,
// and this one writes nothing.
func TestAFreshJobStepsAsideFromARunItNoLongerHolds(t *testing.T) {
	cases := []struct {
		name, sql string
	}{
		{"the run is no longer running", "UPDATE release_runs SET status = 'stopped', stop_reason = 'failed' WHERE id = $1"},
		{"the job lost the heartbeat it was handed", `UPDATE jobs SET payload = payload - 'handed_at'
			WHERE kind = 'release.run' AND status = 'queued' AND payload->>'run_id' = $1::text`},
		{"the job lost the moment of the hand-over", `UPDATE jobs SET payload = payload - 'handed_over'
			WHERE kind = 'release.run' AND status = 'queued' AND payload->>'run_id' = $1::text`},
		{"the run has no heartbeat", "UPDATE release_runs SET heartbeat_at = NULL WHERE id = $1"},
		{"the run has another heartbeat", "UPDATE release_runs SET heartbeat_at = heartbeat_at + interval '1 second' WHERE id = $1"},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			w := newHandingOverWorld(e, fmt.Sprintf("ASIDE%d", i), releaseLimits(false, true))
			e.sql(c.sql, w.run)
			status := e.scalar("SELECT status FROM release_runs WHERE id = $1", w.run)
			if n := e.count("SELECT count(*) FROM jobs WHERE kind = 'release.run' AND status = 'queued'"); n != 1 {
				t.Fatalf("%d jobs wait for the run", n)
			}
			runOneJob(e)
			if n := e.count("SELECT count(*) FROM release_run_pages WHERE run_id = $1 AND outcome = 'released'", w.run); n != 0 {
				t.Fatalf("a fresh job that no longer holds its run released %d pages", n)
			}
			if after := e.scalar("SELECT status FROM release_runs WHERE id = $1", w.run); after != status {
				t.Fatalf("a fresh job that stepped aside left the run %s, not %s", after, status)
			}
			if job := e.scalar("SELECT status FROM jobs WHERE kind = 'release.run' ORDER BY created_at DESC, id DESC LIMIT 1"); job != "done" {
				t.Fatalf("a fresh job that stepped aside ended %s, not done", job)
			}
		})
	}
}

// TestAHandedOverRunWhoseJobHasNotBegunCanBeCancelledAtOnce: a run handed over whose fresh job
// has not begun is written by nobody, so a cancel ends it at once, as it ends a run that stopped,
// and the fresh job that comes after writes nothing.
func TestAHandedOverRunWhoseJobHasNotBegunCanBeCancelledAtOnce(t *testing.T) {
	e := newEnv(t)
	w := newHandingOverWorld(e, "HANDCANCEL", releaseLimits(false, true))
	if run := w.admin.ok("POST", "/api/v1/spaces/"+w.draft+"/releases/"+w.run+"/cancel", nil); run["status"] != "cancelled" {
		t.Fatalf("a cancel of a handed-over run whose job has not begun: %v", run["status"])
	}
	runOneJob(e)
	if n := e.count("SELECT count(*) FROM release_run_pages WHERE run_id = $1 AND outcome = 'released'", w.run); n != 0 {
		t.Fatalf("the fresh job of a cancelled run released %d pages", n)
	}
	if status, out := w.releaseOne(w.pages[5]); status != http.StatusOK {
		t.Fatalf("a release of one page after the cancel: %d %s", status, out)
	}
}

// TestAHandedOverRunWhoseJobHasNotBegunCanBeResumedAtOnce: such a run can also be resumed at
// once; the job of the resume carries it to the end, and the fresh job of the hand-over steps
// aside.
func TestAHandedOverRunWhoseJobHasNotBegunCanBeResumedAtOnce(t *testing.T) {
	e := newEnv(t)
	w := newHandingOverWorld(e, "HANDRESUME", releaseLimits(false, true))
	if run := w.admin.ok("POST", "/api/v1/spaces/"+w.draft+"/releases/"+w.run+"/resume", nil); run["status"] != "queued" {
		t.Fatalf("a resume of a handed-over run whose job has not begun: %v", run["status"])
	}
	e.runJobs()
	if run := w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+w.run, nil); run["status"] != "done" {
		t.Fatalf("the resumed run after its jobs: %v", run["status"])
	}
	if n := e.count("SELECT count(*) FROM release_run_pages WHERE run_id = $1 AND outcome = 'released'", w.run); n != len(w.pages) {
		t.Fatalf("the resumed run released %d of %d pages", n, len(w.pages))
	}
}

// TestAHandedOverRunStopsWhenAnotherRunOfItsPairWentWhileItsJobWaited: a run of the pair that
// was resumed after the hand-over, took the turn and finished while the fresh job waited, began
// before the hand-over; its signs of life after it are what the fresh job finds.
func TestAHandedOverRunStopsWhenAnotherRunOfItsPairWentWhileItsJobWaited(t *testing.T) {
	e := newEnv(t)
	w := newHandingOverWorld(e, "HANDWENT", releaseLimits(false, true))
	e.sql(`INSERT INTO release_runs (id, pair_id, scope, status, actor_id, counts, started_at, heartbeat_at, finished_at)
		SELECT gen_random_uuid(), pair_id, 'space', 'done', actor_id, '{}', now() - interval '1 hour', now(), now()
		FROM release_runs WHERE id = $1`, w.run)
	runOneJob(e)
	run := w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+w.run, nil)
	if run["status"] != "stopped" || run["stop_reason"] != "failed" {
		t.Fatalf("a handed-over run after another run of its pair went: %v %v", run["status"], run["stop_reason"])
	}
}

// TestABatchHoldsNoMorePagesThanFitInTheBudget is spec 122 (M5): when the pages of a run and
// their files would hold a batch past the time budget, each batch takes as many pages as fit, as
// the preview worked out, and not BatchSize.
func TestABatchHoldsNoMorePagesThanFitInTheBudget(t *testing.T) {
	e := newEnv(t)
	w := newPubWorld(e, "BUDGETED")
	for i := range 6 {
		w.page(w.writer, w.draftHome, fmt.Sprintf("Page %d", i), "words")
	}
	l := releaseLimits(false, true)
	l.BatchSize, l.RunPerPage, l.TransactionBudget = 250, time.Second, 2*time.Second
	e.app.PublishingForTest().SetLimits(l)
	preview := w.previewRun(w.admin, runBody{"scope": "space"})
	w.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+w.draft+"/releases/"+preview["id"].(string)+"/start", map[string]any{})
	e.runJobs()
	run := w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+preview["id"].(string), nil)
	done := e.scalar("SELECT batches_done FROM release_runs WHERE id = $1", preview["id"])
	if run["status"] != "done" || preview["batches"] != float64(4) || done != "4" {
		t.Fatalf("a run of 7 pages that fit two to a batch: %v, %v batches previewed, %s done", run["status"], preview["batches"], done)
	}
}
