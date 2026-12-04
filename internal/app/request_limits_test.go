// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// twoNodesBehindProxy starts two nodes on one database with one master key, as a restart or a
// second node meets them, with Anna as a person of the installation.
func twoNodesBehindProxy(t *testing.T) (first, second *env) {
	t.Helper()
	tdb := testutil.Database(t)
	dataDir := t.TempDir()
	behindProxy := func(c *config.Config) {
		c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
		c.DataDir = dataDir
	}
	first = newEnvOn(t, tdb, behindProxy, slog.New(slog.DiscardHandler))
	second = newEnvOn(t, tdb, behindProxy, slog.New(slog.DiscardHandler))
	_, err := first.app.Identity().CreateLocalUser(context.Background(), identity.NewUser{
		Email: "anna@example.com", DisplayName: "Anna", Password: adminPassword,
	}, identity.SystemActor("test"), identity.RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	return first, second
}

func TestWrongPasswordsCountOnEveryNode(t *testing.T) {
	first, second := twoNodesBehindProxy(t)
	for i := range 10 {
		node := first
		if i%2 == 1 {
			node = second
		}
		if got := node.loginFrom("198.51.100.1", "wrong password here"); got != http.StatusUnauthorized {
			t.Fatalf("wrong password %d: %d, want 401", i+1, got)
		}
	}
	if got := first.loginFrom("198.51.100.1", adminPassword); got != http.StatusTooManyRequests {
		t.Fatalf("after 10 wrong passwords on two nodes: %d, want 429", got)
	}
	if got := first.loginFrom("192.0.2.7", adminPassword); got != http.StatusOK {
		t.Fatalf("the person from their own address: %d, want 200", got)
	}
}

func TestGuessesFromOneAddressCountOnEveryNode(t *testing.T) {
	first, second := twoNodesBehindProxy(t)
	for i := range 50 {
		node := first
		if i%2 == 1 {
			node = second
		}
		node.loginAs("198.51.100.2", fmt.Sprintf("someone%d@example.com", i), "wrong password here")
	}
	if got := second.loginFrom("198.51.100.2", adminPassword); got != http.StatusTooManyRequests {
		t.Fatalf("after 50 failed logins from one address on two nodes: %d, want 429", got)
	}
}

// The address of no account, so the stop after 100 wrong passwords in a row (ADR-038) does not
// answer in place of the limit.
func TestGuessesOnOneAccountCountOnEveryNode(t *testing.T) {
	first, second := twoNodesBehindProxy(t)
	for i := range 100 {
		node := first
		if i%2 == 1 {
			node = second
		}
		node.loginAs(fmt.Sprintf("198.51.%d.%d", i/200, i%200+1), "nobody@example.com", "wrong password here")
	}
	if got := first.loginAs("192.0.2.9", "nobody@example.com", "wrong password here"); got != http.StatusTooManyRequests {
		t.Fatalf("after 100 guesses on one account from many addresses on two nodes: %d, want 429", got)
	}
}

func TestAGoodLoginEndsTheSharedCountOfItsAddress(t *testing.T) {
	first, second := twoNodesBehindProxy(t)
	for range 9 {
		first.loginFrom("198.51.100.3", "wrong password here")
	}
	if got := first.loginFrom("198.51.100.3", adminPassword); got != http.StatusOK {
		t.Fatalf("a good login after 9 wrong ones: %d, want 200", got)
	}
	for range 9 {
		second.loginFrom("198.51.100.3", "wrong password here")
	}
	if got := second.loginFrom("198.51.100.3", adminPassword); got != http.StatusOK {
		t.Fatalf("9 wrong passwords after a good login, then a good one: %d, want 200", got)
	}
}

// One account of your own must not buy extra guesses on the accounts of others, also when the
// tries are spread over nodes that each count too few to stop them.
func TestOwnGoodLoginsDoNotBuyGuessesOnAnyNode(t *testing.T) {
	first, second := twoNodesBehindProxy(t)
	checked := 0
	for i := range 80 {
		node := first
		if i%2 == 1 {
			node = second
		}
		if node.loginAs("198.51.100.4", fmt.Sprintf("someone%d@example.com", i), "wrong password here") == http.StatusUnauthorized {
			checked++
		}
		node.loginFrom("198.51.100.4", adminPassword)
	}
	if checked > 50 {
		t.Fatalf("%d wrong passwords on other accounts were checked from one address, want at most 50", checked)
	}
}

// A node that already stopped an address asks the database nothing more for it, so a flood
// costs the database nothing (spec 110, D4).
func TestAFloodPastTheLimitOfANodeAsksNothingOfTheDatabase(t *testing.T) {
	e := newEnvBehindProxy(t)
	for range 10 {
		e.loginFrom("198.51.100.5", "wrong password here")
	}
	lowest := int64(-1)
	for range 3 {
		before := db.Queries(e.app.Pool())
		if got := e.loginFrom("198.51.100.5", "wrong password here"); got != http.StatusTooManyRequests {
			t.Fatalf("a try past the limit: %d, want 429", got)
		}
		if n := db.Queries(e.app.Pool()) - before; lowest < 0 || n < lowest {
			lowest = n
		}
	}
	if lowest != 0 {
		t.Fatalf("a try past the limit of the node made %d queries, want none", lowest)
	}
}

func TestASessionPastItsLimitIsToldWhenToTryAgainAndAuditedOnce(t *testing.T) {
	e := newEnv(t)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	for i := range 120 {
		if got, out := anna.do("GET", "/api/v1/search?q=plans", nil); got == http.StatusTooManyRequests {
			t.Fatalf("search %d was refused: %s", i+1, out)
		}
	}
	resp, out := e.do(anna.c, "GET", "/api/v1/search?q=plans", "")
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "60" {
		t.Fatalf("search 121: %d, Retry-After %q: %s", resp.StatusCode, resp.Header.Get("Retry-After"), out)
	}
	if e.auditActions("session.rate_limited") != 1 {
		t.Fatal("the refusal is not audited once")
	}
	anna.want(http.StatusTooManyRequests, "GET", "/api/v1/search?q=plans", nil)
	if e.auditActions("session.rate_limited") != 1 {
		t.Fatal("every refusal of a minute is audited, not one")
	}
	anna.want(http.StatusOK, "GET", "/api/v1/me", nil)
}
