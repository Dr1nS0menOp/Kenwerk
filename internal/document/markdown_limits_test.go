// SPDX-License-Identifier: Apache-2.0

package document

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// tableText is a table in Markdown of columns by lines, its header and the line below it included.
// Its other rows hold one cell.
func tableText(columns, lines int, prefix string) string {
	return prefix + strings.Repeat("a|", columns-1) + "a\n" + prefix + strings.Repeat("-|", columns-1) + "-\n" +
		strings.Repeat(prefix+"a\n", lines-2)
}

// A text past a limit is kept as it is, and the parser never starts: it would take far more memory
// than this test allows. The texts are only just too large.
func TestATextPastALimitOfTheReaderIsKeptAsText(t *testing.T) {
	const most = 10 << 20
	for name, source := range map[string]string{
		"a table":                     tableText(1000, 101, ""),
		"a table in a quote":          tableText(1000, 101, "> "),
		"a table in a list":           "- one\n\n" + tableText(1000, 101, "  "),
		"a table in a footnote":       "[^a]: one\n\n" + tableText(1000, 101, "    "),
		"tables together":             tableText(1000, 60, "") + "\n" + tableText(1000, 60, ""),
		"lists open over many lines":  strings.Repeat("- ", 40) + "a\n" + strings.Repeat("\n", 13000),
		"quotes inside each other":    strings.Repeat(">", 101) + " a",
		"footnotes inside each other": strings.Repeat("[^a]: ", 101) + "a",
	} {
		for entry, read := range map[string]func([]byte, AttachmentResolver) (Node, []string){"plain": FromMarkdown, "with merges": FromMarkdownWithMerges} {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			n, warnings := read([]byte(source), nil)
			took := time.Since(start)
			runtime.ReadMemStats(&after)
			if len(n.Content) != 1 || n.Content[0].Type != TypeCodeBlock || BlockText(n) != source || len(warnings) != 1 {
				t.Errorf("%s, %s: read as %d blocks with warnings %.200v", name, entry, len(n.Content), warnings)
			}
			if used := after.TotalAlloc - before.TotalAlloc; used > most || took > 2*time.Second {
				t.Errorf("%s, %s: took %d bytes and %s", name, entry, used, took)
			}
		}
	}
}

func TestATextWithinTheLimitsOfTheReaderIsRead(t *testing.T) {
	n, warnings := FromMarkdown([]byte(tableText(1000, 100, "")), nil)
	if len(n.Content) != 1 || n.Content[0].Type != TypeTable || len(warnings) != 0 {
		t.Errorf("the largest table was read as %s with %v", n.Content[0].Type, warnings)
	}
	// One column with a line at both sides is one column, and words with a line are no table.
	for name, source := range map[string]string{
		"a long table of one column": "| A |\n| --- |\n" + strings.Repeat("| 1 |\n", 5000),
		"words with lines":           strings.Repeat("a|", 5000) + "\n" + strings.Repeat("b\n", 100),
	} {
		if tooMuchToParse([]byte(source)) {
			t.Errorf("%s: refused", name)
		}
	}
}
