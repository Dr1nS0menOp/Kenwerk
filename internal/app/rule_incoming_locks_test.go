// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// A signed call and a change of its rule or address meet in the database from two connections.
// They take their locks in one order, the rule before its address, so neither waits for the other
// in a circle, and each ends in an answer of its own: never an error of the server (spec 121,
// D189). A transaction of the test holds a lock to stop one of them at a known point.

// reply is what a request sent on its own goroutine came back with.
type reply struct {
	status int
	err    error
}

// sendAsync sends a POST on its own goroutine; the answer arrives on the channel.
func (e *env) sendAsync(c *http.Client, path, body string, headers ...string) <-chan reply {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	out := make(chan reply, 1)
	go func() {
		resp, err := c.Do(req)
		if err != nil {
			out <- reply{err: err}
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		out <- reply{status: resp.StatusCode}
	}()
	return out
}

// signedAsync sends a call signed with the secret, at this moment, on its own goroutine.
func (e *env) signedAsync(h signedHook, id, body string) <-chan reply {
	e.t.Helper()
	now := strconv.FormatInt(time.Now().Unix(), 10)
	return e.sendAsync(e.client(), h.path, body,
		"webhook-id", id, "webhook-timestamp", now, "webhook-signature", hookSignature(h.secret, id, now, body))
}

// awaitAnswer waits for the answer of a request sent on its own goroutine.
func (e *env) awaitAnswer(sent <-chan reply, what string) int {
	e.t.Helper()
	select {
	case a := <-sent:
		if a.err != nil {
			e.t.Fatalf("%s: %v", what, a.err)
		}
		return a.status
	case <-time.After(30 * time.Second):
		e.t.Fatalf("%s did not answer", what)
		return 0
	}
}

// blockedBy waits until a connection to the database waits for a lock that one of the given
// connections holds, and answers its process id.
func (e *env) blockedBy(pids ...int) int {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		var blocked int
		err := e.app.Pool().QueryRow(context.Background(), `SELECT pid FROM pg_stat_activity
			WHERE pg_blocking_pids(pid) && $1::int[] AND NOT pid = ANY($1::int[]) LIMIT 1`, pids).Scan(&blocked)
		if err == nil {
			return blocked
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			e.t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("nothing waited for %v", pids)
	return 0
}

// holder begins a transaction of the test's own, which holds its locks until it ends, and answers
// its process id.
func (e *env) holder() (pgx.Tx, int) {
	e.t.Helper()
	ctx := context.Background()
	tx, err := e.app.Pool().Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = tx.Rollback(ctx) })
	var pid int
	if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		e.t.Fatal(err)
	}
	return tx, pid
}

// hookID is the id of a signed address, as its path ends.
func hookID(t *testing.T, h signedHook) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(strings.TrimPrefix(h.path, "/hooks/in/"))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// A call holds one connection to the database at a time, so calls that fill the pool together each
// get their turn: with every connection but one in use, a good call is still accepted. Also a call
// that finds the rule at its limit of runs, which pauses the rule and tells its holder.
func TestACallNeedsOneConnectionAtATime(t *testing.T) {
	for name, limit := range map[string]int{"below the limit of runs": 100, "at the limit of runs": 1} {
		t.Run(name, func(t *testing.T) {
			e, owner, space, _ := incomingTeam(t)
			owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": limit})
			rule := owner.rule(space, "From outside", labelFromBody())
			h := makeSignedHook(t, owner, rule)
			if status, _ := e.send(h, "msg_0", `{"label":"a"}`); status != http.StatusAccepted {
				t.Fatalf("the first call: %d", status)
			}
			pool := e.app.Pool()
			for range pool.Config().MaxConns - 1 {
				conn, err := pool.Acquire(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(conn.Release)
			}
			if status := e.awaitAnswer(e.signedAsync(h, "msg_1", `{"label":"b"}`), "a call with one connection free"); status != http.StatusAccepted {
				t.Fatalf("a call with one connection free: %d", status)
			}
			wantPaused := 0
			if limit == 1 {
				wantPaused = 1
			}
			if got := e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND paused_at IS NOT NULL", rule); got != wantPaused {
				t.Fatalf("paused %d, want %d", got, wantPaused)
			}
		})
	}
}

// A new address made while a call is on its way: the change holds the rule and waits, the call
// waits for the change, and then the call is refused at the address that ended. Also when the
// rule is at its limit of runs, where a call would pause it.
func TestANewAddressMadeDuringACallLeavesBothWhole(t *testing.T) {
	for name, limit := range map[string]int{"below the limit of runs": 100, "at the limit of runs": 1} {
		t.Run(name, func(t *testing.T) {
			e, owner, space, _ := incomingTeam(t)
			owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": limit})
			rule := owner.rule(space, "From outside", labelFromBody())
			h := makeSignedHook(t, owner, rule)
			if status, _ := e.send(h, "msg_0", `{"label":"a"}`); status != http.StatusAccepted {
				t.Fatalf("the first call: %d", status)
			}
			tx, pid := e.holder()
			// The change of address stops at the id kept for the first call, which it forgets.
			if _, err := tx.Exec(context.Background(), "SELECT 1 FROM automation_hook_seen WHERE message_id = 'msg_0' FOR UPDATE"); err != nil {
				t.Fatal(err)
			}
			change := e.sendAsync(owner.c, "/api/v1/rules/"+rule+"/hook", `{"signed":true,"new_address":true}`)
			changing := e.blockedBy(pid)
			call := e.signedAsync(h, "msg_1", `{"label":"b"}`)
			e.blockedBy(changing)
			if err := tx.Rollback(context.Background()); err != nil {
				t.Fatal(err)
			}
			if status := e.awaitAnswer(change, "the new address"); status != http.StatusOK && status != http.StatusCreated {
				t.Fatalf("the new address: %d", status)
			}
			if status := e.awaitAnswer(call, "the call"); status != http.StatusUnauthorized {
				t.Fatalf("a call at the address that ended: %d", status)
			}
		})
	}
}

// A call that holds its rule while its run is being recorded: a new address waits for it, and both
// end well.
func TestANewAddressWaitsForACallThatHoldsTheRule(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	rule := owner.rule(space, "From outside", labelFromBody())
	h := makeSignedHook(t, owner, rule)
	tx, pid := e.holder()
	// A run of the same event, not yet committed, stops the call where it records its run.
	event := uuid.NewSHA1(hookID(t, h), []byte("msg_1"))
	if _, err := tx.Exec(context.Background(), `INSERT INTO automation_runs (id, rule_id, event_id, state, context)
		VALUES (gen_random_uuid(), $1, $2, 'queued', '{}')`, rule, event); err != nil {
		t.Fatal(err)
	}
	call := e.signedAsync(h, "msg_1", `{"label":"b"}`)
	calling := e.blockedBy(pid)
	change := e.sendAsync(owner.c, "/api/v1/rules/"+rule+"/hook", `{"signed":true,"new_address":true}`)
	e.blockedBy(pid, calling)
	if err := tx.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if status := e.awaitAnswer(call, "the call"); status != http.StatusAccepted {
		t.Fatalf("the call that held the rule: %d", status)
	}
	if status := e.awaitAnswer(change, "the new address"); status != http.StatusOK && status != http.StatusCreated {
		t.Fatalf("the new address: %d", status)
	}
	if runs := e.runsOf(rule); runs != 1 {
		t.Fatalf("%d runs of one call", runs)
	}
}

// A rule deleted, or an address that ended, while a call waits for its rule: the call is refused
// like any other, not failed.
func TestACallWhoseRuleOrAddressWentWhileItWaitedIsRefused(t *testing.T) {
	for name, change := range map[string]string{
		"a rule deleted":        "DELETE FROM automation_rules WHERE id = $1",
		"an address that ended": "UPDATE automation_hooks SET id = gen_random_uuid() WHERE rule_id = $1",
	} {
		t.Run(name, func(t *testing.T) {
			e, owner, space, _ := incomingTeam(t)
			rule := owner.rule(space, "From outside", labelFromBody())
			h := makeSignedHook(t, owner, rule)
			tx, pid := e.holder()
			ctx := context.Background()
			if _, err := tx.Exec(ctx, "SELECT 1 FROM automation_rules WHERE id = $1 FOR UPDATE", rule); err != nil {
				t.Fatal(err)
			}
			call := e.signedAsync(h, "msg_1", `{"label":"b"}`)
			e.blockedBy(pid)
			if _, err := tx.Exec(ctx, change, rule); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if status := e.awaitAnswer(call, "the call"); status != http.StatusUnauthorized {
				t.Fatalf("a call after %s: %d", name, status)
			}
			if runs := e.runsOf(rule); runs != 0 {
				t.Fatalf("%d runs", runs)
			}
		})
	}
}

// A rule switched off, given another trigger or paused while a call waits for it starts nothing:
// the call is judged by the rule as it is when its run would start. A rule that no longer takes the
// call refuses it; a paused one accepts it, as it would any good call (D178).
func TestARuleChangedWhileACallWaitsIsNotStarted(t *testing.T) {
	for name, c := range map[string]struct {
		change string
		status int
	}{
		"switched off": {"UPDATE automation_rules SET enabled = false WHERE id = $1", http.StatusUnauthorized},
		"another trigger": {`UPDATE automation_rules SET definition = jsonb_set(definition, '{trigger}', '{"kind":"manual"}') WHERE id = $1`,
			http.StatusUnauthorized},
		"paused at a limit": {"UPDATE automation_rules SET paused_at = now() WHERE id = $1", http.StatusAccepted},
	} {
		t.Run(name, func(t *testing.T) {
			e, owner, space, _ := incomingTeam(t)
			rule := owner.rule(space, "From outside", labelFromBody())
			h := makeSignedHook(t, owner, rule)
			tx, pid := e.holder()
			ctx := context.Background()
			if _, err := tx.Exec(ctx, "SELECT 1 FROM automation_rules WHERE id = $1 FOR UPDATE", rule); err != nil {
				t.Fatal(err)
			}
			call := e.signedAsync(h, "msg_1", `{"label":"b"}`)
			e.blockedBy(pid)
			if _, err := tx.Exec(ctx, c.change, rule); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if status := e.awaitAnswer(call, "the call"); status != c.status {
				t.Fatalf("the call: %d, want %d", status, c.status)
			}
			e.settle()
			if runs := e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND state <> 'skipped'", rule); runs != 0 {
				t.Fatalf("%d runs of a rule %s", runs, name)
			}
		})
	}
}
