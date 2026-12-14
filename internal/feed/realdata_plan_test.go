// SPDX-License-Identifier: Apache-2.0

package feed

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
)

// TestTheFeedKeepsItsHashOnRealData is DOC-1301 and spec 122, M3: with document control on a
// tenth of the pages, the first step of the recent feed still builds the visible set once, as
// a hash, and reads the newest versions of its window through their index under a Limit, never
// more than the window and never the whole table. It runs only against a restored dump of the
// seeded data (scripts/stress/real-data.sh) after the pages are put under control.
func TestTheFeedKeepsItsHashOnRealData(t *testing.T) {
	pool, controlled := controlledRealData(t)
	ctx := context.Background()
	var member uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT u.id FROM users u
		WHERE NOT EXISTS (SELECT 1 FROM global_grants g WHERE g.subject_id = u.id AND g.permission = 'administrator')
		ORDER BY (SELECT count(*) FROM group_members gm WHERE gm.user_id = u.id) DESC, u.id LIMIT 1`).Scan(&member); err != nil {
		t.Fatal(err)
	}
	plan := checkWindowedPlan(t, pool, changesArgs{UserID: member, Limit: defaultItems}, firstWindow, buffersPerWindowedVersion)
	t.Logf("%d controlled pages; the first step of the recent feed of the member read %d buffers", controlled, plan.buffers())
	if !plan.anywhere(buildsHash) {
		t.Error("the visible set is no longer built once as a hash")
	}
	compareWithFormerFeed(t, pool, member)
}

// controlledRealData opens the restored dump of seeded data and says how many of its pages
// are under document control. It skips the test without a dump, or without controlled pages.
func controlledRealData(t *testing.T) (*pgxpool.Pool, int) {
	t.Helper()
	url := os.Getenv("KENWERK_REALDATA_URL")
	if url == "" {
		t.Skip("KENWERK_REALDATA_URL is not set; see scripts/stress/real-data.sh")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var migrated bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('page_control') IS NOT NULL").Scan(&migrated); err != nil {
		t.Fatal(err)
	}
	if !migrated {
		t.Skip("the dump is from before spec 064: run TestDocumentControlOnRealData first")
	}
	var controlled int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM page_control").Scan(&controlled); err != nil {
		t.Fatal(err)
	}
	if controlled == 0 {
		t.Skip("no page is controlled yet: run TestDocumentControlOnRealData first")
	}
	return pool, controlled
}

// formerSQL is a feed query as it was before spec 064, which never asked for the current
// version: the same database and moment then show what document control costs.
func formerSQL(query string) string {
	query = strings.Replace(query, " AND "+readable("v"), "", 1)
	query = strings.Replace(query, "\n\t\t\tAND "+readable("n")+")", ")", 1)
	query = strings.Replace(query, "\n\t\tJOIN pages cp ON cp.id = k.page_id", "", 1)
	return strings.Replace(query, " AND n.number <= cp.current_version", "", 1)
}

// compareWithFormerFeed times the recent and "for you" feeds against their former queries,
// alternating, so the cost of document control shows at one moment on one machine. Spec 064
// allows the budgets of spec 061 plus a tenth. The recent feed is timed as the service reads
// it, by windows, against the former query that reads every version.
func compareWithFormerFeed(t *testing.T, pool *pgxpool.Pool, member uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	var watcher uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT user_id FROM watches GROUP BY 1 ORDER BY count(*) DESC LIMIT 1").Scan(&watcher); err != nil {
		t.Fatal(err)
	}
	service := &Service{pool: pool, window: firstWindow}
	forYou := func(ctx context.Context, a changesArgs) error {
		_, err := service.collect(ctx, forYouSQL, a.list()...)
		return err
	}
	recent := func(ctx context.Context, a changesArgs) error {
		_, _, err := service.walkRecent(ctx, a)
		return err
	}
	for _, c := range []struct {
		name   string
		former string
		forYou bool
		budget time.Duration
		now    func(context.Context, changesArgs) error
	}{{"recent", changesSQL, false, 150 * time.Millisecond, recent}, {"for you", forYouSQL, true, 500 * time.Millisecond, forYou}} {
		if former := formerSQL(c.former); former == c.former || strings.Contains(former, "current_version") {
			t.Fatalf("the former %s query could not be rebuilt", c.name)
		}
		former := func(ctx context.Context, a changesArgs) error {
			_, err := service.collect(ctx, formerSQL(c.former), a.list()...)
			return err
		}
		for who, id := range map[string]uuid.UUID{"member": member, "watcher": watcher} {
			a := changesArgs{UserID: id, Limit: defaultItems, ForYou: c.forYou}
			before, now := alternate(t, a, former, c.now)
			t.Logf("%-7s %-7s before %v, now %v", c.name, who, before.Round(time.Millisecond), now.Round(time.Millisecond))
			if now > c.budget+c.budget/10 {
				t.Errorf("%s, %s: %v now, %v before, over the budget of %v plus a tenth", c.name, who, now, before, c.budget)
			}
		}
	}
}

// alternate reads a feed five times each the former way and the new way, one after the other,
// and gives the median time of each.
func alternate(t *testing.T, a changesArgs, former, now func(context.Context, changesArgs) error) (time.Duration, time.Duration) {
	t.Helper()
	var before, after []time.Duration
	for range 5 {
		before = append(before, timeFeed(t, a, former))
		after = append(after, timeFeed(t, a, now))
	}
	slices.Sort(before)
	slices.Sort(after)
	return before[2], after[2]
}

// timeFeed says how long one read of a feed took.
func timeFeed(t *testing.T, a changesArgs, read func(context.Context, changesArgs) error) time.Duration {
	t.Helper()
	started := time.Now()
	if err := read(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	return time.Since(started)
}
