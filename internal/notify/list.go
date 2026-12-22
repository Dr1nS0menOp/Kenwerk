// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/address"
	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

const (
	defaultListed = 50
	maxListed     = 100
)

// Query asks for a part of a person's notifications.
type Query struct {
	UnreadOnly bool
	Type       string
	SpaceID    uuid.UUID
	Limit      int
	Before     time.Time
	// BeforeID is the id of the last item seen; with Before it makes the cursor exact.
	BeforeID uuid.UUID
	// Tab is TabForMe, TabWatched or empty for both (COL-115).
	Tab string
	// Excerpts asks for the start of each comment, for the panel (COL-118).
	Excerpts bool
}

// The two tabs of the panel. A notification belongs to Watched when it came from
// watching a page, a branch or a space, and to For me otherwise (COL-115).
const (
	TabForMe   = "for_me"
	TabWatched = "watched"
)

// aimedAtOwner are the kinds that belong to For me on the person's own page, even when the
// person also watches it: comments and reactions on what they own (COL-115).
var aimedAtOwner = []string{TypeComment, TypeReaction}

// watchedRow is the condition of the tab Watched on a row `n`. Its arguments are the
// placeholders that hold the person, the reason of watching and aimedAtOwner in the query
// that uses it; the values themselves always travel as parameters.
func watchedRow(person, reason, kinds string) string {
	return "(n.reason = " + reason + " AND NOT (n.type = ANY(" + kinds +
		") AND n.page_id IN (SELECT pg.id FROM pages pg WHERE pg.owner_id = " + person + ")))"
}

// watchedOnly turns a tab into a condition on watching: nil for both tabs, true for
// Watched, false for For me. A tab that does not exist is refused.
func watchedOnly(tab string) (*bool, error) {
	switch tab {
	case "":
		return nil, nil
	case TabWatched, TabForMe:
		watched := tab == TabWatched
		return &watched, nil
	}
	return nil, apperr.Invalid("That is not a tab of notifications.")
}

// Item is one line in the panel: one notification, or a group of them.
type Item struct {
	ID        uuid.UUID      `json:"id"`
	Type      string         `json:"type"`
	Reason    string         `json:"reason"`
	Actors    []string       `json:"actors"`
	Count     int            `json:"count"`
	PageID    uuid.UUID      `json:"page_id"`
	PageTitle string         `json:"page_title"`
	SpaceID   uuid.UUID      `json:"space_id"`
	SpaceName string         `json:"space_name"`
	CommentID *uuid.UUID     `json:"comment_id"`
	Read      bool           `json:"read"`
	At        time.Time      `json:"at"`
	Data      map[string]any `json:"data"`
	// PageKind is the kind of content the notification is about, for its icon.
	PageKind string `json:"page_kind"`
	// SpaceKey and Address give the page's canonical address, read when the row is (spec 094).
	SpaceKey string `json:"space_key"`
	Address  string `json:"address"`
	// Excerpt is the start of the comment, only when asked for and allowed (COL-118).
	Excerpt string `json:"excerpt,omitempty"`

	// firstVersion is the oldest version in a group, so a mail can show all of it.
	firstVersion int
}

type stored struct {
	Item
	groupKey string
	actors   []string
}

// addActors adds the names that are not there yet.
func addActors(list, names []string) []string {
	for _, name := range names {
		if name != "" && !slices.Contains(list, name) {
			list = append(list, name)
		}
	}
	return list
}

// visibleRows reads through perm_visible_pages: a row about a page the person may no
// longer see simply does not come back, and returns if access does (COL-072). A row about a
// working version, or a thread for editors, comes back only while the person may edit the
// page (spec 064, DOC-603, DOC-604). A row about a template hangs on its hidden page, and
// comes back while the person owns the template or looks after it (spec 074, TPL-722). A row about
// no page, such as a notice of a rule of the instance, is the person's own and always comes back.
func visibleRows(spaces string) string {
	nobody := "'" + uuid.Nil.String() + "'::uuid"
	// A digest of a live document names everyone who wrote in it, and stores their ids only.
	return `SELECT n.id, n.type, n.reason, CASE WHEN n.data ? 'editors'
			THEN ARRAY(SELECT e.display_name FROM users e WHERE e.id::text IN (SELECT jsonb_array_elements_text(n.data -> 'editors')) ORDER BY 1)
			ELSE ARRAY[COALESCE(u.display_name, '')] END, COALESCE(n.page_id, ` + nobody + `), COALESCE(p.title, ''),
		COALESCE(n.space_id, ` + nobody + `), COALESCE(sp.name, ''), n.comment_id, n.read_at IS NOT NULL, n.created_at, n.data, n.group_key,
		COALESCE(p.kind, 'page'), COALESCE(sp.key, ''), n.page_id IS NOT NULL AND sp.home_page_id IS NOT DISTINCT FROM n.page_id
	FROM notifications n
	LEFT JOIN (SELECT page_id FROM perm_visible_pages($1, ` + spaces + `) UNION SELECT page_id FROM perm_review_pages($1, ` + spaces + `)
		UNION SELECT page_id FROM perm_template_notice_pages($1, ` + spaces + `)) v ON v.page_id = n.page_id
	LEFT JOIN pages p ON p.id = n.page_id
	LEFT JOIN spaces sp ON sp.id = n.space_id
	LEFT JOIN users u ON u.id = n.actor_id
	WHERE n.user_id = $1 AND n.hidden_at IS NULL AND (n.page_id IS NULL OR v.page_id IS NOT NULL)
	  AND (NOT n.needs_edit OR n.page_id IN (SELECT e.page_id FROM perm_editable_pages($1, ` + spaces + `) e WHERE e.page_id = n.page_id)) `
}

func scanStored(r pgx.CollectableRow) (stored, error) {
	var v stored
	var data []byte
	var home bool
	err := r.Scan(&v.ID, &v.Type, &v.Reason, &v.actors, &v.PageID, &v.PageTitle, &v.SpaceID, &v.SpaceName,
		&v.CommentID, &v.Read, &v.At, &data, &v.groupKey, &v.PageKind, &v.SpaceKey, &home)
	if err != nil {
		return v, err
	}
	if v.PageID != uuid.Nil {
		v.Address = address.Page(v.SpaceKey, v.PageID, home)
	}
	if err := json.Unmarshal(data, &v.Data); err != nil {
		return v, fmt.Errorf("notify: read data: %v", err)
	}
	return v, nil
}

// versionOf reads the version a change made. JSON numbers arrive as floats.
func versionOf(i Item) int {
	n, _ := i.Data["version"].(float64)
	return int(n)
}

// previousOf reads the version approved before a new approval.
func previousOf(i Item) int {
	n, _ := i.Data["previous"].(float64)
	return int(n)
}

// grouped makes one line of unread rows of the same type on the same page. Newest
// comes first, so the first row of a group gives it its time and link.
func grouped(rows []stored) []Item {
	out := []Item{}
	at := map[string]int{}
	for _, r := range rows {
		i, ok := at[r.groupKey]
		if ok && !r.Read {
			out[i].Actors = addActors(out[i].Actors, r.actors)
			out[i].Count++
			out[i].firstVersion = versionOf(r.Item)
			continue
		}
		item := r.Item
		item.Count = 1
		item.firstVersion = versionOf(r.Item)
		item.Actors = addActors([]string{}, r.actors)
		if !r.Read {
			at[r.groupKey] = len(out)
		}
		out = append(out, item)
	}
	return out
}

// List returns a person's notifications, newest first.
func (s *Service) List(ctx context.Context, c identity.Caller, q Query) ([]Item, error) {
	limit := q.Limit
	if limit <= 0 || limit > maxListed {
		limit = defaultListed
	}
	var space *uuid.UUID
	if q.SpaceID != uuid.Nil {
		space = &q.SpaceID
	}
	var before *time.Time
	if !q.Before.IsZero() {
		before = &q.Before
	}
	var beforeID *uuid.UUID
	if q.BeforeID != uuid.Nil {
		beforeID = &q.BeforeID
	}
	if q.Type != "" && !slices.Contains(Types, q.Type) {
		return nil, apperr.Invalid("That is not a type of notification.")
	}
	watched, err := watchedOnly(q.Tab)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, visibleRows("$11")+`
		AND (NOT $2 OR n.read_at IS NULL)
		AND ($3 = '' OR n.type = $3)
		AND ($4::uuid IS NULL OR n.space_id = $4)
		AND ($5::timestamptz IS NULL OR n.created_at < $5 OR (n.created_at = $5 AND $7::uuid IS NOT NULL AND n.id > $7))
		AND ($8::boolean IS NULL OR `+watchedRow("$1", "$9", "$10")+` = $8)
		ORDER BY n.created_at DESC, n.id LIMIT $6`, c.UserID, q.UnreadOnly, q.Type, space, before, limit*2, beforeID,
		watched, ReasonWatching, aimedAtOwner, permissions.CredentialSpaces(ctx))
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, scanStored)
	if err != nil {
		return nil, err
	}
	items := grouped(found)
	items = items[:min(len(items), limit)]
	if q.Excerpts {
		if err := s.addExcerpts(ctx, c.UserID, items); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// Count says how many lines are unread, by the same rule as the list.
func (s *Service) Count(ctx context.Context, c identity.Caller) (int, error) {
	var n int
	// The bell asks often, so the rule is asked only about the pages of unread rows: a
	// few, where perm_visible_pages over every page cost tens of milliseconds (spec 050).
	err := s.pool.QueryRow(ctx, `WITH unread AS MATERIALIZED (
			SELECT n.group_key, n.page_id FROM notifications n
			WHERE n.user_id = $1 AND n.read_at IS NULL AND n.hidden_at IS NULL
			  AND (NOT n.needs_edit OR n.page_id IN (SELECT e.page_id FROM perm_editable_pages($1, $2) e WHERE e.page_id = n.page_id)))
		SELECT count(DISTINCT r.group_key) FROM unread r
		WHERE r.page_id IS NULL
		   OR r.page_id IN (SELECT v.page_id FROM perm_visible_pages($1, $2) v
			WHERE v.page_id = ANY (ARRAY(SELECT DISTINCT page_id FROM unread WHERE page_id IS NOT NULL)))
		   OR r.page_id IN (SELECT tp.page_id FROM perm_template_notice_pages($1, $2) tp)`, c.UserID, permissions.CredentialSpaces(ctx)).Scan(&n)
	return n, err
}

// SetRead marks a line as read or unread. A group goes together. Only a person's own
// rows are touched, whatever id comes in.
func (s *Service) SetRead(ctx context.Context, c identity.Caller, id uuid.UUID, read bool) error {
	var at *time.Time
	if read {
		now := s.now()
		at = &now
	}
	tag, err := s.pool.Exec(ctx, `UPDATE notifications SET read_at = $3
		WHERE user_id = $1 AND (id = $2 OR (group_key = (SELECT group_key FROM notifications WHERE id = $2 AND user_id = $1)
			AND (read_at IS NULL) = $4))`, c.UserID, id, at, read)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound()
	}
	return nil
}

// ReadAll marks everything in a tab as read, or everything when the tab is empty.
func (s *Service) ReadAll(ctx context.Context, c identity.Caller, tab string) error {
	watched, err := watchedOnly(tab)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE notifications n SET read_at = now() WHERE n.user_id = $1 AND n.read_at IS NULL
		AND ($2::boolean IS NULL OR `+watchedRow("$1", "$3", "$4")+` = $2)`, c.UserID, watched, ReasonWatching, aimedAtOwner)
	return err
}
