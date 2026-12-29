// SPDX-License-Identifier: Apache-2.0

package blocks

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// What one request for all live blocks of a page may cost (spec 096, D79).
const (
	pageBlocks = 200
	pageRows   = 20
	pageCost   = 40
	pageBytes  = 256 << 10
	pageMemory = 40 << 20
	pageTime   = 5 * time.Second
)

// Why a live block of a page has no answer.
const (
	NoAnswerBrowser = "drawn_in_the_browser" // it shows nothing of its own, such as a table of contents
	NoAnswerScope   = "scope"                // the credential lacks a scope, which Scope names
	NoAnswerLimit   = "limit"                // the blocks before it used up what one request may cost
	NoAnswerRefused = "not_available"        // the block itself says no, such as statistics that are off
)

// OnPage is what one live block of a page shows to one reader, or why it shows nothing here.
type OnPage struct {
	Kind   string  `json:"kind"`
	Answer *Answer `json:"answer,omitempty"`
	// More says that the block has more rows than the answer.
	More     bool   `json:"more,omitempty"`
	NoAnswer string `json:"no_answer,omitempty"`
	Scope    string `json:"scope,omitempty"`
}

// PageAnswers are the answers of the first live blocks of a page, and how many come after those.
type PageAnswers struct {
	Blocks  []OnPage `json:"blocks"`
	LeftOut int      `json:"left_out,omitempty"`
}

// OfPage answers the first pageBlocks live blocks of a page in the order of its text. Each answer is the one Answer
// gives this reader. holds says whether the credential holds a scope: a block that shows what has a
// scope of its own, such as tasks, needs that scope as well.
func (s *Service) OfPage(ctx context.Context, c identity.Caller, pageID uuid.UUID, doc document.Node, holds func(scope string) bool) (PageAnswers, error) {
	inTime, cancel := context.WithTimeout(ctx, pageTime)
	defer cancel()
	left := budget{cost: pageCost, bytes: pageBytes, memory: pageMemory}
	found := document.LiveBlocks(doc)
	answered := found[:min(len(found), pageBlocks)]
	out := PageAnswers{Blocks: make([]OnPage, 0, len(answered)), LeftOut: len(found) - len(answered)}
	for _, n := range answered {
		one, err := s.onPage(inTime, c, requestOf(n, pageID), holds, &left)
		if err != nil && ctx.Err() == nil && inTime.Err() != nil {
			left.cost, err = 0, nil // out of time: the rest is told so without a query
			one = OnPage{Kind: one.Kind, NoAnswer: NoAnswerLimit}
		}
		if err != nil {
			return PageAnswers{}, err
		}
		out.Blocks = append(out.Blocks, one)
	}
	return out, nil
}

func requestOf(n document.Node, pageID uuid.UUID) Request {
	kind, _ := n.Attrs["kind"].(string)
	settings, _ := n.Attrs["settings"].(map[string]any)
	return Request{Kind: kind, PageID: pageID, Settings: settings}
}

func (s *Service) onPage(ctx context.Context, c identity.Caller, in Request, holds func(string) bool, left *budget) (OnPage, error) {
	out := OnPage{Kind: in.Kind}
	if _, answered := handlers[in.Kind]; !answered {
		out.NoAnswer = NoAnswerBrowser
		return out, nil
	}
	needed := scopesOf(in)
	if len(needed) == 0 {
		out.NoAnswer = NoAnswerRefused // nobody said yet what the kind shows
		return out, nil
	}
	for _, scope := range needed {
		if !holds(scope) {
			out.NoAnswer, out.Scope = NoAnswerScope, scope
			return out, nil
		}
	}
	in, people, more := firstPeople(in)
	if left.cost < 1+people {
		out.NoAnswer = NoAnswerLimit
		return out, nil
	}
	left.cost -= 1 + people
	in.left = left
	answer, err := s.Answer(ctx, c, in)
	var refused *apperr.Error
	if errors.As(err, &refused) {
		out.NoAnswer = NoAnswerRefused
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.More = more
	return out.with(answer, left)
}

// firstPeople cuts the people a block names to the rows it may give, because each is looked up by
// itself. It says how many are left and whether there were more.
func firstPeople(in Request) (cut Request, named int, more bool) {
	people, _ := in.Settings["people"].([]any)
	if len(people) <= pageRows {
		return in, len(people), false
	}
	in.Settings = maps.Clone(in.Settings)
	in.Settings["people"] = people[:pageRows]
	return in, pageRows, true
}

// with adds an answer, cut to pageRows, when it still fits.
func (o OnPage) with(answer Answer, left *budget) (OnPage, error) {
	if len(answer.Rows) > pageRows {
		answer.Rows, o.More = answer.Rows[:pageRows], true
	}
	if len(answer.People) > pageRows {
		answer.People, o.More = answer.People[:pageRows], true
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		return o, err
	}
	if len(raw) > left.bytes {
		return OnPage{Kind: o.Kind, NoAnswer: NoAnswerLimit}, nil
	}
	left.bytes -= len(raw)
	o.Answer = &answer
	return o, nil
}

// blockScopes names, for every kind with an answer, the scope of the route that gives the same. A
// kind that is not here is not answered (spec 129, D82).
var blockScopes = map[string]string{
	"child_pages": "page:read", "page_tree": "page:read", "space_index": "page:read", "breadcrumbs": "page:read",
	"recent_changes": "page:read", "my_drafts": "page:read", "filter_list": "page:read", "report_table": "page:read",
	"facts_report": "page:read", "decision_report": "page:read", "contributors": "page:read", "history_here": "page:read",
	"blog_posts": "page:read", "link_cards": "page:read", "rotating_cards": "page:read", "activity_tabs": "page:read",
	document.KindShowExcerpt: "page:read", document.KindEmbeddedPage: "page:read", document.KindSyncedBlock: "page:read",
	"my_tasks": "task:read", "task_report": "task:read",
	"person_card": "person:read", "people_list": "person:read",
	"spaces_list": "space:read", "popular_pages": "space:read",
	"labels_list": "label:read", "popular_labels": "label:read", "related_labels": "label:read", "recent_labels": "label:read",
	"attachments_here": "attachment:read", "space_files": "attachment:read",
	"my_favourites": "preference:read", "contribution_table": "comment:read",
}

// settingScopes names the scope a value of a setting asks for besides.
var settingScopes = []struct{ kind, setting, value, scope string }{
	{"contributors", "kinds", contributionComments, "comment:read"},
	{"contributors", "kinds", contributionWatchers, "watch:read"},
	{"report_table", "columns", "comments", "comment:read"},
	{"activity_tabs", "scope", "favourites", "preference:read"},
	{"activity_tabs", "scope", "network", "person:read"},
}

// scopesOf lists the scopes a block needs, or none for a kind that blockScopes does not name.
func scopesOf(in Request) []string {
	scope, named := blockScopes[in.Kind]
	if !named {
		return nil
	}
	out := []string{scope}
	settings := document.CleanSettings(in.Kind, in.Settings)
	for _, s := range settingScopes {
		values, _ := settings[s.setting].([]any)
		if s.kind == in.Kind && (settings[s.setting] == s.value || slices.Contains(values, any(s.value))) {
			out = append(out, s.scope)
		}
	}
	return out
}
