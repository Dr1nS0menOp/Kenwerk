// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/document"
)

// Limits of the conversion of macros (spec 119, D32).
const (
	// maxParameterRunes is how long a value of a parameter is before it is used.
	maxParameterRunes = 2000
	// maxListedMacros is how many macros of one text become an include or a list; the others stay a
	// note, so one text cannot make a page that fetches hundreds of others.
	maxListedMacros = 200
	// maxRepairDepth is how deep a block that the gate refused is taken apart to keep its other
	// parts.
	maxRepairDepth = 20
	// maxSearchDepth is how deep a parameter is searched for the page or file it points to.
	maxSearchDepth = 20
	// childPageLevels is the most levels of children a list can show; "all" asks for them.
	childPageLevels = 9
	// A sidebar is at most this share of the width, and what is left is at least the other share.
	sidebarShare = 35
	mainShare    = 60
	// defaultExcerpt names an excerpt that has no name here.
	defaultExcerpt = "excerpt"
)

// macroCall is one macro of a body as a conversion sees it.
type macroCall struct {
	name   string
	params map[string]string
	// unreadable names the parameters that params holds as less than the macro gave (cut, or an
	// element that is no words).
	unreadable  []string
	node        *xnode
	rich, plain *xnode
	depth       int
}

func newMacroCall(n *xnode, depth int) macroCall {
	return macroCall{name: strings.ToLower(n.attr("ac:name")), params: macroParameters(n), unreadable: unreadableParameters(n),
		node: n, rich: n.child("ac:rich-text-body"), plain: n.child("ac:plain-text-body"), depth: depth}
}

// macroConverter turns a macro into what Kenwerk has for it, or says false when it cannot: the
// macro then stays a note that names it.
type macroConverter func(r *storageReader, m macroCall) ([]document.Node, bool)

// newConverters is the table of the macros that have an equal here, one function per name.
func newConverters() map[string]macroConverter {
	return map[string]macroConverter{
		"expand":          (*storageReader).expandMacro,
		"ui-expand":       (*storageReader).expandMacro,
		"section":         (*storageReader).sectionMacro,
		"toc":             (*storageReader).tocMacro,
		"children":        (*storageReader).childrenMacro,
		"pagetree":        (*storageReader).pageTreeMacro,
		"include":         (*storageReader).includeMacro,
		"excerpt":         (*storageReader).excerptMacro,
		"excerpt-include": (*storageReader).excerptIncludeMacro,
		"view-file":       (*storageReader).viewFileMacro,
		"drawio":          (*storageReader).drawioMacro,
		"details":         (*storageReader).detailsMacro,
		"detailssummary":  (*storageReader).detailsSummaryMacro,
		// Wave CI1c (D40 to D44).
		"contentbylabel":     (*storageReader).contentByLabelMacro,
		"tasks-report-macro": (*storageReader).tasksReportMacro,
		"multiexcerpt":       (*storageReader).multiExcerptMacro,
		"multiexcerpt-macro": (*storageReader).multiExcerptMacro,
		"document-state":     (*storageReader).documentStateMacro,
	}
}

// descend finds the first element with this name below a node, not deeper than maxSearchDepth.
func descend(n *xnode, name string, depth int) *xnode {
	if n == nil || depth > maxSearchDepth {
		return nil
	}
	for _, c := range n.children {
		if c.name == name {
			return c
		}
		if found := descend(c, name, depth+1); found != nil {
			return found
		}
	}
	return nil
}

// parameter is the element of a parameter of a macro, whose words may be empty when it holds a
// link or a file (D23).
func (m macroCall) parameter(name string) *xnode {
	for _, c := range m.node.children {
		if c.name == "ac:parameter" && strings.EqualFold(c.attr("ac:name"), name) {
			return c
		}
	}
	return nil
}

// pageParameter is the page a parameter points to, when it comes along.
func (r *storageReader) pageParameter(m macroCall, name string) (uuid.UUID, bool) {
	ref := descend(m.parameter(name), "ri:page", 0)
	if ref == nil || r.links.page == nil {
		return uuid.Nil, false
	}
	return r.links.page(ref.attr("ri:content-title"), ref.attr("ri:space-key"))
}

// fileParameter is the file a parameter points to, with its name, when it comes along.
func (r *storageReader) fileParameter(m macroCall, name string) (uuid.UUID, string, bool) {
	ref := descend(m.parameter(name), "ri:attachment", 0)
	if ref == nil || r.links.file == nil {
		return uuid.Nil, "", false
	}
	onPage := ""
	if page := ref.child("ri:page"); page != nil {
		onPage = page.attr("ri:content-title")
	}
	filename := ref.attr("ri:filename")
	id, ok := r.links.file(filename, onPage)
	return id, filename, ok
}

// dynamic is a block that lists or shows pages. A text keeps at most maxListedMacros of them.
func (r *storageReader) dynamic(kind string, settings map[string]any) ([]document.Node, bool) {
	if r.listed >= maxListedMacros {
		return nil, false
	}
	r.listed++
	attrs := map[string]any{"kind": kind}
	if clean := document.CleanSettings(kind, settings); len(clean) > 0 {
		attrs["settings"] = clean
	}
	return []document.Node{{Type: document.TypeDynamic, Attrs: attrs}}, true
}

func (r *storageReader) expandMacro(m macroCall) ([]document.Node, bool) {
	content := []document.Node{{Type: document.TypeParagraph}}
	if blocks := r.richBlocks(m.rich, m.depth); len(blocks) > 0 {
		content = blocks
	}
	return []document.Node{{Type: document.TypeExpand, Attrs: map[string]any{"title": m.params["title"]}, Content: content}}, true
}

// columnShare is the share of the width a column asks for, in per cent, or 0 when it does not
// say in per cent.
func columnShare(width string) int {
	number, ok := strings.CutSuffix(strings.TrimSpace(width), "%")
	if !ok {
		return 0
	}
	share, err := strconv.Atoi(strings.TrimSpace(number))
	if err != nil || share < 1 || share > 100 {
		return 0
	}
	return share
}

// layoutOfShares is the layout of two columns by the share each asks for: a narrow one next to a
// wide one is a sidebar.
func layoutOfShares(first, second int) string {
	switch {
	case first > 0 && first <= sidebarShare && second >= mainShare:
		return "sidebar-start"
	case second > 0 && second <= sidebarShare && first >= mainShare:
		return "sidebar-end"
	}
	return ""
}

// columnsOf puts the blocks of each cell in a column. Fewer than two or more than five cells are
// not columns: their blocks come one after the other.
func (r *storageReader) columnsOf(cells [][]document.Node, layout string) []document.Node {
	if len(cells) < 2 || len(cells) > 5 {
		var all []document.Node
		for _, cell := range cells {
			all = append(all, cell...)
		}
		return all
	}
	columns := document.Node{Type: document.TypeColumns}
	if layout != "" {
		columns.Attrs = map[string]any{"layout": layout}
	}
	for _, cell := range cells {
		if len(cell) == 0 {
			cell = []document.Node{{Type: document.TypeParagraph}}
		}
		columns.Content = append(columns.Content, document.Node{Type: document.TypeColumn, Content: cell})
	}
	return []document.Node{columns}
}

// sectionMacro is a section of columns: its column macros become columns (D22).
func (r *storageReader) sectionMacro(m macroCall) ([]document.Node, bool) {
	if m.rich == nil {
		return nil, false
	}
	var cells [][]document.Node
	var shares []int
	for _, c := range m.rich.children {
		if c.name != "ac:structured-macro" && c.name != "ac:macro" || !strings.EqualFold(c.attr("ac:name"), "column") {
			continue
		}
		r.countMacro("column")
		column := newMacroCall(c, m.depth+1)
		cells = append(cells, r.richBlocks(column.rich, m.depth+1))
		shares = append(shares, columnShare(column.params["width"]))
	}
	if len(cells) == 0 {
		return nil, false
	}
	layout := ""
	if len(shares) == 2 {
		layout = layoutOfShares(shares[0], shares[1])
	}
	return r.columnsOf(cells, layout), true
}

// layoutSection is a section of a page of the new editor: its cells become columns.
func (r *storageReader) layoutSection(n *xnode, depth int) []document.Node {
	var cells [][]document.Node
	for _, c := range n.children {
		if c.name == "ac:layout-cell" {
			cells = append(cells, r.blocks(c.children, depth))
		}
	}
	layout := ""
	switch n.attr("ac:type") {
	case "two_left_sidebar":
		layout = "sidebar-start"
	case "two_right_sidebar":
		layout = "sidebar-end"
	}
	if len(cells) == 0 {
		return r.blocks(n.children, depth)
	}
	return r.columnsOf(cells, layout)
}

func (r *storageReader) tocMacro(m macroCall) ([]document.Node, bool) {
	settings := map[string]any{}
	for key, name := range map[string]string{"from": "minlevel", "to": "maxlevel"} {
		if level, err := strconv.Atoi(m.params[name]); err == nil {
			settings[key] = level
		}
	}
	if strings.EqualFold(m.params["type"], "flat") {
		settings["style"] = "line"
	}
	if strings.EqualFold(m.params["outline"], "true") {
		settings["numbered"] = true
	}
	if exclude := m.params["exclude"]; exclude != "" {
		settings["exclude"] = exclude
	}
	return r.dynamic("toc", settings)
}

// childSorts are the orders of the children of a page, by the word Confluence uses.
var childSorts = map[string]string{"title": "title", "creation": "created", "modified": "changed"}

func (r *storageReader) childrenMacro(m macroCall) ([]document.Node, bool) {
	settings := map[string]any{}
	if m.parameter("page") != nil {
		page, ok := r.pageParameter(m, "page")
		if !ok {
			return nil, false
		}
		settings["page"] = page.String()
	}
	if levels, err := strconv.Atoi(m.params["depth"]); err == nil {
		settings["levels"] = levels
	}
	if strings.EqualFold(m.params["all"], "true") {
		settings["levels"] = childPageLevels
	}
	if sort, ok := childSorts[strings.ToLower(m.params["sort"])]; ok {
		settings["sort"] = sort
	}
	if strings.EqualFold(m.params["reverse"], "true") {
		settings["descending"] = true
	}
	return r.dynamic("child_pages", settings)
}

// pageTreeMacro shows the pages below a page: the page itself, its parent or a page that comes
// along. A root that cannot be found stays a note.
func (r *storageReader) pageTreeMacro(m macroCall) ([]document.Node, bool) {
	settings := map[string]any{}
	if descend(m.parameter("root"), "ri:page", 0) != nil {
		page, ok := r.pageParameter(m, "root")
		if !ok {
			return nil, false
		}
		settings["page"] = page.String()
		return r.dynamic("page_tree", settings)
	}
	switch strings.ToLower(m.params["root"]) {
	case "@parent":
		if r.links.parent == nil {
			return nil, false
		}
		parent, ok := r.links.parent()
		if !ok {
			return nil, false
		}
		settings["page"] = parent.String()
	case "@self", "":
		// With no page, the block shows the tree below the page it is on.
	default:
		return nil, false
	}
	return r.dynamic("page_tree", settings)
}

// includeMacro shows another page here. A page that includes itself stays a note, and loops
// between pages are stopped where they are shown (spec 012, D10).
func (r *storageReader) includeMacro(m macroCall) ([]document.Node, bool) {
	page, ok := r.pageParameter(m, "")
	if !ok || r.links.self != nil && page == r.links.self() {
		return nil, false
	}
	return r.dynamic(document.KindEmbeddedPage, map[string]any{"page": page.String()})
}

// excerptName is the name of an excerpt: the one the macro gives when it is a name here, else the
// default one.
func excerptName(given string) string {
	name := strings.TrimSpace(given)
	probe := document.Node{Type: document.TypeExcerpt, Attrs: map[string]any{"name": name},
		Content: []document.Node{{Type: document.TypeParagraph}}}
	if name == "" || !passesGate(probe) {
		return defaultExcerpt
	}
	return name
}

func (r *storageReader) excerptMacro(m macroCall) ([]document.Node, bool) {
	content := r.richBlocks(m.rich, m.depth)
	if len(content) == 0 {
		return nil, false
	}
	attrs := map[string]any{"name": excerptName(m.params["name"])}
	if strings.EqualFold(m.params["hidden"], "true") {
		attrs["hidden"] = true
	}
	return []document.Node{{Type: document.TypeExcerpt, Attrs: attrs, Content: content}}, true
}

func (r *storageReader) excerptIncludeMacro(m macroCall) ([]document.Node, bool) {
	page, ok := r.pageParameter(m, "")
	if !ok || r.links.self != nil && page == r.links.self() {
		return nil, false
	}
	settings := map[string]any{"page": page.String(), "frame": !strings.EqualFold(m.params["nopanel"], "true")}
	if name := m.params["name"]; name != "" {
		settings["name"] = excerptName(name)
	}
	return r.dynamic(document.KindShowExcerpt, settings)
}

// viewFileMacro shows a file of the import (D22).
func (r *storageReader) viewFileMacro(m macroCall) ([]document.Node, bool) {
	id, name, ok := r.fileParameter(m, "name")
	if !ok {
		return nil, false
	}
	return []document.Node{fileNode(id, name)}, true
}

func fileNode(id uuid.UUID, name string) document.Node {
	return document.Node{Type: document.TypeFile, Attrs: map[string]any{"attachment_id": id.String(), "filename": name}}
}

// drawioMacro shows the preview image of a drawing and its source, which Confluence keeps as two
// files of the page named after the drawing (D22).
func (r *storageReader) drawioMacro(m macroCall) ([]document.Node, bool) {
	name := strings.TrimSpace(m.params["diagramname"])
	if name == "" || r.links.file == nil {
		return nil, false
	}
	var out []document.Node
	if id, ok := r.links.file(name+".png", ""); ok {
		out = append(out, document.Node{Type: document.TypeImage, Attrs: map[string]any{"attachment_id": id.String(), "alt": name}})
	}
	if id, ok := r.links.file(name, ""); ok {
		out = append(out, fileNode(id, name))
	}
	return out, len(out) > 0
}

// detailsMacro is a block of page properties: the tables of its body. Other blocks of its body
// stay after it, so nothing of the page is lost.
func (r *storageReader) detailsMacro(m macroCall) ([]document.Node, bool) {
	var tables, rest []document.Node
	for _, b := range r.richBlocks(m.rich, m.depth) {
		if b.Type == document.TypeTable {
			tables = append(tables, b)
		} else {
			rest = append(rest, b)
		}
	}
	if len(tables) == 0 {
		return nil, false
	}
	attrs := map[string]any{}
	if id := strings.TrimSpace(m.params["id"]); id != "" {
		attrs["facts_id"] = id
	}
	if strings.EqualFold(m.params["hidden"], "true") {
		attrs["hidden"] = true
	}
	facts := document.Node{Type: document.TypePageFacts, Content: tables}
	if len(attrs) > 0 {
		facts.Attrs = attrs
	}
	return append([]document.Node{facts}, rest...), true
}

// detailsSummaryMacro is a report of page properties. It needs the labels that choose the pages:
// without them it would list every page of the space, which is not what the macro said.
func (r *storageReader) detailsSummaryMacro(m macroCall) ([]document.Node, bool) {
	labels := labelsOf(m.params)
	if len(labels) == 0 {
		return nil, false
	}
	settings := map[string]any{"labels": labels}
	if id := strings.TrimSpace(m.params["id"]); id != "" {
		settings["facts_id"] = id
	}
	if headings := commaList(m.params["headings"]); len(headings) > 0 {
		settings["columns"] = headings
	}
	if key := strings.TrimSpace(m.params["sortby"]); key != "" {
		settings["sort_key"] = key
	}
	settings["this_space"] = true
	return r.dynamic("facts_report", settings)
}

// commaList is a list of words written with commas, without the empty ones.
func commaList(value string) []any {
	var out []any
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// labelsOf are the labels a report of properties chooses by: the label parameter, or a query of
// the simple form label = "x" or label in ("x", "y"). Any other query chooses by more than labels,
// so it chooses none here.
func labelsOf(params map[string]string) []any {
	if labels := commaList(params["label"]); len(labels) > 0 {
		return labels
	}
	query := strings.TrimSpace(params["cql"])
	const word = "label"
	if len(query) < len(word) || !strings.EqualFold(query[:len(word)], word) {
		return nil
	}
	return labelsOfQuery(strings.TrimSpace(query[len(word):]))
}

// labelsOfQuery reads what follows "label" in a query: = "x", or in ("x", "y").
func labelsOfQuery(rest string) []any {
	var values string
	switch {
	case strings.HasPrefix(rest, "="):
		values = strings.TrimSpace(rest[1:])
	case len(rest) > 2 && strings.EqualFold(rest[:2], "in"):
		values = strings.Trim(strings.TrimSpace(rest[2:]), "()")
	default:
		return nil
	}
	var out []any
	for _, part := range strings.Split(values, ",") {
		part = strings.Trim(strings.TrimSpace(part), `"'`)
		if part == "" || strings.ContainsAny(part, ` "'()=<>!~`) {
			return nil
		}
		out = append(out, part)
	}
	return out
}
