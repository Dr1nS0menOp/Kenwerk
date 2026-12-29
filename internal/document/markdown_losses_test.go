// SPDX-License-Identifier: Apache-2.0

package document

import (
	"slices"
	"testing"
)

const aPageID = `"0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"`

const someWords = `{"type":"paragraph","content":[{"type":"text","text":"words"}]}`

func inParagraph(inline string) string { return `{"type":"paragraph","content":[` + inline + `]}` }

func markedText(mark string) string {
	return inParagraph(`{"type":"text","text":"words","marks":[` + mark + `]}`)
}

// featureSamples holds a text with exactly one of each feature. The parts of a template and a
// whiteboard are left out: no page an assistant reads or writes as Markdown holds them.
var featureSamples = map[string]string{
	"merged table cells":     `{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableHeader","attrs":{"colspan":2},"content":[` + someWords + `]}]},{"type":"tableRow","content":[{"type":"tableCell","content":[` + someWords + `]},{"type":"tableCell","content":[` + someWords + `]}]}]}`,
	"lists, headings, quotes, code blocks or further paragraphs in table cells": `{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableHeader","content":[{"type":"bulletList","content":[{"type":"listItem","content":[` + someWords + `]}]}]}]}]}`,
	"live blocks":            `{"type":"dynamic","attrs":{"kind":"child_pages"}}`,
	"charts":                 `{"type":"chart","attrs":{"table":"abcdefgh","title":"Costs"}}`,
	"databases":              `{"type":"sheet","attrs":{"columns":[{"id":"a","name":"A","type":"text"}],"rows":[]}}`,
	"page property tables":   `{"type":"pageFacts","content":[{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableHeader","content":[` + someWords + `]},{"type":"tableHeader","content":[` + someWords + `]}]}]}]}`,
	"excerpts":               `{"type":"excerpt","attrs":{"name":"part"},"content":[` + someWords + `]}`,
	"anchors":                inParagraph(`{"type":"anchor","attrs":{"name":"here"}}`),
	"videos and sound files": `{"type":"media","attrs":{"attachment_id":` + aPageID + `,"kind":"video"}}`,
	"links that follow the title of their page": inParagraph(`{"type":"pageLink","attrs":{"page_id":` + aPageID + `}}`),
	"links to pages that do not exist yet":      inParagraph(`{"type":"placeholderLink","attrs":{"title":"Later"}}`),
	"mentions":                                  inParagraph(`{"type":"mention","attrs":{"id":` + aPageID + `}}`),
	"decisions":                                 `{"type":"decision","content":[{"type":"text","text":"We go"}]}`,
	"status marks":                              inParagraph(`{"type":"status","attrs":{"text":"Ready","color":"green"}}`),
	"dates":                                     inParagraph(`{"type":"date","attrs":{"value":"2026-12-28"}}`),
	"columns":                                   `{"type":"columns","content":[{"type":"column","content":[` + someWords + `]},{"type":"column","content":[` + someWords + `]}]}`,
	"folding sections":                          `{"type":"expand","attrs":{"title":"More"},"content":[` + someWords + `]}`,
	"spotlights":                                `{"type":"spotlight","attrs":{"color":"blue"},"content":[` + someWords + `]}`,
	"panels with a look of their own":           `{"type":"panel","attrs":{"kind":"neutral","color":"blue"},"content":[` + someWords + `]}`,
	"images in a line of text":                  inParagraph(`{"type":"inlineImage","attrs":{"attachment_id":` + aPageID + `,"alt":"sun"}}`),
	"blocks this release does not know":         `{"type":"unknownBlock","attrs":{"name":"map"}}`,
	"header cells below the first row, or plain cells in it": `{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableHeader","content":[` + someWords + `]}]},{"type":"tableRow","content":[{"type":"tableHeader","content":[` + someWords + `]}]}]}`,
	"table captions":                     `{"type":"table","attrs":{"caption":"Costs"},"content":[{"type":"tableRow","content":[{"type":"tableHeader","content":[` + someWords + `]}]}]}`,
	"underlined, raised or lowered text": markedText(`{"type":"superscript"}`),
	"coloured text":                      markedText(`{"type":"highlight","attrs":{"color":"yellow"}}`),
	"blocks with an alignment, size, colour or title of their own": `{"type":"paragraph","attrs":{"align":"center"},"content":[{"type":"text","text":"words"}]}`,
}

var featuresWithoutSample = []string{"parts of a template", "whiteboards"}

func TestEveryFeatureSaysTruthfullyWhetherMarkdownKeepsIt(t *testing.T) {
	for _, f := range features {
		sample, there := featureSamples[f.what]
		if !there {
			if !slices.Contains(featuresWithoutSample, f.what) {
				t.Errorf("%s: no sample shows whether Markdown keeps it", f.what)
			}
			continue
		}
		first := normalized(t, sample)
		_, again, _ := readBack(t, first)
		losses := LostBetween(first, again)
		if lost := slices.Contains(losses, Loss{What: f.what, Before: 1}); lost == f.kept {
			t.Errorf("%s: kept is %v, the round trip lost %v", f.what, f.kept, losses)
		}
		if told := slices.Contains(NotInMarkdown(first), Loss{What: f.what, Before: 1}); told == f.kept {
			t.Errorf("%s: kept is %v, NotInMarkdown gives %v", f.what, f.kept, NotInMarkdown(first))
		}
	}
}

// carried are the kinds of node with a notation in Markdown, and those that are only a part of one.
var carried = []string{TypeDoc, TypeParagraph, TypeHeading, TypeBulletList, TypeOrderedList, TypeListItem, TypeTaskList, TypeTaskItem,
	TypeBlockquote, TypeCodeBlock, TypeHorizontalRule, TypeHardBreak, TypeImage, TypeFile, TypePanel, TypeColumn, TypeTable, TypeTableRow,
	TypeTableCell, TypeTableHeader, TypeText}

func TestEveryKindOfNodeIsWrittenAsMarkdownOrReported(t *testing.T) {
	for _, kind := range NodeTypes() {
		counted := slices.ContainsFunc(features, func(f feature) bool { return f.count(Node{Type: kind}) > 0 })
		if named := slices.Contains(carried, kind); counted == named {
			t.Errorf("%s: reported %v, named as carried %v", kind, counted, named)
		}
	}
}

func TestAPlainDocumentLosesNothing(t *testing.T) {
	n, _ := FromMarkdown([]byte("# Title\n\nSome **bold** text.\n\n- [x] done\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n"), nil)
	if got := NotInMarkdown(n); len(got) != 0 {
		t.Fatalf("a plain document is said to lose %v", got)
	}
	if got := LostBetween(n, n); len(got) != 0 {
		t.Fatalf("the same document is said to lose %v", got)
	}
}
