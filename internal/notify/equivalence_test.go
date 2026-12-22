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
	case i%13 == 8:
		r.NeedsReview = true
	case i%17 == 9:
		r.AboutTemplate = true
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

// cast is the people the fixed cases ask about. Each has one thing that sets them apart.
type cast struct {
	member, member2, guest worldPerson // member2 is in group A as well
	disabled, expired      worldPerson // members whose account is disabled, or ended an hour ago
	noProduct              worldPerson // a member who does not hold use_product
	author                 worldPerson // a member who may edit in the space
}

func (w *world) newCast() cast {
	return cast{
		member:    w.addPerson("member", "active", "direct", 0),
		member2:   w.addPerson("member", "active", "direct", 1),
		guest:     w.addPerson("guest", "active", "direct", 0),
		disabled:  w.addPerson("member", "disabled", "direct", 0),
		expired:   w.addPerson("member", "ended", "direct", 0),
		noProduct: w.addPerson("member", "active", "none", 0),
		author:    w.addPerson("member", "active", "direct", 0),
	}
}

func (c cast) everyone() []worldPerson {
	return []worldPerson{c.member, c.member2, c.guest, c.disabled, c.expired, c.noProduct, c.author}
}

// addPageUnder writes a published page below another one, which makes the restrictions of the
// parent its own.
func (w *world) addPageUnder(space, parent uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := ids.New()
	w.exec(`INSERT INTO pages (id, origin_instance_id, space_id, parent_id, title, status, created_by, updated_by, kind)
		VALUES ($1, $2, $3, $4, 't', 'published', $5, $5, 'page')`, id, w.inst, space, parent, w.other)
	w.exec("INSERT INTO page_tree (ancestor_id, descendant_id, depth) VALUES ($1, $1, 0)", id)
	w.exec(`INSERT INTO page_tree (ancestor_id, descendant_id, depth)
		SELECT ancestor_id, $2, depth + 1 FROM page_tree WHERE descendant_id = $1`, parent, id)
	w.pages = append(w.pages, id)
	return id
}

// notSeenCases builds one page for every reason of the matrix that keeps a person from a page,
// beside one nothing keeps them from. The people of the space are the members, and the author may
// edit.
func (w *world) notSeenCases(c cast) []notSeenCase {
	viewers := map[holder][]string{
		{"all_members", uuid.Nil}: {permissions.SpaceView},
		{"user", c.author.id}:     {permissions.SpaceView, permissions.PageEdit},
	}
	space := w.addSpace("active", viewers)
	published := func() uuid.UUID { return w.addRandomPageIn(space, "published", "page") }
	restricted := func(who holder) uuid.UUID {
		p := published()
		w.restrictTo(p, "view", who)
		return p
	}
	controlled := func(state string) uuid.UUID {
		p := published()
		w.control(p, state)
		return p
	}
	parent := restricted(holder{"user", c.member.id})
	open := []worldPerson{c.member, c.member2, c.author}
	return []notSeenCase{
		{"nothing in the way", published(), open},
		{"a restriction on the page", restricted(holder{"user", c.member.id}), []worldPerson{c.member}},
		{"a restriction through a group", restricted(holder{"group", w.groupA}), []worldPerson{c.member2}},
		{"a restriction inherited from an ancestor", w.addPageUnder(space, parent), []worldPerson{c.member}},
		{"a draft of somebody else", w.addRandomPageIn(space, "draft", "page"), nil},
		{"a page in the trash", w.addRandomPageIn(space, "trashed", "page"), nil},
		{"a template", w.addRandomPageIn(space, "published", "template"), nil},
		{"a space in the trash", w.addRandomPageIn(w.addSpace("trashed", viewers), "published", "page"), nil},
		{"a space without a grant", w.addRandomPageIn(w.addSpace("active", nil), "published", "page"), nil},
		{"a page that was never approved, seen by its authors", controlled("draft"), []worldPerson{c.author}},
		{"a page that is approved", controlled("approved"), open},
		{"an obsolete page, seen by its authors", controlled("obsolete"), []worldPerson{c.author}},
	}
}

// Nobody who may not see a page hears of it, for every way of not seeing it: a restriction on the
// page or on one of its ancestors, a trashed page or space, a page never approved, an account that
// is disabled or has ended, a person without the right to use the product. Each case is one
// reason of the matrix, on a page the same people see without it.
func TestNobodyWhoMayNotSeeAPageIsToldOfIt(t *testing.T) {
	w := newBareWorld(t, 9)
	c := w.newCast()
	for _, one := range w.notSeenCases(c) {
		t.Run(one.name, func(t *testing.T) {
			var rows []Row
			for _, p := range c.everyone() {
				rows = append(rows, Row{UserID: p.id, PageID: one.page})
			}
			got, err := w.svc.mayHearAll(context.Background(), w.pool, rows)
			if err != nil {
				t.Fatal(err)
			}
			for i, p := range c.everyone() {
				if want := slices.Contains(one.heard, p); got[i] != want {
					t.Errorf("%s: heard %v, want %v", w.labelOf(p.id), got[i], want)
				}
				if alone, err := w.svc.mayHear(context.Background(), w.pool, rows[i]); err != nil || alone != got[i] {
					t.Errorf("%s: the set says %v, the rule for one person says %v (%v)", w.labelOf(p.id), got[i], alone, err)
				}
			}
		})
	}
}

// noticePeople are the people the cases of the notices are about.
type noticePeople struct{ member, member2, guest uuid.UUID }

type noticeCase struct {
	name string
	row  Row
	want bool
}

func noticeCases(people noticePeople, draft, template, trashed uuid.UUID) []noticeCase {
	member, member2, guest := people.member, people.member2, people.guest
	return []noticeCase{
		{"a member hears of a page in the trash", Row{UserID: member, PageID: trashed, AboutTrashed: true}, true},
		{"a page in the trash is not viewed", Row{UserID: member, PageID: trashed}, false},
		{"a reviewer is asked to review", Row{UserID: member, PageID: draft, NeedsReview: true}, true},
		{"the reviewer may not view it", Row{UserID: member, PageID: draft}, false},
		{"a guest asked to review hears nothing", Row{UserID: guest, PageID: draft, NeedsReview: true}, false},
		{"somebody who is not asked hears nothing", Row{UserID: member2, PageID: draft, NeedsReview: true}, false},
		{"the owner of a template hears of it", Row{UserID: member2, PageID: template, AboutTemplate: true}, true},
		{"the owner may not view the page of a template", Row{UserID: member2, PageID: template}, false},
		{"somebody else hears nothing of a template", Row{UserID: member, PageID: template, AboutTemplate: true}, false},
	}
}

// A person who is asked to review a page that readers do not see, and the owner of a template, hear
// of what concerns them in the same call as people who only ask to view, and the others do not.
func TestRowsThatNeedReviewOrTemplateRightsAreAskedAsTheyAre(t *testing.T) {
	w := newBareWorld(t, 11)
	c := w.newCast()
	space := w.addSpace("active", map[holder][]string{{"all_members", uuid.Nil}: {permissions.SpaceView}})
	draft := w.addRandomPageIn(space, "draft", "page")
	w.control(draft, "draft")
	w.askToReview(draft, "draft", c.member.id, c.guest.id)
	template := w.addRandomPageIn(space, "published", "template")
	w.makeTemplate(template, space, c.member2.id)
	trashed := w.addRandomPageIn(space, "trashed", "page")
	w.exec("UPDATE pages SET pre_trash_status = 'published' WHERE id = $1", trashed)
	cases := noticeCases(noticePeople{c.member.id, c.member2.id, c.guest.id}, draft, template, trashed)
	rows := make([]Row, len(cases))
	for i, one := range cases {
		rows[i] = one.row
	}
	got, err := w.svc.mayHearAll(context.Background(), w.pool, rows)
	if err != nil {
		t.Fatal(err)
	}
	for i, one := range cases {
		if got[i] != one.want {
			t.Errorf("%s: heard %v, want %v", one.name, got[i], one.want)
		}
		if alone, err := w.svc.mayHear(context.Background(), w.pool, one.row); err != nil || alone != got[i] {
			t.Errorf("%s: the set says %v, the rule for one person says %v (%v)", one.name, got[i], alone, err)
		}
	}
}

// A page that is not there tells nobody and is no error: the event that names it can never
// succeed, so retrying it would only fill the list of failed events.
func TestAPageThatIsGoneTellsNobody(t *testing.T) {
	w := newBareWorld(t, 10)
	member := w.addPerson("member", "active", "direct", 0)
	gone := ids.New()
	for _, c := range []struct {
		name string
		row  Row
	}{
		{"a row that asks to view", Row{}},
		{"a row that asks to edit", Row{NeedsEdit: true}},
		{"a row that asks to review", Row{NeedsReview: true}},
		{"a row about a template", Row{AboutTemplate: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.row.UserID, c.row.PageID, c.row.Type, c.row.Reason, c.row.Event = member.id, gone, TypePageChanged, ReasonWatching, ids.New()
			got, err := w.svc.mayHearAll(context.Background(), w.pool, []Row{c.row})
			if err != nil || !slices.Equal(got, []bool{false}) {
				t.Fatalf("heard %v, err %v", got, err)
			}
			if err := w.svc.DeliverAll(context.Background(), w.pool, []Row{c.row}); err != nil {
				t.Fatalf("the event of a page that is gone failed: %v", err)
			}
		})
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
			w.compareStoring(fmt.Sprintf("seed %d", seed), 60, w.randomEvent)
		})
	}
}

// One call can hold the rows of several events about several pages, as the handlers of a set or of
// a release make them, and the same people in more than one of them.
func TestDeliverAllStoresWhatDeliverStoresForMixedPagesAndEvents(t *testing.T) {
	for _, seed := range seedsOfTheWorld[1:] {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			w := newWorld(t, seed, 10)
			w.givePeoplePreferences()
			w.compareStoring(fmt.Sprintf("seed %d", seed), 40, w.randomMixedEvents)
		})
	}
}

// compareStoring stores the rows that next gives, once with Deliver row after row and once with
// DeliverAll, each in a transaction that is never committed, and wants the same lines both times.
func (w *world) compareStoring(name string, rounds int, next func() []Row) {
	w.t.Helper()
	ctx := context.Background()
	var stored int
	for round := range rounds {
		rows := next()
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
			w.t.Fatalf("%s round %d: Deliver row after row stored\n%s\nDeliverAll stored\n%s", name, round, one, all)
		}
		stored += strings.Count(one, "\n")
	}
	// Rounds where nobody is told prove nothing.
	if stored < 150 {
		w.t.Fatalf("only %d lines stored over the rounds: the rounds prove too little", stored)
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
	return w.randomEventOn(w.pageManyMayRead(), w.anyPerson().id)
}

// randomMixedEvents are the rows of two to four events about different pages, with the same
// people in more than one of them, in one list.
func (w *world) randomMixedEvents() []Row {
	actor := w.anyPerson().id
	var rows []Row
	for range 2 + w.rng.IntN(3) {
		page := w.pageManyMayRead()
		if w.chance(3) {
			page = w.pages[w.rng.IntN(len(w.pages))]
		}
		rows = append(rows, w.randomEventOn(page, actor)...)
	}
	return rows
}

func (w *world) randomEventOn(page, actor uuid.UUID) []Row {
	space := w.spaceOf(page)
	event := ids.New()
	kinds := []struct{ kind, reason string }{{TypeTaskAssigned, ReasonAssigned}, {TypeMention, ReasonMentioned}, {TypePageChanged, ReasonWatching}}
	var rows []Row
	for _, k := range kinds {
		base := Row{Type: k.kind, Reason: k.reason, ActorID: actor, PageID: page, SpaceID: space, Event: event,
			NeedsEdit: w.chance(6), NeedsReview: w.chance(10), AboutTemplate: w.chance(15), ForceMail: w.chance(8)}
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
