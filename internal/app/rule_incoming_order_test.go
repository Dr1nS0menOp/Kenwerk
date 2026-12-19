// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Whatever removes several ids of accepted calls at once takes their locks in the order of their
// keys, the same order every time, so two of them that meet never wait for each other in a circle
// (SQLSTATE 40P01). A transaction of the test holds the middle one of three ids; whoever removes them
// must then hold the first, and nothing past the one it waits for.

// expiredSeenCalls puts three ids of accepted calls at a signed address, long past their 15
// minutes. They are written from the last key to the first, and the last is the oldest, so the order
// of the table and the order of its dates are both the reverse of the order of the keys.
func (e *env) expiredSeenCalls(h signedHook) {
	e.t.Helper()
	for i, id := range []string{"msg_c", "msg_b", "msg_a"} {
		e.sql(`INSERT INTO automation_hook_seen (hook_id, message_id, seen_at) VALUES ($1, $2, now() - make_interval(mins => $3))`,
			hookID(e.t, h), id, 30-5*i)
	}
}

// unlockedSeenCalls lists the ids of an address that nobody holds a lock on, in the order of their keys.
func (e *env) unlockedSeenCalls(h signedHook) []string {
	e.t.Helper()
	ctx := context.Background()
	tx, err := e.app.Pool().Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT message_id FROM automation_hook_seen WHERE hook_id = $1 ORDER BY message_id FOR UPDATE SKIP LOCKED`, hookID(e.t, h))
	if err != nil {
		e.t.Fatal(err)
	}
	free, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		e.t.Fatal(err)
	}
	return free
}

// addressOfARule is a rule with a signed address, its holder, and someone who may take it over.
type addressOfARule struct {
	e             *env
	holder, other *user
	rule          string
}

// removalsOfSeenCalls starts each way to remove the ids of an address, on its own goroutine.
func removalsOfSeenCalls() map[string]func(a addressOfARule) <-chan int {
	return map[string]func(a addressOfARule) <-chan int{
		"the clean-up of old ids": func(a addressOfARule) <-chan int {
			return inBackground(func() int {
				if err := a.e.app.Automation().PurgeIncoming(context.Background()); err != nil {
					return -1
				}
				return http.StatusOK
			})
		},
		"a new address": func(a addressOfARule) <-chan int {
			return inBackground(func() int {
				return a.e.statusOf(a.holder, "POST", "/api/v1/rules/"+a.rule+"/hook", `{"signed":true,"new_address":true}`)
			})
		},
		"deleting the rule": func(a addressOfARule) <-chan int {
			return inBackground(func() int { return a.e.statusOf(a.holder, "DELETE", "/api/v1/rules/"+a.rule, "") })
		},
		"taking the rule over": func(a addressOfARule) <-chan int {
			body := `{"name":"From outside","enabled":false,"take_over":true,"take_over_reason":"the owner is away","definition":` +
				mustJSON(a.e.t, labelFromBody()) + `}`
			return inBackground(func() int { return a.e.statusOf(a.other, "PUT", "/api/v1/rules/"+a.rule, body) })
		},
	}
}

func TestWhateverRemovesSeenCallsLocksThemInTheOrderOfTheirKeys(t *testing.T) {
	for name, remove := range removalsOfSeenCalls() {
		t.Run(name, func(t *testing.T) {
			e, owner, space, _ := incomingTeam(t)
			rule := owner.rule(space, "From outside", labelFromBody())
			h := makeSignedHook(t, owner, rule)
			other := secondManager(t, e, space, owner)
			e.expiredSeenCalls(h)
			tx, pid := e.holder()
			if _, err := tx.Exec(context.Background(), "SELECT 1 FROM automation_hook_seen WHERE message_id = 'msg_b' FOR UPDATE"); err != nil {
				t.Fatal(err)
			}
			done := remove(addressOfARule{e: e, holder: owner, other: other, rule: rule})
			e.blockedBy(pid)
			if free := e.unlockedSeenCalls(h); len(free) != 1 || free[0] != "msg_c" {
				t.Fatalf("while it waits for the middle id, %s leaves %v unlocked, want only msg_c: it did not go in the order of the keys", name, free)
			}
			if err := tx.Rollback(context.Background()); err != nil {
				t.Fatal(err)
			}
			awaitStatus(t, done, name, http.StatusOK, http.StatusCreated, http.StatusNoContent)
			if left := e.count("SELECT count(*) FROM automation_hook_seen"); left != 0 {
				t.Fatalf("%d ids are left after %s", left, name)
			}
		})
	}
}

// awaitStatus waits for a request that was started in the background and checks how it ended.
func awaitStatus(t *testing.T, done <-chan int, what string, want ...int) {
	t.Helper()
	select {
	case status := <-done:
		if !slices.Contains(want, status) {
			t.Fatalf("%s ended with %d", what, status)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("%s never ended", what)
	}
}

// inBackground runs a request on its own goroutine; the answer arrives on the channel.
func inBackground(request func() int) <-chan int {
	done := make(chan int, 1)
	go func() { done <- request() }()
	return done
}

// statusOf sends a request as a person and answers its status. It is made to be called off the
// goroutine of the test, so it never fails the test itself.
func (e *env) statusOf(u *user, method, path, body string) int {
	req, err := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		return -1
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := u.c.Do(req)
	if err != nil {
		return -1
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}
