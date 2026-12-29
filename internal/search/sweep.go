// SPDX-License-Identifier: Apache-2.0

package search

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// SweepQuery asks for one batch of the pages a query finds, for a sweep of a rule over the pages of
// a query (spec 121, PLT-172): by page id, after the last one done, up to where the sweep began once
// it went round to the start.
type SweepQuery struct {
	// Text is the query in the search language, read strictly.
	Text string
	// MayNamePeople says the person may look at profiles, which author: needs.
	MayNamePeople bool
	// SpaceID narrows the pages to the space of a rule of a space; Spaces to the chosen spaces of a
	// rule of the instance, none meaning every space.
	SpaceID *uuid.UUID
	Spaces  []uuid.UUID
	// Kinds are the kinds of page a set holds.
	Kinds []string
	After *uuid.UUID
	Upto  *uuid.UUID
	Limit int
}

// sweepPages is the statement of SweepBatch: the conditions of a search by filters, with the words
// of the query as a condition on the page's text, read in the order of the page ids. The rule that
// counts is perm_visible_pages, as for a person searching.
var sweepPages = `SELECT p.id FROM (SELECT $2::text) AS q(query)
	JOIN search_documents d ON true` + searchFilters + holdsWords("$22") + `
	  AND (cardinality($18::uuid[]) = 0 OR p.space_id = ANY($18))
	  AND ($19::uuid IS NULL OR p.id > $19)
	  AND ($20::uuid IS NULL OR p.id <= $20)
	ORDER BY p.id
	LIMIT $21`

// SweepBatch lists one batch of the pages the query finds for this person, who sees only what the
// permission rule lets them see, archived pages left out. It uses a slot of the search, like a person
// searching, and a query that cannot be understood is an error of type *SyntaxError: nothing falls
// back to plain words.
func (s *Service) SweepBatch(ctx context.Context, userID uuid.UUID, q SweepQuery) ([]uuid.UUID, error) {
	parsed, err := ParseStrict(q.Text)
	if err != nil {
		return nil, err
	}
	if len(parsed.Authors) > 0 && !q.MayNamePeople {
		return nil, ErrCannotNamePeople
	}
	leave, err := s.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	args := sweepArgs(ctx, userID, q, parsed)
	var list []uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, statementTime); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, sweepPages, args...)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	})
	if timedOut(err) {
		return nil, apperr.Busy("The search took too long.")
	}
	if list == nil {
		list = []uuid.UUID{}
	}
	return list, err
}

// sweepArgs are the arguments of sweepPages: those of a search by filters as this person, then the
// spaces, the place and the size of the batch, and the words as typed.
func sweepArgs(ctx context.Context, userID uuid.UUID, q SweepQuery, parsed Parsed) []any {
	filters := Query{MayNamePeople: q.MayNamePeople, Kinds: q.Kinds}
	if q.SpaceID != nil {
		filters.SpaceID = *q.SpaceID
	}
	spaces := q.Spaces
	if spaces == nil {
		spaces = []uuid.UUID{}
	}
	return append(filterArgs(ctx, userID, filters, parsed), spaces, q.After, q.Upto, q.Limit, parsed.held())
}
