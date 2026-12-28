// SPDX-License-Identifier: Apache-2.0

package document_test

import (
	"testing"

	"github.com/kenwerk/kenwerk/internal/document"
)

// pictureForms are the ways to write a picture into a drawing, and what the gate makes of each. A
// value here stands in the XML as it is, so a reference in it is one of XML, and &amp;#58; is one
// that only the HTML of the label resolves.
var pictureForms = map[string]struct {
	cell          string
	taken, inside bool
}{
	"a style":                         {rawCell(`image=data:image/png,`+boardPNG+`;`, ``), true, true},
	"an SVG in a style":               {rawCell(`image=data:image/svg+xml,PHN2Zy8+;`, ``), true, true},
	"an indicator":                    {rawCell(`indicatorImage=data:image/png,`+boardPNG+`;`, ``), true, true},
	"a decimal reference in a style":  {rawCell(`image=data&#58;image&#47;png,`+boardPNG+`;`, ``), true, true},
	"a hex reference in a style":      {rawCell(`image=d&#x61;ta&#x3a;image/png,`+boardPNG+`;`, ``), true, true},
	"a style escaped once more":       {rawCell(`image=data&amp;#58;image/png,`+boardPNG+`;`, ``), false, false},
	"percent encoding in a style":     {rawCell(`image=data%3Aimage/png,`+boardPNG+`;`, ``), false, false},
	"percent encoding of the slash":   {rawCell(`image=data:image%2Fpng,`+boardPNG+`;`, ``), false, false},
	"a label":                         {rawCell(`html=1;`, rawImage(`data:image/png;base64,`+boardPNG)), true, true},
	"a reference in a label":          {rawCell(`html=1;`, rawImage(`data&#58;image&#x2f;png;base64,`+boardPNG)), true, true},
	"a reference in HTML":             {rawCell(`html=1;`, rawImage(`data&amp;#58;image&amp;#x2f;png;base64,`+boardPNG)), true, true},
	"a named reference in HTML":       {rawCell(`html=1;`, rawImage(`data&amp;colon;image&amp;sol;png;base64,`+boardPNG)), true, true},
	"line breaks in HTML":             {rawCell(`html=1;`, rawImage(`data:image/png;base64,`+boardPNG[:8]+`&amp;#13;&#xA;`+boardPNG[8:])), true, true},
	"capitals in a label":             {rawCell(`html=1;`, rawImage(`DATA:image/png;base64,`+boardPNG)), true, false},
	"percent encoding in a label":     {rawCell(`html=1;`, rawImage(`data%3Aimage/png;base64,`+boardPNG)), true, false},
	"an escaped label":                {rawCell(`html=1;`, `&lt;b&gt;x&lt;/b&gt;&amp;lt;img src=&quot;data:image/png;base64,`+boardPNG+`&quot;&amp;gt;`), true, false},
	"a label not drawn as HTML":       {rawCell(`rounded=0;`, rawImage(`data:image/png;base64,`+boardPNG)), true, false},
	"words that name an address":      {rawCell(`html=1;`, `&lt;b&gt;Write src=&quot;data:image/png;base64,x&quot;&lt;/b&gt;`), true, false},
	"plain words that name a picture": {rawCell(`rounded=0;`, `Write src=&quot;data:image/png;base64,x&quot;`), true, false},
	"draw.io's library":               {rawCell(`image=img/lib/clip_art/Laptop.png;`, rawImage(`img/lib/x.png`)), true, false},
	"the data of a shape":             {`<object id="7" label="` + rawImage(`data&amp;#58;image/png;base64,`+boardPNG) + `"><mxCell style="html=1;" vertex="1" parent="1"/></object>`, true, true},
	"no picture":                      {rawCell(`rounded=0;`, `A picture`), true, false},
}

func rawCell(style, label string) string {
	return `<mxCell id="7" style="` + style + `" value="` + label + `" vertex="1" parent="1"/>`
}

func rawImage(source string) string { return `&lt;img src=&quot;` + source + `&quot;&gt;` }

func TestAPictureInsideABoardIsFoundWhereverTheGateLetsItThrough(t *testing.T) {
	for name, form := range pictureForms {
		t.Run(name, func(t *testing.T) {
			doc, err := document.NewBoardDocument(boardOf(form.cell))
			if (err == nil) != form.taken {
				t.Fatalf("the gate takes it: %v, want %v (%v)", err == nil, form.taken, err)
			}
			if err != nil {
				return
			}
			if got, err := document.HasPictureInside(doc); err != nil || got != form.inside {
				drawing, _ := document.BoardXML(doc)
				t.Errorf("a picture inside: %v %v, want %v, in %s", got, err, form.inside, drawing)
			}
		})
	}
}

func TestATextWithoutABoardHasNoPictureInside(t *testing.T) {
	if inside, err := document.HasPictureInside(document.Node{Type: document.TypeDoc}); inside || err != nil {
		t.Errorf("a text without a board: %v %v", inside, err)
	}
}
