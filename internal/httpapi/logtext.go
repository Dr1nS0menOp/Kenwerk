// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"strings"
	"unicode"
)

// logText gives text for a line of the log with every character that could end the line or move a
// terminal made harmless, so text that came from a request cannot start a line the server never wrote.
// The log of the app is JSON, which escapes these too, but a line must not depend on the handler of
// the day. A line break is written as \n or \r, and any other control character, and the separators of
// lines and paragraphs, become U+FFFD.
func logText(text string) string {
	text = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\r' && unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp) {
			return unicode.ReplacementChar
		}
		return r
	}, text)
	return strings.ReplaceAll(strings.ReplaceAll(text, "\n", `\n`), "\r", `\r`)
}
