// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/watches"
)

// Notifications of guided templates (spec 074, TPL-720 to TPL-723). Rows hold ids and counts,
// never an answer of a form: the words come when a row is shown or mailed, to those who may
// still see what it is about.

// onTemplateDecision tells the people a proposal or a decision about a template is for: those
// who may approve a proposal, the author of a decision, and the author and the managers of a
// withdrawal (TPL-722). A row hangs on the template's hidden page, so it shows only while the
// person still owns the template or looks after it. The first decision closes a proposal for
// every approver: their rows about it are marked read.
func (s *Service) onTemplateDecision(ctx context.Context, event uuid.UUID, p payload) error {
	kind, reason := TypeTemplateDecided, ReasonAuthor
	if p.Decision == "proposed" {
		kind, reason = TypeTemplateProposed, ReasonAsked
	}
	return s.inEvent(ctx, func(q db.Querier) error {
		if p.Decision != "proposed" {
			if _, err := q.Exec(ctx, `UPDATE notifications SET read_at = now()
				WHERE type = $1 AND page_id = $2 AND read_at IS NULL`, TypeTemplateProposed, p.PageID); err != nil {
				return err
			}
		}
		base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event, AboutTemplate: true,
			Data: map[string]any{"template_id": p.TemplateID, "version": p.Version, "decision": p.Decision}}
		return s.DeliverAll(ctx, q, rowsFor(p.UserIDs, base, kind, reason))
	})
}

// onSetCreated tells of a set once (TPL-720): its creator, when a set made in the background
// is ready (TPL-1433), and, when its pages are published, each watcher of where it went with
// the number of its pages they may see. A watcher who may see none is not told.
func (s *Service) onSetCreated(ctx context.Context, event uuid.UUID, p payload) error {
	if p.SetID == nil || len(p.PageIDs) == 0 {
		return nil
	}
	root := p.PageIDs[0]
	var rows []Row
	if p.Background && p.ActorID != uuid.Nil {
		// No actor: the creator is told of their own set whatever they chose for their own work.
		rows = append(rows, Row{UserID: p.ActorID, Type: TypeTemplateSet, Reason: ReasonAuthor, PageID: root,
			SpaceID: p.SpaceID, Event: event, Data: map[string]any{"set_id": *p.SetID, "pages": len(p.PageIDs), "ready": true}})
	}
	if p.Published {
		watchers, err := s.setWatcherRows(ctx, event, p)
		if err != nil {
			return err
		}
		rows = append(rows, watchers...)
	}
	return s.deliverEvent(ctx, rows)
}

// setWatcherRows are the rows of the watchers of where a set went, each with the number of the
// pages of the set they may see and the first of them. A watcher who may see none has no row.
func (s *Service) setWatcherRows(ctx context.Context, event uuid.UUID, p payload) ([]Row, error) {
	watchers, err := watches.Who(ctx, s.pool, p.PageIDs[0], p.SpaceID)
	if err != nil {
		return nil, err
	}
	var rows []Row
	for _, person := range watchers {
		first, seen, err := s.pagesSeen(ctx, person, p.PageIDs)
		if err != nil {
			return nil, err
		}
		if seen == 0 {
			continue
		}
		rows = append(rows, Row{UserID: person, Type: TypeTemplateSet, Reason: ReasonWatching, ActorID: p.ActorID,
			PageID: first, SpaceID: p.SpaceID, Event: event, Data: map[string]any{"set_id": *p.SetID, "pages": seen}})
	}
	return rows, nil
}

// pagesSeen counts the pages of a list a person may view, and names the first of them.
func (s *Service) pagesSeen(ctx context.Context, person uuid.UUID, list []uuid.UUID) (uuid.UUID, int, error) {
	first, seen := uuid.Nil, 0
	for _, page := range list {
		d, err := s.perms.CheckPage(ctx, s.pool, person, page, permissions.ActionPageView, uuid.Nil)
		if err != nil && !apperr.IsNotFound(err) {
			return first, seen, err
		}
		if err != nil || !d.Allowed {
			continue
		}
		if seen == 0 {
			first = page
		}
		seen++
	}
	return first, seen, nil
}

// tellSetMentions tells each person a published page of a set mentions, once for the whole
// set: the first page makes the row, and each later page that mentions them, and that they may
// see, is added to its list (TPL-721). The rows given go in the same call, so that the mail of
// all the people of the page is written in one order, whoever it is for.
func (s *Service) tellSetMentions(ctx context.Context, q db.Querier, base Row, p payload, rows []Row) error {
	members, err := s.groupMembers(ctx, q, p.MentionedGroups)
	if err != nil {
		return err
	}
	event := uuid.NewSHA1(*p.SetID, []byte("mentions"))
	base.Event = event
	base.Data = map[string]any{"set_id": *p.SetID, "pages": []string{p.PageID.String()}}
	mentioned := rowsFor(distinct(slices.Concat(p.Mentions, members)), base, TypeMention, ReasonMentioned)
	heard, err := s.mayHearAll(ctx, q, mentioned)
	if err != nil {
		return err
	}
	if err := s.DeliverAll(ctx, q, slices.Concat(rows, mentioned)); err != nil {
		return err
	}
	return addPageToSetMentions(ctx, q, event, p.PageID, peopleWhoHear(mentioned, heard))
}

// distinct lists each person once, in the order they first appear.
func distinct(people []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(people))
	out := make([]uuid.UUID, 0, len(people))
	for _, person := range people {
		if !seen[person] {
			seen[person] = true
			out = append(out, person)
		}
	}
	return out
}

// peopleWhoHear are the people of the rows who may hear of them, in the order of the rows.
func peopleWhoHear(rows []Row, heard []bool) []uuid.UUID {
	var people []uuid.UUID
	for i, r := range rows {
		if heard[i] {
			people = append(people, r.UserID)
		}
	}
	return people
}

// addPageToSetMentions adds a page to the list of pages of the notification each of the people
// holds for the set, unless it is there. The rows are locked in the order of their people, so that
// two pages of one set, handled at once, never wait for each other.
func addPageToSetMentions(ctx context.Context, q db.Querier, event, page uuid.UUID, people []uuid.UUID) error {
	if len(people) == 0 {
		return nil
	}
	_, err := q.Exec(ctx, `WITH locked AS (
			SELECT id FROM notifications WHERE user_id = ANY ($1) AND source_event = $2
			  AND NOT COALESCE(data->'pages', '[]'::jsonb) ? $3
			ORDER BY user_id FOR UPDATE)
		UPDATE notifications n SET data = jsonb_set(n.data, '{pages}', COALESCE(n.data->'pages', '[]'::jsonb) || to_jsonb($3::text))
		FROM locked WHERE n.id = locked.id`, people, event, page.String())
	return err
}
