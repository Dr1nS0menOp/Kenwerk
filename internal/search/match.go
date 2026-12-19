// SPDX-License-Identifier: Apache-2.0

package search

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// ErrCannotNamePeople says a query asks for author: while the person searching may not look at
// profiles. The box ignores the field then, which widens the search; a rule's query must not.
var ErrCannotNamePeople = errors.New("search: author: needs the right to view profiles")

// MatchQuery asks whether one page is among the results of a query (spec 121, PLT-069).
type MatchQuery struct {
	// Text is the query in the search language, read strictly.
	Text string
	// PageID is the one page to judge.
	PageID uuid.UUID
	// MayNamePeople says the person may look at profiles, which author: needs.
	MayNamePeople bool
	// IncludeArchived counts an archived page. A rule's page is chosen by its trigger or its set,
	// so whether it is archived is a question for a condition of its own, not for the query.
	IncludeArchived bool
}

// singlePage is the statement of Matches: the conditions of a search by filters, with the words
// of the query as a condition on the page's text, and the one page named first. The rule that
// counts is perm_visible_pages, asked about that page only, as pickedRows does.
const singlePage = `SELECT EXISTS (SELECT 1 FROM (SELECT $2::text) AS q(query)
	JOIN search_documents d ON d.page_id = $18
	JOIN pages p ON p.id = d.page_id AND p.status = 'published'
	JOIN (SELECT v.page_id FROM perm_visible_pages($1, $17) v WHERE v.page_id = $18) v ON v.page_id = p.id
	JOIN spaces s ON s.id = p.space_id` + searchConditions + `
	  AND ($2 = '' OR d.tsv @@ to_tsquery('simple', $2)))`

// Matches says whether the page is among the results of the query for this person, who sees only
// what the permission rule lets them see: the answer for a page they may not see is no. It uses a
// slot of the search, like a person searching, and never reads more than the one page. A query
// that cannot be understood is an error of type *SyntaxError: nothing falls back to plain words.
func (s *Service) Matches(ctx context.Context, userID uuid.UUID, q MatchQuery) (bool, error) {
	parsed, err := ParseStrict(q.Text)
	if err != nil {
		return false, err
	}
	if len(parsed.Authors) > 0 && !q.MayNamePeople {
		return false, ErrCannotNamePeople
	}
	leave, err := s.enter(ctx)
	if err != nil {
		return false, err
	}
	defer leave()
	filters := Query{IncludeArchived: q.IncludeArchived, MayNamePeople: q.MayNamePeople}
	args := append(filterArgs(ctx, userID, filters, parsed), q.PageID)
	var found bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, statementTime); err != nil {
			return err
		}
		return tx.QueryRow(ctx, singlePage, args...).Scan(&found)
	})
	if timedOut(err) {
		return false, apperr.Busy("The search took too long.")
	}
	return found, err
}
