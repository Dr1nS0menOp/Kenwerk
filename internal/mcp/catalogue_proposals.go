// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/kenwerk/kenwerk/internal/features"
)

// maxProposalIDs is how many proposals one list of a decision may name.
const maxProposalIDs = 500

func proposalIDs(name, about string) arg {
	return arg{name: name, kind: argIDs, place: inTool, most: maxProposalIDs, about: about}
}

// proposalTools read the proposals of a page and decide on them (spec 105, section 5.4). They are
// offered only while suggest mode is on. It is data.
var proposalTools = []toolSpec{
	{name: "list_proposals", part: features.ExperimentalSuggestMode, description: "List the proposals on a page: changes that people suggested and that someone who edits the page accepts or rejects. Each has its id, kind, author and the words before and after. Needs the right to edit the page.",
		routes: []string{"GET /api/v1/pages/{id}/proposals"}, args: []arg{pageID(),
			{name: "state", kind: argText, place: inQuery, options: []string{"open", "decided", "all"}, about: "open, decided or all; all when left out. Decided ones are kept for 90 days."},
			{name: "author_id", kind: argID, place: inQuery, about: "Only the proposals of this person."}, listLimit(), listOffset()}},
	{name: "get_page_with_proposals", part: features.ExperimentalSuggestMode, description: "Read the text people are working on, as Markdown, twice: without its open proposals and as it would be with all of them accepted, together with the first 100 open proposals. This is not the published page, which get_page reads. Needs the right to edit the page. A long page comes in parts of 200 kB; ask for the next part with part. " + aboutLive,
		routes: []string{"GET /api/v1/pages/{id}/proposals/text", "GET /api/v1/pages/{id}/proposals"}, run: runGetPageWithProposals,
		args: []arg{pageID(), {name: "part", kind: argNumber, place: inTool, about: "Which part of a long page, from 1."}}},
	{name: "decide_proposals", part: features.ExperimentalSuggestMode, description: "Accept or reject proposals on a page, by their ids. This always waits for the person's approval in Kenwerk. All of them are decided or none. The result waits in the working text until somebody publishes it, but a live document publishes itself soon after. Rejecting removes what someone proposed for good. While somebody is editing the page Kenwerk refuses it.",
		routes: []string{"POST /api/v1/pages/{id}/proposals/decisions"}, run: runDecideProposals, destructive: true, args: []arg{pageID(),
			proposalIDs("accept", "The ids of the proposals to accept."),
			proposalIDs("reject", "The ids of the proposals to reject."),
			{name: "reason", kind: argText, place: inTool, about: "Why, in one line of at most 500 characters. The person who approves it reads this as your words."}}},
}

// proposalText is a text of a page as the proposals routes give it.
type proposalText struct {
	Title       string          `json:"title"`
	BaseVersion int             `json:"base_version"`
	StoredAt    string          `json:"stored_at"`
	Document    json.RawMessage `json:"document"`
}

var errTextMoved = errors.New("the text changed while it was read; call this tool again")

// readProposalText reads the text of a page in one of the ways the API knows, with its Markdown in parts.
func readProposalText(ctx context.Context, s *session, page, as string) (proposalText, []string, error) {
	var t proposalText
	resp, err := s.do(ctx, Request{Method: http.MethodGet, Path: page + "/proposals/text", Query: url.Values{"as": {as}}})
	if err != nil {
		return t, nil, err
	}
	if err := json.Unmarshal(resp.Body, &t); err != nil {
		return t, nil, err
	}
	text, err := markdownOf(t.Document)
	return t, parts(text), err
}

func runGetPageWithProposals(ctx context.Context, s *session, a args) (any, error) {
	page, err := pagePath(a)
	if err != nil {
		return nil, err
	}
	now, without, err := readProposalText(ctx, s, page, "current")
	if err != nil {
		return nil, err
	}
	proposed, with, err := readProposalText(ctx, s, page, "proposed")
	if err != nil {
		return nil, err
	}
	if now.StoredAt != proposed.StoredAt {
		return nil, errTextMoved
	}
	open, err := s.get(ctx, page+"/proposals", url.Values{"state": {"open"}, "limit": {strconv.Itoa(maxListLimit)}})
	if err != nil {
		return nil, err
	}
	all, part := max(len(without), len(with)), max(1, a.number("part"))
	if part > all {
		return nil, fmt.Errorf("the page has %d parts", all)
	}
	return map[string]any{"title": now.Title, "base_version": now.BaseVersion, "stored_at": now.StoredAt, "part": part, "parts": all,
		"without_proposals": partOf(without, part), "with_all_accepted": partOf(with, part), "open_proposals": open}, nil
}

// partOf is a part of a text, from 1, or "" for a text with fewer.
func partOf(all []string, part int) string {
	if part > len(all) {
		return ""
	}
	return all[part-1]
}

func runDecideProposals(ctx context.Context, s *session, a args) (any, error) {
	page, err := pagePath(a)
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	for _, list := range []string{"accept", "reject"} {
		if ids, _ := a[list].([]any); len(ids) > 0 {
			body[list] = ids
		}
	}
	if len(body) == 0 {
		return nil, errors.New("name at least one proposal, in accept or reject; list_proposals gives their ids")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	resp, err := s.do(ctx, Request{Method: http.MethodPost, Path: page + "/proposals/decisions", Body: raw, Reason: a.text("reason")})
	if err != nil {
		return nil, err
	}
	return decoded(resp)
}
