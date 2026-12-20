// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// The purge of a space forgets the ids of the calls its rules accepted itself, in the order of their
// keys over all its addresses, before the space goes, so it never takes them in an order of the
// database's own through the foreign keys, and never waits in a circle with the clean-up of old ids
// (spec 121, D195).

// seenKey is one id of an accepted call: its address and its id.
type seenKey struct{ hook, message string }

// unlockedSeenKeys lists the ids of accepted calls that nobody holds a lock on, in the order of their keys.
func (e *env) unlockedSeenKeys() []seenKey {
	e.t.Helper()
	ctx := context.Background()
	tx, err := e.app.Pool().Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT hook_id::text, message_id FROM automation_hook_seen ORDER BY hook_id, message_id FOR UPDATE SKIP LOCKED`)
	if err != nil {
		e.t.Fatal(err)
	}
	free, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (seenKey, error) {
		var k seenKey
		err := r.Scan(&k.hook, &k.message)
		return k, err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return free
}

// lowAddress and highAddress are the ids addressesAgainstRules gives two addresses.
const lowAddress, highAddress = "00000000-0000-4000-8000-000000000001", "ffffffff-ffff-4fff-bfff-fffffffffffe"

// addressesAgainstRules gives two rules signed addresses whose ids are in the reverse order of the
// rules, so an order by rule is not the order of the keys.
func addressesAgainstRules(t *testing.T, e *env, owner *user, first, second string) {
	t.Helper()
	makeSignedHook(t, owner, first)
	makeSignedHook(t, owner, second)
	ruleLow, ruleHigh := second, first
	if second > first {
		ruleLow, ruleHigh = first, second
	}
	e.sql(`UPDATE automation_hooks SET id = $2 WHERE rule_id = $1`, ruleLow, highAddress)
	e.sql(`UPDATE automation_hooks SET id = $2 WHERE rule_id = $1`, ruleHigh, lowAddress)
}

func TestThePurgeOfASpaceForgetsTheIdsOfItsRulesInTheOrderOfTheirKeys(t *testing.T) {
	e, owner, space, _ := incomingTeam(t)
	first := owner.rule(space, "First", labelFromBody())
	second := owner.rule(space, "Second", labelFromBody())
	addressesAgainstRules(t, e, owner, first, second)
	low, high := lowAddress, highAddress
	for _, k := range []seenKey{{high, "msg_a"}, {low, "msg_b"}, {low, "msg_a"}} {
		e.sql(`INSERT INTO automation_hook_seen (hook_id, message_id) VALUES ($1, $2)`, k.hook, k.message)
	}
	owner.ok("DELETE", "/api/v1/spaces/"+space, nil)
	e.sql(`UPDATE trash_items SET purge_after = now() - interval '1 second' WHERE object_id = $1`, space)
	tx, pid := e.holder()
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM automation_hook_seen WHERE hook_id = $1 AND message_id = 'msg_b' FOR UPDATE`, low); err != nil {
		t.Fatal(err)
	}
	purged := inBackground(func() int {
		if n, err := e.app.Trash().PurgeExpired(context.Background()); err != nil || n != 1 {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
	e.blockedBy(pid)
	if free := e.unlockedSeenKeys(); !slices.Equal(free, []seenKey{{high, "msg_a"}}) {
		t.Fatalf("while it waits for the middle id, the purge leaves %v unlocked, want only the last: it did not go in the order of the keys", free)
	}
	if err := tx.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, purged, "the purge of the space", http.StatusOK)
	if n := e.count(`SELECT count(*) FROM automation_hook_seen`); n != 0 {
		t.Fatalf("%d ids are left after the purge of their space", n)
	}
	if n := e.count(`SELECT count(*) FROM automation_rules WHERE id IN ($1, $2)`, first, second); n != 0 {
		t.Fatalf("%d rules are left after the purge of their space", n)
	}
}
