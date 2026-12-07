// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/search"
)

// The query condition (spec 121, wave AU6; PLT-069): a query in the search language, which holds
// when the page is among the results of that query for the account of the run. It is read strictly
// when the rule is checked, and again when it is judged: nothing falls back to plain words.

// LanguageSearch is the language of the search box. A stored query keeps its language, so another
// language can join later without changing what a stored rule means (PLT-175).
const LanguageSearch = "search"

func (c Condition) queryProblem() fault {
	switch {
	case c.Language != LanguageSearch:
		return fault{code: "choose_language", message: "Choose the language of the query. Only the search syntax exists so far."}
	case strings.TrimSpace(c.Value) == "":
		return fault{code: "needs_value", message: "This condition needs a value."}
	case len([]rune(c.Value)) > maxQueryRunes:
		return fault{code: "query_too_long", message: "A query is at most 1,000 characters."}
	}
	_, err := search.ParseStrict(c.Value)
	var syntax *search.SyntaxError
	if errors.As(err, &syntax) {
		return fault{code: "query_not_understood", message: "This query cannot be understood.", column: syntax.At, reason: syntax.Reason}
	}
	return fault{}
}

// queries lists the queries of a tree, each once.
func (c *Condition) queries() []string {
	var out []string
	if c == nil {
		return out
	}
	c.walk(func(item Condition) {
		if item.Kind == CondQuery && !slices.Contains(out, item.Value) {
			out = append(out, item.Value)
		}
	})
	return out
}

// tooManyQueries judges the whole rule: each query costs one search for every page it judges, so a
// rule holds a few of them.
func (d Definition) tooManyQueries() bool {
	n := 0
	d.walkConditions(func(c Condition) {
		if c.Kind == CondQuery {
			n++
		}
	})
	return n > maxQueryConditions
}

func (j *judging) query(c Condition) bool {
	answer, asked := j.f.queries[c.Value]
	switch {
	case !asked:
		return j.cannot(reasonQueryNotClear)
	case answer.unjudged != "":
		return j.cannot(answer.unjudged)
	}
	return answer.found
}

// queryHolds asks the search whether a page is among the results of a query, as the person the
// run reads as: the account of the rule, or the caller of a test by someone who does not hold the
// rule (spec 092 D4). It never searches as the system, so a rule learns nothing a person with those
// rights could not find. A query that cannot be read, or that names an author while the person
// may not look at profiles, is not judged; any other failure is the run's.
func (s *Service) queryHolds(ctx context.Context, r *run, page uuid.UUID, text string) (queryAnswer, error) {
	mayName, err := s.mayNamePeople(ctx, r)
	if err != nil {
		return queryAnswer{}, err
	}
	found, err := s.Search.Matches(ctx, r.caller.UserID, search.MatchQuery{Text: text, PageID: page, MayNamePeople: mayName, IncludeArchived: true})
	var syntax *search.SyntaxError
	switch {
	case errors.As(err, &syntax):
		return queryAnswer{unjudged: reasonQueryNotClear}, nil
	case errors.Is(err, search.ErrCannotNamePeople):
		return queryAnswer{unjudged: reasonAuthorNotAllowed}, nil
	case err != nil:
		return queryAnswer{}, err
	}
	return queryAnswer{found: found}, nil
}

// mayNamePeople says whether the person the run reads as may look at profiles, which author: in a
// query needs. It is asked once for a run.
func (s *Service) mayNamePeople(ctx context.Context, r *run) (bool, error) {
	if r.mayName != nil {
		return *r.mayName, nil
	}
	may, err := s.Identity.HasGlobalPermission(ctx, r.caller.UserID, identity.PermViewProfiles)
	if err != nil {
		return false, err
	}
	r.mayName = &may
	return may, nil
}
