// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/document"
)

// Limits of one body in the storage format (spec 119, D6 and D14).
const (
	maxStorageDepth        = 200
	maxStorageBodyBytes    = 32 << 20
	maxStorageRemainder    = 1 << 20
	maxNoteParameterRunes  = 200
	storageRoot            = "kenwerk-storage-root"
	notCarriedOver         = "Not carried over: "
	restCouldNotBeRead     = "The rest of this text could not be read, and is kept as it was:"
	bodyTooLarge           = "This text was larger than an import takes, and was left out."
	partKeptAsWords        = "Kept as words:"
	unknownPersonMentioned = "@person"
)

// storageLinks find what a body points to among what the import brings. Each answers false
// for something that does not come along.
type storageLinks struct {
	page   func(title, spaceKey string) (uuid.UUID, bool)
	file   func(filename, onPageTitle string) (uuid.UUID, bool)
	person func(userKey, accountID string) (uuid.UUID, bool)
}

// storageResult is a body turned into a document, with what could only be kept as text.
type storageResult struct {
	doc document.Node
	// notes counts the macros that became a note, by name (SEC-354).
	notes map[string]int
	// kept counts the blocks the gate refused, which were kept as words.
	kept int
	// unread is true when the body broke off, and its rest was kept as text.
	unread bool
}

// xnode is one element or piece of text of a body. Names keep their prefix, as "ac:link".
type xnode struct {
	name     string
	attrs    map[string]string
	children []*xnode
	text     string
}

func (n *xnode) attr(name string) string { return n.attrs[name] }

func (n *xnode) child(name string) *xnode {
	for _, c := range n.children {
		if c.name == name {
			return c
		}
	}
	return nil
}

// words is all the text below a node, as it stands.
func (n *xnode) words() string {
	if n.name == "" {
		return n.text
	}
	var b strings.Builder
	for _, c := range n.children {
		b.WriteString(c.words())
	}
	return b.String()
}

func qualified(name xml.Name) string {
	if name.Space == "" {
		return strings.ToLower(name.Local)
	}
	return strings.ToLower(name.Space + ":" + name.Local)
}

// storageVoidElements are the elements of HTML that never hold anything, so a body may leave
// them open. The reader of XML compares only the local name, which is why "link" of HTML is not
// among them: it would close every ac:link at once.
var storageVoidElements = []string{"br", "hr", "img", "col", "area", "input", "meta", "base", "basefont", "param",
	"frame", "isindex", "wbr", "source", "track", "embed"}

// parseStorage reads a body into a tree. Go's XML reader never reads a document type or an
// outside entity, so a body cannot reach a file or grow by entities (D6). A body that breaks
// off gives the tree read so far, and the rest as it was.
func parseStorage(body string) (*xnode, string) {
	dec := xml.NewDecoder(strings.NewReader("<" + storageRoot + ">" + body + "</" + storageRoot + ">"))
	dec.Strict = false
	dec.AutoClose = storageVoidElements
	dec.Entity = xml.HTMLEntity
	root := &xnode{name: storageRoot}
	// The wrapper itself becomes root, so the elements of the body are its children.
	var stack []*xnode
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return root, ""
		}
		if err != nil {
			rest := body
			if offset := int(dec.InputOffset()) - len(storageRoot) - 2; offset > 0 && offset < len(body) {
				rest = body[offset:]
			}
			return root, rest
		}
		if len(stack) == 0 {
			if _, ok := tok.(xml.StartElement); ok {
				stack = append(stack, root)
			}
			continue
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xnode{name: qualified(t.Name), attrs: map[string]string{}}
			for _, a := range t.Attr {
				n.attrs[qualified(a.Name)] = a.Value
			}
			if len(stack) > maxStorageDepth {
				// Too deep: its words still count, in the element above.
				stack = append(stack, top)
				continue
			}
			top.children = append(top.children, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			top.children = append(top.children, &xnode{text: string(t)})
		}
	}
}

// storageToDocument turns a body in the storage format into a document that passes the gate.
// What has no equal here stays visible as text (SEC-354, D10).
func storageToDocument(body string, links storageLinks) storageResult {
	r := &storageReader{links: links, out: storageResult{notes: map[string]int{}}}
	if len(body) > maxStorageBodyBytes {
		r.out.doc = noteOf(bodyTooLarge)
		return r.out
	}
	root, rest := parseStorage(body)
	blocks := r.blocks(root.children, 0)
	if rest != "" {
		r.out.unread = true
		if len(rest) > maxStorageRemainder {
			rest = strings.ToValidUTF8(rest[:maxStorageRemainder], "")
		}
		blocks = append(blocks, document.Node{Type: document.TypePanel, Attrs: map[string]any{"kind": "note"},
			Content: []document.Node{paragraph(restCouldNotBeRead), codeOf(rest)}})
	}
	r.out.doc = r.gated(blocks)
	return r.out
}

type storageReader struct {
	links storageLinks
	out   storageResult
}

// gated checks each block on its own, so a block the gate refuses becomes its words and the
// rest of the page keeps its form (D10).
func (r *storageReader) gated(blocks []document.Node) document.Node {
	doc := document.Node{Type: document.TypeDoc}
	for _, b := range blocks {
		if passesGate(b) {
			doc.Content = append(doc.Content, b)
			continue
		}
		r.out.kept++
		words := strings.TrimSpace(allWordsOf(b))
		if words == "" {
			continue
		}
		doc.Content = append(doc.Content, noteOf(partKeptAsWords+"\n"+words).Content...)
	}
	if len(doc.Content) == 0 {
		return document.Empty()
	}
	return doc
}

// allWordsOf is all the text of a node, a line per block, whatever its type: a block the gate
// refuses may be of a type the document package does not know.
func allWordsOf(n document.Node) string {
	if n.Type == document.TypeText {
		return n.Text
	}
	var b strings.Builder
	for _, c := range n.Content {
		b.WriteString(allWordsOf(c))
	}
	if n.Type != document.TypeDoc && len(n.Content) > 0 {
		b.WriteByte('\n')
	}
	return b.String()
}

func passesGate(block document.Node) bool {
	raw, err := json.Marshal(document.Node{Type: document.TypeDoc, Content: []document.Node{block}})
	if err != nil {
		return false
	}
	_, err = document.Normalize(raw)
	return err == nil
}

func codeOf(text string) document.Node {
	block := document.Node{Type: document.TypeCodeBlock}
	if text != "" {
		block.Content = []document.Node{{Type: document.TypeText, Text: text}}
	}
	return block
}

// storageBlocks are the elements that stand as blocks of their own.
var storageBlocks = map[string]bool{"p": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"ul": true, "ol": true, "blockquote": true, "pre": true, "hr": true, "table": true, "div": true, "section": true,
	"ac:layout": true, "ac:layout-section": true, "ac:layout-cell": true, "ac:task-list": true, "ac:image": true,
	"ac:rich-text-body": true, "ac:adf-extension": true, "ac:adf-fallback": true}

// inlineMacros are the macros that sit in a line of text.
var inlineMacros = map[string]bool{"status": true, "anchor": true}

func isStorageBlock(n *xnode) bool {
	if n.name == "ac:structured-macro" || n.name == "ac:macro" {
		return !inlineMacros[strings.ToLower(n.attr("ac:name"))]
	}
	return storageBlocks[n.name]
}

// blocks reads a list of nodes. Loose inline content is gathered into a paragraph, because a
// document only holds text inside blocks.
func (r *storageReader) blocks(nodes []*xnode, depth int) []document.Node {
	var out, loose []document.Node
	flush := func() {
		if hasWords(loose) {
			out = append(out, document.Node{Type: document.TypeParagraph, Content: trimInline(loose)})
		}
		loose = nil
	}
	for _, n := range nodes {
		if n.name != "" && isStorageBlock(n) {
			flush()
			out = append(out, r.block(n, depth+1)...)
			continue
		}
		loose = append(loose, r.inline(n, nil, depth+1)...)
	}
	flush()
	return out
}

func (r *storageReader) block(n *xnode, depth int) []document.Node {
	if depth > maxStorageDepth {
		return textBlocks(n.words())
	}
	switch n.name {
	case "p", "div", "section", "ac:layout", "ac:layout-section", "ac:layout-cell", "ac:rich-text-body",
		"ac:adf-extension", "ac:adf-fallback":
		return r.blocks(n.children, depth)
	case "h1", "h2", "h3", "h4", "h5", "h6":
		level, _ := strconv.Atoi(n.name[1:])
		content := trimInline(r.inlines(n.children, nil, depth))
		if !hasWords(content) {
			return nil
		}
		return []document.Node{{Type: document.TypeHeading, Attrs: map[string]any{"level": level}, Content: content}}
	case "ul", "ol":
		return r.list(n, depth)
	case "blockquote":
		content := r.blocks(n.children, depth)
		if len(content) == 0 {
			return nil
		}
		return []document.Node{{Type: document.TypeBlockquote, Content: content}}
	case "pre":
		return []document.Node{codeOf(n.words())}
	case "hr":
		return []document.Node{{Type: document.TypeHorizontalRule}}
	case "table":
		return r.table(n, depth)
	case "ac:task-list":
		return r.tasks(n, depth)
	case "ac:image":
		return r.image(n)
	case "ac:structured-macro", "ac:macro":
		return r.macro(n, depth)
	}
	return r.blocks(n.children, depth)
}

func textBlocks(words string) []document.Node {
	words = strings.TrimSpace(words)
	if words == "" {
		return nil
	}
	return []document.Node{paragraph(words)}
}

func (r *storageReader) inlines(nodes []*xnode, marks []document.Mark, depth int) []document.Node {
	var out []document.Node
	for _, c := range nodes {
		out = append(out, r.inline(c, marks, depth+1)...)
	}
	return out
}

var storageMarks = map[string]string{"strong": document.MarkBold, "b": document.MarkBold, "em": document.MarkItalic,
	"i": document.MarkItalic, "u": document.MarkUnderline, "s": document.MarkStrike, "del": document.MarkStrike,
	"strike": document.MarkStrike, "code": document.MarkCode, "tt": document.MarkCode, "sub": document.MarkSubscript,
	"sup": document.MarkSuperscript}

// storageDropped are elements that hold nothing for a reader: hints to writers, and anything
// that could run.
var storageDropped = map[string]bool{"ac:placeholder": true, "script": true, "style": true, "iframe": true,
	"object": true, "embed": true, "ac:parameter": true, "ac:adf-attribute": true}

func (r *storageReader) inline(n *xnode, marks []document.Mark, depth int) []document.Node {
	if n.name == "" {
		return textNodes(n.text, marks)
	}
	if depth > maxStorageDepth || storageDropped[n.name] {
		return nil
	}
	switch n.name {
	case "br":
		return []document.Node{{Type: document.TypeHardBreak}}
	case "a":
		return r.inlines(n.children, withLink(marks, n.attr("href")), depth)
	case "ac:link":
		return r.link(n, marks, depth)
	case "ac:emoticon":
		return textNodes("("+n.attr("ac:name")+")", marks)
	case "time":
		if when := n.attr("datetime"); when != "" {
			return textNodes(when, marks)
		}
	case "ac:structured-macro", "ac:macro":
		return r.inlineMacro(n, marks)
	case "ac:image":
		return textNodes(n.attr("ac:alt"), marks)
	}
	if mark, ok := storageMarks[n.name]; ok {
		marks = append(append([]document.Mark{}, marks...), document.Mark{Type: mark})
	}
	return r.inlines(n.children, marks, depth)
}

// textNodes keeps one space between words of neighbouring elements, and none at the ends of a
// block (trimInline).
func textNodes(raw string, marks []document.Mark) []document.Node {
	text := strings.Join(strings.Fields(strings.ReplaceAll(raw, "\u00a0", " ")), " ")
	if text == "" {
		if strings.TrimSpace(raw) == "" && raw != "" {
			return []document.Node{{Type: document.TypeText, Text: " ", Marks: marks}}
		}
		return nil
	}
	if strings.TrimLeft(raw, " \n\t\r") != raw {
		text = " " + text
	}
	if strings.TrimRight(raw, " \n\t\r") != raw {
		text += " "
	}
	return []document.Node{{Type: document.TypeText, Text: text, Marks: marks}}
}

// trimInline removes the spaces at the ends of a line, and joins what is left.
func trimInline(list []document.Node) []document.Node {
	var out []document.Node
	for _, n := range list {
		if n.Type == document.TypeText && len(out) > 0 {
			last := &out[len(out)-1]
			if last.Type == document.TypeText && sameMarks(last.Marks, n.Marks) {
				last.Text += n.Text
				continue
			}
		}
		out = append(out, n)
	}
	for len(out) > 0 && out[0].Type == document.TypeText {
		out[0].Text = strings.TrimLeft(out[0].Text, " ")
		if out[0].Text != "" {
			break
		}
		out = out[1:]
	}
	for len(out) > 0 && out[len(out)-1].Type == document.TypeText {
		last := &out[len(out)-1]
		last.Text = strings.TrimRight(last.Text, " ")
		if last.Text != "" {
			break
		}
		out = out[:len(out)-1]
	}
	for i := range out {
		if out[i].Type == document.TypeText {
			out[i].Text = strings.ReplaceAll(out[i].Text, "  ", " ")
		}
	}
	return out
}

func sameMarks(a, b []document.Mark) bool {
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

// withLink adds a link, when its address passes the check of every link.
func withLink(marks []document.Mark, href string) []document.Mark {
	safe, err := document.SafeHref(href)
	if err != nil {
		return marks
	}
	return append(append([]document.Mark{}, marks...), document.Mark{Type: document.MarkLink, Attrs: map[string]any{"href": safe}})
}

// link reads an ac:link: what it points to, and the words it shows.
func (r *storageReader) link(n *xnode, marks []document.Mark, depth int) []document.Node {
	words := func(fallback string) []document.Node {
		if body := n.child("ac:link-body"); body != nil {
			return r.inlines(body.children, marks, depth)
		}
		if plain := n.child("ac:plain-text-link-body"); plain != nil {
			return textNodes(plain.words(), marks)
		}
		return textNodes(fallback, marks)
	}
	linked := func(href, fallback string) []document.Node {
		saved := marks
		marks = withLink(marks, href)
		out := words(fallback)
		marks = saved
		return out
	}
	switch {
	case n.child("ri:page") != nil || n.child("ri:blog-post") != nil:
		target := n.child("ri:page")
		if target == nil {
			target = n.child("ri:blog-post")
		}
		title := target.attr("ri:content-title")
		if id, ok := r.links.page(title, target.attr("ri:space-key")); ok {
			return linked("/pages/"+id.String(), title)
		}
		return words(title)
	case n.child("ri:attachment") != nil:
		return words(n.child("ri:attachment").attr("ri:filename"))
	case n.child("ri:url") != nil:
		value := n.child("ri:url").attr("ri:value")
		return linked(value, value)
	case n.child("ri:user") != nil:
		return r.mention(n.child("ri:user"), marks)
	}
	if anchor := n.attr("ac:anchor"); anchor != "" {
		return linked("#"+anchor, anchor)
	}
	return words("")
}

// mention is a person here, when the mapping knows them; else words that say a person was
// named, because the export holds no name to show (D7).
func (r *storageReader) mention(user *xnode, marks []document.Mark) []document.Node {
	if id, ok := r.links.person(user.attr("ri:userkey"), user.attr("ri:account-id")); ok {
		return []document.Node{{Type: document.TypeMention, Attrs: map[string]any{"id": id.String()}}}
	}
	return textNodes(unknownPersonMentioned, marks)
}

func (r *storageReader) list(n *xnode, depth int) []document.Node {
	list := document.Node{Type: document.TypeBulletList}
	if n.name == "ol" {
		list.Type = document.TypeOrderedList
	}
	for _, c := range n.children {
		if c.name != "li" {
			continue
		}
		list.Content = append(list.Content, document.Node{Type: document.TypeListItem, Content: startWithParagraph(r.blocks(c.children, depth))})
	}
	if len(list.Content) == 0 {
		return nil
	}
	return []document.Node{list}
}

func startWithParagraph(content []document.Node) []document.Node {
	if len(content) == 0 || content[0].Type != document.TypeParagraph {
		return append([]document.Node{{Type: document.TypeParagraph}}, content...)
	}
	return content
}

func (r *storageReader) table(n *xnode, depth int) []document.Node {
	table := document.Node{Type: document.TypeTable}
	var walk func(*xnode)
	walk = func(p *xnode) {
		for _, c := range p.children {
			switch c.name {
			case "tr":
				if row := r.row(c, depth); len(row.Content) > 0 {
					table.Content = append(table.Content, row)
				}
			case "thead", "tbody", "tfoot":
				walk(c)
			}
		}
	}
	walk(n)
	if len(table.Content) == 0 {
		return nil
	}
	return []document.Node{table}
}

func (r *storageReader) row(tr *xnode, depth int) document.Node {
	row := document.Node{Type: document.TypeTableRow}
	for _, c := range tr.children {
		if c.name != "td" && c.name != "th" {
			continue
		}
		cell := document.Node{Type: document.TypeTableCell}
		if c.name == "th" {
			cell.Type = document.TypeTableHeader
		}
		attrs := map[string]any{}
		for _, key := range []string{"colspan", "rowspan"} {
			if span, err := strconv.Atoi(c.attr(key)); err == nil && span > 1 && span < 1000 {
				attrs[key] = span
			}
		}
		if len(attrs) > 0 {
			cell.Attrs = attrs
		}
		cell.Content = r.blocks(c.children, depth)
		if len(cell.Content) == 0 {
			cell.Content = []document.Node{{Type: document.TypeParagraph}}
		}
		row.Content = append(row.Content, cell)
	}
	return row
}

func (r *storageReader) tasks(n *xnode, depth int) []document.Node {
	list := document.Node{Type: document.TypeTaskList}
	for _, task := range n.children {
		if task.name != "ac:task" {
			continue
		}
		done := false
		if status := task.child("ac:task-status"); status != nil {
			done = strings.TrimSpace(status.words()) == "complete"
		}
		var content []document.Node
		if body := task.child("ac:task-body"); body != nil {
			content = r.blocks(body.children, depth)
		}
		list.Content = append(list.Content, document.Node{Type: document.TypeTaskItem, Attrs: map[string]any{"checked": done},
			Content: startWithParagraph(content)})
	}
	if len(list.Content) == 0 {
		return nil
	}
	return []document.Node{list}
}

// image shows a file of the import. An outside image becomes a link, because we never show
// what lives elsewhere (G11).
func (r *storageReader) image(n *xnode) []document.Node {
	alt := n.attr("ac:alt")
	if file := n.child("ri:attachment"); file != nil {
		owner := ""
		if page := file.child("ri:page"); page != nil {
			owner = page.attr("ri:content-title")
		}
		if id, ok := r.links.file(file.attr("ri:filename"), owner); ok {
			attrs := map[string]any{"attachment_id": id.String()}
			if alt != "" {
				attrs["alt"] = alt
			}
			if title := n.attr("ac:title"); title != "" {
				attrs["title"] = title
			}
			return []document.Node{{Type: document.TypeImage, Attrs: attrs}}
		}
		return textBlocks(firstOf(alt, file.attr("ri:filename")))
	}
	if url := n.child("ri:url"); url != nil {
		src := url.attr("ri:value")
		words := firstOf(alt, "Image: "+truncate(src, maxReportedName))
		if _, err := document.SafeHref(src); err != nil {
			return textBlocks(alt)
		}
		return []document.Node{{Type: document.TypeParagraph, Content: textNodes(words, withLink(nil, src))}}
	}
	return textBlocks(alt)
}

func firstOf(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// macroParameters are the parameters of a macro, by name.
func macroParameters(n *xnode) map[string]string {
	out := map[string]string{}
	for _, c := range n.children {
		if c.name == "ac:parameter" {
			out[strings.ToLower(c.attr("ac:name"))] = strings.TrimSpace(c.words())
		}
	}
	return out
}

// panelOfMacro is the kind of panel each panel macro becomes.
var panelOfMacro = map[string]string{"info": "info", "tip": "success", "note": "warning", "warning": "error", "panel": "note"}

// statusColours are the colours a status mark can take here, by the name a macro gives.
var statusColours = map[string]string{"grey": "grey", "red": "red", "yellow": "yellow", "green": "green", "blue": "blue", "purple": "purple"}

func (r *storageReader) macro(n *xnode, depth int) []document.Node {
	name := strings.ToLower(n.attr("ac:name"))
	params := macroParameters(n)
	rich := n.child("ac:rich-text-body")
	plain := n.child("ac:plain-text-body")
	if kind, ok := panelOfMacro[name]; ok {
		var content []document.Node
		if title := params["title"]; title != "" {
			content = append(content, document.Node{Type: document.TypeParagraph,
				Content: []document.Node{{Type: document.TypeText, Text: title, Marks: []document.Mark{{Type: document.MarkBold}}}}})
		}
		if rich != nil {
			content = append(content, r.blocks(rich.children, depth)...)
		}
		if len(content) == 0 {
			content = []document.Node{{Type: document.TypeParagraph}}
		}
		return []document.Node{{Type: document.TypePanel, Attrs: map[string]any{"kind": kind}, Content: content}}
	}
	switch name {
	case "code", "noformat":
		block := codeOf("")
		if plain != nil {
			block = codeOf(plain.words())
		}
		attrs := map[string]any{}
		if language := strings.ToLower(params["language"]); language != "" {
			attrs["language"] = language
		}
		if title := params["title"]; title != "" {
			attrs["title"] = title
		}
		if len(attrs) > 0 {
			block.Attrs = attrs
		}
		// A language the gate does not know must not cost the code itself.
		if !passesGate(block) {
			block.Attrs = nil
		}
		return []document.Node{block}
	case "expand":
		content := []document.Node{{Type: document.TypeParagraph}}
		if rich != nil {
			if blocks := r.blocks(rich.children, depth); len(blocks) > 0 {
				content = blocks
			}
		}
		return []document.Node{{Type: document.TypeExpand, Attrs: map[string]any{"title": params["title"]}, Content: content}}
	case "anchor":
		return nil
	}
	return []document.Node{r.note(name, params, rich, plain, depth)}
}

// note keeps a macro without an equal visible: its name, its parameters and its words (D10).
func (r *storageReader) note(name string, params map[string]string, rich, plain *xnode, depth int) document.Node {
	if name == "" {
		name = "unnamed"
	}
	r.out.notes[name]++
	content := []document.Node{{Type: document.TypeParagraph, Content: []document.Node{
		{Type: document.TypeText, Text: notCarriedOver, Marks: []document.Mark{{Type: document.MarkBold}}},
		{Type: document.TypeText, Text: truncate(name, maxReportedName)}}}}
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := params[key]
		if runes := []rune(value); len(runes) > maxNoteParameterRunes {
			value = string(runes[:maxNoteParameterRunes])
		}
		if line := strings.TrimSpace(key + ": " + value); line != ":" {
			content = append(content, paragraph(line))
		}
	}
	if rich != nil {
		content = append(content, r.blocks(rich.children, depth)...)
	}
	if plain != nil {
		if words := plain.words(); strings.TrimSpace(words) != "" {
			content = append(content, codeOf(words))
		}
	}
	return document.Node{Type: document.TypePanel, Attrs: map[string]any{"kind": "note"}, Content: content}
}

// inlineMacro is a macro inside a line: a status mark, or its name and words in the text.
func (r *storageReader) inlineMacro(n *xnode, marks []document.Mark) []document.Node {
	name := strings.ToLower(n.attr("ac:name"))
	params := macroParameters(n)
	switch name {
	case "status":
		colour := statusColours[strings.ToLower(params["colour"])]
		if colour == "" {
			colour = "grey"
		}
		text := params["title"]
		if text == "" {
			return nil
		}
		return []document.Node{{Type: document.TypeStatus, Attrs: map[string]any{"text": text, "color": colour}}}
	case "anchor":
		return nil
	}
	if name == "" {
		name = "unnamed"
	}
	r.out.notes[name]++
	return textNodes("["+notCarriedOver+truncate(name, maxReportedName)+"]", marks)
}
