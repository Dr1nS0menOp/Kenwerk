// SPDX-License-Identifier: Apache-2.0

package document_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/document"
)

// gateBudget is far above what the gate takes for any input (a few seconds of one core under
// the race detector), and far below what a cost that grows with the square of the input takes.
const gateBudget = 30 * time.Second

// stencilCell is a cell with a custom shape of its own: n spaces of harmless XML.
func stencilCell(t testing.TB, i, n int) string {
	t.Helper()
	shape := fmt.Sprintf(`<shape name="s%d">%s</shape>`, i, strings.Repeat("<!--a-->", n/8))
	return vertex(fmt.Sprint(i+2), "", "shape=stencil("+compressed(t, shape)+")")
}

// filled is a board of one cell repeated as often as the input limit and the cell limit allow.
func filled(cell string) string {
	return boardOf(strings.Repeat(cell, min(19000, (document.MaxBytes-4096)/len(cell))))
}

// costlyBoards are inputs near a limit of the gate, each aimed at work that could be done again
// for every part of it.
var costlyBoards = map[string]func(t testing.TB) string{
	"the text of a page in very many pieces": func(testing.TB) string {
		return `<mxfile><diagram>` + strings.Repeat("a<!---->", document.MaxBytes/8-16) + `</diagram></mxfile>`
	},
	"a custom shape of its own on every cell": func(t testing.TB) string {
		var b strings.Builder
		for i := range 2000 {
			b.WriteString(stencilCell(t, i, 100<<10))
		}
		return boardOf(b.String())
	},
	"one custom shape on every cell": func(t testing.TB) string {
		cell := stencilCell(t, 0, 100<<10)
		return filled(cell)
	},
	"labels of elements inside each other": func(testing.TB) string {
		return filled(htmlCell(strings.Repeat("<b>", 3300)))
	},
	"labels of tables and links that close each other": func(testing.TB) string {
		return filled(htmlCell(strings.Repeat("<a><table><p>", 700)))
	},
	"styles of very many keys": func(testing.TB) string {
		var style strings.Builder
		for i := range 40000 {
			fmt.Fprintf(&style, "k%d=v;", i)
		}
		return filled(vertex("2", "", style.String()))
	},
}

func TestTheBoardGateAnswersCostlyInputsInTime(t *testing.T) {
	for name, board := range costlyBoards {
		t.Run(name, func(t *testing.T) {
			in := board(t)
			start := time.Now()
			_, err := document.NormalizeBoard(in)
			took := time.Since(start)
			t.Logf("%d bytes in %s: %v", len(in), took, err)
			if took > gateBudget {
				t.Errorf("took %s, want at most %s", took, gateBudget)
			}
		})
	}
}

// What a drawing holds compressed shares one limit: pages and custom shapes alike.
func TestCustomShapesAndPagesShareOneLimit(t *testing.T) {
	var cells strings.Builder
	for i := range 60 {
		cells.WriteString(stencilCell(t, i, 100<<10))
	}
	_, err := document.NormalizeBoard(boardOf(cells.String()))
	wantRefusal(t, err, "cannot be unpacked within its limit")
	// The same shape on many cells is unpacked once, so it is taken.
	one := stencilCell(t, 0, 100<<10)
	if _, err := document.NormalizeBoard(boardOf(strings.Repeat(one, 100))); err != nil {
		t.Fatalf("one shape on 100 cells: %v", err)
	}
}

func wantRefusal(t *testing.T, err error, reason string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), reason) {
		t.Fatalf("got %v, want a refusal holding %q", err, reason)
	}
}

// docOfBoards is a document with each drawing in a board block of its own, after the blocks
// given.
func docOfBoards(t testing.TB, blocks string, drawings ...string) []byte {
	t.Helper()
	parts := []string{}
	if blocks != "" {
		parts = append(parts, blocks)
	}
	for _, d := range drawings {
		quoted, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, `{"type":"board","attrs":{"xml":`+string(quoted)+`}}`)
	}
	return []byte(`{"type":"doc","content":[` + strings.Join(parts, ",") + `]}`)
}

// A board that cannot stay is refused before its gate runs: the drawing here is one the gate
// would refuse for another reason.
func TestABoardThatCannotStayIsRefusedBeforeItIsRead(t *testing.T) {
	const unreadable = "not a drawing"
	paragraph := `{"type":"paragraph"}`
	_, err := document.Normalize(docOfBoards(t, "", unreadable, unreadable))
	wantRefusal(t, err, "the only block")
	_, err = document.Normalize(docOfBoards(t, paragraph, unreadable))
	wantRefusal(t, err, "the only block")
	for name, gate := range map[string]func([]byte) (document.Node, error){
		"a draft":    document.NormalizeWorking,
		"a template": document.NormalizeText,
		"a comment":  func(raw []byte) (document.Node, error) { return document.NormalizeComment(raw) },
	} {
		t.Run(name, func(t *testing.T) {
			_, err := gate(docOfBoards(t, "", unreadable))
			wantRefusal(t, err, "cannot hold a board")
		})
	}
}

// cellValue is what the gate keeps of an attribute of the only shape with data.
func keptObject(t *testing.T, attrs, style string) string {
	t.Helper()
	out, err := document.NormalizeBoard(boardOf(`<object id="2" ` + attrs + `><mxCell style="` + style +
		`" vertex="1" parent="1"/></object>`))
	if err != nil {
		t.Fatal(err)
	}
	again, err := document.NormalizeBoard(out)
	if err != nil || again != out {
		t.Fatalf("a second pass: %v\n%s\n%s", err, out, again)
	}
	_, rest, _ := strings.Cut(out, "<object ")
	kept, _, _ := strings.Cut(rest, "><mxCell")
	return kept
}

func wantNone(t *testing.T, kept string, bad ...string) {
	t.Helper()
	for _, b := range bad {
		if strings.Contains(kept, b) {
			t.Errorf("%q stays in %s", b, kept)
		}
	}
}

func TestHTMLInTheValuesOfAShapeIsCleanedHoweverItIsWritten(t *testing.T) {
	handler := xmlAttr(`<img src="x" onerror="top.x" alt="<">`)
	for _, name := range []string{"label", "tooltip", "tooltip_de", "label_de", "note"} {
		t.Run(name, func(t *testing.T) {
			wantNone(t, keptObject(t, name+`="`+handler+`"`, "rounded=0"), "onerror")
		})
	}
	t.Run("an element that is not closed", func(t *testing.T) {
		wantNone(t, keptObject(t, `note="`+xmlAttr(`<img src=x onerror=top.x `)+`"`, "rounded=0"), "&lt;img")
	})
}

func TestValuesPutIntoATextCannotJoinIntoAnElement(t *testing.T) {
	kept := keptObject(t, `placeholders="1" label="`+xmlAttr(`<%a%img src=x onerror=top.x>`)+`" a="" open="`+xmlAttr("<")+
		`" quote="`+xmlAttr(`x" onerror="y`)+`" tooltip="`+xmlAttr("a < b")+`"`, "html=1")
	// Written in XML, a value that still holds a "<" reads &lt; and one escaped reads &amp;lt;.
	for _, want := range []string{`open="&amp;lt;"`, `quote="x&amp;#34; onerror=&amp;#34;y"`, `tooltip="a &amp;lt; b"`} {
		if !strings.Contains(kept, want) {
			t.Errorf("want %s in %s", want, kept)
		}
	}
	wantNone(t, kept, `label="&lt;img`)
	// The name of a page can be asked for too.
	out, err := document.NormalizeBoard(strings.Replace(boardOf(`<object id="2" placeholders="1" label="%page%"><mxCell vertex="1" parent="1"/></object>`),
		`name="Page-1"`, `name="`+xmlAttr("<b>")+`"`, 1))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `name="&amp;lt;b&amp;gt;"`) {
		t.Errorf("the name of the page: %s", out)
	}
}

func TestDataAndRulesThatCanNameAnAddressAreDropped(t *testing.T) {
	kept := keptObject(t, `label="a" styleRules="x" dataSources="x" dataSource="x" dataSource_2="x" dataKey="x" `+
		`dataColumns="x" dataMissing="x" owner="kept"`, "rounded=0")
	wantNone(t, kept, "styleRules", "dataSource", "dataKey", "dataColumns", "dataMissing")
	if !strings.Contains(kept, `owner="kept"`) {
		t.Errorf("the data of a shape is kept: %s", kept)
	}
}

func TestAttributesNamingANamespaceAreRefused(t *testing.T) {
	for _, name := range []string{":a", "a:"} {
		_, err := document.NormalizeBoard(boardOf(`<object id="2" ` + name + `="1"/>`))
		if err == nil {
			t.Errorf("%q is taken", name)
		}
	}
}

func TestAPictureIsOfTheTypeItSays(t *testing.T) {
	_, err := document.NormalizeBoard(boardOf(vertex("2", "", "image=data:image/jpeg,"+boardPNG)))
	wantRefusal(t, err, "a picture of a board")
}

// The gate takes its own answer, also where cleaning makes a label longer.
func TestALabelOfQuotesPassesTheGateAgainOrNotAtAll(t *testing.T) {
	for _, n := range []int{100, 1990, 2001, 9000} {
		out, err := document.NormalizeBoard(boardOf(htmlCell("<b>" + strings.Repeat(`"`, n) + "</b>")))
		if err != nil {
			wantRefusal(t, err, "at most 10000 characters")
			continue
		}
		if again, err := document.NormalizeBoard(out); err != nil || again != out {
			t.Fatalf("%d quotes: a second pass: %v", n, err)
		}
	}
}

func TestPictureAddressesInTheWordsOfALabelCount(t *testing.T) {
	long := "data:image/" + strings.Repeat("a", 10001)
	for name, cell := range map[string]string{
		"a plain label":       vertex("2", long, ""),
		"an HTML label":       htmlCell(long),
		"words in an element": htmlCell("<div>" + long + "</div>"),
		"elements after it":   htmlCell("data:image/" + strings.Repeat("<b>", 4000)),
		// Cleaning leaves little of this one, so only the check before it can refuse it.
		"elements that go": htmlCell("data:image/" + strings.Repeat("<wbr>", 2500)),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := document.NormalizeBoard(boardOf(cell))
			wantRefusal(t, err, "at most 10000 characters")
		})
	}
}

// incompressible is base64 text that stays long when it is packed.
func incompressible(n int) string {
	raw := make([]byte, n)
	source := rand.NewChaCha8([32]byte{1})
	_, _ = source.Read(raw)
	return base64.StdEncoding.EncodeToString(raw)[:n]
}

func TestALinkCannotHoldAnElement(t *testing.T) {
	kept := keptObject(t, `label="a" link="`+xmlAttr(`https://example.org/<b>"'`)+`"`, "rounded=0")
	if !strings.Contains(kept, "%3Cb%3E%22%27") {
		t.Errorf("the link is %s", kept)
	}
}

// The parser is never given a long label, also one that cleaning would make short.
func TestALabelIsMeasuredBeforeItIsParsed(t *testing.T) {
	_, err := document.NormalizeBoard(boardOf(htmlCell("<!--" + strings.Repeat("a", 10001) + "-->")))
	wantRefusal(t, err, "at most 10000 characters")
}
