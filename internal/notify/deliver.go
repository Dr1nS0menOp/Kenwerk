// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/mail"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The set-based delivery of an event (spec 122, M2). One event reaches many people, and the
// cost of reaching them is a few statements, whatever their number: their choices are read at
// once, the people who may see the page are asked of the rule at once, and the rows and the mail
// are written at once. Deliver is the same delivery for one person, for the callers that tell one
// person at a time, and stays the rule these functions are held to.

// delivery is what a person is told about an event: a person hears of an event once.
type delivery struct {
	user, event uuid.UUID
}

// wanted is a row of a person who wants it, with the channel they chose for its type.
type wanted struct {
	row     Row
	channel string
}

// DeliverAll stores the notifications of one event and queues their mail. rows are in the order
// of their reasons, the most personal first: a person hears of an event through the first row
// they want and may hear, as when the rows are delivered one by one. It can run twice for the same
// event without harm, and tells nobody who may not hear about the page.
func (s *Service) DeliverAll(ctx context.Context, q db.Querier, rows []Row) error {
	if len(rows) == 0 {
		return nil
	}
	kept, err := s.wantedAmong(ctx, q, rows)
	if err != nil || len(kept) == 0 {
		return err
	}
	rowsKept := make([]Row, len(kept))
	for i, w := range kept {
		rowsKept[i] = w.row
	}
	heard, err := s.mayHearAll(ctx, q, rowsKept)
	if err != nil {
		return err
	}
	picked := firstHeard(kept, heard)
	stored, err := insertNotifications(ctx, q, picked)
	if err != nil {
		return err
	}
	return s.queueMail(ctx, q, picked, stored)
}

// wantedAmong drops the rows a person turned off, and the rows about their own work that they
// did not ask to hear of, and gives each other row the channel it goes to.
func (s *Service) wantedAmong(ctx context.Context, q db.Querier, rows []Row) ([]wanted, error) {
	people := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		people = append(people, r.UserID)
	}
	slices.SortFunc(people, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	choices, err := loadAll(ctx, q, slices.Compact(people))
	if err != nil {
		return nil, err
	}
	kept := make([]wanted, 0, len(rows))
	for _, r := range rows {
		own := choices[r.UserID]
		channel := own.channel(r.Type)
		if channel == ChannelOff || (r.UserID == r.ActorID && !own.NotifyOwn) {
			continue
		}
		if r.ForceMail {
			channel = ChannelMail
		}
		kept = append(kept, wanted{row: r, channel: channel})
	}
	return kept, nil
}

// mayHearAll says for each row whether its person may hear of it. It is mayHear for many rows:
// the plain question, may this person view the page, is asked once for every page of the rows,
// of all its people at once, through perm_page_readers, which is the rule of permissions.Evaluate
// in SQL (the matrix test of the permissions package holds the two equal). A row that needs more
// than the right to view, a row about a template, and every row in the reach of a credential that
// is limited to spaces keep the question for one person, as mayHear asks it. A page that is not
// there has no readers.
func (s *Service) mayHearAll(ctx context.Context, q db.Querier, rows []Row) ([]bool, error) {
	heard := make([]bool, len(rows))
	limited := permissions.CredentialSpaces(ctx) != nil
	var plain []int // the rows that ask only to view the page
	for i, r := range rows {
		switch {
		case r.NoCheck:
			heard[i] = true
		case asksOnePerson(r) || limited:
			may, err := s.mayHear(ctx, q, r)
			// A page that is gone has no one to tell, as with the readers of a plain row.
			if err != nil && !apperr.IsNotFound(err) {
				return nil, err
			}
			heard[i] = err == nil && may
		default:
			plain = append(plain, i)
		}
	}
	if err := readersOfPages(ctx, q, rows, plain, heard); err != nil {
		return nil, err
	}
	return heard, nil
}

// asksOnePerson says that a row needs more than the right to view its page.
func asksOnePerson(r Row) bool {
	return r.AboutTemplate || r.AboutTrashed || r.NeedsEdit || r.NeedsReview
}

// readersOfPages marks, among the rows at the places given, those whose person may view the
// page of the row: one question for each page, of all the people of its rows.
func readersOfPages(ctx context.Context, q db.Querier, rows []Row, places []int, heard []bool) error {
	byPage := map[uuid.UUID][]int{}
	var pages []uuid.UUID
	for _, i := range places {
		if _, seen := byPage[rows[i].PageID]; !seen {
			pages = append(pages, rows[i].PageID)
		}
		byPage[rows[i].PageID] = append(byPage[rows[i].PageID], i)
	}
	for _, page := range pages {
		people := make([]uuid.UUID, len(byPage[page]))
		for n, i := range byPage[page] {
			people[n] = rows[i].UserID
		}
		readers, err := readersOf(ctx, q, page, people)
		if err != nil {
			return err
		}
		for _, i := range byPage[page] {
			heard[i] = readers[rows[i].UserID]
		}
	}
	return nil
}

// readersOf asks which of the people may view a page, by the rule of permissions.Evaluate.
func readersOf(ctx context.Context, q db.Querier, page uuid.UUID, people []uuid.UUID) (map[uuid.UUID]bool, error) {
	found, err := q.Query(ctx, "SELECT user_id FROM perm_page_readers($1, $2)", page, people)
	if err != nil {
		return nil, err
	}
	readers, err := pgx.CollectRows(found, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	set := make(map[uuid.UUID]bool, len(readers))
	for _, id := range readers {
		set[id] = true
	}
	return set, nil
}

// firstHeard picks, for each person and event, the first row that the person wants and may hear:
// the others are the same event again, which the rows of a person never hold twice. The rows
// come back in the order of person and event, so that every transaction that writes the rows of
// many people locks them in the same order.
func firstHeard(rows []wanted, heard []bool) []wanted {
	seen := map[delivery]bool{}
	picked := make([]wanted, 0, len(rows))
	for i, w := range rows {
		key := delivery{w.row.UserID, w.row.Event}
		if !heard[i] || seen[key] {
			continue
		}
		seen[key] = true
		picked = append(picked, w)
	}
	slices.SortStableFunc(picked, func(a, b wanted) int {
		return cmp.Or(bytes.Compare(a.row.UserID[:], b.row.UserID[:]), bytes.Compare(a.row.Event[:], b.row.Event[:]))
	})
	return picked
}

// notificationColumns are the rows of one insert, a column each, in the order of the statement.
type notificationColumns struct {
	ids, users, pages, spaces, events []uuid.UUID
	actors, comments                  []*uuid.UUID
	types, reasons, groupKeys, data   []string
	digests, needsEdit                []bool
}

func columnsOf(picked []wanted) (notificationColumns, error) {
	var c notificationColumns
	for _, w := range picked {
		r := w.row
		data := []byte("{}")
		if r.Data != nil {
			var err error
			if data, err = json.Marshal(r.Data); err != nil {
				return c, err
			}
		}
		var actor *uuid.UUID
		if r.ActorID != uuid.Nil {
			actor = &r.ActorID
		}
		c.ids = append(c.ids, ids.New())
		c.users = append(c.users, r.UserID)
		c.types = append(c.types, r.Type)
		c.reasons = append(c.reasons, r.Reason)
		c.actors = append(c.actors, actor)
		c.pages = append(c.pages, r.PageID)
		c.spaces = append(c.spaces, r.SpaceID)
		c.comments = append(c.comments, r.CommentID)
		c.groupKeys = append(c.groupKeys, groupKey(r))
		c.events = append(c.events, r.Event)
		c.data = append(c.data, string(data))
		// Anything but the digest channel is marked as already counted for the digest. A row for
		// editors stays one: it is shown and mailed only while its person may edit.
		c.digests = append(c.digests, w.channel == ChannelDigest)
		c.needsEdit = append(c.needsEdit, r.NeedsEdit)
	}
	return c, nil
}

// insertNotifications writes the rows, and says which of them are new: a row that is there
// already, from an earlier try of the same event, is left as it is.
func insertNotifications(ctx context.Context, q db.Querier, picked []wanted) (map[delivery]uuid.UUID, error) {
	c, err := columnsOf(picked)
	if err != nil || len(picked) == 0 {
		return nil, err
	}
	rows, err := q.Query(ctx, `INSERT INTO notifications (id, user_id, type, reason, actor_id, page_id, space_id, comment_id, group_key,
			source_event, data, digested_at, needs_edit)
		SELECT n.id, n.user_id, n.type, n.reason, n.actor_id, n.page_id, n.space_id, n.comment_id, n.group_key,
			n.source_event, n.data::jsonb, CASE WHEN n.digest THEN NULL ELSE now() END, n.needs_edit
		FROM unnest($1::uuid[], $2::uuid[], $3::text[], $4::text[], $5::uuid[], $6::uuid[], $7::uuid[], $8::uuid[], $9::text[],
			$10::uuid[], $11::text[], $12::boolean[], $13::boolean[])
			WITH ORDINALITY AS n (id, user_id, type, reason, actor_id, page_id, space_id, comment_id, group_key,
			source_event, data, digest, needs_edit, ord)
		ORDER BY n.ord
		ON CONFLICT (user_id, source_event) DO NOTHING
		RETURNING user_id, source_event, id`,
		c.ids, c.users, c.types, c.reasons, c.actors, c.pages, c.spaces, c.comments, c.groupKeys, c.events, c.data, c.digests, c.needsEdit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stored := map[delivery]uuid.UUID{}
	for rows.Next() {
		var key delivery
		var id uuid.UUID
		if err := rows.Scan(&key.user, &key.event, &id); err != nil {
			return nil, err
		}
		stored[key] = id
	}
	return stored, rows.Err()
}

// queueMail queues the mail of the rows that were stored and go by mail, unless the
// installation sends none.
func (s *Service) queueMail(ctx context.Context, q db.Querier, picked []wanted, stored map[delivery]uuid.UUID) error {
	var due []mail.InstantMail
	for _, w := range picked {
		if id, ok := stored[delivery{w.row.UserID, w.row.Event}]; ok && w.channel == ChannelMail {
			due = append(due, mail.InstantMail{User: w.row.UserID, Notification: id})
		}
	}
	if len(due) == 0 {
		return nil
	}
	values, err := s.settings.GetIn(ctx, q)
	if err != nil || !values.MailEnabled {
		return err
	}
	return mail.EnqueueInstants(ctx, q, due)
}
