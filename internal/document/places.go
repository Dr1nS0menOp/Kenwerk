// SPDX-License-Identifier: Apache-2.0

package document

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
)

// Surroundings gives, for each named proposal that a text holds, a fingerprint of the blocks around it
// and of its place: the block that holds its words, and for a block that itself comes, goes or changes,
// that block and the one before it. The same words in another sentence have another one. A place is told
// by the words near it and not by a number of the page, so typing elsewhere does not move it. A whole
// line that moves under other words, or under an equal heading elsewhere, therefore stays the same.
//
// The text is read once, and of what is near a proposal only a sum is kept: many proposals in a long
// text would otherwise each keep all of it.
func Surroundings(n Node, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	c := placeCollector{wordingCollector: wordingCollector{parts: map[string][]byte{}}, named: map[string]bool{},
		seen: map[string]int{}, rows: map[string]int{}}
	for _, id := range ids {
		c.named[id.String()] = true
	}
	c.children(n, cell{})
	return c.fingerprints()
}

// placeCollector reads a text in its order and adds what is around the named proposals. All words it
// holds are sums, and "" stands for none.
type placeCollector struct {
	wordingCollector
	named map[string]bool
	// seen counts the blocks so far by their words, and rows the rows of tables by the words that start
	// them, which tells two places with the same words near them apart.
	seen, rows map[string]int
	// heading is the last heading, before the last block with words, and empty how many blocks without
	// words came after that one.
	heading, before string
	empty           int
}

// cell is where a block stands in a table: the words that start its row and its column, the number of
// the column from 1, and how many rows before it start the same. It is empty outside a table.
type cell struct {
	row, column string
	number, nth int
}

func (c *placeCollector) children(n Node, at cell) {
	for i := range n.Content {
		c.child(n, i, at)
	}
}

func (c *placeCollector) child(parent Node, i int, at cell) {
	n := parent.Content[i]
	if _, id, ok := nodeProposal(n); ok && c.named[id] {
		c.addSum(id, parent.Content[max(i-1, 0):i+1])
		c.place(id, "", at)
	}
	switch {
	case n.Type == TypeTable:
		c.table(n)
	case holdsWords(n):
		c.block(n, at)
	default:
		c.children(n, at)
	}
}

func (c *placeCollector) table(n Node) {
	var columns []string
	for i, row := range n.Content {
		if _, id, ok := nodeProposal(row); ok && c.named[id] {
			c.addSum(id, n.Content[max(i-1, 0):i+1])
			c.place(id, "", cell{})
		}
		start, nth := "", 0
		for j, one := range row.Content {
			if j == 0 {
				bare := c.words(one, withoutProposals)
				nth = c.rows[bare]
				c.rows[bare]++
			}
			if i == 0 {
				columns = append(columns, c.words(one, withProposals))
			}
			at := cell{row: start, number: j + 1, nth: nth}
			if i > 0 && j < len(columns) {
				at.column = columns[j]
			}
			c.before, c.empty = start, 0 // what stands beside or above a cell is not before its words
			c.child(row, j, at)
			if j == 0 {
				start = c.words(one, withProposals)
			}
		}
	}
}

// block adds the block and the place of each proposal in its words. The place is told by the rest of
// the words.
func (c *placeCollector) block(n Node, at cell) {
	inWords := map[string]bool{}
	for _, child := range n.Content {
		for _, id := range proposalsOn(child) {
			if c.named[id] {
				inWords[id] = true
			}
		}
	}
	words, rest := c.words(n, withProposals), c.words(n, withoutProposals)
	if len(inWords) > 0 {
		whole := c.sumOf(n)
		for id := range inWords {
			c.parts[id] = append(c.parts[id], whole...)
			c.place(id, rest, at)
		}
	}
	if words == "" {
		c.empty++
		return
	}
	c.seen[words]++
	if rest != "" && rest != words {
		c.seen[rest]++
	}
	c.before, c.empty = words, 0
	if n.Type == TypeHeading {
		c.heading = words
	}
}

// place adds where a proposal stands. rest is what its block says without proposals. When that is
// nothing, the last words before it tell the place, which in a table are those that start the row.
func (c *placeCollector) place(id, rest string, at cell) {
	near, empty := rest, 0
	if near == "" {
		near, empty = c.before, c.empty
	}
	c.add(id, Node{Attrs: map[string]any{"near": near, "seen": c.seen[near], "empty": empty, "heading": c.heading,
		"row": at.row, "column": at.column, "number": at.number, "nth": at.nth}})
}

func (c *placeCollector) addSum(id string, part any) {
	c.parts[id] = append(c.parts[id], c.sumOf(part)...)
}

// sumOf is a sum of fixed size of a part of the text, with everything it holds.
func (c *placeCollector) sumOf(part any) string {
	raw, err := json.Marshal(part)
	if err != nil {
		c.err = err
		return ""
	}
	return sumOfWords(string(raw))
}

func sumOfWords(words string) string {
	sum := sha256.Sum256([]byte(words))
	return hex.EncodeToString(sum[:])
}

// wordChoice says whether the words of a block count with those that are proposed in it.
type wordChoice string

const (
	withProposals    wordChoice = "with"
	withoutProposals wordChoice = "without"
)

// words is a sum of the words of a node, with what is no text in them written out, or "" for none.
func (c *placeCollector) words(n Node, choice wordChoice) string {
	var b strings.Builder
	c.write(&b, n, choice)
	if b.Len() == 0 {
		return ""
	}
	return sumOfWords(b.String())
}

func (c *placeCollector) write(b *strings.Builder, n Node, choice wordChoice) {
	for _, child := range n.Content {
		switch {
		case choice == withoutProposals && len(proposalsOn(child)) > 0:
		case child.Type == TypeText:
			b.WriteString(child.Text)
		case len(child.Content) > 0:
			c.write(b, child, choice)
		case !holdsWords(child):
			raw, err := json.Marshal(child)
			if err != nil {
				c.err = err
			}
			b.Write(raw)
		}
	}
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
