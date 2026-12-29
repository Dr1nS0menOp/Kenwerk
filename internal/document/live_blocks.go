// SPDX-License-Identifier: Apache-2.0

package document

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// LiveBlockLanguage is the language of the code block that stands for a live block in Markdown,
// for a reader who writes the text back (spec 096, D78). The code holds the kind and the settings
// of the block as JSON, and never what it shows: that would become fixed text.
const LiveBlockLanguage = "kenwerk-block"

// liveBlockInCell starts the code that stands for a live block in a cell of a table, where
// Markdown has no blocks.
const liveBlockInCell = LiveBlockLanguage + " "

// LiveBlocks lists the live blocks of a document, in the order of its text.
func LiveBlocks(doc Node) []Node {
	var out []Node
	Walk(doc, func(n Node) {
		if n.Type == TypeDynamic {
			out = append(out, n)
		}
	})
	return out
}

// LiveBlocksAsCode puts code that names each live block in its place.
func LiveBlocksAsCode(doc Node) Node { return liveAsCode(doc, false) }

func liveAsCode(n Node, inCell bool) Node {
	switch {
	case n.Type == TypeDynamic:
		return liveBlockCode(n, inCell)
	case n.Type == TypeCodeBlock:
		return typedCode(n, inCell)
	case inCell && looksLive(n):
		n.Text = withSpace(n.Text)
		return n
	case len(n.Content) == 0:
		return n
	}
	inCell = inCell || n.Type == TypeTableCell || n.Type == TypeTableHeader
	content := make([]Node, len(n.Content))
	for i, child := range n.Content {
		content[i] = liveAsCode(child, inCell)
	}
	n.Content = content
	return n
}

// typedCode keeps code that a person wrote as code, also in the language of live blocks. In a cell it
// has no language, and each of its lines becomes a piece of code.
func typedCode(n Node, inCell bool) Node {
	if n.Attrs["language"] == LiveBlockLanguage {
		n.Attrs = nil
	}
	if !inCell || len(n.Content) == 0 {
		return n
	}
	lines := strings.Split(BlockText(n), "\n")
	for i, line := range lines {
		if typedLive.MatchString(line) {
			lines[i] = withSpace(line)
		}
	}
	n.Content = textNode(strings.Join(lines, "\n"), nil)
	return n
}

// withSpace adds the space that tells typed code from a live block.
func withSpace(code string) string { return liveBlockInCell + code[len(LiveBlockLanguage):] }

func liveBlockCode(n Node, inCell bool) Node {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(n.Attrs); err != nil {
		return n // attributes come from JSON, so this cannot happen; the block is then written as before
	}
	code := strings.TrimSpace(b.String())
	if inCell {
		code = liveBlockInCell + code
	}
	return Node{Type: TypeCodeBlock, Attrs: map[string]any{"language": LiveBlockLanguage}, Content: textNode(code, nil)}
}

// LiveBlocksFromCode turns the code that stands for live blocks back into those blocks, and says
// what it could not turn back. A button that starts a rule comes back only when the text before
// had a button for that rule: an assistant adds no buttons.
func LiveBlocksFromCode(doc, before Node) (Node, []string) {
	r := &liveReader{}
	for _, n := range LiveBlocks(before) {
		if n.Attrs["kind"] == KindRuleButton {
			r.rules = append(r.rules, ruleOf(n))
		}
	}
	return r.read(doc), r.warnings
}

type liveReader struct {
	rules    []string
	warnings []string
}

func (r *liveReader) read(n Node) Node {
	if len(n.Content) == 0 {
		return n
	}
	inCell := n.Type == TypeTableCell || n.Type == TypeTableHeader
	content := make([]Node, 0, len(n.Content))
	for _, child := range n.Content {
		switch {
		case child.Type == TypeCodeBlock && child.Attrs["language"] == LiveBlockLanguage:
			content = append(content, r.block(BlockText(child), child))
		case inCell && child.Type == TypeParagraph:
			content = append(content, r.cellLines(child)...)
		default:
			content = append(content, r.read(child))
		}
	}
	n.Content = content
	return n
}

// cellLines takes the live blocks out of the lines of a cell, which reads as one paragraph.
func (r *liveReader) cellLines(paragraph Node) []Node {
	line, holdsLive := make([]Node, len(paragraph.Content)), false
	for i, n := range paragraph.Content {
		switch {
		case isLiveCode(n):
			n, holdsLive = r.block(strings.TrimPrefix(n.Text, liveBlockInCell), n), true
		case looksLive(n):
			n.Text = LiveBlockLanguage + n.Text[len(liveBlockInCell):]
		}
		line[i] = n
	}
	if !holdsLive {
		paragraph.Content = line
		return []Node{paragraph}
	}
	return blocksOfLines(line)
}

// typedLive is code that reads as a live block of a cell, or would with a space less.
var typedLive = regexp.MustCompile(`^` + LiveBlockLanguage + ` +\{`)

// looksLive says whether a person typed code that a cell would take for a live block. It is written
// with one more space, and loses that when it is read back.
func looksLive(n Node) bool {
	_, code := hasMark(n, MarkCode)
	return code && typedLive.MatchString(n.Text)
}

func isLiveCode(n Node) bool {
	_, code := hasMark(n, MarkCode)
	return code && strings.HasPrefix(n.Text, liveBlockInCell+"{")
}

// block reads one live block. Without one that may stand here, it answers the code itself.
func (r *liveReader) block(code string, asCode Node) Node {
	var given struct {
		Kind     string         `json:"kind"`
		Settings map[string]any `json:"settings"`
		Width    string         `json:"width"`
	}
	if err := json.Unmarshal([]byte(code), &given); err != nil || !IsDynamicKind(given.Kind) {
		r.warnings = append(r.warnings, "A "+LiveBlockLanguage+" block does not name a kind of live block, so it stays code.")
		return asCode
	}
	attrs := map[string]any{}
	if err := cleanDynamic(map[string]any{"kind": given.Kind, "settings": given.Settings, "width": given.Width}, attrs); err != nil {
		r.warnings = append(r.warnings, "A live block was not taken: "+err.Error()+". It stays code.")
		return asCode
	}
	block := Node{Type: TypeDynamic, Attrs: attrs}
	if given.Kind == KindRuleButton && !slices.Contains(r.rules, ruleOf(block)) {
		r.warnings = append(r.warnings, "A button that starts a rule can only be added in the editor, so it stays code.")
		return asCode
	}
	kept, _ := attrs["settings"].(map[string]any)
	if len(kept) < len(given.Settings) {
		r.warnings = append(r.warnings, "The live block "+given.Kind+" has settings it does not know or with a value it cannot have; they were left out.")
	}
	return block
}

func ruleOf(button Node) string {
	settings, _ := button.Attrs["settings"].(map[string]any)
	rule, _ := settings["rule"].(string)
	return rule
}
