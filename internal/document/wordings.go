// SPDX-License-Identifier: Apache-2.0

package document

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/google/uuid"
)

// Wordings gives, for each proposal of a text, a fingerprint of everything it would do: its words in
// full, their formatting, and the blocks and settings it changes. Two texts that hold a proposal with
// one fingerprint propose the same; the excerpts of Proposals are cut and cannot say that.
func Wordings(n Node) (map[uuid.UUID]string, error) {
	c := wordingCollector{parts: map[string][]byte{}}
	Walk(n, c.visit)
	return c.fingerprints()
}

// fingerprints gives one sum for each proposal.
func (c *wordingCollector) fingerprints() (map[uuid.UUID]string, error) {
	if c.err != nil {
		return nil, c.err
	}
	out := make(map[uuid.UUID]string, len(c.parts))
	for id, parts := range c.parts {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(parts)
		out[parsed] = hex.EncodeToString(sum[:])
	}
	return out, nil
}

// wordingCollector adds up what each proposal does, in the order of the text.
type wordingCollector struct {
	parts map[string][]byte
	err   error
}

func (c *wordingCollector) visit(n Node) {
	if _, id, ok := nodeProposal(n); ok {
		c.add(id, proposedPart(n))
	}
	for _, m := range n.Marks {
		if id, ok := m.Attrs["id"].(string); ok && hasProposalMark([]Mark{m}) {
			c.add(id, n)
		}
	}
}

// proposedPart is what of a node its proposal is about: all of it when it comes or goes, its settings
// when those change, and nothing but the kind of change for a paragraph break.
func proposedPart(n Node) Node {
	switch change, _, _ := nodeProposal(n); change {
	case ChangeInsert, ChangeDelete:
		return n
	case ChangeAttrs:
		return Node{Type: n.Type, Attrs: n.Attrs}
	}
	return Node{Attrs: map[string]any{AttrProposal: n.Attrs[AttrProposal]}}
}

func (c *wordingCollector) add(id string, part Node) {
	raw, err := json.Marshal(part)
	if err != nil {
		c.err = err
		return
	}
	c.parts[id] = append(c.parts[id], raw...)
}

// Surroundings gives, for each proposal of a text, a fingerprint of the blocks around it: the block
// that holds its words, and for a block that itself comes, goes or changes, that block and the one
// before it. The same words in another sentence have another one. A first block that comes or goes has
// none before it, so moving it to another first place is not seen.
func Surroundings(n Node) (map[uuid.UUID]string, error) {
	c := surroundingCollector{wordingCollector{parts: map[string][]byte{}}}
	Walk(n, c.visit)
	return c.fingerprints()
}

// surroundingCollector adds up the blocks around each proposal, in the order of the text.
type surroundingCollector struct{ wordingCollector }

func (c *surroundingCollector) visit(parent Node) {
	inWords := map[string]bool{}
	for i, child := range parent.Content {
		if _, id, ok := nodeProposal(child); ok {
			c.add(id, Node{Content: parent.Content[max(i-1, 0) : i+1]})
		}
		for _, m := range child.Marks {
			if id, ok := m.Attrs["id"].(string); ok && hasProposalMark([]Mark{m}) {
				inWords[id] = true
			}
		}
	}
	if len(inWords) == 0 {
		return
	}
	// The sum stands for the block: a block with many proposals would be written out for each.
	raw, err := json.Marshal(parent)
	if err != nil {
		c.err = err
		return
	}
	sum := sha256.Sum256(raw)
	for id := range inWords {
		c.parts[id] = append(c.parts[id], sum[:]...)
	}
}
