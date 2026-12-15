// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/mcp"
)

// statementsOf counts the statements one call asks of the database, the lowest of a few: background
// work can add statements to a run, never take them away.
func statementsOf(e *env, call func()) int64 {
	lowest := int64(-1)
	for range 5 {
		before := db.Queries(e.app.Pool())
		call()
		if n := db.Queries(e.app.Pool()) - before; lowest < 0 || n < lowest {
			lowest = n
		}
	}
	return lowest
}

// TestASearchOverMCPAsksTheDatabaseNoMoreThanItsAPICall holds M8 of spec 122 to a number that does
// not depend on the speed of a machine: the settings are read once for a message, where the message
// and the request inside it each read them.
func TestASearchOverMCPAsksTheDatabaseNoMoreThanItsAPICall(t *testing.T) {
	e := newEnv(t)
	owner := e.user("mcp-search@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := owner.space("MCS")
	for _, title := range []string{"Quarterly plan", "Yearly plan", "Plan of plans"} {
		owner.page(space, home, title, "the words of a plan")
	}
	token := assistantToken(owner, []string{"content:read"}, "")
	c := e.httpMCPClient(token)
	direct := mcp.NewHTTPCaller(e.srv.URL, token, "test")

	viaAPI := statementsOf(e, func() {
		if resp, err := direct.Call(context.Background(), mcp.Request{Method: "GET", Path: "/api/v1/search?q=plan"}); err != nil || resp.Status != 200 {
			t.Fatal(err, resp.Status)
		}
	})
	viaMCP := statementsOf(e, func() {
		if text, failed := c.call("search", map[string]any{"query": "plan"}); failed || !strings.Contains(text, "Quarterly plan") {
			t.Fatalf("%v %s", failed, text)
		}
	})
	t.Logf("a search by API: %d statements, over /mcp: %d", viaAPI, viaMCP)
	// The message reads the switch for assistants once and the request inside it reuses that, as the
	// API call reads it once: one more statement is the second read this wave removed.
	if viaMCP > viaAPI {
		t.Errorf("a search over /mcp asks %d statements, its API call %d", viaMCP, viaAPI)
	}
}

// TestASearchOverMCPCostsLittleMoreThanItsAPICall is the paired probe of M8 (spec 122): the same
// search by API and over /mcp in turn, from one token, and the median and the 95% interval of the
// differences of each pair. The bound catches a real regression; the budget (10 ms, aim 5) is held on
// the dump by stress test 4.
func TestASearchOverMCPCostsLittleMoreThanItsAPICall(t *testing.T) {
	// A token may call 600 times a minute, and the pair counts three of them; a person may search 120 times.
	e := newEnvWith(t, func(c *config.Config) { c.RequestLimits.HeavyPerMinute = 10000 })
	owner := e.user("mcp-pairs@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := owner.space("MCP")
	for _, title := range []string{"Quarterly plan", "Yearly plan", "Plan of plans"} {
		owner.page(space, home, title, strings.Repeat("the words of a plan ", 50))
	}
	token := assistantToken(owner, []string{"content:read"}, "")
	c := e.httpMCPClient(token)
	direct := mcp.NewHTTPCaller(e.srv.URL, token, "test")
	// The race detector makes a pair about ten times dearer, and the bound it holds is loose.
	pairs := 150
	if raceDetector {
		pairs = 40
	}
	differences := make([]time.Duration, 0, pairs)
	for range pairs {
		start := time.Now()
		if resp, err := direct.Call(context.Background(), mcp.Request{Method: "GET", Path: "/api/v1/search?q=plan"}); err != nil || resp.Status != 200 {
			t.Fatal(err, resp.Status)
		}
		api := time.Since(start)
		start = time.Now()
		if text, failed := c.call("search", map[string]any{"query": "plan"}); failed {
			t.Fatal(text)
		}
		differences = append(differences, time.Since(start)-api)
	}
	slices.Sort(differences)
	median, low, high := differences[pairs/2], differences[pairs*25/1000], differences[pairs*975/1000]
	t.Logf("over %d pairs a search over /mcp costs %v more than its API call, 95%% of the pairs between %v and %v", pairs, median, low, high)
	bound := 100 * time.Millisecond
	if raceDetector {
		bound = 250 * time.Millisecond
	}
	if median > bound {
		t.Fatalf("a search over /mcp costs %v more than its API call (bound %v)", median, bound)
	}
}

// TestSearchesOverMCPCountInTheShareOfSearch holds the requests a tool makes inside its message to
// the class of their route: a search over /mcp waits for a place among the searches, and is turned
// away when none is free in time, as one over the API is.
func TestSearchesOverMCPCountInTheShareOfSearch(t *testing.T) {
	e := newEnv(t)
	owner := e.user("mcp-class@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := owner.space("MCC")
	owner.page(space, home, "Quarterly plan", "the words of a plan")
	c := e.httpMCPClient(assistantToken(owner, []string{"content:read"}, ""))

	// Every search waits on a table that is locked, so those that got a place hold it.
	ctx := context.Background()
	tx, err := e.app.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "LOCK TABLE search_pages IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	const messages = 14
	turnedAway := 0
	for _, answer := range searchesAtOnce(ctx, c.cs, messages) {
		if strings.Contains(answer, "Kenwerk is very busy right now") {
			turnedAway++
		}
	}
	if turnedAway == 0 {
		t.Fatalf("none of %d searches that ran at once over /mcp was turned away by the share of search", messages)
	}
}

// searchesAtOnce runs that many searches over one connection together and gives what each said.
func searchesAtOnce(ctx context.Context, cs *sdk.ClientSession, searches int) []string {
	answers := make(chan string, searches)
	var wg sync.WaitGroup
	for range searches {
		wg.Go(func() {
			res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "search", Arguments: map[string]any{"query": "plan"}})
			if err != nil {
				answers <- err.Error()
				return
			}
			var text strings.Builder
			for _, content := range res.Content {
				if tc, ok := content.(*sdk.TextContent); ok {
					text.WriteString(tc.Text)
				}
			}
			answers <- text.String()
		})
	}
	wg.Wait()
	close(answers)
	var all []string
	for answer := range answers {
		all = append(all, answer)
	}
	return all
}
