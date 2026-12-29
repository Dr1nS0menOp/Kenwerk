// SPDX-License-Identifier: Apache-2.0

package document

import (
	"strings"
	"testing"
)

// footnotes holds each shape of a note with the lines that have to stay.
var footnotes = map[string]struct {
	source string
	want   []string
}{
	"one word":               {"Fact[^1].\n\n[^1]: Source\n", []string{"Fact[^1].", "[^1]: Source"}},
	"a sentence":             {"Fact[^1].\n\n[^1]: The source of it.\n", []string{"Fact[^1].", "[^1]: The source of it."}},
	"an address":             {"Fact[^a].\n\n[^a]: https://example.com/a\n", []string{"Fact[^a].", "[^a]: https://example.com/a"}},
	"an address in brackets": {"Fact[^a].\n\n[^a]: <https://example.com/a>\n", []string{"Fact[^a].", "[^a]: https://example.com/a"}},
	"a word and a title":     {"Fact[^a].\n\n[^a]: Source \"second edition\"\n", []string{"Fact[^a].", `[^a]: Source "second edition"`}},
	"two paragraphs":         {"Fact[^1].\n\n[^1]: First.\n\n    Second.\n\nAfter.\n", []string{"Fact[^1].", "[^1]: First.", "Second.", "After."}},
	"two notes":              {"A[^1] b[^2].\n\n[^1]: One\n[^2]: Two\n", []string{"A[^1] b[^2].", "[^1]: One", "[^2]: Two"}},
	"used twice":             {"A[^1] b[^1].\n\n[^1]: One\n", []string{"A[^1] b[^1].", "[^1]: One"}},
	"used nowhere":           {"A.\n\n[^1]: One\n", []string{"A.", "[^1]: One"}},
	"without its note":       {"A[^1].\n", []string{"A[^1]."}},
	"empty":                  {"A[^1].\n\n[^1]:\n", []string{"A[^1].", "[^1]:"}},
	"a list in the note":     {"A[^1].\n\n[^1]:\n    - One\n", []string{"A[^1].", "[^1]:", "One"}},
}

// A footnote is no part of the document format, so its mark and its text stay as words. Whatever
// the shape of the note, nothing of it may go without a trace.
func TestAFootnoteKeepsItsText(t *testing.T) {
	for name, test := range footnotes {
		t.Run(name, func(t *testing.T) {
			n, warnings := FromMarkdown([]byte(test.source), nil)
			var lines []string
			for _, block := range n.Content {
				if block.Type == TypeCodeBlock {
					t.Errorf("a part of the note became code: %q", BlockText(block))
				}
				lines = append(lines, BlockText(block))
			}
			if got, want := strings.Join(lines, "\n"), strings.Join(test.want, "\n"); got != want {
				t.Fatalf("read as\n%s\nwant\n%s", got, want)
			}
			if holds := strings.Contains(test.source, "]:"); holds != (len(warnings) == 1 && strings.Contains(warnings[0], "footnote")) {
				t.Errorf("warnings: %v", warnings)
			}
			raw := asJSON(t, n)
			first, err := Normalize([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			if _, again, _ := readBack(t, first); asJSON(t, again) != asJSON(t, first) {
				t.Errorf("the note changed on the way back\nfirst:  %s\nsecond: %s", asJSON(t, first), asJSON(t, again))
			}
		})
	}
}

// A tab before the mark reaches further than the space the quote or the item takes.
func TestAFootnoteAfterATabKeepsOnlyItsText(t *testing.T) {
	const want = "[^12]: note"
	for _, before := range []string{">\t", "> \t", "   >\t", "-\t", "1.\t"} {
		if n, _ := FromMarkdown([]byte(before+want), nil); BlockText(n) != want {
			t.Errorf("after %q the note was read as %q", before, BlockText(n))
		}
	}
}

// What a character means in Markdown is taken away with a backslash or an entity. Both belong to
// the notation and not to the text, or each time a page is read and written adds one more.
func TestEscapedTextComesBackAsItWas(t *testing.T) {
	for _, words := range []string{"a_b * [c] <d> `e` ~f~", `C:\temp\new`, "Fish & chips &amp; &lt;b&gt; &#38;", `\`, "1 < 2 && 3 > 2", "[^1]: note", "&nosuch;", "&copyright;"} {
		first := normalized(t, `{"type":"paragraph","content":[{"type":"text","text":`+quoted(t, words)+`}]}`)
		if markdown, again, _ := readBack(t, first); BlockText(again) != words {
			t.Errorf("%q came back as %q through %q", words, BlockText(again), markdown)
		}
	}
	for source, want := range map[string]string{`a\_b`: "a_b", "Fish &amp; chips": "Fish & chips", `\&amp;`: "&amp;", `C:\temp`: `C:\temp`, "&copy;": "\u00a9", "&copyright;": "&copyright;", "&semi;&#59;": ";;", "`a\\_b &amp;`": `a\_b &amp;`} {
		if n, _ := FromMarkdown([]byte(source), nil); BlockText(n) != want {
			t.Errorf("%q was read as %q, want %q", source, BlockText(n), want)
		}
	}
}

// A paragraph may start with what Markdown reads as something else, and it stays a paragraph.
func TestAParagraphStaysAParagraph(t *testing.T) {
	for _, words := range []string{"# no heading", "#", "- no list", "+ no list", "-", "1. no list", "12) no list", "> no quote", "---", "- - -", "==="} {
		first := normalized(t, `{"type":"paragraph","content":[{"type":"text","text":"Above"},{"type":"hardBreak"},{"type":"text","text":`+quoted(t, words)+`}]},
			{"type":"paragraph","content":[{"type":"text","text":`+quoted(t, words)+`}]}`)
		if markdown, again, _ := readBack(t, first); asJSON(t, again) != asJSON(t, first) {
			t.Errorf("%q was written as %q and became %s", words, markdown, asJSON(t, again))
		}
	}
	plain := normalized(t, `{"type":"paragraph","content":[{"type":"text","text":"#1 is -5 (1.5) + 2 > 3"}]}`)
	if got := ToMarkdown(plain, nil); got != "#1 is -5 (1.5) + 2 > 3\n" {
		t.Errorf("words that start nothing were changed: %q", got)
	}
}

// A line break after a backslash is a line break, and lines that look like the start of a table are text.
func TestLinesOfAParagraphStayItsLines(t *testing.T) {
	for _, lines := range [][2]string{{`C:\`, "next"}, {"a | b", "--- | ---"}, {"| a |", "| :-: |"}, {"a", ":--"}, {"a|b", "-|-"}} {
		first := normalized(t, `{"type":"paragraph","content":[{"type":"text","text":`+quoted(t, lines[0])+`},{"type":"hardBreak"},{"type":"text","text":`+quoted(t, lines[1])+`}]}`)
		if markdown, again, _ := readBack(t, first); asJSON(t, again) != asJSON(t, first) {
			t.Errorf("%q was written as %q and became %s", lines, markdown, asJSON(t, again))
		}
	}
}

// The words of an alert, written with a backslash, are only words.
func TestAnEscapedAlertStaysAQuote(t *testing.T) {
	first := normalized(t, `{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"[!NOTE] is a mark"}]}]}`)
	if markdown, again, _ := readBack(t, first); asJSON(t, again) != asJSON(t, first) {
		t.Errorf("%q became %s", markdown, asJSON(t, again))
	}
	if n, _ := FromMarkdown([]byte("> [!NOTE]\n> Mind this.\n"), nil); n.Content[0].Type != TypePanel || BlockText(n) != "Mind this." {
		t.Errorf("an alert was read as %s", asJSON(t, n))
	}
}

func quoted(t *testing.T, s string) string {
	t.Helper()
	return asJSON(t, Node{Type: s})[len(`{"type":`) : len(asJSON(t, Node{Type: s}))-1]
}

// Whatever cannot be kept as it was is said, and what a plain document holds is not.
func TestWhatIsLeftOutOfMarkdownIsReported(t *testing.T) {
	for name, test := range map[string]struct{ source, said string }{
		"a definition nobody uses":     {"Text.\n\n[plan]: https://example.com\n", "plan"},
		"the tooltip of a link":        {"[a](https://example.com \"Read this\")\n", "tooltip"},
		"columns that line up":         {"| A |\n| ---: |\n| 1 |\n", "line up"},
		"words after the language":     {"```go title=\"main.go\"\nx\n```\n", "after the language"},
		"a definition that is used":    {"See [plan].\n\n[plan]: https://example.com\n", ""},
		"a definition given twice":     {"See [plan].\n\n[plan]: https://example.com\n[plan]: https://example.org\n", "more than once"},
		"a definition with other case": {"See [the plan][PLAN].\n\n[Plan]: https://example.com\n", ""},
	} {
		_, warnings := FromMarkdown([]byte(test.source), nil)
		if test.said == "" && len(warnings) != 0 || test.said != "" && (len(warnings) != 1 || !strings.Contains(warnings[0], test.said)) {
			t.Errorf("%s: warnings %v, want one that names %q", name, warnings, test.said)
		}
	}
}

// A check box in a list that is no task list has no place in the format, but its state is content.
func TestACheckBoxInAnOrdinaryListKeepsItsState(t *testing.T) {
	n, _ := FromMarkdown([]byte("- [x] done\n- plain\n- [ ] open\n"), nil)
	if got := BlockText(n); got != "[x] done plain [ ] open" {
		t.Fatalf("read as %q", got)
	}
}

// A link that follows its page holds no title, and it may not disappear for that.
func TestALinkThatFollowsItsPageIsWrittenAsALink(t *testing.T) {
	const id = "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	n := normalized(t, `{"type":"paragraph","content":[{"type":"text","text":"See "},{"type":"pageLink","attrs":{"page_id":"`+id+`","fragment":"costs"}}]},
		{"type":"pageCard","attrs":{"page_id":"`+id+`"}},
		{"type":"paragraph","content":[{"type":"placeholderLink","attrs":{"title":"Not yet"}}]}`)
	if got, want := ToMarkdown(n, nil), "See [Linked page](/pages/"+id+"#costs)\n\n[Linked page](/pages/"+id+")\n\nNot yet\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
