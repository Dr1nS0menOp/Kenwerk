// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/analytics"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The search terms of a minute are counted in memory and written together (spec 122, PF2f): a
// search, and the pickers that search while someone types, write nothing.

func flushTerms(t *testing.T, e *env) {
	t.Helper()
	if err := e.app.FlushSearchTerms(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestASearchWritesNothingForItsTermUntilTheFlush(t *testing.T) {
	e := newEnv(t)
	_, reader, _, _ := analyticsTeam(t, e, "counts")
	for range 3 {
		reader.want(200, "GET", "/api/v1/search?q=zzzquux", nil)
	}
	if got := e.count("SELECT count(*) FROM search_terms"); got != 0 {
		t.Fatalf("%d rows were written by the searches", got)
	}
	flushTerms(t, e)
	if got := e.count("SELECT searches FROM search_terms WHERE term = 'zzzquux'"); got != 3 {
		t.Fatalf("%d searches were written", got)
	}
	if got := e.count("SELECT empty FROM search_terms WHERE term = 'zzzquux'"); got != 3 {
		t.Fatalf("%d empty searches were written", got)
	}
}

func TestAFlushAddsToWhatWasWrittenBeforeAndTermsStayApart(t *testing.T) {
	e := newEnv(t)
	_, reader, _, _ := analyticsTeam(t, e, "counts")
	reader.want(200, "GET", "/api/v1/search?q=Handbook", nil)
	reader.want(200, "GET", "/api/v1/search?q=handbook%20", nil)
	reader.want(200, "GET", "/api/v1/search?q=other", nil)
	flushTerms(t, e)
	reader.want(200, "GET", "/api/v1/search?q=handbook", nil)
	flushTerms(t, e)
	if got := e.count("SELECT searches FROM search_terms WHERE term = 'handbook'"); got != 3 {
		t.Fatalf("handbook was counted %d times", got)
	}
	if got := e.count("SELECT empty FROM search_terms WHERE term = 'handbook'"); got != 0 {
		t.Fatalf("a search that found a page was counted empty %d times", got)
	}
	if got := e.count("SELECT searches FROM search_terms WHERE term = 'other'"); got != 1 {
		t.Fatalf("another term was counted %d times", got)
	}
}

func switchAnalytics(admin *user, enabled bool) {
	admin.ok("PUT", "/api/v1/admin/analytics", map[string]any{"enabled": enabled, "mode": "counts", "retention_days": 365})
}

// A term searched while analytics are off is counted nowhere, also when they are switched on
// before the minute is over.
func TestATermSearchedWhileAnalyticsAreOffIsNeverWritten(t *testing.T) {
	e := newEnv(t)
	admin, reader, _, _ := analyticsTeam(t, e, "counts")
	switchAnalytics(admin, false)
	reader.want(200, "GET", "/api/v1/search?q=zzzoff", nil)
	switchAnalytics(admin, true)
	flushTerms(t, e)
	if got := e.count("SELECT count(*) FROM search_terms"); got != 0 {
		t.Fatalf("%d rows were written for a term searched while analytics were off", got)
	}
}

// What was counted in the minute before analytics were switched off is not kept either.
func TestATermCountedJustBeforeAnalyticsAreSwitchedOffIsNeverWritten(t *testing.T) {
	e := newEnv(t)
	admin, reader, _, _ := analyticsTeam(t, e, "counts")
	reader.want(200, "GET", "/api/v1/search?q=zzzquux", nil)
	switchAnalytics(admin, false)
	switchAnalytics(admin, true)
	flushTerms(t, e)
	if got := e.count("SELECT count(*) FROM search_terms"); got != 0 {
		t.Fatalf("%d rows were written for a term counted before analytics were switched off", got)
	}
}

// Another node may switch analytics off while this one holds terms: the flush asks, and drops them.
func TestAFlushDropsTheTermsWhenAnotherNodeSwitchedAnalyticsOff(t *testing.T) {
	e := newEnv(t)
	_, reader, _, _ := analyticsTeam(t, e, "counts")
	reader.want(200, "GET", "/api/v1/search?q=zzzquux", nil)
	e.sql(`UPDATE settings SET value = jsonb_set(value, '{enabled}', 'false') WHERE key = 'analytics'`)
	flushTerms(t, e)
	// The flush told the searches that analytics are off, so this one is not counted either.
	reader.want(200, "GET", "/api/v1/search?q=zzzoff", nil)
	e.sql(`UPDATE settings SET value = jsonb_set(value, '{enabled}', 'true') WHERE key = 'analytics'`)
	flushTerms(t, e)
	if got := e.count("SELECT count(*) FROM search_terms"); got != 0 {
		t.Fatalf("%d rows were written after analytics were switched off elsewhere", got)
	}
}

func TestDeletingViewDataAlsoForgetsTheTermsNotYetWritten(t *testing.T) {
	e := newEnv(t)
	admin, reader, _, _ := analyticsTeam(t, e, "counts")
	reader.want(200, "GET", "/api/v1/search?q=zzzquux", nil)
	admin.want(204, "DELETE", "/api/v1/admin/analytics/data", nil)
	flushTerms(t, e)
	if got := e.count("SELECT count(*) FROM search_terms"); got != 0 {
		t.Fatalf("%d rows came back after the data was deleted", got)
	}
}

// anotherNode is an analytics service of its own on the same database, as a second node has.
func anotherNode(e *env) *analytics.Service { return analytics.NewService(e.app.Pool(), nil, nil) }

// A node that counted a term before another node deleted the view data does not write it after.
func TestATermCountedBeforeAnotherNodeDeletedTheViewDataIsNeverWritten(t *testing.T) {
	e := newEnv(t)
	_, reader, _, _ := analyticsTeam(t, e, "counts")
	reader.want(200, "GET", "/api/v1/search?q=zzzquux", nil)
	if err := anotherNode(e).DeleteData(context.Background(), identity.SystemCaller("test")); err != nil {
		t.Fatal(err)
	}
	flushTerms(t, e)
	if got := e.count("SELECT count(*) FROM search_terms"); got != 0 {
		t.Fatalf("%d rows were written from before the deletion on another node", got)
	}
	// What is counted after that is counted again, and written.
	reader.want(200, "GET", "/api/v1/search?q=zzzafter", nil)
	flushTerms(t, e)
	if got := e.count("SELECT count(*) FROM search_terms WHERE term = 'zzzafter'"); got != 1 {
		t.Fatalf("a term counted after the deletion was written %d times", got)
	}
}

// A node that starts after a deletion has nothing to drop: its first look at the database tells it
// where the deletions stand, and what it counts after that is written.
func TestANodeThatStartsAfterADeletionWritesWhatItCounts(t *testing.T) {
	e := newEnv(t)
	analyticsTeam(t, e, "counts")
	if err := anotherNode(e).DeleteData(context.Background(), identity.SystemCaller("test")); err != nil {
		t.Fatal(err)
	}
	late := anotherNode(e)
	if err := late.FlushSearchTerms(context.Background()); err != nil {
		t.Fatal(err)
	}
	late.RecordSearch("zzzlate", 1)
	if err := late.FlushSearchTerms(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.count("SELECT count(*) FROM search_terms WHERE term = 'zzzlate'"); got != 1 {
		t.Fatalf("a node that started after the deletion wrote %d rows for its term", got)
	}
}

// stalledFlush starts a flush that has taken its terms and waits for the row that the returned
// transaction holds, so a test can do something else at the moment between taking the terms and
// writing them, which is where a deletion once let them come back.
func stalledFlush(ctx context.Context, t *testing.T, e *env, term string) (flushed chan error, holder pgx.Tx) {
	t.Helper()
	holder, err := e.app.Pool().Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(context.Background(), `INSERT INTO search_terms (day, term, searches, empty)
		VALUES ((now() AT TIME ZONE 'UTC')::date, $1, 1, 0)`, term); err != nil {
		t.Fatal(err)
	}
	// A test that fails before it lets the row go would leave the flush waiting for ever, and the
	// environment waits for the flush before it closes; a transaction that ended already is fine.
	t.Cleanup(func() {
		if err := holder.Rollback(context.Background()); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Errorf("letting go of the row of the stalled flush: %v", err)
		}
	})
	flushed = make(chan error, 1)
	go func() { flushed <- e.app.FlushSearchTerms(ctx) }()
	waitFor(t, "the flush to wait for its row", func() bool {
		return e.count(`SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE 'INSERT INTO search_terms%'`) > 0
	})
	return flushed, holder
}

// deleteViewData asks to delete all view data, and gives the answer when it comes.
func deleteViewData(admin *user) chan error {
	deleted := make(chan error, 1)
	go func() {
		if status, out := admin.do("DELETE", "/api/v1/admin/analytics/data", nil); status != 204 {
			deleted <- fmt.Errorf("deleting the view data answered %d: %s", status, out)
			return
		}
		deleted <- nil
	}()
	return deleted
}

// deletionSettles is how long a test waits for a deletion that has to wait for a flush, so that one
// that does not wait has done its work before the flush goes on.
const deletionSettles = 500 * time.Millisecond

// A deletion that comes between the moment a flush takes its terms and the moment it writes them
// leaves none of them behind: the two never overlap.
func TestAFlushAndADeletionOfTheViewDataNeverLeaveATermFromBeforeTheDeletion(t *testing.T) {
	e := newEnv(t)
	admin, reader, _, _ := analyticsTeam(t, e, "counts")
	reader.want(200, "GET", "/api/v1/search?q=zzzrace", nil)
	flushed, holder := stalledFlush(context.Background(), t, e, "zzzrace")
	deleted := deleteViewData(admin)
	time.Sleep(deletionSettles)
	if err := holder.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, done := range []chan error{flushed, deleted} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("a flush or a deletion never finished")
		}
	}
	if got := e.count("SELECT count(*) FROM search_terms"); got != 0 {
		t.Fatalf("%d rows were left from before the deletion", got)
	}
}

// The same on two nodes: the lock in the database orders the flush of one against the deletion of
// the other.
func TestAFlushAndADeletionMadeOnAnotherNodeNeverLeaveATermFromBeforeTheDeletion(t *testing.T) {
	e := newEnv(t)
	_, reader, _, _ := analyticsTeam(t, e, "counts")
	reader.want(200, "GET", "/api/v1/search?q=zzzrace", nil)
	flushed, holder := stalledFlush(context.Background(), t, e, "zzzrace")
	deleted := make(chan error, 1)
	go func() { deleted <- anotherNode(e).DeleteData(context.Background(), identity.SystemCaller("test")) }()
	time.Sleep(deletionSettles)
	if err := holder.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, done := range []chan error{flushed, deleted} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if got := e.count("SELECT count(*) FROM search_terms"); got != 0 {
		t.Fatalf("%d rows were left from before the deletion on another node", got)
	}
}

// A switch of analytics made on another node does not come between a flush that read the switch and
// its write: it waits for the flush.
func TestASwitchMadeOnAnotherNodeWaitsForAFlushThatIsWriting(t *testing.T) {
	e := newEnv(t)
	_, reader, _, _ := analyticsTeam(t, e, "counts")
	reader.want(200, "GET", "/api/v1/search?q=zzzrace", nil)
	flushed, holder := stalledFlush(context.Background(), t, e, "zzzrace")
	switched := make(chan error, 1)
	off := analytics.Settings{Enabled: false, Mode: analytics.ModeCounts, RetentionDays: 365}
	go func() {
		switched <- anotherNode(e).SetSettings(context.Background(), identity.SystemCaller("test"), off)
	}()
	select {
	case err := <-switched:
		t.Fatalf("the switch was made while a flush was writing (%v)", err)
	case <-time.After(deletionSettles):
	}
	if err := holder.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, done := range []chan error{flushed, switched} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

// A flush that fails puts its terms back; a deletion that came meanwhile does not let them return.
func TestTermsPutBackByAFailedFlushDoNotReturnAfterADeletionOfTheViewData(t *testing.T) {
	e := newEnv(t)
	admin, reader, _, _ := analyticsTeam(t, e, "counts")
	reader.want(200, "GET", "/api/v1/search?q=zzzrace", nil)
	ctx, cancel := context.WithCancel(context.Background())
	flushed, holder := stalledFlush(ctx, t, e, "zzzrace")
	deleted := deleteViewData(admin)
	time.Sleep(deletionSettles)
	cancel()
	if err := <-flushed; err == nil {
		t.Fatal("a flush that was cancelled while it wrote said it had written")
	}
	if err := holder.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; err != nil {
		t.Fatal(err)
	}
	flushTerms(t, e)
	if got := e.count("SELECT count(*) FROM search_terms"); got != 0 {
		t.Fatalf("%d rows came back from the terms a failed flush had put back", got)
	}
}

// The daily closing counts the searches of the day in analytics_days from search_terms, so it
// writes the terms in memory first.
func TestClosingTheDaysWritesTheTermsInMemoryFirst(t *testing.T) {
	e := newEnv(t)
	_, reader, _, _ := analyticsTeam(t, e, "counts")
	reader.want(200, "GET", "/api/v1/search?q=zzzquux", nil)
	if err := e.app.CloseAnalyticsDays(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.count("SELECT count(*) FROM search_terms WHERE term = 'zzzquux'"); got != 1 {
		t.Fatalf("%d rows after the closing", got)
	}
}

func TestTheTermListShowsWhatWasCountedInTheLastMinute(t *testing.T) {
	e := newEnv(t)
	admin, reader, _, _ := analyticsTeam(t, e, "counts")
	for range 3 {
		reader.want(200, "GET", "/api/v1/search?q=zzzquux", nil)
	}
	if got := admin.want(200, "GET", "/api/v1/admin/insights/search", nil); !strings.Contains(got, "zzzquux") {
		t.Fatalf("a term counted in memory is missing: %s", got)
	}
}
