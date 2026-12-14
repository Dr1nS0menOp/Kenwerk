// SPDX-License-Identifier: Apache-2.0

package feed

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// world is a throw-away database with people, spaces and pages written straight into the
// tables, so a test can have thousands of versions and say when each was written. The service
// reads them as it reads any database.
type world struct {
	t        *testing.T
	pool     *pgxpool.Pool
	service  *Service
	instance uuid.UUID
}

// newWorld makes a world whose service reads a window of window versions in its first step.
func newWorld(t *testing.T, window int) *world {
	t.Helper()
	tdb := testutil.Database(t)
	return &world{t: t, pool: tdb.Pool, service: &Service{pool: tdb.Pool, window: window}, instance: uuid.New()}
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(context.Background(), sql, args...); err != nil {
		w.t.Fatal(err)
	}
}

// person is a member who may use the product.
func (w *world) person(name string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO users (id, origin_instance_id, type, status, email, display_name)
		VALUES ($1, $2, 'member', 'active', $3, $3)`, id, w.instance, name+"@example.test")
	w.exec(`INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, 'use_product')`, id)
	return id
}

// space is a space that every member may view, or that nobody but an administrator reaches.
func (w *world) space(key string, openToMembers bool) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO spaces (id, origin_instance_id, key, name, status, created_by) VALUES ($1, $2, $3, $3, 'active', $4)`,
		id, w.instance, key, uuid.New())
	if openToMembers {
		w.exec(`INSERT INTO space_grants (space_id, subject_type, subject_id, permission)
			VALUES ($1, 'all_members', $2, 'space.view')`, id, uuid.Nil)
	}
	return id
}

// pageSet is a number of published pages, each with versions that are step apart, the first
// of the first page at first. A step of nothing writes them all at one moment.
type pageSet struct {
	Space    uuid.UUID
	Author   uuid.UUID
	Title    string
	Count    int
	Versions int
	First    time.Time
	Step     time.Duration
}

// pages writes the set, with the current version of each page the last one.
func (w *world) pages(p pageSet) {
	w.t.Helper()
	w.exec(`WITH made AS (
			INSERT INTO pages (id, origin_instance_id, space_id, title, status, current_version, created_by, updated_by)
			SELECT gen_random_uuid(), $1, $2, $3 || ' ' || n, 'published', $5, $4, $4 FROM generate_series(1, $6) n
			RETURNING id, title)
		INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id, created_at)
		SELECT gen_random_uuid(), $1, m.id, v, m.title, '{"type":"doc","content":[]}', 1, $4,
			$7::timestamptz + make_interval(secs => ((row_number() OVER (ORDER BY m.title, v)) - 1) * $8::float8)
		FROM made m, generate_series(1, $5) v`,
		w.instance, p.Space, p.Title, p.Author, p.Versions, p.Count, p.First, p.Step.Seconds())
	w.exec("ANALYZE pages, page_versions")
}

// feedKey names what a person sees of an item, down to the microsecond of its time.
func feedKey(i Item) string {
	return fmt.Sprintf("%s %s %d", i.PageID, i.Kind, i.At.UnixMicro())
}

func keys(items []Item) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = feedKey(item)
	}
	return out
}

// everyItem reads the whole feed of a person through the cursor twice: once as the service
// does, step by step, once with the query that reads every version. It gives both, and the
// step each page of the first came from.
func (w *world) everyItem(a changesArgs) (got, want []Item, steps []int) {
	w.t.Helper()
	ctx := context.Background()
	got, err := collectAll(ctx, a, func(ctx context.Context, a changesArgs) ([]Item, error) {
		items, step, err := w.service.walkRecent(ctx, a)
		steps = append(steps, step)
		return items, err
	})
	if err != nil {
		w.t.Fatal(err)
	}
	want, err = collectAll(ctx, a, func(ctx context.Context, a changesArgs) ([]Item, error) {
		return w.service.collect(ctx, changesSQL, a.list()...)
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return got, want, steps
}

// sameFeed fails the test when the service's feed differs from the feed of every version.
func (w *world) sameFeed(a changesArgs) (items []Item, steps []int) {
	w.t.Helper()
	got, want, steps := w.everyItem(a)
	if !slices.Equal(keys(got), keys(want)) {
		w.t.Errorf("the windowed feed is not the whole feed\n got  %v\n want %v", keys(got), keys(want))
	}
	return got, steps
}

var epoch = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// A window that cannot settle the first items widens, and then reads every version, and the
// person gets the rows of the query that always read every version (spec 122, D4). Here the
// newest versions are those of a space the reader cannot see.
func TestRecentWidensWhenTheNewestVersionsAreOfPagesTheReaderCannotSee(t *testing.T) {
	w := newWorld(t, 10)
	reader, author := w.person("reader"), w.person("author")
	open, closed := w.space("OPEN", true), w.space("SHUT", false)
	w.pages(pageSet{Space: open, Author: author, Title: "Old open", Count: 40, Versions: 1, First: epoch, Step: time.Minute})
	// 300 hidden versions are newer than every open one: one window of 10 holds nothing the
	// reader sees, nor do 100.
	w.pages(pageSet{Space: closed, Author: author, Title: "Newer shut", Count: 300, Versions: 1, First: epoch.Add(24 * time.Hour), Step: time.Minute})

	items, steps := w.sameFeed(changesArgs{UserID: reader, Limit: 20})
	if len(items) != 40 {
		t.Fatalf("the reader sees %d items, want the 40 open pages", len(items))
	}
	if steps[0] != boundedSteps+1 {
		t.Errorf("the first part came from step %d, want %d: the whole table, as 300 hidden versions fill two windows", steps[0], boundedSteps+1)
	}

	// With 25 hidden versions the second window, of 100, holds twenty items.
	small := newWorld(t, 10)
	reader, author = small.person("reader"), small.person("author")
	open, closed = small.space("OPEN", true), small.space("SHUT", false)
	small.pages(pageSet{Space: open, Author: author, Title: "Old open", Count: 90, Versions: 1, First: epoch, Step: time.Minute})
	small.pages(pageSet{Space: closed, Author: author, Title: "Newer shut", Count: 25, Versions: 1, First: epoch.Add(24 * time.Hour), Step: time.Minute})
	_, steps = small.sameFeed(changesArgs{UserID: reader, Limit: 20})
	if steps[0] != 2 {
		t.Errorf("the first part came from step %d, want 2", steps[0])
	}
}

// A feed of one space is a feed whose newest versions may belong to other spaces.
func TestRecentOfOneSpaceWidensWhenOtherSpacesAreNewer(t *testing.T) {
	w := newWorld(t, 10)
	reader, author := w.person("reader"), w.person("author")
	quiet, busy := w.space("QUIET", true), w.space("BUSY", true)
	w.pages(pageSet{Space: quiet, Author: author, Title: "Quiet", Count: 8, Versions: 1, First: epoch, Step: time.Minute})
	w.pages(pageSet{Space: busy, Author: author, Title: "Busy", Count: 60, Versions: 1, First: epoch.Add(time.Hour), Step: time.Minute})

	items, steps := w.sameFeed(changesArgs{UserID: reader, Space: &quiet, Limit: 20})
	if len(items) != 8 || steps[0] == 1 {
		t.Errorf("%d items from step %d, want the 8 pages of the quiet space from a wider step", len(items), steps[0])
	}
}

// The window cuts versions written at one moment, as one transaction writes an import, in no
// order a reader could rely on. Three items that fall in such a window are not the first three
// of the feed, whichever the window happened to keep.
func TestRecentDoesNotSettleOnVersionsOfOneMoment(t *testing.T) {
	w := newWorld(t, 10)
	reader, author := w.person("reader"), w.person("author")
	open := w.space("OPEN", true)
	w.pages(pageSet{Space: open, Author: author, Title: "Imported", Count: 50, Versions: 1, First: epoch.Add(time.Hour), Step: 0})
	w.pages(pageSet{Space: open, Author: author, Title: "Older", Count: 15, Versions: 1, First: epoch, Step: time.Minute})

	items, steps := w.sameFeed(changesArgs{UserID: reader, Limit: 3})
	if len(items) != 65 {
		t.Fatalf("%d items, want the 65 pages", len(items))
	}
	if steps[0] == 1 {
		t.Error("a window of ten versions at one moment settled a page of three")
	}
	w.sameFeed(changesArgs{UserID: reader, Limit: 20})
}

// The cursor is part of the window, so a person who reads on is answered from the first step,
// not from the whole table: the newest versions of the whole table are all newer than the cursor.
func TestRecentReadsDeepPagesFromItsFirstStep(t *testing.T) {
	w := newWorld(t, 10)
	reader, author := w.person("reader"), w.person("author")
	open := w.space("OPEN", true)
	w.pages(pageSet{Space: open, Author: author, Title: "Page", Count: 60, Versions: 1, First: epoch, Step: time.Minute})

	items, steps := w.sameFeed(changesArgs{UserID: reader, Limit: 7})
	if len(items) != 60 {
		t.Fatalf("%d items, want 60", len(items))
	}
	for part, step := range steps {
		if step != 1 {
			t.Errorf("part %d came from step %d, not the first", part+1, step)
		}
	}
}

// A page that was published again shows once, as its newest version, as it did when every
// version was read.
func TestRecentShowsAPublishedAgainPageOnceAsItsNewestVersion(t *testing.T) {
	w := newWorld(t, 10)
	reader, author := w.person("reader"), w.person("author")
	open := w.space("OPEN", true)
	w.pages(pageSet{Space: open, Author: author, Title: "Twice", Count: 30, Versions: 2, First: epoch, Step: time.Minute})

	items, _ := w.sameFeed(changesArgs{UserID: reader, Limit: 20})
	seen := map[uuid.UUID]bool{}
	for _, item := range items {
		if seen[item.PageID] {
			t.Errorf("%s shows twice", item.Title)
		}
		seen[item.PageID] = true
		if item.Kind != "changed" {
			t.Errorf("%s is %q, want its newest version, a change", item.Title, item.Kind)
		}
	}
}

// A failed step is an error, never the items of the steps before it.
func TestRecentReportsAFailedRead(t *testing.T) {
	w := newWorld(t, 10)
	reader := w.person("reader")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if items, _, err := w.service.walkRecent(ctx, changesArgs{UserID: reader, Limit: 20}); err == nil || items != nil {
		t.Errorf("a cancelled read gave %v, %v", items, err)
	}
}

// formerSQL cuts the check of document control out of a query by matching its text. If the
// text moves, it must say so, not time a query that still holds the check.
func TestTheFormerFeedQueriesCanBeRebuilt(t *testing.T) {
	for name, query := range map[string]string{"recent": changesSQL, "bounded": boundedChangesSQL, "for you": forYouSQL} {
		former := formerSQL(query)
		if former == query || strings.Contains(former, "current_version") {
			t.Errorf("the former %s query could not be rebuilt", name)
		}
	}
}

// The budget of the first step is a count of versions and buffers, which does not depend on the
// machine. On 6,000 versions and the window of the service it must hold; and the plan of the
// query that reads every version must fail the same check, so the check is known to see the
// walk of stress test 3 (spec 122, M3).
func TestTheFirstStepOfRecentStaysInItsWindowOnManyVersions(t *testing.T) {
	w := newWorld(t, firstWindow)
	reader, author := w.person("reader"), w.person("author")
	open := w.space("OPEN", true)
	w.pages(pageSet{Space: open, Author: author, Title: "Page", Count: 3 * firstWindow / 2, Versions: 2, First: epoch, Step: time.Second})
	a := changesArgs{UserID: reader, Limit: defaultItems}

	if plan := checkWindowedPlan(t, w.pool, a, firstWindow, buffersPerWindowedVersion); !plan.anywhere(buildsHash) {
		t.Error("the visible set is no longer built once as a hash")
	}

	whole, err := explain(context.Background(), w.pool, changesSQL, a.list()...)
	if err != nil {
		t.Fatal(err)
	}
	violations := windowViolations(whole, firstWindow, buffersPerWindowedVersion)
	if len(violations) == 0 {
		t.Error("the check finds nothing wrong with the query that reads every version")
	}
	t.Logf("the query that reads every version breaks the budget in %d ways: %v", len(violations), violations)
	items, step, err := w.service.walkRecent(context.Background(), a)
	if err != nil || len(items) != defaultItems || step != 1 {
		t.Errorf("%d items from step %d, %v: want a full page from the first", len(items), step, err)
	}
}

// Rows that cannot be pruned while a long transaction holds its snapshot made the walk of
// the newest versions read five times the buffers on generated data (spec 122, M3, cause 2).
// The window stays within its budget, and the rows stay those of the whole feed.
func TestRecentStaysInItsBudgetWhileASnapshotHoldsBackRows(t *testing.T) {
	w := newWorld(t, firstWindow)
	reader, author := w.person("reader"), w.person("author")
	open := w.space("OPEN", true)
	w.pages(pageSet{Space: open, Author: author, Title: "Page", Count: 3000, Versions: 1, First: epoch, Step: time.Second})
	w.pages(pageSet{Space: open, Author: author, Title: "Hot", Count: 100, Versions: 1, First: epoch.Add(24 * time.Hour), Step: time.Second})

	ctx := context.Background()
	holder, err := w.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := holder.Exec(ctx, "SELECT count(*) FROM page_versions"); err != nil {
		t.Fatal(err)
	}
	// Thirty publishes of each of the hundred hot pages: 3,000 new versions, as many updates.
	for publish := 2; publish <= 31; publish++ {
		w.exec(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id, created_at)
			SELECT gen_random_uuid(), $1, p.id, $2::int, p.title, '{"type":"doc","content":[]}', 1, $3, $4::timestamptz + make_interval(secs => $2::int * 1000 + row_number() OVER ())
			FROM pages p WHERE p.title LIKE 'Hot %'`, w.instance, publish, author, epoch.Add(48*time.Hour))
		w.exec("UPDATE pages SET current_version = $1 WHERE title LIKE 'Hot %'", publish)
	}

	checkWindowedPlan(t, w.pool, changesArgs{UserID: reader, Limit: defaultItems}, firstWindow, buffersPerWindowedVersionHeld)
	items, _ := w.sameFeed(changesArgs{UserID: reader, Limit: maxItems * 10})
	if len(items) != 3100 {
		t.Errorf("%d items, want the 3,100 pages", len(items))
	}
}
