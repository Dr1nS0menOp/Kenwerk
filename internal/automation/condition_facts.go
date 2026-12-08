// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/pages"
)

// pageValues are the placeholders that name the page, read as the account sees it. A step's values
// and a comparison's are the same ones, so a person learns one list (PLT-075).
func pageValues(origin string, d pages.Detail) map[string]string {
	out := pageHeadValues(origin, d.Title, d.Address)
	out["page.author"], out["page.owner"] = d.CreatedByName, d.OwnerName
	return out
}

// pageHeadValues are the two values that name a page to anyone who may see it: its title and its
// address. The step that writes values and the condition that compares them read them here, so
// there is one place that says what they are. The people of a page are named elsewhere, by the rule
// of the directory of people.
func pageHeadValues(origin, title, address string) map[string]string {
	return map[string]string{"page.title": title, "page.url": origin + address}
}

// usesGroups says whether a person condition in the tree tests against groups, which is the one
// thing that costs a statement more.
func (c *Condition) usesGroups() bool {
	found := false
	if c != nil {
		c.walk(func(item Condition) { found = found || (item.Kind == CondPerson && len(item.Groups) > 0) })
	}
	return found
}

// moreFacts loads what the conditions of wave AU6 look at, beyond what every condition does. What
// the page holds is already in the Detail, which the account's own read of the page gave, so the
// values never reach past what the account may see (PLT-076). Only what the tree uses costs a
// statement: the groups of the people a person condition tests, and one search for each query.
func (s *Service) moreFacts(ctx context.Context, r *run, f *facts, d pages.Detail, tree *Condition) error {
	f.ownerID, f.editorID, f.updatedAt, f.review = d.OwnerID, d.UpdatedBy, d.UpdatedAt, d.ReviewOn
	f.archived, f.restricted, f.commentsClosed = d.ArchivedAt != nil, d.Restricted, d.CommentsClosed
	if r.context.ActorID != nil {
		f.actorID = *r.context.ActorID
	}
	f.values = pageValues(s.Origin, d)
	f.values["rule.name"] = r.rule.Name
	if tree.usesGroups() {
		var err error
		if f.groupsOf, err = s.groupsOfPeople(ctx, f.people()); err != nil {
			return err
		}
	}
	f.queries = map[string]queryAnswer{}
	for _, text := range tree.queries() {
		answer, err := s.queryHolds(ctx, r, d.ID, text)
		if err != nil {
			return err
		}
		f.queries[text] = answer
	}
	return nil
}

// people lists the people a person condition may test, each once.
func (f facts) people() []uuid.UUID {
	out := []uuid.UUID{}
	for _, id := range []uuid.UUID{f.actorID, f.authorID, f.ownerID, f.editorID} {
		if id != uuid.Nil {
			out = append(out, id)
		}
	}
	return out
}

// groupsOfPeople reads the groups each of the people is in, in one statement.
func (s *Service) groupsOfPeople(ctx context.Context, people []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	rows, err := s.Pool.Query(ctx, "SELECT user_id, group_id FROM group_members WHERE user_id = ANY($1)", people)
	if err != nil {
		return nil, err
	}
	type member struct{ user, group uuid.UUID }
	members, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (member, error) {
		var m member
		return m, row.Scan(&m.user, &m.group)
	})
	out := map[uuid.UUID][]uuid.UUID{}
	for _, m := range members {
		out[m.user] = append(out[m.user], m.group)
	}
	return out, err
}
