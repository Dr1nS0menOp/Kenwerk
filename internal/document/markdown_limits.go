// SPDX-License-Identifier: Apache-2.0

package document

import "bytes"

// maxTableCells is how many cells the tables of one Markdown text may have, columns times rows. No
// page holds more: a cell takes over 50 bytes of the MaxBytes of a document.
const maxTableCells = 100_000

// tooMuchToParse reports whether a text is past a limit of the reader. It is asked before the parser
// starts, for every text that is read as Markdown.
func tooMuchToParse(source []byte) bool {
	return tooHardToParse(source) || tooManyCells(source) || NestsTooDeep(string(source))
}

// tooManyCells counts columns times rows, because every row gets the width of the header. It takes
// the lines up to a blank one as one table, whatever quote, list or footnote they stand in.
func tooManyCells(source []byte) bool {
	cells, rows, columns := 0, 0, 0
	for line := range bytes.SplitSeq(source, []byte("\n")) {
		if len(bytes.Trim(line, " \t\r>")) == 0 {
			cells += columns * rows
			rows, columns = 0, 0
			continue
		}
		rows++
		columns = max(columns, columnsBelowHeader(line))
		if cells+columns*rows > maxTableCells {
			return true
		}
	}
	return false
}

// columnsBelowHeader is how many columns a line under the header of a table gives it, or 0 for any
// other line.
func columnsBelowHeader(line []byte) int {
	line = bytes.Trim(line, " \t\r\v\f>")
	pipes := bytes.Count(line, []byte("|"))
	if pipes == 0 || !bytes.Contains(line, []byte("-")) || len(bytes.Trim(line, " \t\r\v\f>|:-")) > 0 {
		return 0
	}
	return pipes + 1 - oneIf(line[0] == '|') - oneIf(line[len(line)-1] == '|')
}
