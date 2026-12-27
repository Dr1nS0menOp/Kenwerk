// SPDX-License-Identifier: Apache-2.0

package document_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/document"
)

// hashOfPicture is the name the gate gives a picture written as base64.
func hashOfPicture(t *testing.T, data string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Every place of a drawing that shows a picture hands it out, or the virus scanner would miss it.
func TestTheGateHandsOutEveryPictureItLetsThrough(t *testing.T) {
	label := `<b>x</b><img src="data:image/png;base64,` + boardPNG + `">`
	places := map[string]string{
		"the picture of a style":   vertex("7", "", "shape=image;image=data:image/png,"+boardPNG+";"),
		"the indicator of a style": vertex("7", "", "indicatorImage=data:image/png,"+boardPNG+";"),
		"the background":           vertex("7", "", "backgroundImage=data:image/png,"+boardPNG+";"),
		"a label":                  vertex("7", label, "html=1;"),
		"the label of a shape with data": `<object label="` + xmlAttr(label) + `" id="7"><mxCell style="html=1;" vertex="1" parent="1">` +
			`<mxGeometry width="1" height="1" as="geometry"/></mxCell></object>`,
		"a tooltip": `<UserObject label="x" tooltip="` + xmlAttr(label) + `" id="7"><mxCell style="html=1;" vertex="1" parent="1"/></UserObject>`,
		"a picture inside a shape with data": `<object label="x" id="7"><mxCell style="image=data:image/png,` + boardPNG +
			`;" vertex="1" parent="1"/></object>`,
	}
	for place, cell := range places {
		board, err := document.ReadBoard(boardOf(cell))
		if err != nil {
			t.Fatalf("%s: %v", place, err)
		}
		if len(board.Pictures) != 1 || board.Pictures[0].Hash != hashOfPicture(t, boardPNG) || board.Pictures[0].Type != "image/png" ||
			!slices.Equal(board.Pictures[0].Shapes, []string{"7"}) {
			t.Errorf("%s: got %+v", place, board.Pictures)
		}
	}
	packed := `<mxfile><diagram id="d" name="p">` + compressed(t, `<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>`+
		places["a label"]+`</root></mxGraphModel>`) + `</diagram></mxfile>`
	if board, err := document.ReadBoard(packed); err != nil || len(board.Pictures) != 1 {
		t.Errorf("a compressed page: %v %v", board.Pictures, err)
	}
}

func TestAPictureOnManyShapesIsHandedOutOnce(t *testing.T) {
	picture := "image=data:image/png," + boardPNG + ";"
	board, err := document.ReadBoard(boardOf(vertex("a", "", picture) + vertex("b", "", picture) +
		vertex("c", "", "image=img/lib/x.png;")))
	if err != nil {
		t.Fatal(err)
	}
	if len(board.Pictures) != 1 || !slices.Equal(board.Pictures[0].Shapes, []string{"a", "b"}) {
		t.Fatalf("got %+v", board.Pictures)
	}
}

func TestTheSimpleFormMakesADrawingTheGateTakes(t *testing.T) {
	start, _ := document.BoardXML(document.EmptyBoard())
	kinds := []document.BoardElement{
		{Kind: "note", Text: "Buy <b>milk</b> & \"eggs\"\nand tea", X: 10, Y: -20.5, Colour: "pink"},
		{Kind: "text", Text: "Loose words"},
		{Kind: "shape", Shape: "diamond", Text: "Ready?", Width: 200, Height: 90},
		{Kind: "container", Text: "Group", Colour: "blue"},
	}
	drawing, ids, err := document.AddBoardElements(start, kinds)
	if err != nil || len(ids) != len(kinds) {
		t.Fatalf("%v %v", ids, err)
	}
	drawing, _, err = document.AddBoardElements(drawing, []document.BoardElement{{Kind: "connector", From: ids[0], To: ids[2], Text: "then"}})
	if err != nil {
		t.Fatal(err)
	}
	clean, err := document.NormalizeBoard(drawing)
	if err != nil {
		t.Fatalf("the gate refuses the simple form: %v", err)
	}
	words := document.BoardText(clean)
	for _, want := range []string{`Buy <b>milk</b> & "eggs" and tea`, "Loose words", "Ready?", "Group", "then"} {
		if !strings.Contains(words, want) {
			t.Errorf("%q is not among the words %q", want, words)
		}
	}
	if !strings.Contains(clean, `source="`+ids[0]+`" target="`+ids[2]+`"`) || !strings.Contains(clean, `y="-20.5"`) {
		t.Errorf("the drawing is %s", clean)
	}
}

func TestTheSimpleFormRefusesWhatItCannotDraw(t *testing.T) {
	start, _ := document.BoardXML(document.EmptyBoard())
	refused := map[string][]document.BoardElement{
		"nothing":              {},
		"too many":             make([]document.BoardElement, 101),
		"an unknown kind":      {{Kind: "image"}},
		"an unknown colour":    {{Kind: "note", Colour: "url(https://e.example)"}},
		"an unknown shape":     {{Kind: "shape", Shape: "stencil(x)"}},
		"a text too long":      {{Kind: "text", Text: strings.Repeat("x", 10001)}},
		"a place far away":     {{Kind: "text", X: 1e7}},
		"a size below one":     {{Kind: "text", Width: -4}},
		"a size too large":     {{Kind: "text", Height: 10001}},
		"a loose connector":    {{Kind: "connector", From: "x", To: "y"}},
		"a connector to layer": {{Kind: "connector", From: "1", To: "1"}},
	}
	for name, elements := range refused {
		if _, _, err := document.AddBoardElements(start, elements); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}
