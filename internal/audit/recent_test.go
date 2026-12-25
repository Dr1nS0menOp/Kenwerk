// SPDX-License-Identifier: Apache-2.0

package audit_test

import (
	"context"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// An event counts from the moment it is recorded, whether the chain holds it already or not, and only
// for its own action, actor and detail.
func TestARecentEventIsFoundBeforeAndAfterItIsSealed(t *testing.T) {
	ctx := context.Background()
	pool := testutil.Database(t).Pool
	now := time.Now()
	asked := audit.Recent{Action: "token.refused", Actor: "ann", Key: "token_id", Value: "one", Since: now.Add(-time.Minute)}
	happened := func(r audit.Recent) bool {
		t.Helper()
		found, err := audit.Happened(ctx, pool, r)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	if happened(asked) {
		t.Fatal("an event was found in an empty log")
	}
	if err := audit.RecordStandalone(ctx, pool, audit.Event{ActorType: audit.ActorUser, ActorID: "ann", Action: "token.refused",
		Result: "success", OccurredAt: now, Details: map[string]any{"token_id": "one"}}); err != nil {
		t.Fatal(err)
	}
	others := map[string]audit.Recent{"action": asked, "actor": asked, "value": asked, "key": asked, "time": asked}
	change := func(name string, fn func(*audit.Recent)) {
		r := others[name]
		fn(&r)
		others[name] = r
	}
	change("action", func(r *audit.Recent) { r.Action = "token.used" })
	change("actor", func(r *audit.Recent) { r.Actor = "bob" })
	change("value", func(r *audit.Recent) { r.Value = "two" })
	change("key", func(r *audit.Recent) { r.Key = "scope" })
	change("time", func(r *audit.Recent) { r.Since = now.Add(time.Second) })
	for _, state := range []string{"waiting", "sealed"} {
		if !happened(asked) {
			t.Errorf("%s: the event was not found", state)
		}
		for name, r := range others {
			if happened(r) {
				t.Errorf("%s: an event of another %s was found", state, name)
			}
		}
		if _, err := audit.SealWaiting(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
}
