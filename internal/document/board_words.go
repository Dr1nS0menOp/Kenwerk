// SPDX-License-Identifier: Apache-2.0

package document

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// BoardLine is the words of one shape of a board, with its link if it has one.
type BoardLine struct {
	Text string `json:"text"`
	Link string `json:"link,omitempty"`
}

// BoardPage is one page of a board with its words in reading order.
type BoardPage struct {
	Name  string      `json:"name"`
	Lines []BoardLine `json:"lines"`
}

// boardCell is what the words need of one cell.
type boardCell struct {
	id, parent   string
	x, y         float64
	label, extra BoardLine
}

// BoardPages gives the words of a board that passed the gate: the names of its pages and, per
// page, the labels and tooltips of its shapes, by their containers, then from top to bottom and
// left to right (spec 128, 6.3). A drawing that cannot be read has none.
func BoardPages(drawing string) []BoardPage {
	reader := &boardReader{left: MaxBytes}
	file, err := reader.read(drawing, elFile)
	if err != nil {
		return []BoardPage{}
	}
	pages := make([]BoardPage, 0, len(file.children))
	for _, page := range file.children {
		name, _ := page.attr("name")
		var cells []boardCell
		for _, model := range page.children {
			for _, root := range model.children {
				for _, element := range root.children {
					cells = append(cells, cellWords(element))
				}
			}
		}
		pages = append(pages, BoardPage{Name: strings.Join(strings.Fields(name), " "), Lines: readingOrder(cells)})
	}
	return pages
}

// cellWords reads a cell, or a shape with data and the cell inside it.
func cellWords(element *boardElement) boardCell {
	cell := element
	if element.name != elCell && len(element.children) > 0 {
		cell = element.children[0]
	}
	var out boardCell
	out.id, _ = element.attr("id")
	out.parent, _ = cell.attr("parent")
	style, _ := cell.attr("style")
	label, _ := cell.attr("value")
	if element.name != elCell {
		label, _ = element.attr("label")
		out.label.Link, _ = element.attr("link")
		tooltip, _ := element.attr("tooltip")
		out.extra.Text = plainWords(tooltip, opensMarkup(tooltip))
	}
	out.label.Text = plainWords(label, isHTMLStyle(style))
	for _, geometry := range cell.children {
		x, _ := geometry.attr("x")
		y, _ := geometry.attr("y")
		// The gate took numbers only; a cell without a place reads first.
		out.x, _ = strconv.ParseFloat(x, 64)
		out.y, _ = strconv.ParseFloat(y, 64)
	}
	return out
}

func plainWords(text string, isHTML bool) string {
	if isHTML {
		return labelWords(text)
	}
	return strings.Join(strings.Fields(text), " ")
}

// readingOrder walks the cells from those outside every other, each followed by what it holds.
// Cells that hold each other come last, so no word is lost.
func readingOrder(cells []boardCell) []BoardLine {
	outside, inside := nestCells(cells)
	place := func(a, b int) int {
		return cmp.Or(cmp.Compare(cells[a].y, cells[b].y), cmp.Compare(cells[a].x, cells[b].x), cmp.Compare(a, b))
	}
	lines := []BoardLine{}
	seen := make([]bool, len(cells))
	// A stack, not recursion: a board may hold thousands of cells inside each other.
	slices.SortFunc(outside, place)
	stack := slices.Clone(outside)
	slices.Reverse(stack)
	for next := 0; ; {
		if len(stack) == 0 {
			for next < len(cells) && seen[next] {
				next++
			}
			if next == len(cells) {
				return lines
			}
			stack = append(stack, next)
		}
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[i] {
			continue
		}
		seen[i] = true
		lines = appendWords(lines, cells[i])
		// Children are taken out of the map, so cells sharing an id are not walked twice.
		children := inside[cells[i].id]
		delete(inside, cells[i].id)
		slices.SortFunc(children, place)
		slices.Reverse(children)
		stack = append(stack, children...)
	}
}

// nestCells sorts the cells, by their index, into those outside every other and those inside a
// cell, by its id.
func nestCells(cells []boardCell) (outside []int, inside map[string][]int) {
	known := map[string]bool{}
	for _, c := range cells {
		known[c.id] = true
	}
	inside = map[string][]int{}
	for i, c := range cells {
		if c.parent == "" || !known[c.parent] {
			outside = append(outside, i)
		} else {
			inside[c.parent] = append(inside[c.parent], i)
		}
	}
	return outside, inside
}

func appendWords(lines []BoardLine, cell boardCell) []BoardLine {
	for _, line := range []BoardLine{cell.label, cell.extra} {
		if line.Text != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// BoardText gives the words of a board as lines of text, for search and for readers.
func BoardText(drawing string) string {
	var lines []string
	for _, page := range BoardPages(drawing) {
		if page.Name != "" {
			lines = append(lines, page.Name)
		}
		for _, line := range page.Lines {
			lines = append(lines, line.Text)
		}
	}
	return strings.Join(lines, "\n")
}
