// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/ids"
)

// addGroupOf makes a group of count members of the world.
func (w *world) addGroupOf(count int) uuid.UUID {
	w.t.Helper()
	group := ids.New()
	w.exec("INSERT INTO groups (id, origin_instance_id, name, source) VALUES ($1, $2, $3, 'local')", group, w.inst, group.String())
	for range count {
		p := w.addPerson("member", "active", "direct", 0)
		w.exec("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", group, p.id)
	}
	return group
}

// A group that is named twice, and a group that is named once, are the same group: its members
// are counted once against the limit, and told once.
func TestAGroupNamedTwiceIsExpandedOnceAndKeepsItsLimit(t *testing.T) {
	w := newBareWorld(t, 29)
	w.exec("INSERT INTO settings (key, value) VALUES ('group_mentions', 'true') ON CONFLICT (key) DO UPDATE SET value = 'true'")
	page, space, _ := openSpaceWith(w, 0, "")
	actor := w.addPerson("member", "active", "direct", 0)
	small := w.addGroupOf(maxGroupMembers - 20)
	large := w.addGroupOf(maxGroupMembers + 1)
	for _, c := range []struct {
		name   string
		groups []uuid.UUID
		told   int
	}{
		{"a small group named once", []uuid.UUID{small}, maxGroupMembers - 20},
		{"a small group named twice", []uuid.UUID{small, small}, maxGroupMembers - 20},
		{"a small group named twice with another between", []uuid.UUID{small, large, small}, maxGroupMembers - 20},
		{"a group over the limit named twice", []uuid.UUID{large, large}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := eventOn(t, "page.published", map[string]any{"page_id": page, "space_id": space, "actor_id": actor.id,
				"version": 2, "mentioned_groups": c.groups})
			if err := w.svc.Handle(context.Background(), m); err != nil {
				t.Fatal(err)
			}
			var told int
			if err := w.pool.QueryRow(context.Background(),
				"SELECT count(*) FROM notifications WHERE source_event = $1 AND type = $2", m.ID, TypeMention).Scan(&told); err != nil {
				t.Fatal(err)
			}
			if told != c.told {
				t.Fatalf("%d people told, want %d", told, c.told)
			}
		})
	}
}
