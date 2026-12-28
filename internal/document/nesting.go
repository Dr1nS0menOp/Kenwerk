// SPDX-License-Identifier: Apache-2.0

package document

import "strings"

const (
	// listLevels is what one level of a list adds to the depth of a document: the list and its item.
	listLevels = 2
	// maxListDigits is how many digits the number of a list item has at most in Markdown.
	maxListDigits = 9
)

// NestsTooDeep says whether Markdown opens more quotes and lists inside each other than a document may
// hold (MaxDepth), so it is refused before the parser reads it: the work of the parser grows with the
// square of that depth, and a few kilobytes took seconds (spec 127, D92). It reads each line once and
// also counts lines of code; no real text comes near the limit.
func NestsTooDeep(markdown string) bool {
	for line := range strings.SplitSeq(markdown, "\n") {
		if opensLevels(line) > MaxDepth {
			return true
		}
	}
	return false
}

// opensLevels counts the levels the markers at the start of a line stand for. Space before a marker
// counts too, a level a column, because a list inside a list is indented by at least two.
func opensLevels(line string) int {
	levels, between := 0, 0
	for levels <= MaxDepth {
		rest := strings.TrimLeft(line, " \t")
		space := len(line) - len(rest) - between
		length, opened := containerMarker(rest)
		if length == 0 || isRule(rest) {
			break
		}
		levels += opened + max(space, 0)
		// One space belongs to the marker before it.
		line, between = rest[length:], 1
	}
	return levels
}

// containerMarker is the length of the quote or list marker text starts with, and the levels it
// opens. The length is 0 when there is none.
func containerMarker(text string) (length, levels int) {
	if strings.HasPrefix(text, ">") {
		return 1, 1
	}
	length = listMarker(text)
	rest := text[length:]
	if length == 0 || rest != "" && !strings.ContainsRune(" \t", rune(rest[0])) {
		return 0, 0
	}
	return length, listLevels
}

// listMarker is the length of the mark or number of a list item at the start of text, or 0.
func listMarker(text string) int {
	digits := len(text) - len(strings.TrimLeft(text, "0123456789"))
	if digits > maxListDigits || digits == len(text) {
		return 0
	}
	marks := "-+*"
	if digits > 0 {
		marks = ".)"
	}
	if !strings.ContainsRune(marks, rune(text[digits])) {
		return 0
	}
	return digits + 1
}

// isRule says whether a line is a horizontal rule, whose marks look like those of lists.
func isRule(text string) bool {
	return strings.Trim(text, "- \t\r") == "" || strings.Trim(text, "* \t\r") == ""
}
