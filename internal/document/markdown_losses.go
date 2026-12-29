// SPDX-License-Identifier: Apache-2.0

package document

import "slices"

// feature is something a document can hold that Markdown has no notation for.
type feature struct {
	// what names it in the plural, for a person or an assistant.
	what string
	// count is how many of it one node holds itself, without its children.
	count func(Node) int
	// kept says that our Markdown still carries it, so writing the text back loses nothing. It
	// can go all the same when whoever writes the text leaves it out.
	kept bool
}

func ofType(types ...string) func(Node) int {
	return func(n Node) int { return oneIf(slices.Contains(types, n.Type)) }
}

func withMarks(types ...string) func(Node) int {
	return func(n Node) int {
		return oneIf(slices.ContainsFunc(n.Marks, func(m Mark) bool { return slices.Contains(types, m.Type) }))
	}
}

func oneIf(holds bool) int {
	if holds {
		return 1
	}
	return 0
}

// lookAttrs are the attributes that only say how a block looks.
var lookAttrs = []string{"align", "indent", "dir", "size", "width", "wrap", "border", "href", "stretch", "numbered", "flexible",
	"background", "colwidth", "title", "line_numbers", "folded", "line_start", "display"}

// lookedAfter are the types whose lookAttrs Markdown drops while it keeps the block itself.
var lookedAfter = []string{TypeParagraph, TypeHeading, TypeImage, TypeTable, TypeTableCell, TypeTableHeader, TypeCodeBlock, TypeFile}

func hasLook(n Node) int {
	return oneIf(slices.Contains(lookedAfter, n.Type) && slices.ContainsFunc(lookAttrs, func(key string) bool { return n.Attrs[key] != nil }))
}

// oddHeaders counts what differs from the one row of header cells at the top that Markdown knows.
func oddHeaders(n Node) int {
	if n.Type != TypeTable {
		return 0
	}
	odd := 0
	for i, row := range n.Content {
		for _, cell := range row.Content {
			odd += oneIf((cell.Type == TypeTableHeader) != (i == 0))
		}
	}
	return odd
}

const mergedTableCells = "merged table cells"

func mergedCells(n Node) int {
	if n.Type != TypeTable {
		return 0
	}
	return mergesOf(n)
}

// plainInCell are the blocks that Markdown carries, but not in a cell: there only their words stay.
var plainInCell = []string{TypeHeading, TypeBulletList, TypeOrderedList, TypeTaskList, TypeBlockquote, TypePanel, TypeCodeBlock,
	TypeHorizontalRule, TypeTable}

// lostInCell counts the blocks of a cell that become words on its one line, and each paragraph that
// becomes one with the paragraph before it.
func lostInCell(n Node) int {
	if n.Type != TypeTableCell && n.Type != TypeTableHeader {
		return 0
	}
	lost, text := 0, false
	for _, block := range n.Content {
		if block.Type != TypeParagraph {
			live := block.Attrs["language"] == LiveBlockLanguage // it stands for a live block and comes back
			lost += oneIf(!live && slices.Contains(plainInCell, block.Type))
			text = false
		} else if len(block.Content) > 0 {
			lost += oneIf(text)
			text = true
		}
	}
	return lost
}

// features lists what Markdown does not carry, or carries only in a notation of our own.
// TestEveryFeatureSaysTruthfullyWhetherMarkdownKeepsIt holds each line to a real round trip, and
// TestEveryKindOfNodeIsWrittenAsMarkdownOrReported that no kind of node is forgotten.
var features = []feature{
	{what: mergedTableCells, count: mergedCells, kept: true},
	{what: "lists, headings, quotes, code blocks or further paragraphs in table cells", count: lostInCell},
	{what: "live blocks", count: ofType(TypeDynamic)},
	{what: "charts", count: ofType(TypeChart)},
	{what: "databases", count: ofType(TypeSheet)},
	{what: "whiteboards", count: ofType(TypeBoard)},
	{what: "page property tables", count: ofType(TypePageFacts)},
	{what: "excerpts", count: ofType(TypeExcerpt)},
	{what: "anchors", count: ofType(TypeAnchor)},
	{what: "videos and sound files", count: ofType(TypeMedia)},
	{what: "links that follow the title of their page", count: ofType(TypePageLink, TypePageCard)},
	{what: "links to pages that do not exist yet", count: ofType(TypePlaceholderLink)},
	{what: "mentions", count: ofType(TypeMention)},
	{what: "decisions", count: ofType(TypeDecision)},
	{what: "status marks", count: ofType(TypeStatus)},
	{what: "dates", count: ofType(TypeDate)},
	{what: "columns", count: ofType(TypeColumns)},
	{what: "folding sections", count: ofType(TypeExpand)},
	{what: "spotlights", count: ofType(TypeSpotlight)},
	{what: "panels with a look of their own", count: func(n Node) int {
		return oneIf(n.Type == TypePanel && n.Attrs["kind"] == panelNeutral)
	}},
	{what: "images in a line of text", count: ofType(TypeInlineImage)},
	{what: "blocks this release does not know", count: ofType(TypeUnknownBlock)},
	{what: "parts of a template", count: ofType(TypeTemplateField, TypeTemplateValue, TypeInstruction, TypeConditional)},
	{what: "header cells below the first row, or plain cells in it", count: oddHeaders},
	{what: "table captions", count: func(n Node) int {
		caption, _ := TableCaption(n)
		return oneIf(n.Type == TypeTable && caption != "")
	}},
	{what: "underlined, raised or lowered text", count: withMarks(MarkUnderline, MarkSubscript, MarkSuperscript)},
	{what: "coloured text", count: withMarks(MarkTextColor, MarkHighlight)},
	{what: "blocks with an alignment, size, colour or title of their own", count: hasLook},
}

// Loss is a feature of a document that another text of it holds fewer of.
type Loss struct {
	What          string
	Before, After int
}

func countFeatures(doc Node) []int {
	counts := make([]int, len(features))
	Walk(doc, func(n Node) {
		for i, f := range features {
			counts[i] += f.count(n)
		}
	})
	return counts
}

// NotInMarkdown lists what a document holds that its Markdown leaves out or shows only as words,
// so writing that Markdown back would lose it. After is always zero.
func NotInMarkdown(doc Node) []Loss {
	var out []Loss
	if n := mergesLeftOut(doc); n > 0 {
		out = append(out, Loss{What: mergedTableCells, Before: n})
	}
	for i, n := range countFeatures(doc) {
		if n > 0 && !features[i].kept {
			out = append(out, Loss{What: features[i].what, Before: n})
		}
	}
	return out
}

// LostBetween lists what a new text of a document holds fewer of than the text before it.
func LostBetween(before, after Node) []Loss {
	var out []Loss
	now := countFeatures(after)
	for i, n := range countFeatures(before) {
		if now[i] < n {
			out = append(out, Loss{What: features[i].what, Before: n, After: now[i]})
		}
	}
	return out
}
