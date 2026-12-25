// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/proposals"
)

// What people hear of proposals (spec 105, section 2.10). A proposal is working text, so every row
// reaches only someone who may edit the page, and is shown and mailed only while they still may.

// The numbers a row about proposals carries. The lines of one person on one page add them up.
var proposalNumbers = []string{"count", "accepted", "rejected", "closed"}

func aboutProposals(kind string) bool {
	return kind == TypeProposalsMade || kind == TypeProposalsDecided
}

// ProposalExcerpt is the start of the words a proposal takes from the page and adds to it.
type ProposalExcerpt struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

// onProposalsMade tells the owner of the page and its watchers that someone proposed changes.
func (s *Service) onProposalsMade(ctx context.Context, event uuid.UUID, p payload) error {
	return s.inEvent(ctx, func(q db.Querier) error {
		base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event, NeedsEdit: true,
			Data: map[string]any{"count": p.Count, "proposals": p.Proposals}}
		owner, err := pages.OwnerIn(ctx, q, p.PageID)
		if err != nil {
			return err
		}
		rows := []Row{}
		if owner != nil {
			rows = rowsFor([]uuid.UUID{*owner}, base, TypeProposalsMade, ReasonAuthor)
		}
		watchers, err := watcherRows(ctx, q, base, p, TypeProposalsMade)
		if err != nil {
			return err
		}
		return s.DeliverAll(ctx, q, append(rows, watchers...))
	})
}

// onProposalsDecided tells an author what became of their proposals. The event has no actor when
// the proposals were closed while people were editing.
func (s *Service) onProposalsDecided(ctx context.Context, event uuid.UUID, p payload) error {
	return s.deliverEvent(ctx, []Row{{UserID: p.UserID, Type: TypeProposalsDecided, Reason: ReasonAuthor, ActorID: p.ActorID, PageID: p.PageID,
		SpaceID: p.SpaceID, Event: event, NeedsEdit: true, Data: map[string]any{"accepted": p.Accepted, "rejected": p.Rejected, "closed": p.Closed,
			"proposals": p.Proposals}}})
}

// addNumbers adds the numbers of an older row to the line it joins.
func addNumbers(line *Item, older Item) {
	if !aboutProposals(line.Type) {
		return
	}
	for _, name := range proposalNumbers {
		if n := numberOf(older, name); n > 0 {
			line.Data[name] = float64(numberOf(*line, name) + n)
		}
	}
}

// numberOf reads a number from the data of a row. JSON numbers arrive as floats.
func numberOf(i Item, name string) int {
	n, _ := i.Data[name].(float64)
	return int(n)
}

// proposalsOf are the proposals a row names.
func proposalsOf(i Item) []uuid.UUID {
	named, _ := i.Data["proposals"].([]any)
	out := []uuid.UUID{}
	for _, n := range named {
		text, _ := n.(string)
		if id, err := uuid.Parse(text); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// addProposals gives each line about proposals the start of the first ones. The lines passed the
// rule of rows for editors just before. An announcement shows only what still waits for a decision.
func (s *Service) addProposals(ctx context.Context, items []Item) error {
	ids := []uuid.UUID{}
	for _, i := range items {
		if aboutProposals(i.Type) {
			ids = append(ids, proposalsOf(i)...)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	found, err := proposals.Excerpts(ctx, s.pool, ids)
	if err != nil {
		return err
	}
	for n := range items {
		if aboutProposals(items[n].Type) {
			items[n].Proposals = excerptsFor(items[n], found)
		}
	}
	return nil
}

// excerptsFor picks what a line shows of the proposals it names.
func excerptsFor(i Item, found map[uuid.UUID]proposals.Excerpt) []ProposalExcerpt {
	var out []ProposalExcerpt
	for _, id := range proposalsOf(i) {
		e := found[id]
		if e.PageID == i.PageID && e.Before+e.After != "" && (e.Open || i.Type == TypeProposalsDecided) {
			out = append(out, ProposalExcerpt{Before: e.Before, After: e.After})
		}
	}
	return out
}

// proposalLines are the words of a mail about the proposals of a line.
func proposalLines(list []ProposalExcerpt) []string {
	out := []string{}
	for _, p := range list {
		switch {
		case p.Before == p.After:
			out = append(out, proposalChanged+": "+p.After)
		case p.Before == "":
			out = append(out, changeAdded+": "+p.After)
		case p.After == "":
			out = append(out, changeRemoved+": "+p.Before)
		default:
			out = append(out, changeRemoved+": "+p.Before+". "+changeAdded+": "+p.After)
		}
	}
	return out
}

// proposalWords is the sentence of a mail about proposals, by its numbers.
func proposalWords(i Item) string {
	if i.Type == TypeProposalsMade {
		if numberOf(i, "count") > 1 {
			return proposedMany
		}
		return sentences[i.Type]
	}
	accepted, rejected, closed := numberOf(i, "accepted"), numberOf(i, "rejected"), numberOf(i, "closed")
	at := slices.IndexFunc(decidedWords, func(w decidedWording) bool {
		return w.accepted == (accepted > 0) && w.rejected == (rejected > 0)
	})
	if at < 0 || accepted+rejected == 0 && closed > 0 {
		return sentences[i.Type]
	}
	return decidedWords[at].words
}

// decidedWording is a sentence for what one person decided: accepted, rejected or both.
type decidedWording struct {
	accepted, rejected bool
	words              string
}

var decidedWords = []decidedWording{
	{accepted: true, words: "%s accepted changes you proposed on %s"},
	{rejected: true, words: "%s rejected changes you proposed on %s"},
	{accepted: true, rejected: true, words: "%s accepted some of the changes you proposed on %s and rejected others"},
}

const (
	proposedMany    = "%s proposed several changes on %s"
	proposalChanged = "Changed"
)
