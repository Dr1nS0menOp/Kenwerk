// SPDX-License-Identifier: Apache-2.0

package document

import "strings"

const (
	// listLevels is what one level of a list adds to the depth of a document: the list and its item.
	listLevels = 2
	// maxListDigits is how many digits the number of a list item has at most in Markdown.
	maxListDigits = 9
	// maxOpenLines is how many lines the levels of a text may stay open together. The parser looks at
	// every open level on every line, also on a blank one.
	maxOpenLines = 1_000_000
	// tabColumns is how many columns a tab moves a line at most.
	tabColumns = 4
)

// NestsTooDeep says whether Markdown opens more quotes, lists and footnotes inside each other than a
// document may hold (MaxDepth), or keeps them open over more lines than maxOpenLines, so it is refused
// before the parser reads it: the work of the parser grows with the square of that depth, and a few
// kilobytes took seconds (spec 127, D92). It reads each line once and also counts lines of code; no
// real text comes near the limits.
func NestsTooDeep(markdown string) bool {
	n := nestingOf(markdown)
	return n.deepest > MaxDepth || n.openLines > maxOpenLines
}

// nesting is how deep a text nests, and over how many lines its levels stay open together.
type nesting struct{ deepest, openLines int }

// nestingOf counts at least what the parser opens, never less: a level is open after a line only when
// it was open before or a marker of the line opens it, and when the line has room for it before its
// text. It stops at the first limit it passes.
func nestingOf(markdown string) nesting {
	var n nesting
	open, afterBlank := 0, true
	for line := range strings.SplitSeq(markdown, "\n") {
		blank := strings.Trim(line, lineSpace) == ""
		if !blank {
			at := levelsOf(line)
			now := min(at.columns, open+at.opened)
			if !afterBlank {
				now = max(now, open) // it may go on with the text above it, which closes nothing
			}
			open = now
		}
		afterBlank = blank
		n.deepest = max(n.deepest, open)
		n.openLines += open
		if n.deepest > MaxDepth || n.openLines > maxOpenLines {
			break
		}
	}
	return n
}

// lineLevels is what the start of a line says about the levels around its text.
type lineLevels struct {
	// opened is how many levels its markers open at most.
	opened int
	// columns is how many levels it has room for: those of its markers, and one for each column of
	// space before the text, because a level that goes on from the line above takes at least one.
	columns int
}

// levelsOf counts the levels at the start of a line, up to the first past MaxDepth.
func levelsOf(line string) lineLevels {
	var at lineLevels
	between := 0
	for at.opened <= MaxDepth {
		rest := strings.TrimLeft(line, " \t")
		space := line[:len(line)-len(rest)]
		at.columns += max(len(space)+(tabColumns-1)*strings.Count(space, "\t")-between, 0)
		length, opened := containerMarker(rest)
		if length == 0 || isRule(rest) {
			break
		}
		at.columns += opened
		at.opened += opened
		// One space belongs to the marker before it.
		line, between = rest[length:], 1
	}
	return at
}

// footnoteMarker is the length of the start of a footnote, [^name]:, at the start of text, or 0.
func footnoteMarker(text string) int {
	if !strings.HasPrefix(text, "[^") {
		return 0
	}
	for i := len("[^"); i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case ']':
			if strings.HasPrefix(text[i:], "]:") {
				return i + len("]:")
			}
			return 0
		}
	}
	return 0
}

// containerMarker is the length of the quote, footnote or list marker text starts with, and the
// levels it opens. The length is 0 when there is none.
func containerMarker(text string) (length, levels int) {
	if strings.HasPrefix(text, ">") {
		return 1, 1
	}
	if length = footnoteMarker(text); length > 0 {
		return length, 1
	}
	length = listMarker(text)
	rest := text[length:]
	if length == 0 || rest != "" && !strings.ContainsRune(lineSpace, rune(rest[0])) {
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

// isRule says whether a line is a horizontal rule: three or more of one mark, which look like those of
// lists. One or two are empty items of a list.
func isRule(text string) bool {
	for _, mark := range []string{"-", "*"} {
		if strings.Trim(text, mark+lineSpace) == "" && strings.Count(text, mark) > 2 {
			return true
		}
	}
	return false
}
