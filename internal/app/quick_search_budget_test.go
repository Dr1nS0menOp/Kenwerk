// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"net/url"
	"testing"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The load budget of the quick search (spec 122, M4, decision D21): what the box itself asks of the
// database, in statements (a round trip counted by db.Queries: begin and commit count, a batch would
// not) and in acquires of a connection. The session lookup and the read of the settings that every
// request pays before its handler are not the box's: they are measured on a request with no text,
// which stops right after them. The box holds one connection from start to end.
const (
	maxStatementsOfAQuickSearch = 13
	maxAcquiresOfAQuickSearch   = 1
)

// costOf counts the statements and the acquires of one request. Background work can add both in
// the same moment, never take them away, so the lowest of a few runs is the cost of the request.
func costOf(t *testing.T, e *env, u *user, path string) (statements, acquires int64) {
	t.Helper()
	statements, acquires = -1, -1
	for range 5 {
		queriesBefore, acquiresBefore := db.Queries(e.app.Pool()), e.app.Pool().Stat().AcquireCount()
		if status, out := u.do("GET", path, nil); status != 200 {
			t.Fatalf("%s: %d %s", path, status, out)
		}
		if n := db.Queries(e.app.Pool()) - queriesBefore; statements < 0 || n < statements {
			statements = n
		}
		if n := e.app.Pool().Stat().AcquireCount() - acquiresBefore; acquires < 0 || n < acquires {
			acquires = n
		}
	}
	return statements, acquires
}

// quickSearchWorld is a reader of a space with many pages, files and people that hold one word.
func quickSearchWorld(t *testing.T) (e *env, reader *user, word string) {
	t.Helper()
	e = newEnv(t)
	reader = e.user("quick-reader@example.com", identity.PermUseProduct, identity.PermCreateSpace, identity.PermViewProfiles)
	space, home := reader.space("QUICK")
	word = "quarterly"
	for i := range 12 {
		page := reader.page(space, home, fmt.Sprintf("Quarterly plan %d", i), "the plan of the quarter")
		if i < 3 {
			reader.file(page, fmt.Sprintf("quarterly-figures-%d.txt", i), "figures")
		}
	}
	e.user("quarterly-person@example.com", identity.PermUseProduct)
	e.sql("UPDATE users SET display_name = 'Quarterly Person' WHERE email = 'quarterly-person@example.com'")
	return e, reader, word
}

func TestAQuickSearchStaysWithinItsBudget(t *testing.T) {
	e, reader, word := quickSearchWorld(t)
	statements, acquires := costOf(t, e, reader, "/api/v1/search/quick?q="+url.QueryEscape(word))
	beforeHandler, acquiresBeforeHandler := costOf(t, e, reader, "/api/v1/search/quick?q=")
	statements, acquires = statements-beforeHandler, acquires-acquiresBeforeHandler
	t.Logf("a quick search of a common word: %d statements in %d acquires, beyond the %d and %d every request pays", statements, acquires, beforeHandler, acquiresBeforeHandler)
	if statements > maxStatementsOfAQuickSearch {
		t.Errorf("%d statements, budget %d", statements, maxStatementsOfAQuickSearch)
	}
	if acquires > maxAcquiresOfAQuickSearch {
		t.Errorf("%d acquires, budget %d", acquires, maxAcquiresOfAQuickSearch)
	}
}
