// SPDX-License-Identifier: Apache-2.0

package document

import (
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// LinkResolver turns what a link names into the address of a page.
type LinkResolver func(name string) (href string, ok bool)

// Links is how links between a set of files lead to the pages made of them.
type Links struct {
	// Page takes the address of another file.
	Page LinkResolver
	// Title takes the title in [[Title]] or [[Title|words]]. Without it such brackets are text.
	Title LinkResolver
}

// wikiLinkPriority puts wiki links just before links, which start with the same bracket.
const wikiLinkPriority = 199

var (
	wikiLinkKind = ast.NewNodeKind("WikiLink")
	// A line in a cell of a table is written with a backslash before it.
	wikiLinkPattern = regexp.MustCompile(`^(!?)\[\[([^\[\]|]+?)(?:\\?\|([^\[\]]+))?\]\]`)
)

// wikiLink is a [[Title]] in the text.
type wikiLink struct {
	ast.BaseInline
	// before is the sign that would show the page itself; it stays text.
	before, title, words string
}

func (*wikiLink) Kind() ast.NodeKind { return wikiLinkKind }

func (n *wikiLink) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

// wikiLinkParser finds wiki links in the source, where escaped brackets can still be told apart.
type wikiLinkParser struct{}

func (wikiLinkParser) Trigger() []byte { return []byte{'[', '!'} }

func (wikiLinkParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, _ := block.PeekLine()
	found := wikiLinkPattern.FindSubmatch(line)
	if found == nil {
		return nil
	}
	if after := line[len(found[0]):]; len(after) > 0 && (after[0] == '(' || after[0] == '[') {
		return nil // a link whose words stand in brackets
	}
	block.Advance(len(found[0]))
	title := strings.TrimSpace(plainText(found[2]))
	words := title
	if len(found[3]) > 0 {
		words = strings.TrimSpace(plainText(found[3]))
	}
	return &wikiLink{before: string(found[1]), title: title, words: words}
}

// wikiLink writes the words of a wiki link, as a link when its page is known.
func (c *converter) wikiLink(v *wikiLink, marks []Mark) []Node {
	out := textNode(v.before, marks)
	if href, ok := c.links.Title(v.title); ok {
		marks = withMark(marks, Mark{Type: MarkLink, Attrs: map[string]any{"href": href}})
	}
	return append(out, textNode(v.words, marks)...)
}
