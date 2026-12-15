// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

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
	// name is the display name an administrator gave an account that is no person here, else "".
	name func(userKey, accountID string) string
	// task is what the table of the task add-on says of the task with this number on the page.
	task func(number string) (taskExtra, bool)
	// self is the page the body belongs to, parent its parent, and jira the address an
	// administrator gave to a Jira site by its server id.
	self   func() uuid.UUID
	parent func() (uuid.UUID, bool)
	jira   func(serverID string) (string, bool)
	// spaceKey is the key the space of the backup had in Confluence: a report that names it names
	// the space it is in.
	spaceKey string
}

// taskExtra is the row of the task add-on for a task of the text, when there is one.
func (r *storageReader) taskExtra(task *xnode) (taskExtra, bool) {
	id := task.child("ac:task-id")
	if r.links.task == nil || id == nil {
		return taskExtra{}, false
	}
	return r.links.task(strings.TrimSpace(id.words()))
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
	// macros counts every macro by name, converted or not, and servers the Jira sites that
	// macros name, by server id (D29).
	macros, servers map[string]int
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
	// The wrapper itself becomes root, so the elements of the body are its children.
	tree := storageTree{root: &xnode{name: storageRoot}}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return tree.root, ""
		}
		if err != nil {
			rest := body
			if offset := int(dec.InputOffset()) - len(storageRoot) - 2; offset > 0 && offset < len(body) {
				rest = body[offset:]
			}
			return tree.root, rest
		}
		tree.take(tok)
	}
}

// storageTree builds the tree of a body from its tokens.
type storageTree struct {
	root  *xnode
	stack []*xnode
}

func (t *storageTree) take(tok xml.Token) {
	if len(t.stack) == 0 {
		if _, ok := tok.(xml.StartElement); ok {
			t.stack = append(t.stack, t.root)
		}
		return
	}
	top := t.stack[len(t.stack)-1]
	switch tok := tok.(type) {
	case xml.StartElement:
		if len(t.stack) > maxStorageDepth {
			// Too deep: its words still count, in the element above.
			t.stack = append(t.stack, top)
			return
		}
		n := &xnode{name: qualified(tok.Name), attrs: make(map[string]string, len(tok.Attr))}
		for _, a := range tok.Attr {
			n.attrs[qualified(a.Name)] = a.Value
		}
		top.children = append(top.children, n)
		t.stack = append(t.stack, n)
	case xml.EndElement:
		if len(t.stack) > 1 {
			t.stack = t.stack[:len(t.stack)-1]
		}
	case xml.CharData:
		top.children = append(top.children, &xnode{text: string(tok)})
	}
}

// storageToDocument turns a body in the storage format into a document that passes the gate.
// What has no equal here stays visible as text (SEC-354, D10).
func storageToDocument(body string, links storageLinks) storageResult {
	r := &storageReader{links: links, converters: newConverters(),
		out: storageResult{notes: map[string]int{}, macros: map[string]int{}, servers: map[string]int{}}}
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
	links      storageLinks
	out        storageResult
	converters map[string]macroConverter
	// listed counts the macros of this text that became an include or a list (D32).
	listed int
}

// countMacro counts a macro by its name.
func (r *storageReader) countMacro(name string) { countName(r.out.macros, reportKey(name)) }

// gated checks each block on its own, so a block the gate refuses becomes its words and the
// rest of the page keeps its form (D10).
func (r *storageReader) gated(blocks []document.Node) document.Node {
	doc := document.Node{Type: document.TypeDoc}
	for _, b := range blocks {
		doc.Content = append(doc.Content, r.fit(b, 0)...)
	}
	if len(doc.Content) == 0 {
		return document.Empty()
	}
	return doc
}

// fit keeps a block that the gate takes. A container that the gate refuses is taken apart, so its
// other blocks keep their form and only the refused one becomes its words (D31); anything else
// becomes its words.
func (r *storageReader) fit(block document.Node, level int) []document.Node {
	if passesGate(block) {
		return []document.Node{block}
	}
	if repaired, ok := r.repair(block, level); ok {
		return []document.Node{repaired}
	}
	r.out.kept++
	words := strings.TrimSpace(allWordsOf(block))
	if words == "" {
		return nil
	}
	return noteOf(partKeptAsWords + "\n" + words).Content
}

// fitAll fits each block, and never returns an empty list: a container needs a block.
func (r *storageReader) fitAll(blocks []document.Node, level int) []document.Node {
	var out []document.Node
	for _, b := range blocks {
		out = append(out, r.fit(b, level)...)
	}
	if len(out) == 0 {
		return []document.Node{{Type: document.TypeParagraph}}
	}
	return out
}

// repair fits the blocks inside a container, and says whether the container passes then.
func (r *storageReader) repair(block document.Node, level int) (document.Node, bool) {
	if level >= maxRepairDepth || len(block.Content) == 0 {
		return block, false
	}
	switch block.Type {
	case document.TypePanel, document.TypeExpand, document.TypeExcerpt, document.TypeBlockquote:
		block.Content = r.fitAll(block.Content, level+1)
	case document.TypeColumns:
		columns := make([]document.Node, 0, len(block.Content))
		for _, c := range block.Content {
			c.Content = r.fitAll(c.Content, level+1)
			columns = append(columns, c)
		}
		block.Content = columns
	default:
		return block, false
	}
	return block, passesGate(block)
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
var inlineMacros = map[string]bool{"status": true, "anchor": true, "jira": true, "jirachart": true}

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
	case "p", "div", "section", "ac:layout", "ac:layout-cell", "ac:rich-text-body",
		"ac:adf-extension", "ac:adf-fallback":
		return r.blocks(n.children, depth)
	case "ac:layout-section":
		return r.layoutSection(n, depth)
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return r.heading(n, depth)
	case "ul", "ol":
		return r.list(n, depth)
	case "blockquote":
		return r.quote(n, depth)
	}
	return r.otherBlock(n, depth)
}

func (r *storageReader) otherBlock(n *xnode, depth int) []document.Node {
	switch n.name {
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

func (r *storageReader) heading(n *xnode, depth int) []document.Node {
	level, _ := strconv.Atoi(n.name[1:])
	content := trimInline(r.inlines(n.children, nil, depth))
	if !hasWords(content) {
		return nil
	}
	return []document.Node{{Type: document.TypeHeading, Attrs: map[string]any{"level": level}, Content: content}}
}

func (r *storageReader) quote(n *xnode, depth int) []document.Node {
	content := r.blocks(n.children, depth)
	if len(content) == 0 {
		return nil
	}
	return []document.Node{{Type: document.TypeBlockquote, Content: content}}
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
	if out, ok := r.inlineElement(n, marks, depth); ok {
		return out
	}
	if mark, ok := storageMarks[n.name]; ok {
		marks = append(append([]document.Mark{}, marks...), document.Mark{Type: mark})
	}
	return r.inlines(n.children, marks, depth)
}

// inlineElement reads the elements of a line that are more than a mark around their words.
func (r *storageReader) inlineElement(n *xnode, marks []document.Mark, depth int) ([]document.Node, bool) {
	switch n.name {
	case "br":
		return []document.Node{{Type: document.TypeHardBreak}}, true
	case "a":
		return r.inlines(n.children, withLink(marks, n.attr("href")), depth), true
	case "ac:link":
		return r.link(n, marks, depth), true
	case "ac:emoticon":
		return textNodes("("+n.attr("ac:name")+")", marks), true
	case "time":
		when := n.attr("datetime")
		if day, ok := dayOf(when); ok {
			return []document.Node{{Type: document.TypeDate, Attrs: map[string]any{"value": day}}}, true
		}
		return textNodes(when, marks), when != ""
	case "ac:structured-macro", "ac:macro":
		return r.inlineMacro(n, marks), true
	case "ac:image":
		return textNodes(n.attr("ac:alt"), marks), true
	}
	return nil, false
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
	out := trimEnd(trimStart(joinTexts(list)))
	for i := range out {
		if out[i].Type == document.TypeText {
			out[i].Text = strings.ReplaceAll(out[i].Text, "  ", " ")
		}
	}
	return out
}

// joinTexts joins neighbouring texts with the same marks.
func joinTexts(list []document.Node) []document.Node {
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
	return out
}

func trimStart(out []document.Node) []document.Node {
	for len(out) > 0 && out[0].Type == document.TypeText {
		out[0].Text = strings.TrimLeft(out[0].Text, " ")
		if out[0].Text != "" {
			break
		}
		out = out[1:]
	}
	return out
}

func trimEnd(out []document.Node) []document.Node {
	for len(out) > 0 && out[len(out)-1].Type == document.TypeText {
		last := &out[len(out)-1]
		last.Text = strings.TrimRight(last.Text, " ")
		if last.Text != "" {
			break
		}
		out = out[:len(out)-1]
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
	if target := firstChild(n, "ri:page", "ri:blog-post"); target != nil {
		title := target.attr("ri:content-title")
		if id, ok := r.links.page(title, target.attr("ri:space-key")); ok {
			return r.linkWords(n, title, withLink(marks, "/pages/"+id.String()), depth)
		}
		return r.linkWords(n, title, marks, depth)
	}
	if file := n.child("ri:attachment"); file != nil {
		return r.linkWords(n, file.attr("ri:filename"), marks, depth)
	}
	if url := n.child("ri:url"); url != nil {
		value := url.attr("ri:value")
		return r.linkWords(n, value, withLink(marks, value), depth)
	}
	if user := n.child("ri:user"); user != nil {
		return r.mention(user, marks)
	}
	if anchor := n.attr("ac:anchor"); anchor != "" {
		return r.linkWords(n, anchor, withLink(marks, "#"+anchor), depth)
	}
	return r.linkWords(n, "", marks, depth)
}

// linkWords are the words a link shows: its body, else fallback.
func (r *storageReader) linkWords(n *xnode, fallback string, marks []document.Mark, depth int) []document.Node {
	if body := n.child("ac:link-body"); body != nil {
		return r.inlines(body.children, marks, depth)
	}
	if plain := n.child("ac:plain-text-link-body"); plain != nil {
		return textNodes(plain.words(), marks)
	}
	return textNodes(fallback, marks)
}

// firstChild is the first child of n with one of the names, in the order of the names.
func firstChild(n *xnode, names ...string) *xnode {
	for _, name := range names {
		if c := n.child(name); c != nil {
			return c
		}
	}
	return nil
}

// mention is a person here, when the mapping knows them; else words that say a person was
// named, because the export holds no name to show (D7).
func (r *storageReader) mention(user *xnode, marks []document.Mark) []document.Node {
	if id, ok := r.links.person(user.attr("ri:userkey"), user.attr("ri:account-id")); ok {
		return []document.Node{{Type: document.TypeMention, Attrs: map[string]any{"id": id.String()}}}
	}
	if r.links.name != nil {
		// A name given by an administrator is text, never a person (spec 119, D19).
		if name := r.links.name(user.attr("ri:userkey"), user.attr("ri:account-id")); name != "" {
			return textNodes("@"+name, marks)
		}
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
		if c.name == "td" || c.name == "th" {
			row.Content = append(row.Content, r.cell(c, depth))
		}
	}
	return row
}

func (r *storageReader) cell(c *xnode, depth int) document.Node {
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
	return cell
}
func (r *storageReader) tasks(n *xnode, depth int) []document.Node {
	list := document.Node{Type: document.TypeTaskList}
	for _, task := range n.children {
		if task.name != "ac:task" {
			continue
		}
		done := false
		status := task.child("ac:task-status")
		if status != nil {
			done = strings.TrimSpace(status.words()) == "complete"
		}
		var content []document.Node
		if body := task.child("ac:task-body"); body != nil {
			content = r.blocks(body.children, depth)
		}
		content = startWithParagraph(content)
		if extra, found := r.taskExtra(task); found {
			content = fillTask(content, extra)
			done = done || status == nil && extra.checked
		}
		list.Content = append(list.Content, document.Node{Type: document.TypeTaskItem, Attrs: map[string]any{"checked": done},
			Content: content})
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

// macroParameters are the parameters of a macro, by name, each cut at maxParameterRunes. A
// parameter that holds a link or a file has no words: its value is the title of the page or the
// name of the file it points to (D23).
func macroParameters(n *xnode) map[string]string {
	out := map[string]string{}
	for _, c := range n.children {
		if c.name != "ac:parameter" {
			continue
		}
		out[strings.ToLower(c.attr("ac:name"))] = string(cutRunes([]rune(parameterValue(c)), maxParameterRunes))
	}
	return out
}

// parameterValue is the words of a parameter, or else what it points to.
func parameterValue(param *xnode) string {
	if value := strings.TrimSpace(param.words()); value != "" {
		return value
	}
	return targetOf(param)
}

// unreadableParameters names the parameters of a macro whose value in macroParameters is not what
// the macro gave: one that was cut at maxParameterRunes, one that names a space or a person (an
// element, not words), and one that holds an element and says nothing else. Such a parameter
// reads as less than it asked, and a macro that narrows what it shows by it must not be read as
// if it had not been given.
func unreadableParameters(n *xnode) []string {
	var names []string
	for _, c := range n.children {
		if c.name == "ac:parameter" && parameterIsUnreadable(c) {
			names = append(names, strings.ToLower(c.attr("ac:name")))
		}
	}
	return names
}

func parameterIsUnreadable(param *xnode) bool {
	value := parameterValue(param)
	switch {
	case utf8.RuneCountInString(value) > maxParameterRunes:
		return true
	case descend(param, "ri:space", 0) != nil, descend(param, "ri:user", 0) != nil:
		return true
	}
	return value == "" && slices.ContainsFunc(param.children, func(c *xnode) bool { return c.name != "" })
}

// targetOf is the title of the page, the name of the file or the address a parameter points to.
func targetOf(param *xnode) string {
	if page := descend(param, "ri:page", 0); page != nil {
		return strings.TrimSpace(page.attr("ri:content-title"))
	}
	if file := descend(param, "ri:attachment", 0); file != nil {
		return strings.TrimSpace(file.attr("ri:filename"))
	}
	if url := descend(param, "ri:url", 0); url != nil {
		return strings.TrimSpace(url.attr("ri:value"))
	}
	return ""
}

// parameterLine is a parameter as a line of a note: its name and its value, or the value of the
// unnamed parameter alone.
func parameterLine(key, value string) string {
	if key == "" {
		return strings.TrimSpace(value)
	}
	return strings.TrimSpace(key + ": " + value)
}

// panelOfMacro is the kind of panel each panel macro becomes.
var panelOfMacro = map[string]string{"info": "info", "tip": "success", "note": "warning", "warning": "error", "panel": "note"}

// statusColours are the colours a status mark can take here, by the name a macro gives.
var statusColours = map[string]string{"grey": "grey", "red": "red", "yellow": "yellow", "green": "green", "blue": "blue", "purple": "purple"}

func (r *storageReader) macro(n *xnode, depth int) []document.Node {
	m := newMacroCall(n, depth)
	r.countMacro(m.name)
	if kind, ok := panelOfMacro[m.name]; ok {
		return []document.Node{r.panel(kind, m.params["title"], m.rich, depth)}
	}
	switch m.name {
	case "code", "noformat":
		return []document.Node{codeMacro(m.params, m.plain)}
	case "anchor":
		return nil
	}
	if convert, ok := r.converters[m.name]; ok {
		if nodes, converted := convert(r, m); converted {
			return nodes
		}
	}
	return []document.Node{r.note(m.name, m.params, m.rich, m.plain, depth)}
}

// richBlocks are the blocks of a macro's body, if it has one.
func (r *storageReader) richBlocks(rich *xnode, depth int) []document.Node {
	if rich == nil {
		return nil
	}
	return r.blocks(rich.children, depth)
}

func (r *storageReader) panel(kind, title string, rich *xnode, depth int) document.Node {
	var content []document.Node
	if title != "" {
		content = append(content, document.Node{Type: document.TypeParagraph,
			Content: []document.Node{{Type: document.TypeText, Text: title, Marks: []document.Mark{{Type: document.MarkBold}}}}})
	}
	content = append(content, r.richBlocks(rich, depth)...)
	if len(content) == 0 {
		content = []document.Node{{Type: document.TypeParagraph}}
	}
	return document.Node{Type: document.TypePanel, Attrs: map[string]any{"kind": kind}, Content: content}
}

// codeMacro is a block of code, with its language and title when the gate knows them.
func codeMacro(params map[string]string, plain *xnode) document.Node {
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
	return block
}

// note keeps a macro without an equal visible: its name, its parameters and its words (D10).
func (r *storageReader) note(name string, params map[string]string, rich, plain *xnode, depth int) document.Node {
	if name == "" {
		name = "unnamed"
	}
	countName(r.out.notes, reportKey(name))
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
		if line := parameterLine(key, value); line != "" {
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
	r.countMacro(name)
	switch name {
	case "jira", "jirachart":
		return r.jiraMacro(name, params, marks)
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
	countName(r.out.notes, reportKey(name))
	return textNodes("["+notCarriedOver+truncate(name, maxReportedName)+"]", marks)
}

// maxReportKey is the longest name a report counts by.
const maxReportKey = 64

// reportKey is a name from the archive, such as of a macro or a state, as a report may count by
// it: a short word of the product's own, else "other". So a crafted backup cannot put text of a
// page, or text without end, into the stored report.
func reportKey(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	if key == "" || len(key) > maxReportKey || strings.Trim(key, "abcdefghijklmnopqrstuvwxyz0123456789._:-") != "" {
		return "other"
	}
	return key
}
