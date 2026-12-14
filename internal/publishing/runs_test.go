// SPDX-License-Identifier: Apache-2.0

package publishing

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/pages"
)

// TestEachPageOfAScopeGetsItsPartInARun is PUB-401 to PUB-403, PUB-420 to PUB-422, PUB-1010 and
// PUB-1013 as a table: from the facts of a page to what a run does with it.
func TestEachPageOfAScopeGetsItsPartInARun(t *testing.T) {
	parent := uuid.New()
	named := uuid.New()
	page := func(change func(*scopeRow)) scopeRow {
		r := scopeRow{ID: uuid.New(), Kind: pages.KindPage, Status: pages.StatusPublished, CurrentVersion: 2, Visible: true}
		change(&r)
		return r
	}
	released := func(r *scopeRow) { r.ReleasedVersion = 1 }
	space := scopeRules{mirror: true, named: map[uuid.UUID]bool{}}
	cases := []struct {
		name  string
		row   scopeRow
		rules scopeRules
		want  string
	}{
		{"never released", page(func(*scopeRow) {}), space, "make:"},
		{"in step", page(released), space, "none:"},
		{"text changed", page(func(r *scopeRow) { released(r); r.Changed = []string{"text"} }), space, "change:"},
		{"a link waiting", page(func(r *scopeRow) { released(r); r.Changed = []string{aspectLinks} }), space, "change:"},
		{"moved only", page(func(r *scopeRow) { released(r); r.Changed = []string{"place"} }), space, "update:"},
		{"a file only", page(func(r *scopeRow) { released(r); r.Changed = []string{"files"} }), space, "update:"},
		{"left out", page(func(r *scopeRow) { r.LeftOut = true }), space, "skip:left_out"},
		{"left out and released", page(func(r *scopeRow) { released(r); r.LeftOut = true; r.Changed = []string{"text"} }), space, "skip:left_out"},
		{"below a page left out", page(func(r *scopeRow) { r.ParentID = &parent }), space, "skip:below_left_out"},
		{"restricted, never released", page(func(r *scopeRow) { r.Restricted = true }), space, "skip:restricted"},
		{"restricted and named", page(func(r *scopeRow) { r.ID = named; r.Restricted = true }),
			scopeRules{mirror: true, named: map[uuid.UUID]bool{named: true}}, "make:"},
		{"restricted and chosen", page(func(r *scopeRow) { r.Restricted = true }), scopeRules{chosen: true}, "make:"},
		{"restricted, released alone before", page(func(r *scopeRow) { released(r); r.Restricted = true; r.Changed = []string{"text"} }), space, "change:"},
		{"a database", page(func(r *scopeRow) { r.Kind = pages.KindDatabase }), space, "skip:kind"},
		{"never approved", page(func(r *scopeRow) { r.NeverApproved = true }), space, "skip:not_approved"},
		{"archived, never released", page(func(r *scopeRow) { r.Archived = true }), space, "skip:archived"},
		{"archived after its release", page(func(r *scopeRow) { released(r); r.Archived = true }), space, "archive:archived"},
		{"archived on both sides", page(func(r *scopeRow) { released(r); r.Archived = true; r.TwinArchived = true }), space, "none:"},
		{"archived, removals kept", page(func(r *scopeRow) { released(r); r.Archived = true }), scopeRules{}, "none:"},
		{"deleted after its release", page(func(r *scopeRow) { released(r); r.Status = pages.StatusTrashed }), space, "take_off:deleted"},
		{"deleted, removals kept", page(func(r *scopeRow) { released(r); r.Status = pages.StatusTrashed }), scopeRules{}, "none:"},
	}
	for _, c := range cases {
		d := decide(c.row, c.rules, map[uuid.UUID]bool{parent: true})
		if got := fmt.Sprint(d.action, ":", d.reason); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// TestATwinTakesItsPlaceAfterTheSiblingBeforeItsDraftPage is PUB-412: twins written are placed
// as in the draft, and twins not written keep their order.
func TestATwinTakesItsPlaceAfterTheSiblingBeforeItsDraftPage(t *testing.T) {
	a, b, c, d, other := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	name := map[uuid.UUID]string{a: "A", b: "B", c: "C", d: "D", other: "x"}
	words := func(list []uuid.UUID) string {
		out := ""
		for _, id := range list {
			out += name[id]
		}
		return out
	}
	cases := []struct {
		current, draft []uuid.UUID
		written        []uuid.UUID
		want           string
	}{
		{[]uuid.UUID{c, a}, []uuid.UUID{a, c}, []uuid.UUID{a}, "AC"},
		{[]uuid.UUID{a, c, b, d}, []uuid.UUID{a, b, c, d}, []uuid.UUID{a, b, c, d}, "ABCD"},
		{[]uuid.UUID{a, b, c, d}, []uuid.UUID{d, a, b, c}, []uuid.UUID{d}, "DABC"},
		{[]uuid.UUID{a, other, c}, []uuid.UUID{a, b, c}, []uuid.UUID{b}, "ABxC"},
		{[]uuid.UUID{b, a}, []uuid.UUID{a, b}, []uuid.UUID{}, "BA"},
	}
	for _, c := range cases {
		written := map[uuid.UUID]bool{}
		for _, id := range c.written {
			written[id] = true
		}
		if got := words(placeInOrder(c.current, c.draft, written)); got != c.want {
			t.Errorf("%s with %s written in %s: %s, want %s", words(c.current), words(c.written), words(c.draft), got, c.want)
		}
	}
}

// TestARunThatWouldTakeLongGoesInBatches is PUB-450, PUB-451 and PUB-1106: up to the limit in
// one transaction, past it or past the time budget in batches of 250, or of fewer pages when
// their files or the pages that go alone would hold a batch past the budget.
func TestARunThatWouldTakeLongGoesInBatches(t *testing.T) {
	l := DefaultLimits()
	cases := []struct {
		name          string
		work          runWork
		batches, size int
	}{
		{"1,000 pages", runWork{pages: 1000}, 0, 250},
		{"1,001 pages", runWork{pages: 1001}, 5, 250},
		{"2,000 pages", runWork{pages: 2000}, 8, 250},
		// Spec 122 (M5): no transaction of a run lasts over 5 s, so files that take longer to
		// copy than the pages leave room for send a run of a few hundred pages in batches.
		{"1,000 pages with 100 MB of files", runWork{pages: 1000, bytes: 100 << 20}, 4, 250},
		{"1,000 pages with 20 MB of files", runWork{pages: 1000, bytes: 20 << 20}, 0, 250},
		// A batch holds as many pages as its files can be copied in the budget.
		{"250 pages of 4 MB each", runWork{pages: 250, bytes: 250 * 4 << 20}, 9, 30},
		// A page whose files take longer than the budget goes in a batch by itself.
		{"ten pages with 2 GB of files", runWork{pages: 10, bytes: 2 << 30}, 10, 1},
		// A page that goes alone takes as long as a page of a start.
		{"1,000 pages that only move", runWork{pages: 1000, alone: 1000}, 7, 166},
		{"1,000 pages, 30 of them alone", runWork{pages: 1000, alone: 30}, 0, 250},
		{"1,000 pages, 50 of them alone", runWork{pages: 1000, alone: 50}, 4, 250},
	}
	for _, c := range cases {
		if n, size := l.batchesFor(c.work), l.batchPages(c.work); n != c.batches || size != c.size {
			t.Errorf("%s: %d batches of %d, want %d of %d", c.name, n, size, c.batches, c.size)
		}
	}
	slow := l
	slow.RunPerPage = time.Minute
	if n := slow.batchesFor(runWork{pages: 2}); n != 2 {
		t.Errorf("a slow run of two pages: %d batches, want 2", n)
	}
}

// TestAJobHandsOverBeforeItsDeadline is spec 122 (M5): a job hands its run over after
// HandOverAfter, or sooner when the time its job may take runs out first, as that time counts
// from the claim and the waits came out of it; it always does one batch first.
func TestAJobHandsOverBeforeItsDeadline(t *testing.T) {
	near, cancel := context.WithTimeout(context.Background(), deadlineMargin-time.Minute)
	defer cancel()
	turn := newJobTurn(near, time.Hour)
	if turn.due() {
		t.Error("a job near its deadline hands over before its first batch")
	}
	if !turn.due() {
		t.Error("a job near its deadline does not hand over after its first batch")
	}
	far, cancelFar := context.WithTimeout(context.Background(), time.Hour)
	defer cancelFar()
	turn = newJobTurn(far, time.Hour)
	if first, second := turn.due(), turn.due(); first || second {
		t.Error("a job with time left hands over before HandOverAfter")
	}
	turn = newJobTurn(context.Background(), 0)
	if first, second := turn.due(), turn.due(); first || second {
		t.Error("a job with no deadline and no limit hands over")
	}
	turn = newJobTurn(context.Background(), time.Nanosecond)
	if first, second := turn.due(), turn.due(); first || !second {
		t.Error("a job past HandOverAfter does not hand over after its first batch")
	}
}

// TestAPageThatGoesAloneIsPricedAsOne is spec 122 (M5): the preview counts the pages a run will
// write by themselves, as a start writes its pages, so the run's estimate holds: those that make
// no new version, and those that move or come back from the archive. A controlled draft page,
// a take-off and an archive are priced as pages of a set.
func TestAPageThatGoesAloneIsPricedAsOne(t *testing.T) {
	change := decision{action: actionChange, aspects: []string{"text"}}
	moved := decision{action: actionChange, aspects: []string{"text", aspectPlace}}
	cases := []struct {
		name string
		row  scopeRow
		d    decision
		want bool
	}{
		{"a change of text", scopeRow{}, change, false},
		{"a change that moves", scopeRow{}, moved, true},
		{"a change of a controlled page", scopeRow{Control: &controlFacts{}}, change, false},
		{"a change of a page whose twin is archived", scopeRow{TwinArchived: true}, change, true},
	}
	for _, c := range cases {
		if got := goesAlone(c.row, c.d); got != c.want {
			t.Errorf("%s: alone %v, want %v", c.name, got, c.want)
		}
	}
	plan := []runPagePlan{{action: actionMake}, {action: actionChange}, {action: actionChange, alone: true}, {action: actionUpdate},
		{action: actionTakeOff}, {action: actionArchive}, {action: actionSkip}}
	if n := aloneIn(plan); n != 2 {
		t.Errorf("%d pages of the plan go alone, want 2", n)
	}
}
