// SPDX-License-Identifier: Apache-2.0

package document

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// readerWork is what the parser really did for a text, against which the counts of the limits are held.
type readerWork struct {
	cells, deepest int
	// looked is how often the parser asked an open quote, list, item or footnote about a line.
	looked int
}

// countingParser counts the lines on which one of the parser's blocks was asked whether it goes on.
type countingParser struct {
	parser.BlockParser
	looked *int
}

func (p countingParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	*p.looked += oneIf(isLevel(node))
	return p.BlockParser.Continue(node, reader, pc)
}

// isLevel says whether a block of the parser is one that others stand inside.
func isLevel(node ast.Node) bool {
	switch node.Kind() {
	case ast.KindBlockquote, ast.KindList, ast.KindListItem, extast.KindFootnote:
		return true
	}
	return false
}

// workMeter reads small texts and tells what the parser did for each.
type workMeter struct {
	parser parser.Parser
	looked *int
}

// newWorkMeter has the blocks of newMarkdownParser, each of them counted.
func newWorkMeter() workMeter {
	looked := new(int)
	blocks := append(parser.DefaultBlockParsers(),
		util.Prioritized(footnoteParser{extension.NewFootnoteBlockParser()}, footnotePriority))
	for i, b := range blocks {
		blocks[i].Value = countingParser{b.Value.(parser.BlockParser), looked}
	}
	p := parser.NewParser(parser.WithBlockParsers(blocks...),
		parser.WithInlineParsers(parser.DefaultInlineParsers()...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...))
	return workMeter{goldmark.New(goldmark.WithParser(p), goldmark.WithExtensions(extension.Table)).Parser(), looked}
}

func (m workMeter) workOf(source string) readerWork {
	*m.looked = 0
	m.parser.Parse(text.NewReader([]byte(source)))
	work, level := readerWork{looked: *m.looked}, 0
	_ = ast.Walk(markdownParser.Parse(text.NewReader([]byte(source))), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		switch {
		case n.Kind() == extast.KindTableCell:
			work.cells += oneIf(entering)
		case isLevel(n) && entering:
			level++
			work.deepest = max(work.deepest, level)
		case isLevel(n):
			level--
		}
		return ast.WalkContinue, nil
	})
	return work
}

// check parses a text and fails when a limit counts less in it than the parser made of it. The count
// of levels stops where a text is refused, so there it may be less.
func (m workMeter) check(t *testing.T, source string) readerWork {
	t.Helper()
	did, cells, nests := m.workOf(source), tableCells([]byte(source)), nestingOf(source)
	if cells < did.cells {
		t.Errorf("%q: counted %d cells, the parser made %d", source, cells, did.cells)
	}
	if NestsTooDeep(source) {
		return did
	}
	if nests.deepest < did.deepest {
		t.Errorf("%q: counted %d levels, the parser opened %d", source, nests.deepest, did.deepest)
	}
	if nests.openLines < did.looked {
		t.Errorf("%q: counted %d open lines, the parser looked at %d", source, nests.openLines, did.looked)
	}
	return did
}

// markdownSigns are what a small text is built from: every start of a block that others stand inside,
// the parts of a table, and each kind of space.
var markdownSigns = []string{
	"\n", "\n", "\n\n", " ", "  ", "    ", "\t", "\r", "\v", "\f", "\u00a0", "\u0085", "a", "\\", "_", "=", "`",
	"-", "*", "+", ">", "1.", "10)", "1234567890.", "[^a]:", "- ", "* ", "+ ", "> ", "1. ", "[^a]: ", "---", "- - -",
	"|", ":", ":-", "|-", "-|-", "|-|-|", "a|a", "\n-|-\n", "#", "```", "<b>", "[a]: b", "\n  ", "\n    ", "\n\t",
}

// maxSigns keeps a text small: the parser has little to do for it, whatever it says.
const maxSigns = 60

// textOfSigns reads each byte as one of the signs.
func textOfSigns(choices []byte) string {
	var b strings.Builder
	for _, c := range choices[:min(len(choices), maxSigns)] {
		b.WriteString(markdownSigns[int(c)%len(markdownSigns)])
	}
	return b.String()
}

// Each text takes a few of the signs, so that they meet often enough to stand inside each other.
func TestTheCountsOfTheLimitsAreNeverBelowWhatTheParserDoes(t *testing.T) {
	const texts = 30_000
	meter := newWorkMeter()
	random := rand.New(rand.NewPCG(56, 1))
	var most readerWork
	for range texts {
		signs := make([]byte, 2+random.IntN(7))
		for i := range signs {
			signs[i] = byte(random.IntN(len(markdownSigns)))
		}
		choices := make([]byte, 1+random.IntN(maxSigns))
		for i := range choices {
			choices[i] = signs[random.IntN(len(signs))]
		}
		did := meter.check(t, textOfSigns(choices))
		most = readerWork{max(most.cells, did.cells), max(most.deepest, did.deepest), max(most.looked, did.looked)}
		if t.Failed() {
			return
		}
	}
	if most.cells < 40 || most.deepest < 20 || most.looked < 200 {
		t.Errorf("the texts are too plain to prove anything: at most %+v", most)
	}
}

func FuzzTheCountsOfTheLimitsAreNeverBelowWhatTheParserDoes(f *testing.F) {
	for seed := range uint64(20) {
		random, choices := rand.New(rand.NewPCG(56, seed)), make([]byte, maxSigns)
		for i := range choices {
			choices[i] = byte(random.IntN(len(markdownSigns)))
		}
		f.Add(choices)
	}
	meter := newWorkMeter()
	f.Fuzz(func(t *testing.T, choices []byte) { meter.check(t, textOfSigns(choices)) })
}

// Texts in which a count of the limits was once below what the parser does.
func TestTheCountsOfTheLimitsHoldWhereTheyOnceFellShort(t *testing.T) {
	meter := newWorkMeter()
	for _, source := range []string{
		"a|a\n-|-\n    >\n    >\n    >",
		"a\n:-\na\na",
		"-\n  -\n    -\n      -",
		"*\n  *\n    *\n\n\n",
		"- -\n    - -",
		"- - a\n\u00a0\na\n\n\n",
		"- - a\n\v\na\n\n\n",
		"- - a\n\f\na\n\n\n",
		"- - a\n\u0085\na\n\n\n",
	} {
		meter.check(t, source)
	}
}

// emptyItems is a list inside a list, a line each, whose items hold nothing but the next.
func emptyItems(mark string, lines int) string {
	var b strings.Builder
	for n := range lines {
		b.WriteString(strings.Repeat(" ", n*(len(mark)+1)) + mark + "\n")
	}
	return b.String()
}

// The texts are only just past a limit, so they are safe to read without it.
func TestEmptyItemsAndUnusualSpacesDoNotHideWhatNests(t *testing.T) {
	for _, mark := range []string{"-", "*", "+", "1."} {
		if !NestsTooDeep(emptyItems(mark, MaxDepth/listLevels+1)) {
			t.Errorf("empty items with %s inside each other: not seen", mark)
		}
		if !NestsTooDeep(emptyItems(mark, 40) + strings.Repeat("\n", 13_000)) {
			t.Errorf("empty items with %s over blank lines: not seen", mark)
		}
	}
	for _, space := range []string{"\u00a0", "\u0085", "\v", "\f"} {
		if !NestsTooDeep(strings.Repeat("- ", MaxDepth/listLevels) + "a\n" + space + "\nb\n" + strings.Repeat("\n", 10_100)) {
			t.Errorf("lists that go on after a line of %q: not seen", space)
		}
	}
	if !tooMuchToParse([]byte(tableText(1000, 2, "") + strings.Repeat("    >\n", 99))) {
		t.Error("a table with rows of a lone quote mark: not seen")
	}
}

// Code far to the right is no list, whatever sign it starts with, so its text is read as Markdown.
func TestCodeFarToTheRightDoesNotTurnATextIntoCode(t *testing.T) {
	source := "# Plan\n\n```\n" + strings.Repeat(" ", 200) + "- x\n" + strings.Repeat("\t", 60) + "> y\n```\n"
	n, warnings := FromMarkdown([]byte(source), nil)
	if len(n.Content) != 2 || n.Content[0].Type != TypeHeading || len(warnings) != 0 {
		t.Errorf("read as %d blocks with warnings %v", len(n.Content), warnings)
	}
}
