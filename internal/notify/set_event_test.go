// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/mail"
)

// twoPeopleByMail makes two people of the world who are told of assignments and mentions by
// mail, the first with the lower id.
func (w *world) twoPeopleByMail() (lower, higher worldPerson) {
	w.t.Helper()
	both := []worldPerson{w.addPerson("member", "active", "direct", 0), w.addPerson("member", "active", "direct", 0)}
	slices.SortFunc(both, func(a, b worldPerson) int { return slices.Compare(a.id[:], b.id[:]) })
	for _, p := range both {
		v := defaultSettings()
		v.Channels[TypeTaskAssigned] = ChannelMail
		v.Channels[TypeMention] = ChannelMail
		if err := save(context.Background(), w.pool, p.id, v); err != nil {
			w.t.Fatal(err)
		}
	}
	return both[0], both[1]
}

// publishedInSet is the event of a page of a template set that is published with people assigned
// and mentioned.
func publishedInSet(t *testing.T, page, space, set, actor uuid.UUID, assigned, mentioned worldPerson) map[string]any {
	t.Helper()
	return map[string]any{"page_id": page, "space_id": space, "actor_id": actor, "version": 2, "set_id": set,
		"assigned": []uuid.UUID{assigned.id}, "mentions": []uuid.UUID{mentioned.id}}
}

// A page of a template set tells the people it assigns and the people it mentions in one call, so
// that the mail of all of them is locked in the order of the people. Here the person who is
// assigned has the higher id and the person mentioned the lower, and the higher one is busy: the
// lower one must be locked already, as it is when both are written in one order.
func TestAPageOfASetQueuesTheMailOfAssignedAndMentionedInOneOrder(t *testing.T) {
	w := newBareWorld(t, 27)
	page, space, _ := openSpaceWith(w, 0, "")
	lower, higher := w.twoPeopleByMail()
	ctx := context.Background()
	if err := mail.EnqueueInstants(ctx, w.pool, instantsFor([]uuid.UUID{lower.id, higher.id})); err != nil {
		t.Fatal(err)
	}
	blocker := w.holdQueuedMail(higher.id)
	defer func() { _ = blocker.Rollback(ctx) }()
	actor := w.addPerson("member", "active", "direct", 0)
	m := eventOn(t, "page.published", publishedInSet(t, page, space, ids.New(), actor.id, higher, lower))
	done := make(chan error, 1)
	go func() { done <- w.svc.Handle(ctx, m) }()
	waitUntilOneWaitsForALock(t, w)
	if !w.rowIsLocked(lower.id) {
		t.Fatal("the mail of the person mentioned is not locked while the mail of the person assigned waits: the two are written one after the other")
	}
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Two pages of one set that assign and mention the same two people the other way round, handled
// at once, never wait for each other.
func TestTwoPagesOfASetWithCrossedAssigneesDoNotDeadlock(t *testing.T) {
	w := newBareWorld(t, 28)
	_, space, _ := openSpaceWith(w, 0, "")
	first, second := w.addRandomPageIn(space, "published", "page"), w.addRandomPageIn(space, "published", "page")
	lower, higher := w.twoPeopleByMail()
	actor := w.addPerson("member", "active", "direct", 0)
	set := ids.New()
	for round := range 30 {
		var wg sync.WaitGroup
		errs := make([]error, 2)
		events := []map[string]any{
			publishedInSet(t, first, space, set, actor.id, lower, higher),
			publishedInSet(t, second, space, set, actor.id, higher, lower),
		}
		for i, payload := range events {
			m := eventOn(t, "page.published", payload)
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = w.svc.Handle(context.Background(), m)
			}()
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
	}
}
