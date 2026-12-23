// SPDX-License-Identifier: Apache-2.0

package document

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// Proposals in the working text (spec 105, section 4.3): three marks on text, and the attribute
// proposal on every other node. They live only in the text people are still working on: the
// refusing gate (Normalize) refuses them, the working gate (NormalizeWorking) checks them, and a
// version never holds one (ForPublish takes them out).
const (
	MarkProposedInsertion = "proposedInsertion"
	MarkProposedDeletion  = "proposedDeletion"
	MarkProposedFormat    = "proposedFormat"
	// AttrProposal is the attribute of a node that is not text and carries a proposal.
	AttrProposal = "proposal"
	// MaxProposalsAtGate bounds the proposals one text holds, so a hostile client cannot make the
	// index grow without end (spec 105, section 2.14).
	MaxProposalsAtGate = 2000
	// maxWasMarks bounds the marks a formatting proposal remembers.
	maxWasMarks = 10
	// FormatLevelProposals is the format level a browser states when it knows proposals. A
	// browser that states less gets no working text where a proposal could be (spec 105, 4.8).
	FormatLevelProposals = 2
)

// The changes a proposal on a node can say.
const (
	ChangeInsert = "insert"
	ChangeDelete = "delete"
	ChangeAttrs  = "attrs"
	ChangeSplit  = "split"
	ChangeJoin   = "join"
)

var (
	proposalMarks = []string{MarkProposedInsertion, MarkProposedDeletion, MarkProposedFormat}
	nodeChanges   = []string{ChangeInsert, ChangeDelete, ChangeAttrs, ChangeSplit, ChangeJoin}
	// textBlocks between which a paragraph break can be proposed, and the types a change of
	// settings may turn a block into and back.
	breakBlocks = []string{TypeParagraph, TypeHeading}
)

// ReloadNeeded answers a browser below FormatLevelProposals where it could destroy a proposal.
func ReloadNeeded() error {
	return apperr.Conflict("reload_needed", "This page needs a newer version of Kenwerk in your browser. Reload the page.")
}

// NormalizeWorking is the working gate: Normalize, letting proposals through after checking each
// (spec 105, section 4.4). Only the stores of working text call it: saving a draft, storing the
// shared draft, and publishing, which takes the proposals out before a version is written.
// TestOnlyTheStoresOfWorkingTextCallTheWorkingGate names them.
func NormalizeWorking(raw []byte) (Node, error) {
	return (&gate{working: true}).normalize(raw)
}

func hasProposalMark(marks []Mark) bool {
	return slices.ContainsFunc(marks, func(m Mark) bool { return slices.Contains(proposalMarks, m.Type) })
}

// canonicalID reads an id or a person's id: a UUID, written one way.
func canonicalID(v any, what string) (string, error) {
	s, _ := v.(string)
	id, err := uuid.Parse(s)
	if err != nil || len(s) != 36 {
		return "", fmt.Errorf("the %s of a proposal must be a UUID", what)
	}
	return id.String(), nil
}

// seen counts a proposal's id against the limit of the gate.
func (g *gate) seen(id string) {
	if g.proposals == nil {
		g.proposals = map[string]bool{}
	}
	g.proposals[id] = true
}

// cleanTextMarks checks the marks of a text. The refusing gate knows no proposal mark; the working
// gate lets each through once, with its ids and what it remembers checked.
func (g *gate) cleanTextMarks(in []Mark) ([]Mark, error) {
	var plain, proposed []Mark
	for _, m := range in {
		if g.working && slices.Contains(proposalMarks, m.Type) {
			proposed = append(proposed, m)
		} else {
			plain = append(plain, m)
		}
	}
	out, err := cleanMarks(plain)
	if err != nil {
		return nil, err
	}
	kinds := map[string]bool{}
	for _, m := range proposed {
		if kinds[m.Type] {
			return nil, errors.New("a text holds one proposal of each kind")
		}
		kinds[m.Type] = true
		clean, err := g.cleanProposalMark(m)
		if err != nil {
			return nil, err
		}
		out = append(out, clean)
	}
	return out, nil
}

// cleanProposalMark rebuilds a proposal mark from its id, its author and, for formatting, what it remembers.
func (g *gate) cleanProposalMark(m Mark) (Mark, error) {
	id, by, err := idAndAuthor(m.Attrs)
	if err != nil {
		return Mark{}, err
	}
	g.seen(id)
	attrs := map[string]any{"id": id, "by": by}
	if m.Type == MarkProposedFormat {
		was, err := cleanWasMarks(m.Attrs["was"])
		if err != nil {
			return Mark{}, err
		}
		attrs["was"] = was
	}
	return Mark{Type: m.Type, Attrs: attrs}, nil
}

// cleanWasMarks checks the marks a text had before a formatting proposal. Each passes the cleaner
// of live marks, so a link in it passes SafeHref, and none is a proposal.
func cleanWasMarks(v any) ([]any, error) {
	if v == nil {
		return []any{}, nil
	}
	list, ok := v.([]any)
	if !ok || len(list) > maxWasMarks {
		return nil, fmt.Errorf("a formatting proposal remembers at most %d marks", maxWasMarks)
	}
	out := make([]any, 0, len(list))
	for _, item := range list {
		raw, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		var m Mark
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, errors.New("a formatting proposal remembers marks")
		}
		clean, err := cleanMark(m)
		if err != nil {
			return nil, err
		}
		out = append(out, markJSON(clean))
	}
	return out, nil
}

func markJSON(m Mark) map[string]any {
	out := map[string]any{"type": m.Type}
	if len(m.Attrs) > 0 {
		out["attrs"] = m.Attrs
	}
	return out
}

// takeNodeProposal takes the attribute proposal off a node before its own attributes are
// rebuilt, and gives it back checked. The editor sends it empty on every node, which is no
// proposal. The refusing gate refuses one that is set.
func (g *gate) takeNodeProposal(n *Node) (map[string]any, error) {
	v, set := n.Attrs[AttrProposal]
	if !set || v == nil {
		return nil, nil
	}
	if !g.working || n.Type == TypeDoc || n.Type == TypeText {
		return nil, errors.New("a proposal can only be kept in the text people are still working on")
	}
	in, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("a proposal on a block must be an object")
	}
	out, id, err := cleanNodeProposal(n.Type, in)
	if err != nil {
		return nil, err
	}
	g.seen(id)
	return out, nil
}

// cleanNodeProposal rebuilds the proposal on a node of nodeType from what was sent, and gives its id.
func cleanNodeProposal(nodeType string, in map[string]any) (map[string]any, string, error) {
	change, _ := in["change"].(string)
	if !slices.Contains(nodeChanges, change) {
		return nil, "", errors.New("a proposal on a block says insert, delete, attrs, split or join")
	}
	id, by, err := idAndAuthor(in)
	if err != nil {
		return nil, "", err
	}
	out := map[string]any{"change": change, "id": id, "by": by}
	if change != ChangeAttrs {
		return out, id, nil
	}
	was, err := cleanWasAttrs(nodeType, in["was"])
	if err != nil {
		return nil, "", err
	}
	out["was"] = was
	return out, id, nil
}

// idAndAuthor reads the id of a proposal and the id of the person who made it.
func idAndAuthor(attrs map[string]any) (id, by string, err error) {
	if id, err = canonicalID(attrs["id"], "id"); err != nil {
		return "", "", err
	}
	by, err = canonicalID(attrs["by"], "author")
	return id, by, err
}

// cleanWasAttrs checks the settings a node had before a change of settings: they pass the
// cleaner of the type they belong to, which is the node's own, or paragraph or heading for a
// text block that changed between the two.
func cleanWasAttrs(nodeType string, v any) (map[string]any, error) {
	in, _ := v.(map[string]any)
	wasType := nodeType
	if t, set := in["type"]; set {
		s, _ := t.(string)
		if !slices.Contains(breakBlocks, s) || !slices.Contains(breakBlocks, nodeType) {
			return nil, errors.New("only a paragraph and a heading can be proposed to change into each other")
		}
		wasType = s
	}
	attrs, _ := in["attrs"].(map[string]any)
	clean := map[string]any{}
	if cleaner, ok := attrCleaners[wasType]; ok {
		if err := cleaner(attrs, clean); err != nil {
			return nil, err
		}
	}
	out := map[string]any{"attrs": clean}
	if wasType != nodeType {
		out["type"] = wasType
	}
	return out, nil
}

// nodeProposal reads the proposal on a node, as the gate wrote it.
func nodeProposal(n Node) (change, id string, ok bool) {
	p, _ := n.Attrs[AttrProposal].(map[string]any)
	change, _ = p["change"].(string)
	id, _ = p["id"].(string)
	return change, id, change != "" && id != ""
}

// cleanBreakProposal holds a proposed paragraph break, and one proposed to go, to a paragraph or a
// heading. On the first block of its parent the proposal says nothing any more, because the block
// before it went, so it is left out: refusing would refuse the whole text of everyone editing.
func cleanBreakProposal(n *Node, index int) error {
	change, _, ok := nodeProposal(*n)
	if !ok || (change != ChangeSplit && change != ChangeJoin) {
		return nil
	}
	if !slices.Contains(breakBlocks, n.Type) {
		return errors.New("a paragraph break can only be proposed between two paragraphs or headings")
	}
	if index == 0 {
		delete(n.Attrs, AttrProposal)
		if len(n.Attrs) == 0 {
			n.Attrs = nil
		}
	}
	return nil
}

// HasProposals reports whether a document holds any proposal.
func HasProposals(n Node) bool {
	found := false
	Walk(n, func(c Node) {
		if _, _, ok := nodeProposal(c); ok || hasProposalMark(c.Marks) {
			found = true
		}
	})
	return found
}

// Kinds of proposal, as the index of a page lists them (spec 105, section 4.6).
const (
	KindInsert    = "insert"
	KindDelete    = "delete"
	KindReplace   = "replace"
	KindFormat    = "format"
	KindAttrs     = "attrs"
	KindStructure = "structure"
	KindMove      = "move"
)

// maxExcerptRunes is how much of what a proposal removes and adds the index keeps.
const maxExcerptRunes = 300

// Proposal is one proposal as the text holds it.
type Proposal struct {
	ID     uuid.UUID
	By     uuid.UUID
	Kind   string
	Before string
	After  string
}

// proposalParts gathers what one proposal does, across the places of the text that carry it.
type proposalParts struct {
	by                               string
	textIn, textOut, nodeIn, nodeOut bool
	format, attrs, structure         bool
	before, after                    strings.Builder
}

// adds and removes say whether a proposal brings content in or takes it away.
func (p *proposalParts) adds() bool    { return p.textIn || p.nodeIn }
func (p *proposalParts) removes() bool { return p.textOut || p.nodeOut }

func (p *proposalParts) kind() string {
	switch {
	case p.nodeIn && p.nodeOut:
		return KindMove
	case p.adds() && p.removes():
		return KindReplace
	case p.adds():
		return KindInsert
	case p.removes():
		return KindDelete
	case p.format:
		return KindFormat
	case p.attrs:
		return KindAttrs
	}
	return KindStructure
}

func excerpt(b *strings.Builder) string {
	s := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(s) <= maxExcerptRunes {
		return s
	}
	return string([]rune(s)[:maxExcerptRunes])
}

// proposalCollector gathers the proposals of a text, in the order of the text.
type proposalCollector struct {
	parts map[string]*proposalParts
	order []string
}

func (c *proposalCollector) part(id, by string) *proposalParts {
	p, ok := c.parts[id]
	if !ok {
		p = &proposalParts{by: by}
		c.parts[id] = p
		c.order = append(c.order, id)
	}
	return p
}

// node notes the proposal on a node that is not text.
func (c *proposalCollector) node(n Node) {
	change, id, ok := nodeProposal(n)
	if !ok {
		return
	}
	by, _ := n.Attrs[AttrProposal].(map[string]any)["by"].(string)
	p := c.part(id, by)
	switch change {
	case ChangeInsert:
		p.nodeIn = true
		p.after.WriteString(BlockText(n) + " ")
	case ChangeDelete:
		p.nodeOut = true
		p.before.WriteString(BlockText(n) + " ")
	case ChangeAttrs:
		p.attrs = true
	default:
		p.structure = true
	}
}

// text notes the proposal marks of a text.
func (c *proposalCollector) text(n Node) {
	for _, m := range n.Marks {
		if !slices.Contains(proposalMarks, m.Type) {
			continue
		}
		id, _ := m.Attrs["id"].(string)
		by, _ := m.Attrs["by"].(string)
		p := c.part(id, by)
		switch m.Type {
		case MarkProposedInsertion:
			p.textIn = true
			p.after.WriteString(n.Text)
		case MarkProposedDeletion:
			p.textOut = true
			p.before.WriteString(n.Text)
		default:
			p.format = true
			p.after.WriteString(n.Text)
		}
	}
}

// Proposals lists the proposals a document holds, in the order of the text, each once. A
// document that passed the working gate has only well-formed ones.
func Proposals(n Node) []Proposal {
	c := proposalCollector{parts: map[string]*proposalParts{}}
	Walk(n, func(child Node) {
		c.node(child)
		c.text(child)
	})
	out := make([]Proposal, 0, len(c.order))
	for _, id := range c.order {
		p := c.parts[id]
		proposalID, errID := uuid.Parse(id)
		by, errBy := uuid.Parse(p.by)
		if errID != nil || errBy != nil {
			continue // the working gate lets no such proposal through
		}
		out = append(out, Proposal{ID: proposalID, By: by, Kind: p.kind(), Before: excerpt(&p.before), After: excerpt(&p.after)})
	}
	return out
}
