// SPDX-License-Identifier: Apache-2.0

package document

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

const (
	anImage = `{"type":"image","attrs":{"attachment_id":` + aPageID + `,"alt":"sun"}}`
	aFile   = `{"type":"file","attrs":{"attachment_id":` + aPageID + `,"filename":"plan.pdf"}}`
)

func wordsBlock(words string) string {
	return `{"type":"paragraph","content":[{"type":"text","text":"` + words + `"}]}`
}

// inACell is a document whose one table holds blocks in a cell.
func inACell(t *testing.T, blocks string) Node {
	t.Helper()
	cell := `{"type":"tableCell","content":[` + blocks + `]}`
	return normalized(t, tableOf(rowOf(headOf("A"), headOf("B")), rowOf(cell, cellOf("next"))))
}

// readBackWithFiles is readBack for a page with files, as an assistant sees their addresses.
func readBackWithFiles(t *testing.T, n Node) (string, Node, []string) {
	t.Helper()
	const scheme = "attachment:"
	markdown := ToMarkdownWithMerges(n, func(id uuid.UUID) string { return scheme + id.String() })
	back, warnings := FromMarkdownWithMerges([]byte(markdown), func(destination string) (uuid.UUID, bool) {
		id, err := uuid.Parse(strings.TrimPrefix(destination, scheme))
		return id, err == nil
	})
	raw, err := Marshal(back)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Normalize(raw)
	if err != nil {
		t.Fatal(err)
	}
	return markdown, again, warnings
}

// A page an assistant reads and writes back many times may not grow, and an image stays between
// the texts it stands between.
func TestFilesAndImagesInACellKeepTheirPlaceEveryRound(t *testing.T) {
	broken := `{"type":"paragraph","content":[{"type":"text","text":"one"},{"type":"hardBreak"},{"type":"text","text":"two"}]}`
	for name, blocks := range map[string]string{
		"text and an image":         wordsBlock("text") + "," + anImage,
		"an image alone":            anImage,
		"two images":                anImage + "," + anImage,
		"text and two images":       wordsBlock("text") + "," + anImage + "," + anImage,
		"text and a file":           wordsBlock("text") + "," + aFile,
		"an image between texts":    wordsBlock("a") + "," + anImage + "," + wordsBlock("b"),
		"a file between texts":      wordsBlock("a") + "," + aFile + "," + wordsBlock("b"),
		"a line break and an image": broken + "," + anImage,
	} {
		first := inACell(t, blocks)
		again := first
		for round := 1; round <= 3; round++ {
			var markdown string
			var warnings []string
			if markdown, again, warnings = readBackWithFiles(t, again); asJSON(t, again) != asJSON(t, first) || len(warnings) != 0 {
				t.Errorf("%s: round %d gave %v\n%s\n%s\nwant\n%s", name, round, warnings, markdown, asJSON(t, again), asJSON(t, first))
				break
			}
		}
	}
}

// A file in a sentence follows it, and the sentence keeps every word.
func TestAFileInASentenceOfACellLeavesTheWords(t *testing.T) {
	source := "| A |\n| --- |\n| See **[the plan](files/plan.pdf)** first<br>then go |\n"
	id := uuid.MustParse(strings.Trim(aPageID, `"`))
	n, _ := FromMarkdown([]byte(source), func(string) (uuid.UUID, bool) { return id, true })
	cell := n.Content[0].Content[1].Content[0]
	if len(cell.Content) != 3 || BlockText(cell.Content[0]) != "See the plan first" || cell.Content[1].Attrs["filename"] != "plan.pdf" || BlockText(cell.Content[2]) != "then go" {
		t.Fatalf("read as %s", asJSON(t, cell))
	}
}

// What a cell cannot hold on its one line comes back the same, or is named before and after.
func TestEveryBlockOfACellIsKeptOrReported(t *testing.T) {
	item := func(kind string) string { return `{"type":"` + kind + `","content":[` + someWords + `]}` }
	for name, blocks := range map[string]string{
		"a paragraph":         someWords,
		"an image":            anImage,
		"a file":              aFile,
		"two paragraphs":      someWords + "," + someWords,
		"a bullet list":       `{"type":"bulletList","content":[` + item("listItem") + `]}`,
		"a numbered list":     `{"type":"orderedList","content":[` + item("listItem") + `]}`,
		"a task list":         `{"type":"taskList","content":[` + item("taskItem") + `]}`,
		"a heading":           `{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"words"}]}`,
		"code":                `{"type":"codeBlock","content":[{"type":"text","text":"a\n\nb"}]}`,
		"a quote":             `{"type":"blockquote","content":[` + someWords + `]}`,
		"a panel":             `{"type":"panel","attrs":{"kind":"info"},"content":[` + someWords + `]}`,
		"a line between them": `{"type":"horizontalRule"}`,
	} {
		first := inACell(t, blocks)
		_, again, _ := readBackWithFiles(t, first)
		same := asJSON(t, again) == asJSON(t, first)
		left, lost := NotInMarkdown(first), LostBetween(first, again)
		if same != (len(left) == 0) || same != (len(lost) == 0) {
			t.Errorf("%s: came back the same %v, left out %v, lost %v", name, same, left, lost)
		}
	}
}

// Columns that no cell starts in are not written. Nobody sees them, so nothing is lost.
func TestATableWhoseRowsAllSpanTheSameColumnsLosesNothing(t *testing.T) {
	first := normalized(t, tableOf(rowOf(spanned(TypeTableHeader, "A", 2, 1), headOf("B")), rowOf(spanned(TypeTableCell, "1", 2, 1), cellOf("2"))))
	_, again, _ := readBack(t, first)
	if lost := LostBetween(first, again); len(lost) != 0 {
		t.Fatalf("lost %v", lost)
	}
}

// The words about too many merges are ours: they are named, and no page gets them as text.
func TestMergesOverTheLimitAreNamedAndLeaveNoText(t *testing.T) {
	cells := make([]string, 40)
	for i := range cells {
		cells[i] = spanned(TypeTableHeader, "x", 1, 1000)
	}
	rows := []string{rowOf(cells...)}
	for range 999 {
		rows = append(rows, rowOf())
	}
	table := normalized(t, tableOf(rows...)).Content[0]
	n := Node{Type: TypeDoc, Content: []Node{table, table}}
	if left := NotInMarkdown(n); len(left) != 1 || left[0] != (Loss{What: "merged table cells", Before: 40}) {
		t.Errorf("left out: %v", left)
	}
	back, _ := FromMarkdownWithMerges([]byte(ToMarkdownWithMerges(n, nil)), nil)
	if len(back.Content) != 2 || back.Content[1].Type != TypeTable {
		t.Errorf("%d blocks came back, the first of kind %s", len(back.Content), back.Content[0].Type)
	}
}
