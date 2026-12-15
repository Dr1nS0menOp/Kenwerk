// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

const (
	// pageReadBudget is the p95 of opening a page that blueprint 01 allows.
	pageReadBudget = 300 * time.Millisecond
	// sweepReaders open pages at once, each every readEvery: 160 page views a second at most, above
	// the 130 a second that 5,000 people make (limits.md), and within one person's limit of requests.
	sweepReaders = 16
	readEvery    = 100 * time.Millisecond
	// readerStride is the step by which a reader goes through the 1,000 pages: a prime that does not
	// divide their number, so a reader meets every page before it meets one again.
	readerStride = 37
)

// readLoad opens pages as several readers at a steady pace until it is stopped, and keeps how long
// each took and how each other answer ended.
type readLoad struct {
	mu     sync.Mutex
	took   []time.Duration
	others map[int]int
}

func (l *readLoad) run(stop <-chan struct{}, readers []*user, pages []string) *sync.WaitGroup {
	var wg sync.WaitGroup
	for i, r := range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(readEvery)
			defer tick.Stop()
			// Each reader walks all the pages from a place of its own, by a step that shares no factor
			// with their number, so the readers spread over them without a random source.
			next := i * len(pages) / len(readers)
			for {
				select {
				case <-stop:
					return
				case <-tick.C:
				}
				next = (next + readerStride) % len(pages)
				started := time.Now()
				status, _ := r.do("GET", "/api/v1/pages/"+pages[next], nil)
				took := time.Since(started)
				l.mu.Lock()
				if status == 200 {
					l.took = append(l.took, took)
				} else {
					l.others[status]++
				}
				l.mu.Unlock()
			}
		}()
	}
	return &wg
}

// readsMeasured is what a read load measured.
type readsMeasured struct {
	p50, p95, p99 time.Duration
	reads         int
	others        map[int]int
}

func (m readsMeasured) String() string {
	return fmt.Sprintf("%d reads, p50 %v, p95 %v, p99 %v, other answers %v", m.reads,
		m.p50.Round(100*time.Microsecond), m.p95.Round(100*time.Microsecond), m.p99.Round(100*time.Microsecond), m.others)
}

// measureReads runs the read load until done closes.
func measureReads(readers []*user, pages []string, until <-chan struct{}) readsMeasured {
	load := &readLoad{others: map[int]int{}}
	stop := make(chan struct{})
	wg := load.run(stop, readers, pages)
	<-until
	close(stop)
	wg.Wait()
	sorted := slices.Clone(load.took)
	slices.Sort(sorted)
	at := func(p float64) time.Duration {
		if len(sorted) == 0 {
			return 0
		}
		return sorted[int(float64(len(sorted)-1)*p)]
	}
	return readsMeasured{p50: at(0.50), p95: at(0.95), p99: at(0.99), reads: len(sorted), others: load.others}
}

// realDataSpaces are the spaces of the dump with the most published pages, largest first.
func realDataSpaces(t *testing.T, e *env, n int) []string {
	t.Helper()
	rows, err := e.app.Pool().Query(context.Background(), `SELECT space_id::text FROM pages WHERE status = 'published'
		AND archived_at IS NULL GROUP BY space_id ORDER BY count(*) DESC LIMIT $1`, n)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

// TestSweepsOnRealData measures spec 121, wave AU13, on a restored dump of the seeded data of the
// stress test (scripts/stress/real-data.sh with REALDATA_PACKAGE=./internal/app/ and
// REALDATA_RUN=SweepsOnRealData). Two rules of the instance, each over two of the four largest
// spaces, sweep 10,000 pages each at once while readers open pages at a steady pace; the p95 of
// opening a page must stay within its budget. The sweeps judge a title on every page, which no
// listing can answer, so each loads every page it looks at: the costliest sweep the limits allow,
// short of its actions.
func TestSweepsOnRealData(t *testing.T) {
	e := openRealData(t)
	stamp := time.Now().Format("150405")
	w := sweepWorldOf(t, e, stamp)

	alone := make(chan struct{})
	time.AfterFunc(60*time.Second, func() { close(alone) })
	before := measureReads(w.readers, w.pages, alone)
	t.Logf("reads alone, 60 s: %v", before)

	ids := w.makeSweeps(t, e, stamp)
	started := time.Now()
	beside := runSweepsBeside(t, e, w, ids)
	t.Logf("reads beside two sweeps, %v: %v", time.Since(started).Round(time.Second), beside)
	for _, id := range ids {
		state, report, counts := sweepRun(e, id)
		t.Logf("sweep %s: %s %q, %v pages looked at, %v batches resumed", id[:13], state, report, counts["looked"], counts["resumes"])
		if state != "done" {
			t.Errorf("a sweep ended %s %q", state, report)
		}
	}
	if beside.p95 > pageReadBudget {
		t.Errorf("beside two sweeps a page opens at p95 %v, budget %v", beside.p95, pageReadBudget)
	}
	timeDryRun(t, e, w.admin, ids[0])
}

// sweepWorld is what the measurement works with: an administrator who holds the rules, the
// readers, the four largest spaces and the pages the readers open.
type sweepWorld struct {
	admin   *user
	readers []*user
	spaces  []string
	pages   []string
}

// sweepWorldOf makes the people of the measurement on the dump: the administrator is an
// administrator of the four largest spaces, the readers are viewers of them.
func sweepWorldOf(t *testing.T, e *env, stamp string) sweepWorld {
	t.Helper()
	w := sweepWorld{admin: e.user("au13-admin-"+stamp+"@example.com", identity.PermUseProduct, identity.PermAdministrator)}
	w.spaces = realDataSpaces(t, e, 4)
	if len(w.spaces) < 4 {
		t.Fatalf("the dump has %d spaces, the measurement wants 4", len(w.spaces))
	}
	for i := range sweepReaders {
		w.readers = append(w.readers, e.user("au13-reader-"+strconv.Itoa(i)+"-"+stamp+"@example.com", identity.PermUseProduct))
	}
	for _, space := range w.spaces {
		e.sql("SELECT rbac_set_exact($1::uuid, 'user', $2::uuid, $3::text[])", space, w.admin.id, permissions.Templates[permissions.TemplateSpaceAdmin])
		for _, r := range w.readers {
			e.sql("SELECT rbac_set_exact($1::uuid, 'user', $2::uuid, $3::text[])", space, r.id, permissions.Templates[permissions.TemplateViewer])
		}
		t.Logf("space %s: %d published pages", space[:13], e.count("SELECT count(*) FROM pages WHERE space_id = $1 AND status = 'published' AND archived_at IS NULL", space))
	}
	w.pages = readablePages(t, e, w.spaces)
	return w
}

// readablePages are 1,000 published pages of the spaces without a restriction, which a viewer of
// the space may open.
func readablePages(t *testing.T, e *env, spaces []string) []string {
	t.Helper()
	rows, err := e.app.Pool().Query(context.Background(), `SELECT p.id::text FROM pages p WHERE p.space_id = ANY($1::uuid[]) AND p.kind = 'page'
		AND p.status = 'published' AND p.archived_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM page_restrictions r JOIN page_tree t ON t.ancestor_id = r.page_id WHERE t.descendant_id = p.id)
		ORDER BY md5(p.id::text) LIMIT 1000`, spaces)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

// makeSweeps makes two rules of the instance, each over two of the spaces, whose condition no page
// holds and no listing answers, and switches them on to run now.
func (w sweepWorld) makeSweeps(t *testing.T, e *env, stamp string) []string {
	t.Helper()
	ids := []string{}
	for i, pair := range [][]string{w.spaces[:2], w.spaces[2:]} {
		sweep := forEachStep(scopeOf("space"), labelStep("au13-swept"))
		sweep["when"] = map[string]any{"kind": "title_contains", "value": "au13 never in a title"}
		definition := weekly(sweep)
		definition["spaces"] = pair
		made := w.admin.ok("POST", "/api/v1/admin/rules", ruleBody("AU13 sweep "+strconv.Itoa(i)+" "+stamp, false, definition))
		id := made["id"].(string)
		// Switched on in the database: the dry run is measured on its own below.
		e.sql("UPDATE automation_rules SET enabled = true, next_run_at = now() - interval '1 minute' WHERE id = $1", id)
		ids = append(ids, id)
	}
	if err := e.app.Automation().RunSchedules(context.Background()); err != nil {
		t.Fatal(err)
	}
	return ids
}

// runSweepsBeside runs the sweeps with three workers, as a node runs long jobs beside short ones,
// and measures the reads until every sweep has ended.
func runSweepsBeside(t *testing.T, e *env, w sweepWorld, ids []string) readsMeasured {
	swept := make(chan struct{})
	var workers sync.WaitGroup
	var once sync.Once
	ended := func() bool {
		return e.count("SELECT count(*) FROM automation_runs WHERE rule_id = ANY($1::uuid[]) AND state IN ('done', 'failed', 'skipped')", ids) == len(ids)
	}
	for range 3 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if runJobsUntil(t, e, ended) {
				once.Do(func() { close(swept) })
			}
		}()
	}
	beside := measureReads(w.readers, w.pages, swept)
	workers.Wait()
	return beside
}

// runJobsUntil runs jobs until none is left and ended says so. It says whether it got there, rather
// than stopping at an error.
func runJobsUntil(t *testing.T, e *env, ended func() bool) bool {
	for {
		ran, err := e.app.Jobs().RunOnce(context.Background())
		if err != nil {
			t.Error(err)
			return false
		}
		if ran {
			continue
		}
		if ended() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// timeDryRun times the dry run of one sweep over its whole scope, alone.
func timeDryRun(t *testing.T, e *env, admin *user, id string) {
	t.Helper()
	status, out := admin.do("POST", "/api/v1/rules/"+id+"/test", map[string]any{"scope": true})
	if status != 202 {
		t.Fatalf("the dry run was refused: %d %s", status, out)
	}
	started := time.Now()
	for {
		ran, err := e.app.Jobs().RunOnce(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !ran {
			break
		}
	}
	t.Logf("the dry run over the scope took %v", time.Since(started).Round(100*time.Millisecond))
}
