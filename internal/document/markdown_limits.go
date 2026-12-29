// SPDX-License-Identifier: Apache-2.0

package document

import (
	"bytes"
	"fmt"
)

// maxTableCells is how many cells the tables of one Markdown text may have, columns times rows. No
// page holds more: a cell takes over 50 bytes of the MaxBytes of a document.
const maxTableCells = 100_000

// tooMuchToParse reports whether a text is past a limit of the reader. It is asked before the parser
// starts, for every text that is read as Markdown.
func tooMuchToParse(source []byte) bool { return PastReaderLimit(source) != "" }

// PastReaderLimit names the limit a text is past, for whoever refuses it, or gives nothing when it
// can be read as Markdown. FromMarkdown keeps such a text as code.
func PastReaderLimit(source []byte) string {
	switch {
	case tooHardToParse(source):
		return fmt.Sprintf("it holds more than %d brackets, stars, line ends and other marks without a blank line between them", maxMarkdownBlockMarks)
	case tableCells(source) > maxTableCells:
		return fmt.Sprintf("its tables have more than %d cells, columns times rows", maxTableCells)
	case NestsTooDeep(string(source)):
		return fmt.Sprintf("its lists, quotes and footnotes stand more than %d levels inside each other, or stay open over too many lines", MaxDepth)
	}
	return ""
}

// lineSpace is what a line that is blank to the parser may hold. Any other space is text to it, such
// as one that does not break.
const lineSpace = " \t\r"

// tableCells is at least how many cells the parser makes: columns times rows, because every row gets
// the width of the header. It takes the lines up to a blank one as one table, whatever quote, list or
// footnote they stand in, and only a line of nothing but space as blank.
func tableCells(source []byte) int {
	cells, rows, columns := 0, 0, 0
	for line := range bytes.SplitSeq(source, []byte("\n")) {
		if len(bytes.Trim(line, lineSpace)) == 0 {
			cells += columns * rows
			rows, columns = 0, 0
			continue
		}
		rows++
		columns = max(columns, columnsBelowHeader(line))
	}
	return cells + columns*rows
}

// columnsBelowHeader is how many columns a line under the header of a table gives it, or 0 for any
// other line.
func columnsBelowHeader(line []byte) int {
	line = bytes.Trim(line, " \t\r\v\f>")
	pipes := bytes.Count(line, []byte("|"))
	if !bytes.Contains(line, []byte("-")) || len(bytes.Trim(line, " \t\r\v\f>|:-")) > 0 {
		return 0
	}
	return pipes + 1 - oneIf(line[0] == '|') - oneIf(line[len(line)-1] == '|')
}
