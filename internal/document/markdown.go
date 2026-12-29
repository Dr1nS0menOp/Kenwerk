// SPDX-License-Identifier: Apache-2.0

package document

import (
	"bytes"
	"fmt"
	"html"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var (
	markdownParser = newMarkdownParser()
	// wikiMarkdownParser also reads [[Title]], for files that link to each other by title.
	wikiMarkdownParser = newMarkdownParser(util.Prioritized(wikiLinkParser{}, wikiLinkPriority))
)

func newMarkdownParser(inline ...util.PrioritizedValue) parser.Parser {
	return goldmark.New(
		goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.TaskList),
		goldmark.WithParserOptions(
			parser.WithBlockParsers(util.Prioritized(footnoteParser{extension.NewFootnoteBlockParser()}, footnotePriority)),
			parser.WithInlineParsers(inline...)),
	).Parser()
}

// footnotePriority puts footnotes just before paragraphs, where goldmark's own extension puts them.
const footnotePriority = 999

// footnoteParser reads the text of footnotes, which a paragraph would take for the address of a
// link. It leaves each where it was written: goldmark's own extension gathers them at the end and
// drops those that nothing points to.
type footnoteParser struct{ parser.BlockParser }

// Open starts the text right after the mark of the footnote. Where a tab before the mark leaves columns
// over, goldmark stops as many bytes too early and would read the end of the mark as text.
func (p footnoteParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	_, before := reader.Position()
	node, state := p.BlockParser.Open(parent, reader, pc)
	if node != nil && before.Padding > 0 {
		reader.Advance(2 * before.Padding) // the columns goldmark puts back, and the bytes it left
	}
	return node, state
}

// Close keeps the footnote in its place.
func (footnoteParser) Close(ast.Node, text.Reader, parser.Context) {}

// AttachmentResolver turns a destination from Markdown into an attachment. It
// returns false when the destination is not available as an attachment.
type AttachmentResolver func(destination string) (uuid.UUID, bool)

// FromMarkdown converts Markdown into a document. It always succeeds: anything
// that has no safe equivalent becomes plain text or a link, with a warning.
// The result passes Normalize.
func FromMarkdown(source []byte, attachments AttachmentResolver) (Node, []string) {
	return FromMarkdownLinked(source, attachments, Links{})
}

// FromMarkdownLinked is FromMarkdown for a set of files, whose links lead to each other.
func FromMarkdownLinked(source []byte, attachments AttachmentResolver, links Links) (Node, []string) {
	return convert(&converter{src: source, attachments: attachments, links: links})
}

// FromMarkdownWithMerges is FromMarkdown for text that ToMarkdownWithMerges wrote: its marks become
// merged cells again. Everywhere else such words are text a person typed.
func FromMarkdownWithMerges(source []byte, attachments AttachmentResolver) (Node, []string) {
	return convert(&converter{src: source, attachments: attachments, merges: true})
}

func convert(c *converter) (Node, []string) {
	source := c.src
	if limit := PastReaderLimit(source); limit != "" {
		block := Node{Type: TypeCodeBlock, Content: textNode(string(source), nil)}
		return Node{Type: TypeDoc, Content: []Node{block}}, []string{"This text is kept as plain text, because it is too large to read as Markdown: " + limit + "."}
	}
	reader := markdownParser
	if c.links.Title != nil {
		reader = wikiMarkdownParser
	}
	root := reader.Parse(text.NewReader(source))
	doc := Node{Type: TypeDoc, Content: c.blocks(root)}
	if len(doc.Content) == 0 {
		doc.Content = []Node{{Type: TypeParagraph}}
	}
	c.warnUnusedDefinitions()
	return doc, c.warnings
}

// maxMarkdownBlockMarks is how many marks one block may hold. The parser's work grows with
// the square of them: at this limit a block takes under a second, and at a megabyte of open
// brackets it took minutes (spec 025).
const maxMarkdownBlockMarks = 16 << 10

// tooHardToParse reports whether a block, the lines between two blank lines, holds more marks
// than the parser can take. It counts every line, also in code and tables: skipping those
// would need the parser's own view of the text, and a wrong guess would let an attack through.
func tooHardToParse(source []byte) bool {
	marks, blankLine := 0, true
	for _, c := range source {
		switch c {
		case '\n':
			if blankLine {
				marks = 0
			}
			marks++
			blankLine = true
		case ' ', '\t', '\r':
		case '[', ']', '(', '!', '*', '_', '~', '>', '-', '+', '.':
			marks++
			blankLine = false
		default:
			blankLine = false
		}
		if marks > maxMarkdownBlockMarks {
			return true
		}
	}
	return false
}

type converter struct {
	src         []byte
	attachments AttachmentResolver
	links       Links
	// merges reads the marks of merged cells (FromMarkdownWithMerges).
	merges   bool
	warnings []string
	// definitions are the labels of the link definitions, and used those a link asked for.
	definitions []string
	used        map[string]bool
}

func (c *converter) warn(format string, args ...any) {
	if len(c.warnings) < 100 {
		c.warnings = append(c.warnings, fmt.Sprintf(format, args...))
	}
}

// warnOnce says once for a whole text what would otherwise be said for each place.
func (c *converter) warnOnce(warning string) {
	if !slices.Contains(c.warnings, warning) {
		c.warn("%s", warning)
	}
}

// useDefinition notes that a link or an image takes its address from a definition elsewhere.
func (c *converter) useDefinition(ref *ast.ReferenceLink) {
	if ref == nil {
		return
	}
	if c.used == nil {
		c.used = map[string]bool{}
	}
	c.used[util.ToLinkReference(ref.Value)] = true
}

func (c *converter) warnUnusedDefinitions() {
	seen := map[string]bool{}
	for _, label := range c.definitions {
		key := util.ToLinkReference([]byte(label))
		switch {
		case !c.used[key]:
			c.warn("The address defined as %q is used by no link and was left out.", truncate(label, 80))
		case seen[key]:
			c.warn("%q is defined more than once: links use the first address, and the others were left out.", truncate(label, 80))
		}
		seen[key] = true
	}
}

func (c *converter) blocks(parent ast.Node) []Node {
	var out []Node
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		out = append(out, c.block(n)...)
	}
	return out
}

func (c *converter) lines(n ast.Node) string {
	var b bytes.Buffer
	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		b.Write(seg.Value(c.src))
	}
	return b.String()
}

func textNode(s string, marks []Mark) []Node {
	if s == "" {
		return nil
	}
	return []Node{{Type: TypeText, Text: s, Marks: marks}}
}

// entity is the notation of an entity, such as &amp;.
const entity = `&(#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{1,31});`

var entityAtStart = regexp.MustCompile("^" + entity)

// plainText is what a piece of the source says: without the backslashes that take away the meaning
// of a character, and with its entities as characters. The parser leaves both in the text.
func plainText(source []byte) string {
	if !bytes.ContainsAny(source, `\&`) {
		return string(source)
	}
	var b strings.Builder
	for i := 0; i < len(source); i++ {
		if source[i] == '\\' && i+1 < len(source) && util.IsPunct(source[i+1]) {
			i++
		} else if source[i] == '&' {
			if found := entityAtStart.Find(source[i:]); found != nil {
				b.WriteString(entityText(string(found)))
				i += len(found) - 1
				continue
			}
		}
		b.WriteByte(source[i])
	}
	return b.String()
}

// entityText is the character an entity stands for, or the entity itself when nobody knows its name:
// html.UnescapeString would read &copyright; as the sign of &copy and the rest as text.
func entityText(name string) string {
	character := html.UnescapeString(name)
	if strings.HasSuffix(character, ";") && name[1] != '#' && name != "&semi;" {
		return name
	}
	return character
}

// startWith puts words before what blocks say, in their first paragraph or in one of its own.
func startWith(words string, blocks []Node) []Node {
	if len(blocks) == 0 || blocks[0].Type != TypeParagraph {
		return append([]Node{{Type: TypeParagraph, Content: textNode(strings.TrimSpace(words), nil)}}, blocks...)
	}
	blocks[0].Content = mergeText(append(textNode(words, nil), blocks[0].Content...))
	return blocks
}

// footnote keeps a footnote as words where it was written, in the notation people know it by.
func (c *converter) footnote(v *extast.Footnote) []Node {
	c.warnOnce("Kenwerk has no footnotes: the mark of each stays in the text as [^name], and its text is a paragraph that starts with that mark.")
	return startWith("[^"+plainText(v.Ref)+"]: ", c.blocks(v))
}

// codeLanguage gives the language of a code block, and says when the line held more than that.
func (c *converter) codeLanguage(v *ast.FencedCodeBlock) string {
	language := string(v.Language(c.src))
	if !languagePattern.MatchString(language) {
		language = ""
	}
	if v.Info != nil && strings.TrimSpace(string(v.Info.Segment.Value(c.src))) != language {
		c.warnOnce("What stands after the language of a code block was left out.")
	}
	return language
}

func (c *converter) block(n ast.Node) []Node {
	switch v := n.(type) {
	case *extast.Footnote:
		return c.footnote(v)
	case *ast.LinkReferenceDefinition:
		c.definitions = append(c.definitions, string(v.Label))
		return nil
	case *ast.Heading:
		level := min(max(v.Level, 1), 6)
		inline, hoisted := c.inlineWithImages(v)
		return append([]Node{{Type: TypeHeading, Attrs: map[string]any{"level": level}, Content: inline}}, hoisted...)
	case *ast.Paragraph, *ast.TextBlock:
		if c.merges && strings.TrimSpace(c.lines(n)) == tooManyMerges {
			return nil // our own words about a table, not those of the page
		}
		inline, hoisted := c.inlineWithImages(n)
		if len(inline) == 0 {
			return hoisted
		}
		return append([]Node{{Type: TypeParagraph, Content: inline}}, hoisted...)
	case *ast.Blockquote:
		content := c.blocks(v)
		if c.startsWithAlert(v) { // first, because panelOf takes the mark out of the content
			if kind, rest, ok := panelOf(content); ok {
				return []Node{{Type: TypePanel, Attrs: map[string]any{"kind": kind}, Content: rest}}
			}
		}
		if len(content) == 0 {
			content = []Node{{Type: TypeParagraph}}
		}
		return []Node{{Type: TypeBlockquote, Content: content}}
	case *ast.ThematicBreak:
		return []Node{{Type: TypeHorizontalRule}}
	case *ast.FencedCodeBlock:
		node := Node{Type: TypeCodeBlock, Content: textNode(strings.TrimSuffix(c.lines(v), "\n"), nil)}
		if lang := c.codeLanguage(v); lang != "" {
			node.Attrs = map[string]any{"language": lang}
		}
		return []Node{node}
	case *ast.CodeBlock:
		return []Node{{Type: TypeCodeBlock, Content: textNode(strings.TrimSuffix(c.lines(v), "\n"), nil)}}
	case *ast.HTMLBlock:
		var b strings.Builder
		b.WriteString(c.lines(v))
		if v.HasClosure() {
			b.Write(v.ClosureLine.Value(c.src))
		}
		c.warn("Raw HTML was kept as a code block.")
		return []Node{{Type: TypeCodeBlock, Content: textNode(strings.TrimSuffix(b.String(), "\n"), nil)}}
	case *ast.List:
		return []Node{c.list(v)}
	case *extast.Table:
		return []Node{c.table(v)}
	}
	return c.blocks(n)
}

// alertNames maps a panel kind to the name of the widely used Markdown alert.
var alertNames = map[string]string{"info": "NOTE", "note": "IMPORTANT", "success": "TIP", "warning": "WARNING", "error": "CAUTION"}

var alertPattern = regexp.MustCompile(`^\[!(NOTE|IMPORTANT|TIP|WARNING|CAUTION)\]\s*`)

func panelKind(alert string) string {
	for kind, name := range alertNames {
		if name == alert {
			return kind
		}
	}
	return ""
}

// panelOf recognises a quote that starts with an alert such as [!NOTE], and
// returns the panel's kind and its content without that marker.
func panelOf(content []Node) (string, []Node, bool) {
	if len(content) == 0 || content[0].Type != TypeParagraph || len(content[0].Content) == 0 {
		return "", nil, false
	}
	lead := content[0].Content
	match := alertPattern.FindStringSubmatch(lead[0].Text)
	if lead[0].Type != TypeText || match == nil {
		return "", nil, false
	}
	lead[0].Text = lead[0].Text[len(match[0]):]
	if lead[0].Text == "" {
		lead = lead[1:]
	}
	rest := content[1:]
	if len(lead) > 0 {
		rest = append([]Node{{Type: TypeParagraph, Content: lead}}, rest...)
	}
	if len(rest) == 0 {
		rest = []Node{{Type: TypeParagraph}}
	}
	return panelKind(match[1]), rest, true
}

// startsWithAlert says whether the source of a quote starts with an alert. In an escaped one the
// words are the same, and they are only words.
func (c *converter) startsWithAlert(quote *ast.Blockquote) bool {
	first := quote.FirstChild()
	return first != nil && first.Type() == ast.TypeBlock && alertPattern.MatchString(strings.TrimSpace(c.lines(first)))
}

func isTaskList(l *ast.List) bool {
	if l.FirstChild() == nil {
		return false
	}
	for item := l.FirstChild(); item != nil; item = item.NextSibling() {
		if checkBoxOf(item) == nil {
			return false
		}
	}
	return true
}

// checkBoxOf is the check box an item of a list starts with, or nil.
func checkBoxOf(item ast.Node) *extast.TaskCheckBox {
	first := item.FirstChild()
	if first == nil {
		return nil
	}
	box, _ := first.FirstChild().(*extast.TaskCheckBox)
	return box
}

func checkBoxWords(box *extast.TaskCheckBox) string {
	if box.IsChecked {
		return "[x] "
	}
	return "[ ] "
}

func (c *converter) list(l *ast.List) Node {
	task := isTaskList(l)
	node := Node{Type: TypeBulletList}
	itemType := TypeListItem
	switch {
	case task:
		node.Type, itemType = TypeTaskList, TypeTaskItem
	case l.IsOrdered():
		node.Type = TypeOrderedList
		if l.Start > 1 {
			node.Attrs = map[string]any{"start": l.Start}
		}
	}
	for item := l.FirstChild(); item != nil; item = item.NextSibling() {
		child := Node{Type: itemType, Content: c.blocks(item)}
		box := checkBoxOf(item)
		if task {
			child.Attrs = map[string]any{"checked": box != nil && box.IsChecked}
		} else if box != nil {
			// One item without a box makes the whole an ordinary list, whose items hold no state.
			child.Content = startWith(checkBoxWords(box), child.Content)
		}
		if len(child.Content) == 0 {
			child.Content = []Node{{Type: TypeParagraph}}
		}
		node.Content = append(node.Content, child)
	}
	return node
}

// inlineWithImages converts inline content. Images and files are block nodes in
// our model, so they are lifted out and placed after the text they appeared in.
func (c *converter) inlineWithImages(parent ast.Node) ([]Node, []Node) {
	var hoisted []Node
	inline := c.inline(parent, nil, &hoisted)
	return inline, hoisted
}

func withMark(marks []Mark, m Mark) []Mark {
	out := make([]Mark, 0, len(marks)+1)
	for _, e := range marks {
		if e.Type != m.Type {
			out = append(out, e)
		}
	}
	return append(out, m)
}

// inline converts what stands in a line. Images and files go to hoisted, or stay where they are when
// it is nil.
func (c *converter) inline(parent ast.Node, marks []Mark, hoisted *[]Node) []Node {
	var out []Node
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		switch v := n.(type) {
		case *ast.Text:
			out = append(out, textNode(plainText(v.Segment.Value(c.src)), marks)...)
			switch {
			case v.HardLineBreak():
				out = append(out, Node{Type: TypeHardBreak})
			case v.SoftLineBreak():
				out = append(out, textNode(" ", marks)...)
			}
		case *ast.String:
			out = append(out, textNode(string(v.Value), marks)...)
		case *ast.CodeSpan:
			var b strings.Builder
			for ch := v.FirstChild(); ch != nil; ch = ch.NextSibling() {
				if t, ok := ch.(*ast.Text); ok {
					b.Write(t.Segment.Value(c.src))
				}
			}
			out = append(out, textNode(b.String(), []Mark{{Type: MarkCode}})...)
		case *ast.Emphasis:
			m := MarkItalic
			if v.Level >= 2 {
				m = MarkBold
			}
			out = append(out, c.inline(v, withMark(marks, Mark{Type: m}), hoisted)...)
		case *extast.Strikethrough:
			out = append(out, c.inline(v, withMark(marks, Mark{Type: MarkStrike}), hoisted)...)
		case *ast.Link:
			c.useDefinition(v.Reference)
			if len(v.Title) > 0 {
				// The document gate leaves it out as well (spec 090).
				c.warnOnce("The tooltip of a link was left out.")
			}
			out = append(out, c.link(string(v.Destination), v, marks, hoisted)...)
		case *ast.AutoLink:
			url := string(v.URL(c.src))
			label := string(v.Label(c.src))
			if href, err := SafeHref(autoLinkHref(v, url)); err == nil {
				out = append(out, textNode(label, withMark(marks, Mark{Type: MarkLink, Attrs: map[string]any{"href": href}}))...)
			} else {
				out = append(out, textNode(label, marks)...)
			}
		case *ast.Image:
			c.useDefinition(v.Reference)
			out = append(out, c.image(v, marks, hoisted)...)
		case *ast.RawHTML:
			out = append(out, c.rawHTML(v, marks)...)
		case *wikiLink:
			out = append(out, c.wikiLink(v, marks)...)
		case *extast.TaskCheckBox:
			// Kept by the item of the list it stands in.
		default:
			out = append(out, c.inline(n, marks, hoisted)...)
		}
	}
	return mergeText(out)
}

var lineBreakTag = regexp.MustCompile(`(?i)^<br\s*/?>$`)

// rawHTML keeps a tag in a line as text, but for the line break: a cell of a table has no other
// way to hold more than one line.
func (c *converter) rawHTML(v *ast.RawHTML, marks []Mark) []Node {
	tag := c.tag(v)
	if lineBreakTag.MatchString(tag) {
		return []Node{{Type: TypeHardBreak}}
	}
	c.warn("Inline HTML was kept as plain text.")
	return textNode(tag, marks)
}

// tag is an HTML tag as it stands in the source.
func (c *converter) tag(v *ast.RawHTML) string {
	var b strings.Builder
	for i := 0; i < v.Segments.Len(); i++ {
		seg := v.Segments.At(i)
		b.Write(seg.Value(c.src))
	}
	return b.String()
}

func autoLinkHref(v *ast.AutoLink, url string) string {
	if v.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(strings.ToLower(url), "mailto:") {
		return "mailto:" + url
	}
	return url
}

// fileName is the last part of a Markdown destination, as a person would read it.
func fileName(destination string) string {
	base := path.Base(destination)
	if decoded, err := url.PathUnescape(base); err == nil {
		base = decoded
	}
	return truncate(base, maxFilenameBytes)
}

// attachedName is the name of a linked file: the end of its address, or the words of the link where
// the address holds the id of the attachment and no name.
func attachedName(dest string, id uuid.UUID, words []Node) string {
	name := fileName(dest)
	if said := strings.TrimSpace(BlockText(Node{Content: words})); said != "" && strings.Contains(name, id.String()) {
		return truncate(said, maxFilenameBytes)
	}
	return name
}

// aloneInLine says whether nothing but space stands beside a link, up to a line break or the end.
func (c *converter) aloneInLine(n ast.Node) bool {
	for ; n != nil && n.Type() == ast.TypeInline; n = n.Parent() {
		if !c.emptyUpToBreak(n.PreviousSibling(), ast.Node.PreviousSibling) || !c.emptyUpToBreak(n.NextSibling(), ast.Node.NextSibling) {
			return false
		}
	}
	return true
}

func (c *converter) emptyUpToBreak(n ast.Node, next func(ast.Node) ast.Node) bool {
	for ; n != nil; n = next(n) {
		if tag, ok := n.(*ast.RawHTML); ok && lineBreakTag.MatchString(c.tag(tag)) {
			return true
		}
		if words, ok := n.(*ast.Text); !ok || !util.IsBlank(words.Segment.Value(c.src)) {
			return false
		}
	}
	return true
}

func (c *converter) link(dest string, n ast.Node, marks []Mark, hoisted *[]Node) []Node {
	if c.attachments != nil {
		if id, ok := c.attachments(dest); ok {
			words := c.inline(n, marks, hoisted)
			file := Node{Type: TypeFile, Attrs: map[string]any{"attachment_id": id.String(), "filename": attachedName(dest, id, words)}}
			if c.aloneInLine(n) {
				_, words = apart(words) // the file is the whole line
			}
			if hoisted == nil {
				return append(words, file)
			}
			*hoisted = append(*hoisted, file)
			return words // a sentence keeps its words
		}
	}
	if c.links.Page != nil {
		if page, ok := c.links.Page(dest); ok {
			dest = page
		}
	}
	href, err := SafeHref(dest)
	if err != nil {
		c.warn("A link to %q is not allowed and was removed.", truncate(dest, 80))
		return c.inline(n, marks, hoisted)
	}
	// The title of a Markdown link is left out, as the document gate leaves it out (spec 090).
	return c.inline(n, withMark(marks, Mark{Type: MarkLink, Attrs: map[string]any{"href": href}}), hoisted)
}

func (c *converter) image(v *ast.Image, marks []Mark, hoisted *[]Node) []Node {
	dest := string(v.Destination)
	var alt strings.Builder
	for ch := v.FirstChild(); ch != nil; ch = ch.NextSibling() {
		if t, ok := ch.(*ast.Text); ok {
			alt.WriteString(plainText(t.Segment.Value(c.src)))
		}
	}
	if c.attachments != nil {
		if id, ok := c.attachments(dest); ok {
			attrs := map[string]any{"attachment_id": id.String()}
			if alt.Len() > 0 {
				attrs["alt"] = truncate(alt.String(), 1000)
			}
			if len(v.Title) > 0 {
				attrs["caption"] = truncate(plainText(v.Title), maxCaptionBytes)
			}
			image := Node{Type: TypeImage, Attrs: attrs}
			if hoisted == nil {
				return []Node{image}
			}
			*hoisted = append(*hoisted, image)
			return nil
		}
	}
	// External images would leak who is reading, so they become links.
	label := alt.String()
	if label == "" {
		label = dest
	}
	if href, err := SafeHref(dest); err == nil {
		c.warn("The image %q is not an attachment and became a link.", truncate(dest, 80))
		return textNode(label, withMark(marks, Mark{Type: MarkLink, Attrs: map[string]any{"href": href}}))
	}
	c.warn("The image %q could not be imported.", truncate(dest, 80))
	return textNode(label, marks)
}

func sameMarks(a, b []Mark) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || fmt.Sprint(a[i].Attrs) != fmt.Sprint(b[i].Attrs) {
			return false
		}
	}
	return true
}

func mergeText(in []Node) []Node {
	var out []Node
	for _, n := range in {
		if k := len(out) - 1; k >= 0 && n.Type == TypeText && out[k].Type == TypeText && sameMarks(out[k].Marks, n.Marks) {
			out[k].Text += n.Text
			continue
		}
		out = append(out, n)
	}
	return out
}

// AttachmentTarget returns the Markdown destination of an attachment.
type AttachmentTarget func(id uuid.UUID) string

// ToMarkdown writes a document as GitHub-flavoured Markdown.
func ToMarkdown(doc Node, target AttachmentTarget) string {
	return write(doc, &mdWriter{target: target, mergeMarks: new(int)})
}

// ToMarkdownWithMerges is ToMarkdown for a reader who may write the text back: a place that a merged
// cell covers holds a mark, where ToMarkdown leaves it empty. FromMarkdownWithMerges reads them.
func ToMarkdownWithMerges(doc Node, target AttachmentTarget) string {
	return write(doc, &mdWriter{target: target, mergeMarks: new(int), merges: true})
}

func write(doc Node, w *mdWriter) string {
	w.blocks(doc.Content, "")
	return strings.TrimRight(w.b.String(), "\n") + "\n"
}

type mdWriter struct {
	b      strings.Builder
	target AttachmentTarget
	// merges writes a mark in each place a merged cell covers.
	merges bool
	// mergeMarks counts the places merged cells cover in the whole document (maxMergeMarks).
	mergeMarks *int
	// inCell writes for a cell of a table, which is one line.
	inCell bool
}

// nested is a writer for a part of the same document.
func (w *mdWriter) nested() *mdWriter {
	return &mdWriter{target: w.target, mergeMarks: w.mergeMarks, merges: w.merges, inCell: w.inCell}
}

// destination returns where a node's attachment lives in the export.
func (w *mdWriter) destination(n Node) string {
	id, _ := n.Attrs["attachment_id"].(string)
	if parsed, err := uuid.Parse(id); err == nil && w.target != nil {
		return w.target(parsed)
	}
	return id
}

func (w *mdWriter) blocks(nodes []Node, prefix string) {
	for i, n := range nodes {
		if i > 0 {
			w.b.WriteString(strings.TrimRight(prefix, " ") + "\n")
		}
		w.block(n, prefix)
	}
}

func (w *mdWriter) line(prefix, s string) {
	for i, l := range strings.Split(s, "\n") {
		_ = i
		w.b.WriteString(prefix + l + "\n")
	}
}

func (w *mdWriter) block(n Node, prefix string) {
	switch n.Type {
	case TypeParagraph:
		w.paragraph(n, prefix)
	case TypeHeading:
		if w.inCell {
			w.line(prefix, w.inline(n.Content)) // a cell knows no headings
			return
		}
		level, _ := intAttr(n.Attrs["level"])
		w.line(prefix, strings.Repeat("#", min(max(level, 1), 6))+" "+w.inline(n.Content))
	case TypeBlockquote:
		w.blocks(n.Content, prefix+"> ")
	case TypeHorizontalRule:
		w.line(prefix, "---")
	case TypeCodeBlock:
		w.code(n, prefix)
	case TypeBulletList, TypeOrderedList, TypeTaskList:
		start := 1
		if v, ok := intAttr(n.Attrs["start"]); ok {
			start = v
		}
		for i, item := range n.Content {
			marker := "- "
			switch n.Type {
			case TypeOrderedList:
				marker = strconv.Itoa(start+i) + ". "
			case TypeTaskList:
				marker = "- [ ] "
				if checked, _ := item.Attrs["checked"].(bool); checked {
					marker = "- [x] "
				}
			}
			w.listItem(item, prefix, marker)
		}
	case TypeImage:
		alt, _ := n.Attrs["alt"].(string)
		title := ""
		if caption := wordsOf(n); caption != "" {
			title = ` "` + escapeEntities(captionEscaper.Replace(caption)) + `"`
		}
		w.line(prefix, "!["+escapeInline(alt)+"]("+w.destination(n)+title+")")
	case TypeFile:
		name, _ := n.Attrs["filename"].(string)
		w.line(prefix, "["+escapeInline(name)+"]("+w.destination(n)+")")
	case TypePanel:
		kind, _ := n.Attrs["kind"].(string)
		if kind == panelNeutral {
			w.blocks(n.Content, prefix+"> ")
			return
		}
		w.line(prefix+"> ", "[!"+alertNames[kind]+"]")
		w.blocks(n.Content, prefix+"> ")
	case TypeSpotlight:
		w.blocks(n.Content, prefix)
		if text, _ := n.Attrs["button_text"].(string); text != "" {
			stored, _ := n.Attrs["button_href"].(string)
			// Checked again, so a stored value that never passed the gate is no link.
			if href, err := SafeHref(stored); err == nil {
				w.line(prefix, "["+escapeInline(text)+"]("+markdownAddress(href)+")")
			} else {
				w.line(prefix, escapeInline(text))
			}
		}
	case TypeUnknownBlock:
		name, _ := n.Attrs["name"].(string)
		w.line(prefix, "Block not shown: "+escapeInline(name))
	case TypeExpand:
		if title := wordsOf(n); title != "" {
			w.line(prefix, "**"+escapeInline(title)+"**")
			w.line(prefix, "")
		}
		w.blocks(n.Content, prefix)
	case TypeDecision:
		w.line(prefix, "**Decision:** "+w.inline(n.Content))
	case TypePageCard:
		w.line(prefix, w.inline([]Node{n}))
	case TypeTable:
		w.table(n, prefix)
	case TypeDynamic:
		kind, _ := n.Attrs["kind"].(string)
		w.line(prefix, "*(A dynamic block: "+kind+")*")
	case TypeSheet:
		w.b.WriteString(sheetMarkdown(n))
	case TypeBoard:
		// The words of the board; its picture follows with the screen (spec 128, 9).
		for line := range strings.SplitSeq(wordsOf(n), "\n") {
			w.line(prefix, escapeInline(line))
			w.line(prefix, "")
		}
	case TypeChart:
		title, _ := n.Attrs["title"].(string)
		w.line(prefix, "*(A chart: "+title+")*")
	default:
		w.blocks(n.Content, prefix)
	}
}

// blockStart finds what makes a line a heading, a quote, a list, a rule, an underlining or the line
// below the header of a table.
var blockStart = regexp.MustCompile(`(?m)^ *(?:#{1,6}(?:[ \t]|$)|>|[-+](?:[ \t]|$)|[-=]+ *$|[0-9]{1,9}[.)](?:[ \t]|$)|[|: \t]*-[-|: \t]*$)`)

// paragraph writes a paragraph, with a backslash where a line of it would start something else. A
// cell of a table holds no such things.
func (w *mdWriter) paragraph(n Node, prefix string) {
	s := w.inline(n.Content)
	if !w.inCell {
		s = blockStart.ReplaceAllStringFunc(s, func(start string) string {
			sign := strings.IndexAny(start, "#>-+=.)")
			return start[:sign] + `\` + start[sign:]
		})
	}
	w.line(prefix, s)
}

// code writes a code block between fences, or in a cell each of its lines as code.
func (w *mdWriter) code(n Node, prefix string) {
	code := BlockText(n)
	if w.inCell {
		for line := range strings.SplitSeq(code, "\n") {
			w.line(prefix, w.inline(textNode(line, []Mark{{Type: MarkCode}})))
		}
		return
	}
	lang, _ := n.Attrs["language"].(string)
	fence := strings.Repeat("`", max(3, longestBacktickRun(code)+1))
	w.line(prefix, fence+lang)
	w.line(prefix, code)
	w.line(prefix, fence)
}

func (w *mdWriter) listItem(item Node, prefix, marker string) {
	inner := w.nested()
	inner.blocks(item.Content, "")
	lines := strings.Split(strings.TrimRight(inner.b.String(), "\n"), "\n")
	// What follows stands below the sign of the list. The check box of a task is part of its text.
	pad := strings.Repeat(" ", strings.Index(marker, " ")+1)
	for i, l := range lines {
		switch {
		case i == 0:
			w.b.WriteString(prefix + marker + l + "\n")
		case l == "":
			w.b.WriteString(strings.TrimRight(prefix, " ") + "\n")
		default:
			w.b.WriteString(prefix + pad + l + "\n")
		}
	}
}

var (
	inlineEscaper  = strings.NewReplacer(`\`, `\\`, "`", "\\`", `*`, `\*`, `_`, `\_`, `[`, `\[`, `]`, `\]`, `<`, `\<`, `~`, `\~`)
	captionEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	entityInText   = regexp.MustCompile(entity)
)

func escapeInline(s string) string { return escapeEntities(inlineEscaper.Replace(s)) }

// escapeEntities keeps words that look like an entity from being read as one.
func escapeEntities(s string) string { return entityInText.ReplaceAllString(s, `\$0`) }
func hasMark(n Node, t string) (Mark, bool) {
	for _, m := range n.Marks {
		if m.Type == t {
			return m, true
		}
	}
	return Mark{}, false
}

// inline writes the content of one line of text.
func (w *mdWriter) inline(nodes []Node) string {
	var b strings.Builder
	for _, n := range nodes {
		switch n.Type {
		case TypeText:
			b.WriteString(textMarkdown(n))
		case TypeHardBreak:
			switch {
			case w.inCell:
				b.WriteString("<br>") // a cell is one line
			case strings.HasSuffix(b.String(), `\`):
				b.WriteString("  \n") // one more backslash would only be a backslash
			default:
				b.WriteString("\\\n")
			}
		case TypePageLink, TypePageCard:
			b.WriteString(pageLinkMarkdown(n))
		default:
			b.WriteString(escapeInline(wordsOf(n)))
		}
	}
	return b.String()
}

// pageLinkMarkdown writes a link that follows its page and holds no title. Whoever may give the
// title resolves such links first (ResolveLinks); without that the address alone is written.
func pageLinkMarkdown(n Node) string {
	id, _ := n.Attrs["page_id"].(string)
	page, err := uuid.Parse(id)
	if err != nil {
		return LinkedPageWords
	}
	return textMarkdown(resolvedLink(n, page, func(uuid.UUID) (string, bool) { return LinkedPageWords, true }))
}

// textMarkdown writes one text with its marks.
func textMarkdown(n Node) string {
	link, linked := hasMark(n, MarkLink)
	if _, code := hasMark(n, MarkCode); code {
		fence := strings.Repeat("`", longestBacktickRun(n.Text)+1)
		s := fence + n.Text + fence
		if linked {
			s = "[" + s + "](" + hrefOf(link) + ")"
		}
		return s
	}
	s := escapeInline(n.Text)
	// Emphasis cannot wrap surrounding spaces, so keep them outside the markers.
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return s
	}
	lead := s[:strings.Index(s, trimmed)]
	trail := s[len(lead)+len(trimmed):]
	s = trimmed
	for _, wrap := range []struct{ mark, sign string }{{MarkStrike, "~~"}, {MarkItalic, "*"}, {MarkBold, "**"}} {
		if _, ok := hasMark(n, wrap.mark); ok {
			s = wrap.sign + s + wrap.sign
		}
	}
	if linked {
		s = "[" + s + "](" + hrefOf(link) + ")"
	}
	return lead + s + trail
}

// longestBacktickRun returns the length of the longest run of backticks in s. A fence one
// longer than it cannot close early. It reads s once: growing a fence until s no longer
// contains it reads s once per backtick of the run.
func longestBacktickRun(s string) int {
	longest, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return longest
}

func hrefOf(m Mark) string {
	href, _ := m.Attrs["href"].(string)
	return markdownAddress(href)
}

// markdownAddress writes an address so that it cannot end the link early and start another.
func markdownAddress(href string) string {
	return strings.NewReplacer("(", "%28", ")", "%29", " ", "%20").Replace(href)
}
