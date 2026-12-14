// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// PF2b replaced the question "may this person hear of this page?", asked of one person after
// another with permissions.CheckPage, by one question about all the people of an event (spec 122,
// M2). Deliver, which asks one person at a time, stays for the callers that deliver to one person,
// so it is the rule these tests hold the set-based path to. permissions.CheckPage in its turn is
// held equal to the SQL rule by the matrix test of the permissions package.

// seedsOfTheWorld are the shapes the tests below draw. A failure names its seed, so it can be
// rebuilt.
var seedsOfTheWorld = []uint64{1, 2, 3}

// rowVariant gives the person at index i a kind of row, so that one call mixes the kinds of
// check: most rows ask only to view the page.
func rowVariant(i int, r Row) Row {
	switch {
	case i%7 == 3:
		r.NeedsEdit = true
	case i%11 == 5:
		r.NoCheck = true
	}
	return r
}

func TestEverySetAnswerEqualsTheAnswerForOnePerson(t *testing.T) {
	for _, seed := range seedsOfTheWorld {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			w := newWorld(t, seed, 12)
			var heard, refused int
			for _, page := range w.pages {
				h, r := w.compareOnePage(context.Background(), page, fmt.Sprintf("seed %d", seed))
				heard, refused = heard+h, refused+r
			}
			t.Logf("seed %d: %d pages, %d answers yes, %d answers no", seed, len(w.pages), heard, refused)
			// A test where everybody or nobody may hear proves nothing.
			if heard < 200 || refused < 200 {
				t.Fatalf("the world is too one-sided: %d yes, %d no", heard, refused)
			}
		})
	}
}

// compareOnePage asks about every person of the world, and about a person twice and a person
// who does not exist, in one call, and checks each answer against the answer for that row alone.
func (w *world) compareOnePage(ctx context.Context, page uuid.UUID, name string) (heard, refused int) {
	w.t.Helper()
	rows := make([]Row, 0, len(w.people)+2)
	for i, p := range w.people {
		rows = append(rows, rowVariant(i, Row{UserID: p.id, PageID: page}))
	}
	rows = append(rows, Row{UserID: w.people[0].id, PageID: page}, Row{UserID: ids.New(), PageID: page})
	got, err := w.svc.mayHearAll(ctx, w.pool, rows)
	if err != nil {
		w.t.Fatalf("%s: page %s: %v", name, page, err)
	}
	if len(got) != len(rows) {
		w.t.Fatalf("%s: %d answers for %d rows", name, len(got), len(rows))
	}
	for i, r := range rows {
		want, err := w.svc.mayHear(ctx, w.pool, r)
		if err != nil {
			w.t.Fatalf("%s: the rule for one person: %v", name, err)
		}
		if got[i] != want {
			w.t.Fatalf("%s: page %s in space %s, person %s (needs edit %v, no check %v): the set says %v, the rule for one person says %v",
				name, page, w.spaceOf(page), w.labelOf(r.UserID), r.NeedsEdit, r.NoCheck, got[i], want)
		}
		if want {
			heard++
		} else {
			refused++
		}
	}
	return heard, refused
}

func (w *world) labelOf(id uuid.UUID) string {
	for _, p := range w.people {
		if p.id == id {
			return p.label
		}
	}
	return "nobody known (" + id.String() + ")"
}

// A credential limited to some spaces narrows what its own person may see, and nobody else: the
// set path leaves that rule to the check of one person. The people tried are those who read most
// pages outside the limit, so that the limit is what turns their answer from yes to no.
func TestASetAnswerKeepsTheLimitOfACredential(t *testing.T) {
	w := newWorld(t, 5, 6)
	limit := w.spaces[:len(w.spaces)/2]
	for _, p := range w.peopleReadingOutside(limit, 2) {
		ctx := permissions.WithCredentialSpaces(context.Background(), p.id, limit)
		for _, page := range w.pages {
			w.compareOnePage(ctx, page, "limited "+p.label)
		}
		if refused := w.pagesRefusedByTheLimit(ctx, p); refused == 0 {
			t.Fatalf("%s: the limit changes no answer, so the test proves nothing", p.label)
		}
	}
}

// peopleReadingOutside gives the count people who may view the most pages outside the spaces.
func (w *world) peopleReadingOutside(spaces []uuid.UUID, count int) []worldPerson {
	w.t.Helper()
	reads := map[uuid.UUID]int{}
	for _, page := range w.pages {
		if slices.Contains(spaces, w.spaceOf(page)) {
			continue
		}
		rows, err := w.pool.Query(context.Background(), "SELECT user_id FROM perm_page_readers($1, ARRAY(SELECT id FROM users))", page)
		if err != nil {
			w.t.Fatal(err)
		}
		readers, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			w.t.Fatal(err)
		}
		for _, id := range readers {
			reads[id]++
		}
	}
	people := slices.Clone(w.people)
	slices.SortStableFunc(people, func(a, b worldPerson) int { return reads[b.id] - reads[a.id] })
	return people[:count]
}

// pagesRefusedByTheLimit counts the pages that the person may view, but not under the credential
// of ctx.
func (w *world) pagesRefusedByTheLimit(ctx context.Context, p worldPerson) int {
	w.t.Helper()
	refused := 0
	for _, page := range w.pages {
		row := Row{UserID: p.id, PageID: page}
		free, err := w.svc.mayHear(context.Background(), w.pool, row)
		if err != nil {
			w.t.Fatal(err)
		}
		limited, err := w.svc.mayHear(ctx, w.pool, row)
		if err != nil {
			w.t.Fatal(err)
		}
		if free && !limited {
			refused++
		}
	}
	return refused
}

// notSeenCase is a page the people of TestNobodyWhoMayNotSeeAPageIsToldOfIt are asked about, and
// the people of it who may see it.
type notSeenCase struct {
	name  string
	page  uuid.UUID
	heard []worldPerson
}

// notSeenCases builds one page for every reason of the matrix that keeps a person from a page,
// beside one nothing keeps them from. member is a member of the space, member2 is a member of
// group A as well.
func (w *world) notSeenCases(member, member2 worldPerson) []notSeenCase {
	viewers := map[holder][]string{{"all_members", uuid.Nil}: {permissions.SpaceView}}
	space := w.addSpace("active", viewers)
	restricted := func(who holder) uuid.UUID {
		p := w.addRandomPageIn(space, "published", "page")
		w.restrictTo(p, "view", who)
		return p
	}
	neverApproved := w.addRandomPageIn(space, "published", "page")
	w.control(neverApproved, "draft")
	return []notSeenCase{
		{"nothing in the way", w.addRandomPageIn(space, "published", "page"), []worldPerson{member, member2}},
		{"a restriction on the page", restricted(holder{"user", member.id}), []worldPerson{member}},
		{"a restriction through a group", restricted(holder{"group", w.groupA}), []worldPerson{member2}},
		{"a draft of somebody else", w.addRandomPageIn(space, "draft", "page"), nil},
		{"a page in the trash", w.addRandomPageIn(space, "trashed", "page"), nil},
		{"a template", w.addRandomPageIn(space, "published", "template"), nil},
		{"a space in the trash", w.addRandomPageIn(w.addSpace("trashed", viewers), "published", "page"), nil},
		{"a space without a grant", w.addRandomPageIn(w.addSpace("active", nil), "published", "page"), nil},
		{"a page that was never approved", neverApproved, nil},
	}
}

// Nobody who may not see a page hears of it, for every way of not seeing it. Each case is one
// reason of the matrix, on a page the same person sees without it.
func TestNobodyWhoMayNotSeeAPageIsToldOfIt(t *testing.T) {
	w := newBareWorld(t, 9)
	member := w.addPerson("member", "active", "direct", 0)
	member2 := w.addPerson("member", "active", "direct", 1)
	guest := w.addPerson("guest", "active", "direct", 0)
	for _, c := range w.notSeenCases(member, member2) {
		t.Run(c.name, func(t *testing.T) {
			rows := []Row{{UserID: member.id, PageID: c.page}, {UserID: member2.id, PageID: c.page}, {UserID: guest.id, PageID: c.page}}
			got, err := w.svc.mayHearAll(context.Background(), w.pool, rows)
			if err != nil {
				t.Fatal(err)
			}
			want := []bool{slices.Contains(c.heard, member), slices.Contains(c.heard, member2), false}
			if !slices.Equal(got, want) {
				t.Fatalf("heard %v, want %v (member, member of group A, guest)", got, want)
			}
		})
	}
}

// A page that is not there tells nobody and is no error: the event that names it can never
// succeed, so retrying it would only fill the list of failed events.
func TestAPageThatIsGoneTellsNobody(t *testing.T) {
	w := newBareWorld(t, 10)
	member := w.addPerson("member", "active", "direct", 0)
	got, err := w.svc.mayHearAll(context.Background(), w.pool, []Row{{UserID: member.id, PageID: ids.New()}})
	if err != nil || !slices.Equal(got, []bool{false}) {
		t.Fatalf("heard %v, err %v", got, err)
	}
}

// addRandomPageIn writes a page of a given state and kind, with no restriction and no control.
func (w *world) addRandomPageIn(space uuid.UUID, status, kind string) uuid.UUID {
	w.t.Helper()
	id := ids.New()
	w.exec(`INSERT INTO pages (id, origin_instance_id, space_id, title, status, created_by, updated_by, kind)
		VALUES ($1, $2, $3, 't', $4, $5, $5, $6)`, id, w.inst, space, status, w.other, kind)
	w.exec("INSERT INTO page_tree (ancestor_id, descendant_id, depth) VALUES ($1, $1, 0)", id)
	w.pages = append(w.pages, id)
	return id
}

func (w *world) restrictTo(page uuid.UUID, kind string, who holder) {
	w.t.Helper()
	w.exec("INSERT INTO page_restrictions (page_id, kind, subject_type, subject_id) VALUES ($1, $2, $3, $4)", page, kind, who.kind, who.id)
}

// control puts a page under document control in a state of kind: never approved when it is "draft".
func (w *world) control(page uuid.UUID, kind string) {
	w.t.Helper()
	w.exec(`INSERT INTO page_control (page_id, workflow_id, workflow_version, state_id, state_kind, approved_version, governed_by)
		VALUES ($1, $2, 1, $3, $3, CASE WHEN $3 = 'draft' THEN NULL ELSE 1 END, 'page')`, page, w.workflow, kind)
}

// What the people of an event are given does not depend on how the event is stored: the rows that
// DeliverAll writes and the mail it queues are those that Deliver gives, row after row.
func TestDeliverAllStoresWhatDeliverStoresRowAfterRow(t *testing.T) {
	for _, seed := range seedsOfTheWorld[:2] {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			w := newWorld(t, seed, 10)
			w.givePeoplePreferences()
			ctx := context.Background()
			var stored int
			for round := range 60 {
				rows := w.randomEvent()
				one := w.outcome(func(tx pgx.Tx) error {
					for _, r := range rows {
						if err := w.svc.Deliver(ctx, tx, r); err != nil {
							return err
						}
					}
					return nil
				})
				all := w.outcome(func(tx pgx.Tx) error { return w.svc.DeliverAll(ctx, tx, rows) })
				if one != all {
					t.Fatalf("seed %d round %d: Deliver row after row stored\n%s\nDeliverAll stored\n%s", seed, round, one, all)
				}
				stored += strings.Count(one, "\n")
			}
			if stored < 150 {
				t.Fatalf("only %d lines stored over the rounds: the rounds prove too little", stored)
			}
		})
	}
}

// givePeoplePreferences lets most people choose where their types go, and whether they hear of
// their own work.
func (w *world) givePeoplePreferences() {
	w.t.Helper()
	channelsOf := []string{ChannelOff, ChannelApp, ChannelMail, ChannelDigest}
	for _, p := range w.people {
		if w.chance(3) {
			continue
		}
		v := defaultSettings()
		for _, kind := range []string{TypeMention, TypeTaskAssigned, TypePageChanged, TypeComment, TypeReply} {
			v.Channels[kind] = channelsOf[w.rng.IntN(len(channelsOf))]
		}
		v.NotifyOwn = w.chance(2)
		if err := save(context.Background(), w.pool, p.id, v); err != nil {
			w.t.Fatal(err)
		}
	}
}

// randomEvent is the rows of one event on one page: three groups of people in the order the
// handlers tell them, each with its own type and reason, and some people in more than one group.
func (w *world) randomEvent() []Row {
	page := w.pageManyMayRead()
	space := w.spaceOf(page)
	actor := w.anyPerson().id
	event := ids.New()
	kinds := []struct{ kind, reason string }{{TypeTaskAssigned, ReasonAssigned}, {TypeMention, ReasonMentioned}, {TypePageChanged, ReasonWatching}}
	var rows []Row
	for _, k := range kinds {
		base := Row{Type: k.kind, Reason: k.reason, ActorID: actor, PageID: page, SpaceID: space, Event: event,
			NeedsEdit: w.chance(6), ForceMail: w.chance(8)}
		if w.chance(2) {
			base.Data = map[string]any{"version": 3}
		}
		if w.chance(5) {
			comment := ids.New()
			base.CommentID = &comment
		}
		for range w.rng.IntN(30) {
			r := base
			r.UserID = w.anyPerson().id
			if w.chance(25) {
				r.UserID = ids.New() // somebody who is not there
			}
			if w.chance(12) {
				r.UserID = actor
			}
			rows = append(rows, r)
		}
	}
	return rows
}

// outcome runs fn in a transaction it never commits, and describes what it left in the
// notifications and the mail queue, without the ids and times that are new every time.
func (w *world) outcome(fn func(pgx.Tx) error) string {
	w.t.Helper()
	ctx := context.Background()
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		w.t.Fatalf("storing: %v", err)
	}
	return w.notificationLines(ctx, tx) + w.mailLines(ctx, tx)
}

func (w *world) notificationLines(ctx context.Context, tx pgx.Tx) string {
	w.t.Helper()
	rows, err := tx.Query(ctx, `SELECT n.user_id, n.type, n.reason, COALESCE(n.actor_id::text, '-'), n.page_id, n.space_id,
			COALESCE(n.comment_id::text, '-'), n.group_key, n.source_event, n.data::text, n.digested_at IS NULL, n.needs_edit,
			(SELECT count(*) FROM mail_queue m WHERE m.user_id = n.user_id AND n.id = ANY (m.notification_ids))
		FROM notifications n ORDER BY n.user_id, n.source_event, n.type`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out strings.Builder
	for rows.Next() {
		var user, page, space, event uuid.UUID
		var typ, reason, actor, comment, group, data string
		var undigested, needsEdit bool
		var mails int
		if err := rows.Scan(&user, &typ, &reason, &actor, &page, &space, &comment, &group, &event, &data, &undigested, &needsEdit, &mails); err != nil {
			w.t.Fatal(err)
		}
		fmt.Fprintf(&out, "notification %s %s %s actor=%s page=%s space=%s comment=%s group=%s event=%s data=%s undigested=%v needs_edit=%v mails=%d\n",
			user, typ, reason, actor, page, space, comment, group, event, data, undigested, needsEdit, mails)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out.String()
}

func (w *world) mailLines(ctx context.Context, tx pgx.Tx) string {
	w.t.Helper()
	queued, err := tx.Query(ctx, `SELECT user_id, kind, status, cardinality(notification_ids) FROM mail_queue ORDER BY user_id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer queued.Close()
	var out strings.Builder
	for queued.Next() {
		var user uuid.UUID
		var kind, status string
		var count int
		if err := queued.Scan(&user, &kind, &status, &count); err != nil {
			w.t.Fatal(err)
		}
		fmt.Fprintf(&out, "mail %s %s %s holds %s\n", user, kind, status, strconv.Itoa(count))
	}
	if err := queued.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out.String()
}

// pageManyMayRead is a page that at least a twentieth of the people may read, so that most
// rounds of a test have someone to tell, and every so often a page of any kind.
func (w *world) pageManyMayRead() uuid.UUID {
	if w.chance(8) {
		return w.pages[w.rng.IntN(len(w.pages))]
	}
	if w.wellRead == nil {
		for _, page := range w.pages {
			var readers int
			err := w.pool.QueryRow(context.Background(),
				"SELECT count(*) FROM perm_page_readers($1, ARRAY(SELECT id FROM users))", page).Scan(&readers)
			if err != nil {
				w.t.Fatal(err)
			}
			if readers*20 >= len(w.people) {
				w.wellRead = append(w.wellRead, page)
			}
		}
		w.t.Logf("%d of %d pages are read by a twentieth of the people", len(w.wellRead), len(w.pages))
	}
	if len(w.wellRead) == 0 {
		w.t.Fatal("no page is read by a twentieth of the people: the world is too closed")
	}
	return w.wellRead[w.rng.IntN(len(w.wellRead))]
}
