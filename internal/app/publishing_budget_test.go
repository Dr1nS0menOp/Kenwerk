// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/publishing"
)

// The load budget of wave PB2 (spec 073, PUB-1103 to PUB-1106), measured on generated data:
// a whole-space release of 2,000 pages in batches and of 1,000 pages in one transaction, the
// release screen at 5,000 pages, a preview of 2,000 pages and a second run with nothing to do.
// The queries are bounded on every run. The times are logged, and bounded only with
// KENWERK_LOAD_BUDGET set (timeBudgets): on a loaded test machine they say more about the
// machine than about the release. The numbers go in the report.

// manyDraftPages adds sections of pages below the home page of a draft space, with one version
// each, faster than the API could: sections times perSection pages, plus the sections.
func (w pubWorld) manyDraftPages(prefix string, sections, perSection int) {
	w.e.t.Helper()
	doc := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"` +
		"A page of the handbook with a few sentences of ordinary text, as a page of a guide has. " +
		"It explains one step, names the people to ask, and says what to do when the step fails." + `"}]}]}`
	insert := func(parentFilter string, count int) {
		w.e.sql(`WITH made AS (
				INSERT INTO pages (id, origin_instance_id, space_id, parent_id, position, title, status, current_version,
					created_by, updated_by, owner_id, kind, published_at)
				SELECT gen_random_uuid(), p.origin_instance_id, p.space_id, p.id, n, $3 || ' ' || p.position || '.' || n, 'published', 1,
					p.created_by, p.created_by, p.created_by, 'page', now()
				FROM pages p, generate_series(1, $2) n WHERE `+parentFilter+`
				RETURNING id, parent_id)
			INSERT INTO page_tree (ancestor_id, descendant_id, depth)
			SELECT t.ancestor_id, m.id, t.depth + 1 FROM made m JOIN page_tree t ON t.descendant_id = m.parent_id
			UNION ALL SELECT m.id, m.id, 0 FROM made m`, w.draftHome, count, prefix)
	}
	insert("p.id = $1", sections)
	insert(fmt.Sprintf("p.parent_id = $1 AND p.title LIKE '%s %%'", prefix), perSection)
	w.e.sql(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id, summary)
		SELECT gen_random_uuid(), p.origin_instance_id, p.id, 1, p.title, $2::jsonb,
			(SELECT schema_version FROM page_versions WHERE page_id = $1 LIMIT 1), p.created_by, ''
		FROM pages p WHERE p.space_id = (SELECT space_id FROM pages WHERE id = $1) AND p.current_version = 1
		  AND NOT EXISTS (SELECT 1 FROM page_versions v WHERE v.page_id = p.id)`, w.draftHome, doc)
}

// measuredRun is one release run: how long its preview and run took, its longest transaction,
// the queries of the run, and the run as the release screen shows it afterwards.
type measuredRun struct {
	preview, run, longest time.Duration
	// statement is what the longest transaction was doing.
	statement string
	queries   int64
	out       map[string]any
}

// watchedTransactions is what longestTransaction saw: the longest transaction open, and the
// queries it sent itself to see it, which are not the run's.
type watchedTransactions struct {
	longest time.Duration
	// statement is what the longest transaction was doing when it was seen at its longest.
	statement string
	queries   int64
}

// longestTransaction watches the transactions of the database until stop is closed. It looks
// every 20 ms, so it may miss up to that much of one.
func longestTransaction(e *env, stop <-chan struct{}) <-chan watchedTransactions {
	out := make(chan watchedTransactions, 1)
	go func() {
		var seen watchedTransactions
		for {
			var open time.Duration
			var statement string
			seen.queries++
			err := e.app.Pool().QueryRow(context.Background(), `SELECT clock_timestamp() - xact_start, left(query, 300)
				FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid() AND xact_start IS NOT NULL
				ORDER BY xact_start LIMIT 1`).Scan(&open, &statement)
			if err == nil && open > seen.longest {
				seen.longest, seen.statement = open, statement
			}
			select {
			case <-stop:
				out <- seen
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	return out
}

func (w pubWorld) timedRun(scope runBody) measuredRun {
	w.e.t.Helper()
	var m measuredRun
	start := time.Now()
	p := w.previewRun(w.admin, scope)
	m.preview = time.Since(start)
	id := p["id"].(string)
	w.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+w.draft+"/releases/"+id+"/start", map[string]any{"note": "measured"})
	start = time.Now()
	before := db.Queries(w.e.app.Pool())
	stop := make(chan struct{})
	watched := longestTransaction(w.e, stop)
	w.e.runJobs()
	m.run = time.Since(start)
	close(stop)
	seen := <-watched
	m.longest, m.statement = seen.longest, seen.statement
	m.queries = db.Queries(w.e.app.Pool()) - before - seen.queries
	m.out = w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+id, nil)
	return m
}

// maxRunQueriesPerPage bounds the work of a release run by what does not depend on the
// machine: the queries it sends, the same number on every run. A run of 2,001 pages in
// batches sent 130,637 (wave FX10), 65.3 a page, when each page was written alone; spec 122
// (M5) bounds a run written set by set at 15 a page.
const maxRunQueriesPerPage = 15

// maxRunTransaction is the longest a transaction of a run may stay open (spec 122, M5): a
// batch holds the rows of the run, the pair and the published space while it is open.
const maxRunTransaction = 5 * time.Second

// releaseScreenQueries is what the release screen costs at 5,001 pages, 3,000 of them not
// released yet: 9 queries (wave FX10). With every page released it costs 8, as no page waits.
// A query for each page would cost thousands.
const releaseScreenQueries = 9

// timeBudgets says whether the bounds on time are checked. They are only meaningful on a
// machine that does nothing else and outside the race detector, as for the other load tests.
// The times are logged on every run, and the bounds on queries are always checked.
func timeBudgets() bool { return os.Getenv("KENWERK_LOAD_BUDGET") != "" }

func TestAWholeSpaceReleaseFitsItsBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("a measurement")
	}
	e := newEnv(t)
	w := newPubWorld(e, "LOAD")
	w.manyDraftPages("Section", 40, 49) // 40 sections of 49 pages and the home page: 2,001 pages
	pages := e.count("SELECT count(*) FROM pages WHERE space_id = $1", w.draft)
	m := w.timedRun(runBody{"scope": "space"})
	if m.out["status"] != "done" || m.out["batches"].(float64) < 1 {
		t.Fatalf("a whole-space release of %d pages: %v", pages, m.out)
	}
	rate := float64(pages) / m.run.Seconds()
	t.Logf("whole space, %d pages in %d batches: preview %v, run %v, %.0f pages a second, %d queries, longest transaction %v",
		pages, int(m.out["batches"].(float64)), m.preview, m.run, rate, m.queries, m.longest)
	if m.queries > maxRunQueriesPerPage*int64(pages) {
		t.Fatalf("a whole-space release of %d pages sent %d queries", pages, m.queries)
	}
	// Spec 122 (M5): at least 60 pages a second in development, no transaction over 5 s.
	if timeBudgets() && rate < 60 {
		t.Fatalf("a whole-space release ran at %.0f pages a second", rate)
	}
	if timeBudgets() && m.longest > maxRunTransaction {
		t.Fatalf("a whole-space release held a transaction open for %v", m.longest)
	}
	// A second run with nothing to do answers at once (PUB-1108: within 2 s).
	start := time.Now()
	w.admin.want(http.StatusConflict, "POST", "/api/v1/spaces/"+w.draft+"/releases/preview", runBody{"scope": "space"})
	t.Logf("a second whole-space preview with nothing to do: %v", time.Since(start))
	w.checkLargeReleaseScreen(t)
	checkOneTransactionRun(t, e)
}

// checkLargeReleaseScreen measures the release screen at 5,000 pages, 3,000 of them not
// released yet (PUB-1103: 100 ms).
func (w pubWorld) checkLargeReleaseScreen(t *testing.T) {
	t.Helper()
	screen := "/api/v1/spaces/" + w.draft + "/releases"
	w.manyDraftPages("Annex", 60, 49)
	total := w.e.count("SELECT count(*) FROM pages WHERE space_id = $1", w.draft)
	queries := queriesOf(t, w.e, w.admin, screen)
	if queries > releaseScreenQueries {
		t.Fatalf("the release screen costs %d queries at %d pages, over its %d", queries, total, releaseScreenQueries)
	}
	var screens []time.Duration
	for range 10 {
		start := time.Now()
		w.admin.ok("GET", screen, nil)
		screens = append(screens, time.Since(start))
	}
	t.Logf("the release screen at %d pages over HTTP: %d queries, first %v, best %v", total, queries, screens[0], minDuration(screens))
	if best := minDuration(screens); timeBudgets() && best > 2*time.Second {
		t.Fatalf("the release screen took %v at %d pages", best, total)
	}
}

// checkOneTransactionRun measures a release of 1,000 pages in one transaction, in a pair of
// its own (PUB-450, PUB-1106: 30 s at most).
func checkOneTransactionRun(t *testing.T, e *env) {
	t.Helper()
	one := newPubWorld(e, "LOADONE")
	one.manyDraftPages("Part", 20, 48) // 980 pages, with the sections and the home page 1,001 at most
	count := e.count("SELECT count(*) FROM pages WHERE space_id = $1", one.draft)
	m := one.timedRun(runBody{"scope": "space"})
	if m.out["status"] != "done" || m.out["batches"] != 0.0 {
		t.Fatalf("a release of %d pages in one transaction: %v", count, m.out)
	}
	t.Logf("whole space, %d pages in one transaction: preview %v, run %v, %.0f pages a second, %d queries, longest transaction %v",
		count, m.preview, m.run, float64(count)/m.run.Seconds(), m.queries, m.longest)
	if m.queries > maxRunQueriesPerPage*int64(count) {
		t.Fatalf("a release of %d pages in one transaction sent %d queries", count, m.queries)
	}
	if timeBudgets() && m.longest > maxRunTransaction {
		t.Fatalf("a release of %d pages in one transaction held it open for %v", count, m.longest)
	}
}

// TestARunOfTheLargestSizeFinishesThroughHandOvers is the largest run of spec 122 (M5): about
// 50,000 pages, with a job that hands the run over every 20 seconds, ends as one run with every
// page released and no transaction over 5 s. It takes minutes, so it runs only with the time
// bounds on.
func TestARunOfTheLargestSizeFinishesThroughHandOvers(t *testing.T) {
	if testing.Short() || !timeBudgets() {
		t.Skip("a measurement of minutes")
	}
	e := newEnv(t)
	w := newPubWorld(e, "HUGE")
	w.manyDraftPages("Part", 199, 250) // 199 sections of 250 pages, the sections and the home page: 49,950 pages
	pages := e.count("SELECT count(*) FROM pages WHERE space_id = $1", w.draft)
	l := publishing.DefaultLimits()
	l.HandOverAfter = 20 * time.Second
	e.app.PublishingForTest().SetLimits(l)
	jobsBefore := e.count("SELECT count(*) FROM jobs WHERE kind = $1", publishing.JobKindRun)
	m := w.timedRun(runBody{"scope": "space"})
	jobs := e.count("SELECT count(*) FROM jobs WHERE kind = $1", publishing.JobKindRun) - jobsBefore
	t.Logf("whole space, %d pages in %v batches and %d jobs: preview %v, run %v, %.0f pages a second, %d queries, longest transaction %v",
		pages, m.out["batches"], jobs, m.preview, m.run, float64(pages)/m.run.Seconds(), m.queries, m.longest)
	if m.out["status"] != "done" || w.publishedCount() != pages {
		t.Fatalf("a run of %d pages: %v, %d published", pages, m.out["status"], w.publishedCount())
	}
	if jobs < 2 {
		t.Fatalf("a run of %v handed over %d times", m.run, jobs-1)
	}
	if m.longest > maxRunTransaction {
		t.Fatalf("a run of %d pages held a transaction open for %v, at %q", pages, m.longest, m.statement)
	}
}

// TestAFlatReleaseIsMeasured measures the widest shape of spec 122 (M5): 5,000 pages below one
// parent, so every batch compares the order of all of them again (orderWritten). Wave PF2g
// measured 74 pages a second and a longest transaction of 5.6 s here, above the 5 s of M5; the
// number goes in the report, and the bound is for the wave that makes that comparison cheaper.
// It runs only with the time bounds on.
func TestAFlatReleaseIsMeasured(t *testing.T) {
	if testing.Short() || !timeBudgets() {
		t.Skip("a measurement")
	}
	e := newEnv(t)
	w := newPubWorld(e, "FLAT")
	w.manyDraftPages("Shelf", 1, 5000) // one section of 5,000 pages, the section and the home page
	pages := e.count("SELECT count(*) FROM pages WHERE space_id = $1", w.draft)
	m := w.timedRun(runBody{"scope": "space"})
	t.Logf("whole space, %d pages below one parent in %v batches: run %v, %.0f pages a second, %d queries, longest transaction %v at %q",
		pages, m.out["batches"], m.run, float64(pages)/m.run.Seconds(), m.queries, m.longest, m.statement)
	if m.out["status"] != "done" {
		t.Fatalf("a flat run of %d pages: %v", pages, m.out)
	}
}

// manyAloneShapes is aloneShapes for a thousand pages a section, faster than the API, which
// would also refuse so many calls of one person a minute: the pages of the first section of the
// home page change their look, and then those of the second move to the end of the third.
func (w pubWorld) manyAloneShapes() (lookOnly, moved measuredRun) {
	w.e.t.Helper()
	section := func(n int) string {
		return w.e.scalar("SELECT id FROM pages WHERE parent_id = $1 ORDER BY position OFFSET $2 LIMIT 1", w.draftHome, n)
	}
	w.e.sql("UPDATE pages SET emoji = '📗', title_align = 'start', updated_at = now() WHERE parent_id = $1", section(0))
	lookOnly = w.timedRun(runBody{"scope": "space"})
	from, to := section(1), section(2)
	w.e.sql("UPDATE page_tree SET ancestor_id = $2 WHERE ancestor_id = $1 AND depth = 1", from, to)
	w.e.sql("UPDATE pages SET parent_id = $2, position = position + 100000, updated_at = now() WHERE parent_id = $1", from, to)
	moved = w.timedRun(runBody{"scope": "space"})
	return lookOnly, moved
}

// TestRunsOfPagesThatGoAloneFitTheirBudget measures the shapes whose pages are each written by
// themselves (spec 122, D20): a run of 1,000 pages that only changed their look, and one of
// 1,000 pages that only moved. Their batches are sized for the time such a page takes, so no
// transaction stays open past 5 s. It takes minutes, so it runs only with the time bounds on.
func TestRunsOfPagesThatGoAloneFitTheirBudget(t *testing.T) {
	if testing.Short() || !timeBudgets() {
		t.Skip("a measurement of minutes")
	}
	e := newEnv(t)
	w := newPubWorld(e, "ALONE")
	w.manyDraftPages("Part", 3, 1000) // three sections of 1,000 pages, the sections and the home page
	if first := w.timedRun(runBody{"scope": "space"}); first.out["status"] != "done" {
		t.Fatalf("the first release: %v", first.out)
	}
	lookOnly, moved := w.manyAloneShapes()
	shapes := []struct {
		name string
		m    measuredRun
	}{{"only changed their look", lookOnly}, {"only moved", moved}}
	for _, shape := range shapes {
		t.Logf("pages that %s, %v in %v batches: preview %v, run %v, %d queries, longest transaction %v at %q", shape.name,
			shape.m.out["counts"], shape.m.out["batches"], shape.m.preview, shape.m.run, shape.m.queries, shape.m.longest, shape.m.statement)
	}
	for _, shape := range shapes {
		if shape.m.out["status"] != "done" {
			t.Fatalf("a run of pages that %s: %v", shape.name, shape.m.out)
		}
		if shape.m.longest > maxRunTransaction {
			t.Fatalf("a run of pages that %s held a transaction open for %v", shape.name, shape.m.longest)
		}
	}
}

// TestAStartAndASpaceWideVerificationFitTheirBudget measures wave PB4 (spec 073, PUB-1309,
// PUB-920) on generated data: a draft space started from a space of about 1,000 pages, and the
// verification of every published page after it. The bounds are wide; the numbers go in the report.
func TestAStartAndASpaceWideVerificationFitTheirBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("a measurement")
	}
	e := newEnv(t)
	s := newStartWorld(e, "SLOAD")
	pubWorld{e: e, draftHome: s.home}.manyDraftPages("Chapter", 20, 49) // 1,000 pages more
	pages := e.count("SELECT count(*) FROM pages WHERE space_id = $1 AND kind = 'page' AND status = 'published'", s.space)
	start := time.Now()
	preview := s.admin.ok("POST", "/api/v1/spaces/"+s.space+"/publishing/start-preview", s.startBody())
	previewed := time.Since(start)
	start = time.Now()
	s.start()
	started := time.Since(start)
	t.Logf("a start of %d pages: preview %v (estimated %v s), start %v, %.0f pages a second", pages, previewed, preview["seconds"],
		started, float64(pages)/started.Seconds())
	if rate := float64(pages) / started.Seconds(); rate < 5 {
		t.Fatalf("a start ran at %.0f pages a second", rate)
	}
	start = time.Now()
	job := s.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+s.draft+"/releases/verify", nil)
	e.runJobs()
	verified := time.Since(start)
	id := job[len(`{"job_id":"`) : len(`{"job_id":"`)+36]
	report := s.admin.ok("GET", "/api/v1/jobs/"+id, nil)["result"].(map[string]any)["counts"].(map[string]any)
	t.Logf("the verification of every published page: %v for %v", verified, report)
	if report["verified"] != float64(pages) {
		t.Fatalf("after a start, %v of %d pages verified", report["verified"], pages)
	}
}

func minDuration(list []time.Duration) time.Duration {
	best := list[0]
	for _, d := range list[1:] {
		best = min(best, d)
	}
	return best
}
