// SPDX-License-Identifier: Apache-2.0

package document

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
)

// Outcome is what happens to one proposal.
type Outcome int

// The outcomes of a proposal. Open leaves it as it is.
const (
	Open Outcome = iota
	Accept
	Reject
)

// Decider says what happens to the proposal with an id.
type Decider func(id string) Outcome

// AcceptAll and RejectAll decide every proposal the same way.
var (
	AcceptAll Decider = func(string) Outcome { return Accept }
	RejectAll Decider = func(string) Outcome { return Reject }
)

// Containers that cannot stand empty: when deciding takes their last child, they go with it.
var needsAChild = []string{TypeBulletList, TypeOrderedList, TypeTaskList, TypeListItem, TypeTaskItem, TypeBlockquote,
	TypeTable, TypeTableRow, TypePanel, TypeExpand, TypeColumn, TypeSpotlight, TypeConditional, TypeExcerpt}

// startsWithParagraph are the containers whose first child must be a paragraph.
var startsWithParagraph = []string{TypeListItem, TypeTaskItem}

// cells keep an empty paragraph rather than go.
var cells = []string{TypeTableCell, TypeTableHeader}

// Decide accepts and rejects proposals (spec 105, section 2.5): first the marks on text, then the
// settings of nodes, then what goes, then the paragraph breaks that go. The editor's resolver
// keeps the same order, and both are held to the cases in testdata/proposals.
func Decide(n Node, decide Decider) Node {
	n = cloneNode(n)
	decideText(&n, decide)
	decideNodeSettings(&n, decide)
	removeDecided(&n, decide)
	joinDecided(&n, decide)
	return n
}

// WithoutProposals is the text readers would get: every open proposal left out.
func WithoutProposals(n Node) Node { return Decide(n, RejectAll) }

func cloneNode(n Node) Node {
	raw, err := json.Marshal(n)
	if err != nil {
		return n // a node of the gate always encodes
	}
	var out Node
	if json.Unmarshal(raw, &out) != nil {
		return n
	}
	return out
}

// textGoes says whether a decision takes the words of a text away.
func textGoes(m Mark, outcome Outcome) bool {
	return (m.Type == MarkProposedInsertion && outcome == Reject) || (m.Type == MarkProposedDeletion && outcome == Accept)
}

func markID(m Mark) string {
	id, _ := m.Attrs["id"].(string)
	return id
}

// wasMarks reads what a formatting proposal remembers.
func wasMarks(m Mark) []Mark {
	list, _ := m.Attrs["was"].([]any)
	out := make([]Mark, 0, len(list))
	for _, item := range list {
		raw, err := json.Marshal(item)
		if err != nil {
			continue
		}
		var restored Mark
		if json.Unmarshal(raw, &restored) == nil {
			out = append(out, restored)
		}
	}
	return out
}

// decideMarks gives the marks of one text after the decisions, or false when its words go.
func decideMarks(marks []Mark, decide Decider) ([]Mark, bool) {
	var plain, proposals []Mark
	for _, m := range marks {
		if slices.Contains(proposalMarks, m.Type) {
			proposals = append(proposals, m)
		} else {
			plain = append(plain, m)
		}
	}
	var open []Mark
	for _, m := range proposals {
		outcome := decide(markID(m))
		switch {
		case outcome == Open:
			open = append(open, m)
		case textGoes(m, outcome):
			return nil, false
		case m.Type == MarkProposedFormat && outcome == Reject:
			plain = wasMarks(m)
		}
	}
	plain = append(plain, open...)
	if len(plain) == 0 {
		return nil, true
	}
	return plain, true
}

// decideText applies the decisions on the marks of every text, and joins what is the same again.
func decideText(n *Node, decide Decider) {
	if len(n.Content) == 0 {
		return
	}
	kept := make([]Node, 0, len(n.Content))
	for _, c := range n.Content {
		if c.Type != TypeText {
			decideText(&c, decide)
			kept = append(kept, c)
			continue
		}
		marks, stays := decideMarks(c.Marks, decide)
		if !stays {
			continue
		}
		c.Marks = marks
		kept = append(kept, c)
	}
	n.Content = joinTexts(kept)
}

// markSet is a mark set written one way, whatever the order of its marks.
func markSet(marks []Mark) string {
	parts := make([]string, 0, len(marks))
	for _, m := range marks {
		raw, _ := json.Marshal(markJSON(m))
		parts = append(parts, string(raw))
	}
	sort.Strings(parts)
	return strings.Join(parts, "\x00")
}

// joinTexts joins neighbouring texts with the same marks in any order, as the editor does: it keeps marks as a set.
func joinTexts(nodes []Node) []Node {
	out := make([]Node, 0, len(nodes))
	for _, c := range nodes {
		last := len(out) - 1
		if c.Type == TypeText && last >= 0 && out[last].Type == TypeText && markSet(out[last].Marks) == markSet(c.Marks) {
			out[last].Text += c.Text
			continue
		}
		out = append(out, c)
	}
	return out
}

// keepsNode says whether a decided proposal on a node leaves the node where it is.
func keepsNode(change string, outcome Outcome) bool {
	switch change {
	case ChangeInsert:
		return outcome == Accept
	case ChangeDelete:
		return outcome == Reject
	case ChangeSplit:
		return outcome == Accept
	case ChangeJoin:
		return outcome == Reject
	}
	return true
}

// decideNodeSettings ends every decided proposal that leaves its node in place, and gives back the
// settings a rejected change of settings took.
func decideNodeSettings(n *Node, decide Decider) {
	if change, id, ok := nodeProposal(*n); ok {
		if outcome := decide(id); outcome != Open && keepsNode(change, outcome) {
			if change == ChangeAttrs && outcome == Reject {
				restoreSettings(n)
			} else {
				delete(n.Attrs, AttrProposal)
			}
			if len(n.Attrs) == 0 {
				n.Attrs = nil
			}
		}
	}
	for i := range n.Content {
		decideNodeSettings(&n.Content[i], decide)
	}
}

func restoreSettings(n *Node) {
	p, _ := n.Attrs[AttrProposal].(map[string]any)
	was, _ := p["was"].(map[string]any)
	if t, ok := was["type"].(string); ok && t != "" {
		n.Type = t
	}
	attrs, _ := was["attrs"].(map[string]any)
	n.Attrs = map[string]any{}
	for k, v := range attrs {
		n.Attrs[k] = v
	}
}

// goes says whether a decision takes a node away.
func goes(c Node, decide Decider) bool {
	change, id, ok := nodeProposal(c)
	if !ok {
		return false
	}
	outcome := decide(id)
	return (change == ChangeInsert && outcome == Reject) || (change == ChangeDelete && outcome == Accept)
}

// removal is what a container asks of its parent after deciding.
type removal int

const (
	stays removal = iota
	removeMe
	unwrapMe
)

// removeDecided takes away the nodes a decision takes, and repairs each container so that it
// still holds what it needs.
func removeDecided(n *Node, decide Decider) removal {
	if len(n.Content) == 0 {
		return stays
	}
	lost := false
	kept := make([]Node, 0, len(n.Content))
	for _, c := range n.Content {
		if goes(c, decide) {
			lost = true
			continue
		}
		switch removeDecided(&c, decide) {
		case removeMe:
			lost = true
		case unwrapMe:
			lost = true
			kept = append(kept, c.Content[0].Content...)
		default:
			kept = append(kept, c)
		}
	}
	n.Content = joinTexts(kept)
	if !lost {
		return stays
	}
	return repair(n)
}

// repair keeps a container that lost children within what it needs (spec 105, section 4.4).
func repair(n *Node) removal {
	if len(n.Content) == 0 {
		return repairEmpty(n)
	}
	if n.Type == TypeColumns && len(n.Content) == 1 {
		return unwrapMe
	}
	if slices.Contains(startsWithParagraph, n.Type) && n.Content[0].Type != TypeParagraph {
		n.Content = append([]Node{{Type: TypeParagraph}}, n.Content...)
	}
	return stays
}

// repairEmpty keeps an empty cell or page with an empty paragraph, and takes away any other
// container that cannot stand empty.
func repairEmpty(n *Node) removal {
	if slices.Contains(cells, n.Type) || n.Type == TypeDoc {
		n.Content = []Node{{Type: TypeParagraph}}
		return stays
	}
	if slices.Contains(needsAChild, n.Type) || n.Type == TypeColumns {
		return removeMe
	}
	return stays
}

// breakGoes says whether a decision takes away the paragraph break before a block.
func breakGoes(c Node, decide Decider) bool {
	change, id, ok := nodeProposal(c)
	if !ok {
		return false
	}
	outcome := decide(id)
	return (change == ChangeSplit && outcome == Reject) || (change == ChangeJoin && outcome == Accept)
}

// joinDecided takes away the paragraph breaks a decision takes: a block joins the one before it
// when both are paragraphs or headings, and otherwise only loses its proposal.
func joinDecided(n *Node, decide Decider) {
	if len(n.Content) == 0 {
		return
	}
	kept := make([]Node, 0, len(n.Content))
	for _, c := range n.Content {
		joinDecided(&c, decide)
		if !breakGoes(c, decide) {
			kept = append(kept, c)
			continue
		}
		last := len(kept) - 1
		if last >= 0 && slices.Contains(breakBlocks, kept[last].Type) && slices.Contains(breakBlocks, c.Type) {
			kept[last].Content = joinTexts(append(kept[last].Content, c.Content...))
			continue
		}
		delete(c.Attrs, AttrProposal)
		if len(c.Attrs) == 0 {
			c.Attrs = nil
		}
		kept = append(kept, c)
	}
	n.Content = kept
}
