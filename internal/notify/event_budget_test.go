// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/mail"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The load budget of spec 122, M2: a page.published costs at most 10 statements and one write
// transaction, whatever the number of people it reaches.
const (
	maxStatementsOfAnEvent = 10
	writeTransactionsOfOne = 1
)

// eventOn is the outbox message of an event of a type on a page.
func eventOn(t *testing.T, typ string, payload map[string]any) outbox.Message {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return outbox.Message{ID: ids.New(), Type: typ, Payload: body}
}

// openSpaceWith builds a space everybody may view and a published page in it, and gives back
// the people who watch the page.
func openSpaceWith(w *world, watchers int, channel string) (page, space uuid.UUID, people []worldPerson) {
	w.t.Helper()
	space = w.addSpace("active", map[holder][]string{{"all_members", uuid.Nil}: {permissions.SpaceView}})
	page = w.addRandomPageIn(space, "published", "page")
	for i := range watchers {
		p := w.addPerson("member", "active", "direct", i%4)
		w.exec("INSERT INTO watches (user_id, target_type, target_id) VALUES ($1, 'page', $2)", p.id, page)
		if channel != "" {
			v := defaultSettings()
			v.Channels[TypePageChanged] = channel
			if err := save(context.Background(), w.pool, p.id, v); err != nil {
				w.t.Fatal(err)
			}
		}
		people = append(people, p)
	}
	return page, space, people
}

// measure runs an event through Handle and says how many statements it took, and in how many
// transactions the rows it wrote were written. The transactions are counted on the rows (the
// transaction that wrote a row is its xmin), because the counter of transactions of the whole
// database also counts what other tests write at the same time.
func (w *world) measure(m outbox.Message) (statements, writes int64) {
	w.t.Helper()
	ctx := context.Background()
	startedAt := db.Queries(w.pool)
	if err := w.svc.Handle(ctx, m); err != nil {
		w.t.Fatalf("handling %s: %v", m.Type, err)
	}
	statements = db.Queries(w.pool) - startedAt
	err := w.pool.QueryRow(ctx, `SELECT count(DISTINCT written_by) FROM (
			SELECT xmin::text AS written_by FROM notifications WHERE source_event = $1
			UNION ALL SELECT xmin::text FROM mail_queue WHERE kind = 'instant') rows`, m.ID).Scan(&writes)
	if err != nil {
		w.t.Fatal(err)
	}
	return statements, writes
}

func TestAPublishedPageCostsTheSameForEveryNumberOfPeople(t *testing.T) {
	for _, channel := range []string{"", ChannelMail} {
		name := map[string]string{"": "digest", ChannelMail: "mail"}[channel]
		t.Run(name, func(t *testing.T) {
			var seen []int64
			for _, watchers := range []int{1, 8, 400} {
				t.Run(fmt.Sprintf("%d watchers", watchers), func(t *testing.T) {
					w := newBareWorld(t, 20)
					page, space, people := openSpaceWith(w, watchers, channel)
					actor := w.addPerson("member", "active", "direct", 0)
					m := eventOn(t, "page.published", map[string]any{"page_id": page, "space_id": space, "actor_id": actor.id, "version": 2})
					statements, writes := w.measure(m)
					t.Logf("%d watchers: %d statements, %d write transactions", watchers, statements, writes)
					if statements > maxStatementsOfAnEvent {
						t.Errorf("%d statements, budget %d", statements, maxStatementsOfAnEvent)
					}
					if writes != writeTransactionsOfOne {
						t.Errorf("%d transactions wrote, want %d", writes, writeTransactionsOfOne)
					}
					var told int
					if err := w.pool.QueryRow(context.Background(), "SELECT count(*) FROM notifications WHERE source_event = $1", m.ID).Scan(&told); err != nil {
						t.Fatal(err)
					}
					if told != len(people) {
						t.Errorf("%d told, want %d", told, len(people))
					}
					seen = append(seen, statements)
				})
			}
			for _, n := range seen {
				if n != seen[0] {
					t.Fatalf("the statements grow with the people: %v", seen)
				}
			}
		})
	}
}

// A thousand watchers are one event of one lane: they cost rows, not round trips.
func TestAThousandWatchersAreToldInOneEvent(t *testing.T) {
	w := newBareWorld(t, 21)
	page, space, _ := openSpaceWith(w, 1000, ChannelMail)
	actor := w.addPerson("member", "active", "direct", 0)
	m := eventOn(t, "page.published", map[string]any{"page_id": page, "space_id": space, "actor_id": actor.id, "version": 2})
	started := time.Now()
	statements, writes := w.measure(m)
	t.Logf("a thousand watchers took %v (spec 122 asks 0.5 s on the dump)", time.Since(started))
	if statements > maxStatementsOfAnEvent || writes != writeTransactionsOfOne {
		t.Fatalf("%d statements and %d write transactions", statements, writes)
	}
	var told, mails int
	err := w.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM notifications WHERE source_event = $1),
		(SELECT count(*) FROM mail_queue WHERE kind = 'instant')`, m.ID).Scan(&told, &mails)
	if err != nil || told != 1000 || mails != 1000 {
		t.Fatalf("told %d, mailed %d, err %v", told, mails, err)
	}
}

// Whoever is in the first group but turned that reason off still hears as one of the next, and
// whoever hears as the first is not told twice.
func TestThePersonalReasonComesFirstOnlyWhenThePersonHearsIt(t *testing.T) {
	w := newBareWorld(t, 22)
	page, space, watchers := openSpaceWith(w, 3, "")
	actor := w.addPerson("member", "active", "direct", 0)
	assignedAndOff, assigned, onlyWatching := watchers[0], watchers[1], watchers[2]
	off := defaultSettings()
	off.Channels[TypeTaskAssigned] = ChannelOff
	if err := save(context.Background(), w.pool, assignedAndOff.id, off); err != nil {
		t.Fatal(err)
	}
	m := eventOn(t, "page.published", map[string]any{"page_id": page, "space_id": space, "actor_id": actor.id, "version": 2,
		"assigned": []uuid.UUID{assignedAndOff.id, assigned.id}})
	if err := w.svc.Handle(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	want := map[uuid.UUID]string{assignedAndOff.id: TypePageChanged, assigned.id: TypeTaskAssigned, onlyWatching.id: TypePageChanged}
	rows, err := w.pool.Query(context.Background(), "SELECT user_id, type FROM notifications WHERE source_event = $1", m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[uuid.UUID]string{}
	for rows.Next() {
		var user uuid.UUID
		var typ string
		if err := rows.Scan(&user, &typ); err != nil {
			t.Fatal(err)
		}
		got[user] = typ
	}
	if len(got) != len(want) {
		t.Fatalf("told %v, want %v", got, want)
	}
	for user, typ := range want {
		if got[user] != typ {
			t.Errorf("%s heard as %q, want %q", w.labelOf(user), got[user], typ)
		}
	}
}

// An event handled twice, as a retry does, adds nothing the second time, and queues no second mail.
func TestAnEventHandledTwiceTellsAndMailsOnce(t *testing.T) {
	w := newBareWorld(t, 23)
	page, space, watchers := openSpaceWith(w, 5, ChannelMail)
	actor := w.addPerson("member", "active", "direct", 0)
	m := eventOn(t, "page.published", map[string]any{"page_id": page, "space_id": space, "actor_id": actor.id, "version": 2})
	for range 2 {
		if err := w.svc.Handle(context.Background(), m); err != nil {
			t.Fatal(err)
		}
	}
	var told, queued, held int
	err := w.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM notifications WHERE source_event = $1),
		(SELECT count(*) FROM mail_queue), (SELECT COALESCE(sum(cardinality(notification_ids)), 0) FROM mail_queue)`, m.ID).Scan(&told, &queued, &held)
	if err != nil || told != len(watchers) || queued != len(watchers) || held != len(watchers) {
		t.Fatalf("told %d, queued %d holding %d, err %v", told, queued, held, err)
	}
}

// Nothing of an event is kept when a part of it fails, and the retry starts from nothing.
func TestAnEventThatFailsLeavesNothingBehind(t *testing.T) {
	w := newBareWorld(t, 24)
	page, space, _ := openSpaceWith(w, 4, ChannelMail)
	w.exec(`CREATE FUNCTION refuse_mail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no mail today'; END $$`)
	w.exec("CREATE TRIGGER refuse_mail BEFORE INSERT ON mail_queue FOR EACH ROW EXECUTE FUNCTION refuse_mail()")
	actor := w.addPerson("member", "active", "direct", 0)
	m := eventOn(t, "page.published", map[string]any{"page_id": page, "space_id": space, "actor_id": actor.id, "version": 2})
	if err := w.svc.Handle(context.Background(), m); err == nil {
		t.Fatal("the event passed although its mail could not be queued")
	}
	var told, watching int
	err := w.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM notifications),
		(SELECT count(*) FROM watches WHERE user_id = $1)`, actor.id).Scan(&told, &watching)
	if err != nil || told != 0 || watching != 0 {
		t.Fatalf("%d notifications and %d watches stayed after a failed event, err %v", told, watching, err)
	}
}

// Two events that mention the same people in opposite orders must not wait for each other for ever:
// every write that locks many people locks them in one order.
func TestEventsThatNameTheSamePeopleInOppositeOrdersDoNotDeadlock(t *testing.T) {
	w := newBareWorld(t, 25)
	page, space, people := openSpaceWith(w, 30, "")
	forward := make([]uuid.UUID, 0, len(people))
	for _, p := range people {
		forward = append(forward, p.id)
	}
	backward := make([]uuid.UUID, len(forward))
	for i, id := range forward {
		backward[len(forward)-1-i] = id
	}
	for round := range 25 {
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, order := range [][]uuid.UUID{forward, backward} {
			m := eventOn(t, "comment.edited", map[string]any{"page_id": page, "space_id": space, "actor_id": ids.New(),
				"comment_id": ids.New(), "mentions": order})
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

// Mail for many people is queued in the order of their ids, so two events that queue mail for the
// same people can never each hold what the other waits for. The test holds the queued mail of one
// person in the middle of the order, and sees that the people before them are locked already
// while the statement waits: in any other order some of them would not be.
func TestMailOfAnEventIsQueuedInTheOrderOfThePeople(t *testing.T) {
	w := newBareWorld(t, 26)
	_, _, people := openSpaceWith(w, 12, "")
	ctx := context.Background()
	order := make([]uuid.UUID, len(people))
	for i, p := range people {
		order[i] = p.id
	}
	slices.SortFunc(order, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	if err := mail.EnqueueInstants(ctx, w.pool, instantsFor(order)); err != nil {
		t.Fatal(err)
	}
	middle := len(order) / 2
	blocker := w.holdQueuedMail(order[middle])
	defer func() { _ = blocker.Rollback(ctx) }()
	slices.Reverse(order)
	done := make(chan error, 1)
	go func() { done <- mail.EnqueueInstants(ctx, w.pool, instantsFor(order)) }()
	waitUntilOneWaitsForALock(t, w)
	for _, user := range order[len(order)-middle:] {
		if !w.rowIsLocked(user) {
			t.Fatalf("the queued mail of person %s before the one waited for is not locked: the people are not taken in order", user)
		}
	}
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// instantsFor is one new notification for each of the people.
func instantsFor(people []uuid.UUID) []mail.InstantMail {
	list := make([]mail.InstantMail, 0, len(people))
	for _, user := range people {
		list = append(list, mail.InstantMail{User: user, Notification: ids.New()})
	}
	return list
}

// holdQueuedMail locks the queued mail of a person until the transaction it gives back ends.
func (w *world) holdQueuedMail(user uuid.UUID) pgx.Tx {
	w.t.Helper()
	tx, err := w.pool.Begin(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(context.Background(), "SELECT 1 FROM mail_queue WHERE user_id = $1 AND status = 'queued' FOR UPDATE", user); err != nil {
		w.t.Fatal(err)
	}
	return tx
}
func waitUntilOneWaitsForALock(t *testing.T, w *world) {
	t.Helper()
	for range 200 {
		var waiting int
		err := w.pool.QueryRow(context.Background(),
			"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("the statement never waited for the lock that the test holds")
}

// rowIsLocked says whether somebody else holds the queued mail of the person.
func (w *world) rowIsLocked(user uuid.UUID) bool {
	w.t.Helper()
	ctx := context.Background()
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "SELECT 1 FROM mail_queue WHERE user_id = $1 AND status = 'queued' FOR UPDATE NOWAIT", user)
	var refused *pgconn.PgError
	if errors.As(err, &refused) && refused.Code == "55P03" {
		return true
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return false
}
