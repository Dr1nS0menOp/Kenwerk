// SPDX-License-Identifier: Apache-2.0

package document

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// spanned is a cell of a test table that covers wide columns and tall rows.
func spanned(kind, words string, wide, tall int) string {
	return fmt.Sprintf(`{"type":%q,"attrs":{"colspan":%d,"rowspan":%d},"content":[{"type":"paragraph","content":[{"type":"text","text":%q}]}]}`,
		kind, wide, tall, words)
}

func cellOf(words string) string { return spanned(TypeTableCell, words, 1, 1) }

func headOf(words string) string { return spanned(TypeTableHeader, words, 1, 1) }

func rowOf(cells ...string) string {
	return `{"type":"tableRow","content":[` + strings.Join(cells, ",") + `]}`
}

func tableOf(rows ...string) string {
	return `{"type":"table","content":[` + strings.Join(rows, ",") + `]}`
}

func normalized(t *testing.T, blocks string) Node {
	t.Helper()
	n, err := Normalize(doc(blocks))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// readBack writes a document as Markdown and reads that again, through the gate.
func readBack(t *testing.T, n Node) (string, Node, []string) {
	t.Helper()
	markdown := ToMarkdownWithMerges(n, nil)
	back, warnings := FromMarkdownWithMerges([]byte(markdown), nil)
	raw, err := Marshal(back)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Normalize(raw)
	if err != nil {
		t.Fatalf("what was written does not pass the gate: %v\n%s", err, markdown)
	}
	return markdown, again, warnings
}

func asJSON(t *testing.T, n Node) string {
	t.Helper()
	raw, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

var mergeHead = rowOf(headOf("Service"), headOf("Environment"), headOf("State"))

// mergedTables holds each kind of merge with the lines an assistant has to read.
var mergedTables = map[string]struct {
	table string
	want  []string
}{
	"a cell over two rows": {
		tableOf(mergeHead, rowOf(spanned(TypeTableCell, "Mail", 1, 2), cellOf("Test"), cellOf("fine")), rowOf(cellOf("Production"), cellOf("down"))),
		[]string{"| Service | Environment | State |", "| --- | --- | --- |", "| Mail | Test | fine |", "| {merged up} | Production | down |"},
	},
	"a cell over two rows in the middle": {
		tableOf(mergeHead, rowOf(cellOf("Mail"), spanned(TypeTableCell, "Test", 1, 2), cellOf("fine")), rowOf(cellOf("Wiki"), cellOf("down"))),
		[]string{"| Service | Environment | State |", "| --- | --- | --- |", "| Mail | Test | fine |", "| Wiki | {merged up} | down |"},
	},
	"a cell over two columns": {
		tableOf(mergeHead, rowOf(spanned(TypeTableCell, "Mail", 2, 1), cellOf("fine")), rowOf(cellOf("Wiki"), cellOf("Test"), cellOf("down"))),
		[]string{"| Service | Environment | State |", "| --- | --- | --- |", "| Mail | {merged left} | fine |", "| Wiki | Test | down |"},
	},
	"a cell over two columns and two rows": {
		tableOf(mergeHead, rowOf(spanned(TypeTableCell, "Mail", 2, 2), cellOf("fine")), rowOf(cellOf("down")), rowOf(cellOf("Wiki"), cellOf("Test"), cellOf("fine"))),
		[]string{"| Service | Environment | State |", "| --- | --- | --- |", "| Mail | {merged left} | fine |", "| {merged up} | {merged up} | down |", "| Wiki | Test | fine |"},
	},
	"a header over two columns": {
		tableOf(rowOf(headOf("Service"), spanned(TypeTableHeader, "State", 2, 1)), rowOf(cellOf("Mail"), cellOf("fine"), cellOf("today"))),
		[]string{"| Service | State | {merged left} |", "| --- | --- | --- |", "| Mail | fine | today |"},
	},
	"a header over two rows": {
		tableOf(rowOf(spanned(TypeTableHeader, "Service", 1, 2), headOf("State")), rowOf(cellOf("fine")), rowOf(cellOf("Mail"), cellOf("down"))),
		[]string{"| Service | State |", "| --- | --- |", "| {merged up} | fine |", "| Mail | down |"},
	},
	"a row that only holds what comes from above": {
		tableOf(rowOf(headOf("A"), headOf("B")), rowOf(spanned(TypeTableCell, "1", 1, 2), spanned(TypeTableCell, "2", 1, 2)), rowOf(), rowOf(cellOf("3"), cellOf("4"))),
		[]string{"| A | B |", "| --- | --- |", "| 1 | 2 |", "| {merged up} | {merged up} |", "| 3 | 4 |"},
	},
}

// Each value stands under its own column and in its own row, a merged place says so, and the
// table that is read back is the table that was written.
func TestMergedCellsKeepEveryValueInItsColumnAndRow(t *testing.T) {
	for name, test := range mergedTables {
		t.Run(name, func(t *testing.T) {
			first := normalized(t, test.table)
			markdown, again, warnings := readBack(t, first)
			if want := strings.Join(test.want, "\n") + "\n"; markdown != want {
				t.Fatalf("written as\n%s\nwant\n%s", markdown, want)
			}
			if len(warnings) != 0 {
				t.Errorf("warnings: %v", warnings)
			}
			if a, b := asJSON(t, first), asJSON(t, again); a != b {
				t.Errorf("the table changed\nfirst:  %s\nsecond: %s", a, b)
			}
		})
	}
}

// Export and everything built on it must not change for a table that merges nothing.
func TestATableWithoutMergedCellsIsWrittenAsBefore(t *testing.T) {
	n := normalized(t, tableOf(rowOf(headOf("A"), headOf("B")), rowOf(cellOf("1 | 2"), cellOf("")), rowOf(cellOf("x_y"), cellOf("z"))))
	if got, want := ToMarkdown(n, nil), "| A | B |\n| --- | --- |\n| 1 \\| 2 |  |\n| x\\_y | z |\n"; got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTextThatLooksLikeAMergedCellStaysText(t *testing.T) {
	first := normalized(t, tableOf(rowOf(headOf("A"), headOf("B")), rowOf(cellOf("1"), cellOf("{merged left}")), rowOf(cellOf("{merged up}"), cellOf("2"))))
	markdown, again, warnings := readBack(t, first)
	if a, b := asJSON(t, first), asJSON(t, again); a != b || len(warnings) != 0 {
		t.Fatalf("the text became a merge: %v\n%s\n%s\n%s", warnings, a, b, markdown)
	}
}

// Whatever a person types in a cell stays what they typed, also where a mark would be a merge.
func TestWordsAPersonTypedNeverBecomeAMerge(t *testing.T) {
	for _, words := range []string{"{merged left}", "{merged up}", " {merged left} ", "{merged left} {merged up}", `\{merged up}`, "{Merged left}", "&#123;merged left}"} {
		for _, marks := range []string{`[]`, `[{"type":"bold"}]`, `[{"type":"code"}]`} {
			typed := `"content":[{"type":"paragraph","content":[{"type":"text","text":` + quoted(t, words) + `,"marks":` + marks + `}]}]}`
			body, head := `{"type":"tableCell",`+typed, `{"type":"tableHeader",`+typed
			first := normalized(t, tableOf(rowOf(headOf("A"), head), rowOf(cellOf("1"), body), rowOf(body, cellOf("2"))))
			markdown, again, warnings := readBack(t, first)
			if raw := asJSON(t, again); strings.Contains(raw, "span") || len(warnings) != 0 || strings.Count(BlockText(again), strings.TrimSpace(words)) < 3 {
				t.Errorf("%q with marks %s became %s\n%s%v", words, marks, raw, markdown, warnings)
			}
		}
	}
}

// Only a reader who writes the text back asks for the marks. An export, a paste, an import and an
// answer of an AI provider use the plain converter: it writes none and takes them for words.
func TestThePlainConverterKnowsNoMergeMarks(t *testing.T) {
	merged := normalized(t, tableOf(rowOf(headOf("A"), headOf("B")), rowOf(spanned(TypeTableCell, "1", 2, 2)), rowOf(), rowOf(cellOf("3"), cellOf("4"))))
	if got, want := ToMarkdown(merged, nil), "| A | B |\n| --- | --- |\n| 1 |  |\n|  |  |\n| 3 | 4 |\n"; got != want {
		t.Errorf("written as\n%s\nwant\n%s", got, want)
	}
	if text := Text(merged); strings.Contains(text, "merged") {
		t.Errorf("the search text holds a mark: %q", text)
	}
	source := "| A | B |\n| --- | --- |\n| 1 | {merged left} |\n| {merged up} | 2 |\n"
	read, warnings := FromMarkdown([]byte(source), nil)
	if raw := asJSON(t, read); strings.Contains(raw, "span") || len(warnings) != 0 || ToMarkdown(read, nil) != source {
		t.Errorf("words became a merge: %v %s", warnings, raw)
	}
}

func TestAMergeMarkThatFollowsNoCellIsReported(t *testing.T) {
	for name, source := range map[string]string{
		"left in the first column":    "| A | B |\n| --- | --- |\n| {merged left} | 1 |\n",
		"up in the first row":         "| {merged up} | B |\n| --- | --- |\n| 1 | 2 |\n",
		"up below half a merged cell": "| A | B |\n| --- | --- |\n| 1 | {merged left} |\n| {merged up} | 2 |\n",
	} {
		n, warnings := FromMarkdownWithMerges([]byte(source), nil)
		if len(warnings) != 1 || !strings.Contains(warnings[0], "merged cell") {
			t.Errorf("%s: warnings %v", name, warnings)
		}
		if text := BlockText(n); strings.Contains(text, "merged") || !strings.Contains(text, "1") || !strings.Contains(text, "2") && !strings.Contains(text, "B") {
			t.Errorf("%s: read as %q", name, text)
		}
	}
}

// A line break, a list or code in a cell must not end its row: the values after it would move.
func TestWhatACellHoldsStaysOnTheLineOfItsRow(t *testing.T) {
	para := `{"type":"paragraph","content":[{"type":"text","text":"one"},{"type":"hardBreak"},{"type":"text","text":"two"}]}`
	item := func(words string) string {
		return `{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"` + words + `"}]}]}`
	}
	for name, test := range map[string]struct{ blocks, want string }{
		"a line break":   {para, "one<br>two"},
		"two paragraphs": {`{"type":"paragraph","content":[{"type":"text","text":"one"}]},{"type":"paragraph","content":[{"type":"text","text":"two"}]}`, "one<br>two"},
		"a list":         {`{"type":"bulletList","content":[` + item("one") + `,` + item("two") + `]}`, "- one<br>- two"},
		"code":           {`{"type":"codeBlock","content":[{"type":"text","text":"a := 1\nb|c"}]}`, "`a := 1`<br>`b\\|c`"},
		"a heading":      {`{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"one"}]}`, "one"},
	} {
		cell := `{"type":"tableCell","content":[` + test.blocks + `]}`
		n := normalized(t, tableOf(rowOf(headOf("A"), headOf("B")), rowOf(cell, cellOf("next"))))
		if got, want := ToMarkdown(n, nil), "| A | B |\n| --- | --- |\n| "+test.want+" | next |\n"; got != want {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, want)
		}
	}
	back, warnings := FromMarkdown([]byte("| A |\n| --- |\n| one<br>two |\n"), nil)
	if raw := asJSON(t, back); !strings.Contains(raw, `"hardBreak"`) || len(warnings) != 0 {
		t.Fatalf("a line break in a cell is lost: %v %s", warnings, raw)
	}
}

// A header with fewer cells than a row below it would make every reader drop the values beyond it.
func TestTheHeaderIsAsWideAsTheWidestRow(t *testing.T) {
	n := normalized(t, tableOf(rowOf(headOf("A")), rowOf(cellOf("1"), cellOf("2"))))
	if got, want := ToMarkdown(n, nil), "| A |  |\n| --- | --- |\n| 1 | 2 |\n"; got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestValuesBeyondTheHeaderAreReported(t *testing.T) {
	_, warnings := FromMarkdown([]byte("| A | B |\n| --- | --- |\n| 1 | 2 | 3 |\n| 1 \\| 2 | 3 |\n"), nil)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "more cells than the header") {
		t.Fatalf("warnings: %v", warnings)
	}
	if _, warnings := FromMarkdown([]byte("| A | B |\n| --- | --- |\n| 1 \\| 2 | 3 |\n"), nil); len(warnings) != 0 {
		t.Fatalf("an escaped line between cells was counted: %v", warnings)
	}
}

// A few cells may claim a thousand columns and rows each: writing them out must stay small, and
// say so when the merges are left out.
func TestHugeMergesStaySmallInMarkdown(t *testing.T) {
	wide := normalized(t, tableOf(rowOf(spanned(TypeTableHeader, "A", 1000, 1), headOf("B")), rowOf(cellOf("1"))))
	if got := ToMarkdown(wide, nil); len(got) > 200 || !strings.Contains(got, "| A | B |") {
		t.Fatalf("a column no cell starts in is written: %.300s", got)
	}

	cells := make([]string, 1000)
	for i := range cells {
		cells[i] = spanned(TypeTableCell, "x", 1000, 1000)
	}
	rows := []string{rowOf(cells...)}
	for range 999 {
		rows = append(rows, rowOf())
	}
	table := normalized(t, tableOf(rows...))
	start := time.Now()
	got := ToMarkdown(Node{Type: TypeDoc, Content: []Node{table.Content[0], table.Content[0]}}, nil)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %s", took)
	}
	if len(got) > 2<<20 || !strings.Contains(got, "more merged cells than Markdown can show") {
		t.Fatalf("%d bytes, without a word about the merges: %.200s", len(got), got)
	}
}

// The limit is for the whole document: many tables below it would together still be too much.
func TestTheMergesOfAllTablesShareOneLimit(t *testing.T) {
	cells := make([]string, 40)
	for i := range cells {
		cells[i] = spanned(TypeTableCell, "x", 1, 1000)
	}
	rows := []string{rowOf(cells...)}
	for range 999 {
		rows = append(rows, rowOf())
	}
	table := normalized(t, tableOf(rows...)).Content[0]
	const said = "more merged cells than Markdown can show"
	if got := ToMarkdown(Node{Type: TypeDoc, Content: []Node{table}}, nil); strings.Contains(got, said) {
		t.Errorf("one table is over the limit: %.200s", got)
	}
	if got := ToMarkdown(Node{Type: TypeDoc, Content: []Node{table, table, table}}, nil); strings.Count(got, said) != 2 {
		t.Errorf("%d of the three tables say that they are over the limit, want 2", strings.Count(got, said))
	}
}
