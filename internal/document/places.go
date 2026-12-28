// SPDX-License-Identifier: Apache-2.0

package document

import (
	"encoding/json"
	"strings"
)

// placeCollector reads a text in its order and adds, for each proposal, the place it stands in. A place
// is told by the words near it and not by a number of the page, so typing elsewhere does not move it.
type placeCollector struct {
	*wordingCollector
	// seen counts the blocks so far by their words, which tells two places with the same words near
	// them apart.
	seen map[string]int
	// heading is the last heading, before the last block with words, and empty how many blocks without
	// words came after that one.
	heading, before string
	empty           int
}

// cell is where a block stands in a table: the words that start its row and its column, and the number
// of the column from 1. It is empty outside a table.
type cell struct {
	row, column string
	number      int
}

func (c *placeCollector) read(n Node, at cell) {
	if _, id, ok := nodeProposal(n); ok {
		c.place(id, "", at)
	}
	switch {
	case n.Type == TypeTable:
		c.table(n)
	case holdsWords(n):
		c.block(n, at)
	default:
		for _, child := range n.Content {
			c.read(child, at)
		}
	}
}

func (c *placeCollector) table(n Node) {
	var columns []string
	for i, row := range n.Content {
		if _, id, ok := nodeProposal(row); ok {
			c.place(id, "", cell{})
		}
		start := ""
		for j, one := range row.Content {
			at := cell{row: start, number: j + 1}
			if i == 0 {
				columns = append(columns, c.words(one))
			} else if j < len(columns) {
				at.column = columns[j]
			}
			if j == 0 {
				start = c.words(one)
			} else if start != "" {
				c.before, c.empty = start, 0 // the start of the row says more than the cell beside it
			}
			c.read(one, at)
		}
	}
}

// block adds the place of each proposal in the words of a block, told by the rest of its words.
func (c *placeCollector) block(n Node, at cell) {
	placed := map[string]bool{}
	for _, child := range n.Content {
		for _, id := range proposalsOn(child) {
			if !placed[id] {
				placed[id] = true
				c.place(id, c.wordsWithout(n, id), at)
			}
		}
	}
	words := c.words(n)
	if words == "" {
		c.empty++
		return
	}
	c.seen[words]++
	c.before, c.empty = words, 0
	if n.Type == TypeHeading {
		c.heading = words
	}
}

// place adds where a proposal stands. rest is what its block says without it. When that is nothing, the
// last words before it tell the place, which in a table are those that start the row.
func (c *placeCollector) place(id, rest string, at cell) {
	near, empty := rest, 0
	if near == "" {
		near, empty = c.before, c.empty
	}
	c.add(id, Node{Attrs: map[string]any{"near": near, "seen": c.seen[near], "empty": empty, "heading": c.heading,
		"row": at.row, "column": at.column, "number": at.number}})
}

// words are the words of a node, with what is no text in them written out.
func (c *placeCollector) words(n Node) string { return c.wordsWithout(n, "") }

func (c *placeCollector) wordsWithout(n Node, id string) string {
	var b strings.Builder
	for _, child := range n.Content {
		switch {
		case id != "" && contains(proposalsOn(child), id):
		case child.Type == TypeText:
			b.WriteString(child.Text)
		case contains(inlineTypes, child.Type) || !holdsWords(child) && len(child.Content) == 0:
			raw, err := json.Marshal(child)
			if err != nil {
				c.err = err
			}
			b.Write(raw)
		default:
			b.WriteString(c.wordsWithout(child, id))
		}
	}
	return b.String()
}

// holdsWords says whether a node is a block of words, also when it has none.
func holdsWords(n Node) bool {
	return n.Type == TypeParagraph || n.Type == TypeHeading || n.Type == TypeCodeBlock ||
		len(n.Content) > 0 && contains(inlineTypes, n.Content[0].Type)
}

// proposalsOn are the proposals that the marks of a node belong to.
func proposalsOn(n Node) []string {
	var ids []string
	for _, m := range n.Marks {
		if id, ok := m.Attrs["id"].(string); ok && hasProposalMark([]Mark{m}) {
			ids = append(ids, id)
		}
	}
	return ids
}
