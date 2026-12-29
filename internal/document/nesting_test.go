// SPDX-License-Identifier: Apache-2.0

package document

import (
	"strings"
	"testing"
)

func TestMarkdownThatNestsPastTheDepthOfADocumentIsSeenBeforeParsing(t *testing.T) {
	steps := func(marker string, indent, lines int) string {
		var b strings.Builder
		for n := range lines {
			b.WriteString(strings.Repeat(" ", n*indent) + marker + "a\n")
		}
		return b.String()
	}
	for name, text := range map[string]string{
		"lists on one line":                 "# T\n\n" + strings.Repeat("- ", 5000) + "a",
		"quotes on one line":                "# T\n\n" + strings.Repeat(">", 5000) + " a",
		"numbers on one line":               strings.Repeat("1. ", MaxDepth) + "a",
		"both on one line":                  strings.Repeat("> - ", MaxDepth) + "a",
		"a rule at the end":                 strings.Repeat("+ ", MaxDepth) + "---",
		"a step on each line":               steps("- ", 2, MaxDepth),
		"wide steps":                        strings.Repeat("- ", 40) + "a\n" + strings.Repeat(" ", 80) + strings.Repeat("- ", 40) + "a",
		"footnotes on one line":             strings.Repeat("[^a]: ", MaxDepth+1) + "a",
		"footnotes, no space":               strings.Repeat("[^a]:", MaxDepth+1) + "a",
		"footnotes and quotes":              strings.Repeat(`[^\]b]: > `, MaxDepth/2+1) + "a",
		"quotes in a footnote":              "[^a]: " + strings.Repeat("> ", MaxDepth) + "a",
		"lists in a footnote":               "[^a]: " + strings.Repeat("- ", MaxDepth/2) + "a",
		"steps of a tab":                    strings.Repeat("- ", 40) + "a\n" + strings.Repeat("\t", 20) + strings.Repeat("- ", 40) + "a",
		"lists over blank lines":            strings.Repeat("- ", 40) + "a\n" + strings.Repeat("\n", 13_000),
		"lists over blank lines of a quote": "> " + strings.Repeat("- ", 40) + "a\n" + strings.Repeat(">\n", 13_000),
		"lists over lines of text":          strings.Repeat("- ", 40) + "a\n" + strings.Repeat("5. b\n", 13_000),
	} {
		if !NestsTooDeep(text) {
			t.Errorf("%s: not seen", name)
		}
	}
	for name, text := range map[string]string{
		"nothing":             "",
		"text":                "# Plan\n\nFirst, 2 - 1 = 1.\n- one\n  - two\n    1. three\n> a quote\n> - in it\n",
		"rules":               strings.Repeat("- ", 5000) + "\n" + strings.Repeat("* ", 5000) + "\n" + strings.Repeat("-", 5000),
		"emphasis":            strings.Repeat("*a* ", 5000) + strings.Repeat("**", 500),
		"code with marks":     "```\n" + strings.Repeat(" ", 300) + "- x\n" + strings.Repeat("\t", 90) + "> y\n```",
		"code in a quote":     "> " + strings.Repeat(" ", 300) + "- a",
		"deep code":           "```\n" + strings.Repeat(" ", 300) + "return x\n```",
		"a long table":        "|" + strings.Repeat("a|", 3000),
		"a long number":       strings.Repeat("9", 5000) + ". a",
		"the deepest it may":  strings.Repeat(">", MaxDepth) + " a",
		"marks of footnotes":  strings.Repeat("a[^1] ", 5000) + "\n\n" + strings.Repeat("[^1]: b\n", 5000),
		"a footnote unclosed": strings.Repeat("[^", 5000),
		"many short lists":    strings.Repeat("- a\n  - b\n\n", 50_000),
		"code after a list":   strings.Repeat("- a\n\n", 40) + "```\n" + strings.Repeat(strings.Repeat(" ", 90)+"x\n\n", 20_000),
	} {
		if NestsTooDeep(text) {
			t.Errorf("%s: refused", name)
		}
	}
}
