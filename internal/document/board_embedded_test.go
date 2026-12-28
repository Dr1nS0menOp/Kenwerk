// SPDX-License-Identifier: Apache-2.0

package document_test

import (
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/document"
)

func TestAPictureInsideABoardIsFoundWhereverTheGateLetsItThrough(t *testing.T) {
	const page = `<mxfile><diagram id="a" name="Page-1"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>CELL</root></mxGraphModel></diagram></mxfile>`
	for name, c := range map[string]struct {
		cell string
		want bool
	}{
		"in a style":           {`<mxCell id="2" style="shape=image;image=data:image/png,iVBORw0KGgo=;" vertex="1" parent="1"/>`, true},
		"in a label":           {`<mxCell id="2" value="&lt;img src=&quot;data:image/png;base64,iVBORw0KGgo=&quot;&gt;" style="html=1;" vertex="1" parent="1"/>`, true},
		"in the data":          {`<object id="2" label="&lt;img src=&quot;data:image/png;base64,iVBORw0KGgo=&quot;&gt;"><mxCell style="html=1;" vertex="1" parent="1"/></object>`, true},
		"an SVG":               {`<mxCell id="2" style="image=data:image/svg+xml,PHN2Zy8+;" vertex="1" parent="1"/>`, true},
		"of draw.io's library": {`<mxCell id="2" style="image=img/lib/clip_art/computers/Laptop_128x128.png;" vertex="1" parent="1"/>`, false},
		"none":                 {`<mxCell id="2" value="A picture" style="rounded=0;" vertex="1" parent="1"/>`, false},
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := document.NewBoardDocument(strings.Replace(page, "CELL", c.cell, 1))
			if err != nil {
				t.Fatal(err)
			}
			if got := document.HasPictureInside(doc); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestATextWithoutABoardHasNoPictureInside(t *testing.T) {
	if document.HasPictureInside(document.Node{Type: document.TypeDoc}) {
		t.Error("a text without a board has a picture inside")
	}
}
