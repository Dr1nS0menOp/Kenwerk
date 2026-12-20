// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/events"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/pacing"
)

// backgroundEnv is an app whose pools of background work hold one connection each, so work that
// asks for a second connection while it holds one waits for ever. look is a pool of the test's
// own, apart from the app's pools, to read the database without touching them.
func backgroundEnv(t *testing.T) (e *env, look *pgxpool.Pool) {
	t.Helper()
	var address string
	e = newEnvWith(t, func(c *config.Config) {
		address = c.DatabaseURL
		c.BackgroundPools = config.BackgroundPools{Order: 1, Events: 1, Work: 1}
	})
	look, err := db.Open(context.Background(), address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(look.Close)
	return e, look
}

// serveInBackground runs the app with every loop of a node of role all until the test ends.
func serveInBackground(t *testing.T, e *env) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func(a *app.App) { done <- a.Serve(ctx, ln) }(e.app)
	t.Cleanup(func() {
		stop()
		<-done
	})
}

// backgroundClasses are the classes of background work, each with a pool of its own.
var backgroundClasses = []db.Class{db.Order, db.Events, db.Work}

// holdBackgroundPools takes every connection of the pools of background work, until the returned
// function is called or the test ends. release frees the pools of the classes it is given, or
// every pool when it is given none.
func holdBackgroundPools(t *testing.T, pools *db.Pools) (release func(classes ...db.Class)) {
	t.Helper()
	held := map[db.Class][]*pgxpool.Conn{}
	for _, class := range backgroundClasses {
		pool := pools.Of(class)
		for range pool.Config().MaxConns {
			c, err := pool.Acquire(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			held[class] = append(held[class], c)
		}
	}
	release = func(classes ...db.Class) {
		if len(classes) == 0 {
			classes = backgroundClasses
		}
		for _, class := range classes {
			for _, c := range held[class] {
				c.Release()
			}
			delete(held, class)
		}
	}
	t.Cleanup(func() { release() })
	return release
}

// lookCount reads a count through the test's own pool.
func lookCount(t *testing.T, look *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := look.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The connections saving needs stay with the people's requests, whoever else is busy: while the
// pools of background work are full, every loop waits for its own pool and none takes a
// connection of the pool of requests, and once they are free the work gets done the same way
// (spec 122, M7). Both paths of events are run: through NATS, and through the log of PostgreSQL.
func TestNoBackgroundLoopTakesAConnectionOfThePoolOfRequests(t *testing.T) {
	for _, transport := range []string{"nats", "postgres"} {
		t.Run(transport, func(t *testing.T) {
			e, look := backgroundEnv(t)
			owner, reader, space, page := ruleTeam(t, e)
			owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "discussed"}))
			owner.ok("POST", "/api/v1/exports", map[string]any{"space_id": space, "root_id": page, "format": "text"})
			// The switch of an operator, which gives the consumers their cursors before any event
			// takes the new path. A bare update of the transport left them to the consumers' first
			// pass, at the head of that moment, past an event the relay had already put in the log.
			if _, err := app.SwitchEvents(context.Background(), look, events.Transport(transport)); err != nil {
				t.Fatal(err)
			}
			// An event for the rule and the notifications, a run of a rule and an export wait.
			reader.comment(page, "hello")

			requests := e.app.Pool()
			release := holdBackgroundPools(t, e.app.Pools())
			before := requests.Stat().AcquireCount()
			serveInBackground(t, e)
			// Every loop has had its turn: periodic tasks look every five seconds, jobs and lanes
			// every second.
			time.Sleep(7 * time.Second)
			if n := requests.Stat().AcquireCount() - before; n != 0 {
				t.Fatalf("with the pools of background work full, background loops took %d connections of the pool of requests", n)
			}
			// The loops that keep order go first and hand the events on while the consumers still
			// wait for their pool, the order that once lost the event for the rule (wave FX21).
			release(db.Order)
			waitFor(t, "the events handed on", func() bool {
				return lookCount(t, look, `SELECT count(*) FROM outbox_events WHERE published_at IS NULL`) == 0
			})
			release()
			waitFor(t, "the run of the rule", func() bool {
				return lookCount(t, look, `SELECT count(*) FROM page_labels WHERE page_id = $1 AND label = 'discussed'`, page) == 1
			})
			waitFor(t, "the export", func() bool {
				return lookCount(t, look, `SELECT count(*) FROM jobs WHERE kind = 'export' AND status = 'done'`) == 1
			})
			waitFor(t, "the notification of the comment", func() bool {
				return lookCount(t, look, `SELECT count(*) FROM notifications WHERE user_id = $1`, owner.id) > 0
			})
			if n := requests.Stat().AcquireCount() - before; n != 0 {
				t.Fatalf("doing the work, background loops took %d connections of the pool of requests", n)
			}
		})
	}
}

// A release takes one connection of work at a time, so it ends in a pool of work of one
// connection; one that asked for a second while it held a batch would wait for ever (spec 122,
// M5 and M7).
func TestAReleaseEndsInAPoolOfWorkOfOneConnection(t *testing.T) {
	e, look := backgroundEnv(t)
	w := newPubWorld(e, "ONE")
	w.manyDraftPages("Section", 2, 5)
	id := w.previewRun(w.admin, runBody{"scope": "space"})["id"].(string)
	w.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+w.draft+"/releases/"+id+"/start", map[string]any{"note": "one connection"})
	serveInBackground(t, e)
	waitFor(t, "the release", func() bool {
		return lookCount(t, look, `SELECT count(*) FROM jobs WHERE kind = 'release.run' AND status = 'done'`) == 1
	})
}

// The relay sets an event too large for the queue aside inside the transaction that holds the
// event, so it ends in a pool of order of one connection; one that asked for a second connection
// to keep the event while it held the batch would wait for ever.
func TestAnEventTooLargeForTheQueueIsSetAsideInAPoolOfOrderOfOneConnection(t *testing.T) {
	e, look := backgroundEnv(t)
	ctx := context.Background()
	if _, err := look.Exec(ctx, "UPDATE event_transport SET transport = 'nats'"); err != nil {
		t.Fatal(err)
	}
	err := pgx.BeginFunc(ctx, look, func(tx pgx.Tx) error {
		_, err := outbox.Enqueue(ctx, tx, "page.huge", map[string]string{"text": strings.Repeat("y", outbox.MaxEventBytes)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	serveInBackground(t, e)
	waitFor(t, "the event set aside", func() bool {
		return lookCount(t, look, `SELECT count(*) FROM event_failures WHERE consumer = 'relay'`) == 1
	})
}

// A copy in the background remembers each file it stores apart from the pool of work, so a copy
// of a page with a file ends in a pool of work of one connection (TPL-821, spec 122).
func TestACopyWithAFileEndsInAPoolOfWorkOfOneConnection(t *testing.T) {
	e, look := backgroundEnv(t)
	owner, _, _, space := e.team("ONE")
	top := owner.page(space, nil, "Pictured branch", "x")
	if status, body := owner.upload(top, "dot.png", pngHeader); status != http.StatusCreated {
		t.Fatalf("upload: %d %s", status, body)
	}
	for i := range 51 {
		owner.page(space, top, fmt.Sprintf("Part %d", i), "x")
	}
	owner.ok("POST", "/api/v1/pages/"+top+"/copy", map[string]any{"parent_id": nil, "include_children": true, "prefix": "New "})
	serveInBackground(t, e)
	waitFor(t, "the copy", func() bool {
		return lookCount(t, look, `SELECT count(*) FROM jobs WHERE kind = 'pages.copy' AND status = 'done'`) == 1
	})
	if n := lookCount(t, look, `SELECT count(*) FROM attachments a JOIN pages p ON p.id = a.page_id WHERE p.title = 'New Pictured branch'`); n != 1 {
		t.Fatalf("the copy has %d files, want 1", n)
	}
}

// A set in the background takes its turn inside its own transaction, so it ends in a pool of
// work of one connection; one that held its turn on a connection apart would wait for ever
// (TPL-827, spec 122).
func TestABackgroundSetEndsInAPoolOfWorkOfOneConnection(t *testing.T) {
	e, look := backgroundEnv(t)
	owner, _, _, space := e.team("ONE")
	tpl := owner.guided(space, "Planning round", "Overview")
	for i := range 26 {
		owner.entry(tpl, map[string]any{"name": fmt.Sprintf("Team %02d", i), "parent": "root"})
	}
	if status, out := owner.makeSet(tpl, map[string]any{"space_id": space}); status != http.StatusAccepted {
		t.Fatalf("background: %d %v", status, out)
	}
	serveInBackground(t, e)
	waitFor(t, "the set", func() bool {
		return lookCount(t, look, `SELECT count(*) FROM jobs WHERE kind = 'template_set' AND status = 'done'`) == 1
	})
}

// A node says it lives, and looks for a restore, on a pool apart from its work: while background
// work holds every connection of its pools, the node is still seen in both registries, so it is
// never counted as gone while it runs (spec 059, spec 122).
func TestANodeWhoseWorkFillsItsPoolsIsStillSeen(t *testing.T) {
	e, look := backgroundEnv(t)
	holdBackgroundPools(t, e.app.Pools())
	serveInBackground(t, e)
	waitFor(t, "the node in the registry of nodes", func() bool {
		return lookCount(t, look, `SELECT count(*) FROM nodes`) == 1
	})
	waitFor(t, "the node in the registry of restores", func() bool {
		return lookCount(t, look, `SELECT count(*) FROM ops.nodes WHERE mode = 'serving'`) == 1
	})
}

// An import gives way to people's requests before each page it writes (spec 122, M6).
func TestAnImportYieldsWhilePeopleWait(t *testing.T) {
	e, admin := confluenceSetup(t)
	pacer := pacing.New(func() bool { return true })
	e.app.Exchange().PaceWith(pacer)
	run := admin.confluenceRead(newSyntheticSpace().b)
	id := run["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "PACED"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	if got := pacer.Yielded(); got < 2*pacing.MostPerYield {
		t.Fatalf("an import of two pages yielded %s while people waited, want at least %s", got, 2*pacing.MostPerYield)
	}
}

// The node's own pacer looks at the node's own people: while every connection of the pool of
// requests is taken, it yields; once they are free, it does not.
func TestTheImportsOfANodeYieldToThePeopleOfThatNode(t *testing.T) {
	e := newEnv(t)
	pacer := e.app.ImportPacer()
	release := holdThePool(t, e)
	started := time.Now()
	if err := pacer.Yield(context.Background()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took < pacing.MostPerYield {
		t.Fatalf("with the pool of requests full the import went on after %s", took)
	}
	release()
	started = time.Now()
	if err := pacer.Yield(context.Background()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took >= pacing.MostPerYield {
		t.Fatalf("with nobody waiting the import waited %s", took)
	}
}

// Readiness reports on the pool of requests: a node whose background work holds every connection
// of its own pools is not busy for the people.
func TestFullPoolsOfBackgroundWorkLeaveANodeWithoutTheBusyNote(t *testing.T) {
	e, _ := backgroundEnv(t)
	holdBackgroundPools(t, e.app.Pools())
	c := e.client()
	resp, body := e.do(c, "GET", "/readyz", "")
	if resp.StatusCode != 200 || readyNotes(t, body) != nil {
		t.Fatalf("readyz with the pools of background work full: %d %s", resp.StatusCode, body)
	}
}
