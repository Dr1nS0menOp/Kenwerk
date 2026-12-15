// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// holdThePool takes every connection of the app's pool until the test ends or the returned
// function is called.
func holdThePool(t *testing.T, e *env) (release func()) {
	t.Helper()
	pool := e.app.Pool()
	var held []*pgxpool.Conn
	for range pool.Config().MaxConns {
		c, err := pool.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	release = func() {
		for _, c := range held {
			c.Release()
		}
		held = nil
	}
	// The app closes its pool after the test, which waits for every connection.
	t.Cleanup(release)
	return release
}

// A node with every connection taken still serves: its requests wait their turn or are told to
// come back. Taking it out of the load balancer would send its load to the others, or to nobody.
func TestAFullPoolStaysReadyAndChecksTheDatabaseOnItsOwn(t *testing.T) {
	e := newEnv(t)
	release := holdThePool(t, e)
	start := time.Now()
	if err := e.app.Ready(context.Background()); err != nil {
		t.Fatalf("a node with a full pool is not ready: %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("readiness waited %v for the full pool", took)
	}
	release()
	if err := e.app.Ready(context.Background()); err != nil {
		t.Fatalf("a free pool is not ready: %v", err)
	}
}

func TestReadyzSaysBusyAsANoteWhileItAnswersReady(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	if _, body := e.do(c, "GET", "/readyz", ""); body == "" || readyNotes(t, body) != nil {
		t.Fatalf("an idle node has notes: %s", body)
	}
	holdThePool(t, e)
	resp, body := e.do(c, "GET", "/readyz", "")
	notes := readyNotes(t, body)
	if resp.StatusCode != 200 || len(notes) != 1 || notes[0] != "busy" {
		t.Fatalf("readyz with a full pool: %d %s", resp.StatusCode, body)
	}
	if resp, _ := e.do(c, "GET", "/livez", ""); resp.StatusCode != 200 {
		t.Fatalf("livez: %d", resp.StatusCode)
	}
}

func readyNotes(t *testing.T, body string) []string {
	t.Helper()
	var answer struct {
		Notes []string `json:"notes"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return answer.Notes
}
