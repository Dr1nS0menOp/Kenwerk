// SPDX-License-Identifier: Apache-2.0

package document

import (
	"bytes"
	"slices"
	"strings"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
)

// Markdown has no merged cells, so a merged cell is written once and each other place it covers
// stays empty. Every value then keeps its own column and row. An assistant, which writes the text
// back, gets a mark in those places that says where the value stands, and reading the marks back
// gives the same table (spec 096, D75).
const (
	mergedLeft = "{merged left}"
	mergedUp   = "{merged up}"

	// maxMergeMarks is how many places without a value of their own one document may write. A
	// few cells may each claim a thousand columns and a thousand rows.
	maxMergeMarks = 50_000
	// maxSpan is the most columns or rows a cell may cover, as cleanCell keeps it.
	maxSpan = 1000

	tooManyMerges = "*(This table has more merged cells than Markdown can show, so its values may not stand in their own columns.)*"
)

// placed is a cell where it stands in the grid of its table, in columns from start up to end. A
// place a cell of an earlier row covers holds no cell.
type placed struct {
	cell       *Node
	start, end int
	// rows counts the row it stands in and those it covers below.
	rows int
}

// places are the first of the written columns it stands in and the first after it.
func (p placed) places(columns []int) (from, to int) {
	from, _ = slices.BinarySearch(columns, p.start)
	to, _ = slices.BinarySearch(columns, p.end)
	return from, to
}

// openSpan is a cell that also covers the next rows.
type openSpan struct{ start, end, rows int }

func spanOf(cell Node, key string) int {
	if v, ok := intAttr(cell.Attrs[key]); ok && v > 1 {
		return v
	}
	return 1
}

// tableGrid places every cell of a table, one list per row in the order of the columns. It
// answers false when cells cover more than maxMergeMarks places below them.
func tableGrid(table Node) ([][]placed, bool) {
	var open []openSpan
	grid := make([][]placed, 0, len(table.Content))
	covered := 0
	for i, row := range table.Content {
		if covered += len(open); covered > maxMergeMarks {
			return nil, false
		}
		var line []placed
		line, open = placeRow(row.Content, open, len(table.Content)-i)
		grid = append(grid, line)
	}
	return grid, true
}

// placeRow puts the cells of one row in the columns that no cell from above covers. rowsLeft
// counts this row and those below it: a cell cannot reach past the last.
func placeRow(cells []Node, open []openSpan, rowsLeft int) (line []placed, next []openSpan) {
	column := 0
	keep := func(p placed, rows int) {
		p.rows = rows
		line = append(line, p)
		if rows > 1 {
			next = append(next, openSpan{start: p.start, end: p.end, rows: rows - 1})
		}
		column = p.end
	}
	for len(cells) > 0 || len(open) > 0 {
		if len(open) > 0 && (open[0].start == column || len(cells) == 0) {
			keep(placed{start: open[0].start, end: open[0].end}, open[0].rows)
			open = open[1:]
			continue
		}
		end := column + spanOf(cells[0], "colspan")
		if len(open) > 0 {
			end = min(end, open[0].start)
		}
		keep(placed{cell: &cells[0], start: column, end: end}, min(spanOf(cells[0], "rowspan"), rowsLeft))
		cells = cells[1:]
	}
	return line, next
}

// startColumns are the columns a cell starts in. A column no cell starts in holds nothing of its
// own, so it is not written.
func startColumns(grid [][]placed) []int {
	var columns []int
	for _, line := range grid {
		for _, p := range line {
			columns = append(columns, p.start)
		}
	}
	slices.Sort(columns)
	return slices.Compact(columns)
}

// tableRows gives the text of every place in the rows of a table. It answers false when the
// document has too many merged cells to write them all; each row then holds its own cells alone.
func (w *mdWriter) tableRows(table Node) ([][]string, bool) {
	rows := make([][]string, 0, len(table.Content))
	if grid, columns, fits := markedGrid(table, w.mergeMarks); fits {
		for _, line := range grid {
			rows = append(rows, w.gridRow(line, columns))
		}
		return rows, true
	}
	for _, row := range table.Content {
		var texts []string
		for _, cell := range row.Content {
			texts = append(texts, w.cell(cell))
		}
		rows = append(rows, texts)
	}
	return rows, false
}

// markedGrid gives the grid of a table and its columns, and adds its places without a value to
// those of the tables before it. It answers false when the document then has too many.
func markedGrid(table Node, marks *int) (grid [][]placed, columns []int, fits bool) {
	if grid, fits = tableGrid(table); !fits {
		return nil, nil, false
	}
	columns = startColumns(grid)
	empty := 0
	for _, line := range grid {
		for _, p := range line {
			from, to := p.places(columns)
			empty += to - from - oneIf(p.cell != nil)
		}
	}
	*marks += empty
	return grid, columns, empty == 0 || *marks <= maxMergeMarks
}

// mergesOf counts the cells of a table that Markdown shows as merged: a column no cell starts in is
// not written, so a cell that covers only such columns besides its own is a plain one there.
func mergesOf(table Node) int {
	grid, fits := tableGrid(table)
	if !fits {
		grid = [][]placed{}
	}
	columns, merged := startColumns(grid), 0
	for _, line := range grid {
		for _, p := range line {
			from, to := p.places(columns)
			merged += oneIf(p.cell != nil && (to-from > 1 || p.rows > 1))
		}
	}
	if !fits {
		Walk(table, func(n Node) { merged += oneIf(spanOf(n, "colspan") > 1 || spanOf(n, "rowspan") > 1) })
	}
	return merged
}

// mergesLeftOut counts the merged cells of the tables that are written without marks (D77).
func mergesLeftOut(doc Node) int {
	marks, left := 0, 0
	Walk(doc, func(n Node) {
		if n.Type != TypeTable {
			return
		}
		if _, _, fits := markedGrid(n, &marks); !fits {
			left += mergesOf(n)
		}
	})
	return left
}

// gridRow writes one row: the text of its cells, and a mark or nothing in every other place they cover.
func (w *mdWriter) gridRow(line []placed, columns []int) []string {
	var row []string
	for _, p := range line {
		_, to := p.places(columns)
		mark := mergedUp
		if p.cell != nil {
			row = append(row, w.cell(*p.cell))
			mark = mergedLeft
		}
		for len(row) < to {
			if !w.merges {
				mark = ""
			}
			row = append(row, mark)
		}
	}
	return row
}

func (w *mdWriter) table(n Node, prefix string) {
	caption, below := TableCaption(n)
	if caption != "" && !below {
		w.line(prefix, "*"+escapeInline(caption)+"*")
		w.line(prefix, "")
	}
	rows, fits := w.tableRows(n)
	if !fits {
		w.line(prefix, tooManyMerges)
		w.line(prefix, "")
	}
	width := 1
	for _, row := range rows {
		width = max(width, len(row))
	}
	for i, row := range rows {
		if i == 0 {
			// Whoever reads the table drops what stands beyond its header.
			row = append(row, make([]string, width-len(row))...)
		}
		w.line(prefix, "| "+strings.Join(row, " | ")+" |")
		if i == 0 {
			w.line(prefix, "|"+strings.Repeat(" --- |", width))
		}
	}
	if caption != "" && below {
		w.line(prefix, "")
		w.line(prefix, "*"+escapeInline(caption)+"*")
	}
}

// cell writes what a cell holds on the one line it has.
func (w *mdWriter) cell(cell Node) string {
	inner := w.nested()
	inner.inCell = true
	inner.blocks(cell.Content, "")
	var lines []string
	for line := range strings.SplitSeq(inner.b.String(), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	text := strings.ReplaceAll(strings.Join(lines, "<br>"), "|", `\|`)
	if w.merges && isMergeMark(text) {
		return strings.Replace(text, "{", `\{`, 1)
	}
	return text
}

func isMergeMark(text string) bool {
	text = strings.TrimSpace(text)
	return text == mergedLeft || text == mergedUp
}

// readCell is a cell of a table in Markdown, with the merge mark it holds, if any.
type readCell struct {
	node  Node
	mark  string
	taken bool
}

func (c *converter) table(t *extast.Table) Node {
	var rows [][]readCell
	beyond := 0
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		rows = append(rows, c.tableRow(row))
		if c.cellsWritten(row) > len(t.Alignments) {
			beyond++
		}
	}
	if beyond > 0 {
		c.warn("Rows of a table with more cells than the header: %d. What stood beyond the header was left out.", beyond)
	}
	if slices.ContainsFunc(t.Alignments, func(a extast.Alignment) bool { return a != extast.AlignNone }) {
		c.warnOnce("How the columns of a table line up was left out.")
	}
	if stray := mergeCells(rows); stray > 0 {
		c.warn("Marks of a merged cell that follow no such cell: %d. An empty cell is in the place of each.", stray)
	}
	return tableNode(rows)
}

// tableRow reads the cells of one row, with their merge marks set apart.
func (c *converter) tableRow(row ast.Node) []readCell {
	kind := TypeTableCell
	if _, header := row.(*extast.TableHeader); header {
		kind = TypeTableHeader
	}
	var cells []readCell
	for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
		// An escaped mark is text, so the source decides and not what it means.
		if source := strings.TrimSpace(c.lines(cell)); c.merges && isMergeMark(source) {
			cells = append(cells, readCell{mark: source, node: Node{Type: kind, Content: []Node{{Type: TypeParagraph}}}})
			continue
		}
		cells = append(cells, readCell{node: Node{Type: kind, Content: c.cellContent(cell)}})
	}
	return cells
}

// cellContent gives the blocks of a cell. The writer puts a break between blocks, so an image or a
// file is a block in the place of its line, and that break belongs to no text. Images and files in a
// line with words follow those words.
func (c *converter) cellContent(cell ast.Node) []Node {
	if blocks := blocksOfLines(c.inline(cell, nil, nil)); len(blocks) > 0 {
		return blocks
	}
	return []Node{{Type: TypeParagraph}}
}

// blocksOfLines is cellContent for what stands in a cell, or nothing for an empty one.
func blocksOfLines(inline []Node) []Node {
	var out, words []Node
	open := false
	closeText := func() {
		if len(words) > 0 {
			out = append(out, Node{Type: TypeParagraph, Content: words})
		}
		words, open = nil, false
	}
	for _, line := range splitAtBreaks(inline) {
		text, blocks := apart(line)
		if len(blocks) == 0 || strings.TrimSpace(BlockText(Node{Content: text})) != "" {
			if open {
				words = append(words, Node{Type: TypeHardBreak})
			}
			words, open = append(words, text...), true
		}
		if len(blocks) > 0 {
			closeText()
			out = append(out, blocks...)
		}
	}
	closeText()
	return out
}

func splitAtBreaks(inline []Node) [][]Node {
	lines := [][]Node{nil}
	for _, n := range inline {
		if n.Type == TypeHardBreak {
			lines = append(lines, nil)
			continue
		}
		lines[len(lines)-1] = append(lines[len(lines)-1], n)
	}
	return lines
}

// apart parts the text of a line from the images, files and live blocks in it.
func apart(line []Node) (text, blocks []Node) {
	for _, n := range line {
		if n.Type == TypeImage || n.Type == TypeFile || n.Type == TypeDynamic {
			blocks = append(blocks, n)
			continue
		}
		text = append(text, n)
	}
	return mergeText(text), blocks
}

// cellsWritten counts the cells in the source of a row, which the parser cuts at the header.
func (c *converter) cellsWritten(row ast.Node) int {
	start := row.Pos()
	if _, body := row.(*extast.TableRow); !body || start < 0 || start >= len(c.src) {
		return 0
	}
	line, _, _ := bytes.Cut(c.src[start:], []byte("\n"))
	line = bytes.TrimSuffix(bytes.TrimPrefix(bytes.TrimSpace(line), []byte("|")), []byte("|"))
	cells := 1
	for i, b := range line {
		if b == '|' && (i == 0 || line[i-1] != '\\') {
			cells++
		}
	}
	return cells
}

// mergeCells gives each cell the places whose marks point to it, a full rectangle or none. It
// answers how many marks are left: they become the empty cells they already hold.
func mergeCells(rows [][]readCell) (stray int) {
	for r := range rows {
		for column := range rows[r] {
			cell := &rows[r][column]
			if cell.mark != "" {
				if !cell.taken {
					stray++
				}
				continue
			}
			wide := 1
			for wide < maxSpan && allMarked(rows, r, column+wide, 1, mergedLeft) {
				wide++
			}
			tall := 1
			for tall < maxSpan && allMarked(rows, r+tall, column, wide, mergedUp) {
				take(rows[r+tall][column : column+wide])
				tall++
			}
			take(rows[r][column+1 : column+wide])
			cell.node.Attrs = spanAttrs(wide, tall)
		}
	}
	return stray
}

// allMarked says whether count cells of row r, from a column on, all hold mark.
func allMarked(rows [][]readCell, r, column, count int, mark string) bool {
	if r >= len(rows) || column+count > len(rows[r]) {
		return false
	}
	return !slices.ContainsFunc(rows[r][column:column+count], func(c readCell) bool { return c.mark != mark })
}

func take(cells []readCell) {
	for i := range cells {
		cells[i].taken = true
	}
}

func spanAttrs(wide, tall int) map[string]any {
	attrs := map[string]any{}
	if wide > 1 {
		attrs["colspan"] = wide
	}
	if tall > 1 {
		attrs["rowspan"] = tall
	}
	if len(attrs) == 0 {
		return nil
	}
	return attrs
}

// tableNode is the table without the places its merged cells took. A row that holds no cell of
// its own stays, or the cells above it would reach one row too far.
func tableNode(rows [][]readCell) Node {
	table := Node{Type: TypeTable}
	for _, cells := range rows {
		if len(cells) == 0 {
			continue
		}
		row := Node{Type: TypeTableRow}
		for _, cell := range cells {
			if !cell.taken {
				row.Content = append(row.Content, cell.node)
			}
		}
		table.Content = append(table.Content, row)
	}
	return table
}
