// SPDX-License-Identifier: Apache-2.0

package document_test

import (
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/kenwerk/kenwerk/internal/document"
)

// What draw.io 32.8.0 replaces in a text, as its placeholderPattern has it, and what its date
// masks rewrite.
var (
	drawnPlaceholder = regexp.MustCompile(`%(date\{[^{}\n\r\x{2028}\x{2029}]*\}|[^%{}"'=;]+)%`)
	dateMaskToken    = regexp.MustCompile(`d{1,4}|m{1,4}|yy(?:yy)?|HH?|hh?|MM?|ss?|tt?|TT?|[LloSZ]|"[^"]*"|'[^']*'`)
)

// drawnDate rewrites a date mask: each letter it knows becomes part of a date, and a quoted
// part loses its quotes.
func drawnDate(mask string) string {
	return dateMaskToken.ReplaceAllStringFunc(mask, func(token string) string {
		if token[0] == '"' || token[0] == '\'' {
			return token[1 : len(token)-1]
		}
		return "7"
	})
}

// drawn fills a text the way draw.io does: in one pass, from left to right.
func drawn(text string, values map[string]string) string {
	var b strings.Builder
	last := 0
	for _, m := range drawnPlaceholder.FindAllStringIndex(text, -1) {
		found := text[m[0]:m[1]]
		if found == "%label%" || found == "%tooltip%" {
			continue
		}
		name := found[1 : len(found)-1]
		value, known := values[name]
		switch {
		case m[0] > last && text[m[0]-1] == '%':
			value = found[1:]
		case strings.HasPrefix(name, "date{") && strings.HasSuffix(name, "}"):
			value = drawnDate(name[len("date{") : len(name)-1])
		case !known:
			value = found
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(value)
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// shapeValues gives the attributes of every shape of a drawing that holds data.
func shapeValues(t testing.TB, drawing string) []map[string]string {
	t.Helper()
	var shapes []map[string]string
	decoder := xml.NewDecoder(strings.NewReader(drawing))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return shapes
		}
		if err != nil {
			t.Fatalf("%v: %s", err, drawing)
		}
		if e, ok := token.(xml.StartElement); ok && (e.Name.Local == "object" || e.Name.Local == "UserObject") {
			values := map[string]string{}
			for _, a := range e.Attr {
				values[a.Name.Local] = a.Value
			}
			shapes = append(shapes, values)
		}
	}
}

// markupOf lists the elements and attributes of an HTML text.
func markupOf(t testing.TB, text string) []string {
	t.Helper()
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(text), body)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			found = append(found, "<"+n.Data+">")
			for _, a := range n.Attr {
				found = append(found, fmt.Sprintf("%s %s=%q", n.Data, a.Key, a.Val))
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return found
}

// writtenDirectly is what the gate keeps of a text that a cell holds itself.
func writtenDirectly(t testing.TB, text string) (string, bool) {
	t.Helper()
	out, err := document.NormalizeBoard(boardOf(htmlCell(text)))
	if err != nil {
		return "", false
	}
	decoder := xml.NewDecoder(strings.NewReader(out))
	for {
		token, err := decoder.Token()
		if err != nil {
			t.Fatalf("no cell came out: %s", out)
		}
		if e, ok := token.(xml.StartElement); ok && e.Name.Local == "mxCell" {
			for _, a := range e.Attr {
				if a.Name.Local == "value" {
					return a.Value, true
				}
			}
		}
	}
}

// checkDrawnTexts fills every text of a drawing that uses placeholders, and fails on an element
// or an attribute that the gate would not keep had it been written directly.
func checkDrawnTexts(t testing.TB, drawing string) {
	t.Helper()
	shapes := shapeValues(t, drawing)
	values := merged(shapes...)
	for _, shape := range shapes {
		if on := shape["placeholders"]; on == "" || on == "0" {
			continue
		}
		// A value of a shape around this one answers where the shape has none.
		own := merged(values, shape)
		for name, text := range shape {
			if !strings.HasPrefix(name, "label") && !strings.HasPrefix(name, "tooltip") {
				continue
			}
			wantAllKept(t, drawn(text, own))
		}
	}
}

// merged puts the values of shapes into one map, the later ones first.
func merged(shapes ...map[string]string) map[string]string {
	values := map[string]string{}
	for _, shape := range shapes {
		maps.Copy(values, shape)
	}
	return values
}

func wantAllKept(t testing.TB, filled string) {
	t.Helper()
	direct, taken := writtenDirectly(t, filled)
	if !taken {
		return
	}
	kept := map[string]bool{}
	for _, part := range markupOf(t, direct) {
		kept[part] = true
	}
	for _, part := range markupOf(t, filled) {
		if !kept[part] {
			t.Errorf("filled in, a text holds %s: %q", part, filled)
		}
	}
}

// placeholderShape is a shape with a label that takes values from its other attributes.
func placeholderShape(label string, values ...string) string {
	attrs := `placeholders="1" label="` + xmlAttr(label) + `"`
	for i := 0; i < len(values); i += 2 {
		attrs += " " + values[i] + `="` + xmlAttr(values[i+1]) + `"`
	}
	return `<object id="2" ` + attrs + `><mxCell style="html=1" vertex="1" parent="1"/></object>`
}

// Each label puts a value, or a date mask, where an element or an attribute is made.
var placeholderCases = map[string]string{
	"a value named like a label in a link":  placeholderShape(`<a align="%labelx%">x</a>`, "labelx", `left" href="data:action/json,{&quot;actions&quot;:[]}`),
	"a value in the text of a picture":      placeholderShape(`<img alt="%labelx%" src="data:image/png;base64,`+boardPNG+`">`, "labelx", `" src="https://t.example/a.png`),
	"a value in the colour of a font":       placeholderShape(`<font color="%labelx%">x</font>`, "labelx", `red" onmouseover="f()`),
	"a value named like a tooltip":          placeholderShape(`<font face="%tooltipx%">x</font>`, "tooltipx", `a" onclick="f()`),
	"a value in a style":                    placeholderShape(`<b style="color: %a%">x</b>`, "a", "red;background-image:url(https://t.example/a.png)"),
	"a value in an address":                 placeholderShape(`<a href="/%abc%20">x</a>`, "abc", "/t.example/"),
	"a date mask that reaches an attribute": placeholderShape(`%date{<a align="x onmouseover=f()">y</a>}%`),
	"a date mask with its sign twice":       placeholderShape(`%%date{<a align="x onmouseover=f()">y</a>}%`),
	"a value that holds a placeholder":      placeholderShape(`<b align="%labela%">y</b>`, "labela", `%b%" onclick="f()`),
	"a tooltip that takes a value":          placeholderShape("x", "tooltip", `<a align="%labelx%">x</a>`, "labelx", `l" href="data:action/json,{&quot;actions&quot;:[]}`),
	"a value of the layer around": `<object id="9" label="" labelx="left&quot; href=&quot;data:action/json,x"><mxCell parent="0"/></object>` +
		strings.Replace(placeholderShape(`<a align="%labelx%">x</a>`), `parent="1"`, `parent="9"`, 1),
}

func TestAPlaceholderStandsOnlyInTheTextOfALabel(t *testing.T) {
	for name, shape := range placeholderCases {
		t.Run(name, func(t *testing.T) {
			out, err := document.NormalizeBoard(boardOf(shape))
			if err != nil {
				t.Fatal(err)
			}
			checkDrawnTexts(t, out)
			again, err := document.NormalizeBoard(out)
			if err != nil || again != out {
				t.Fatalf("a second pass: %v\n%s\n%s", err, out, again)
			}
		})
	}
}

func TestAnAttributeThatOpensADateMaskIsDropped(t *testing.T) {
	label := xmlAttr(`<b align="%date{">y</b>`)
	if kept := keptObject(t, `placeholders="1" label="`+label+`"`, "html=1"); strings.Contains(kept, "align") {
		t.Errorf("the attribute stays: %s", kept)
	}
}

func TestPlaceholdersInTextsAndPlainPercentagesStay(t *testing.T) {
	kept := keptObject(t, `placeholders="1" owner="Ann" label="`+xmlAttr(`<b style="width: 50%; height: 40%">%owner% %date{yyyy}%</b>`)+`"`, "html=1")
	wantAll(t, kept, "%owner% %date{yyyy}%", "width: 50%; height: 40%;")
}

func TestAPlainLabelKeepsItsQuotesAsTyped(t *testing.T) {
	const typed = `D'Arcy said "yes"`
	kept := keptObject(t, `placeholders="1" owner="`+xmlAttr(typed)+`" label="`+xmlAttr(typed+` %owner%`)+`"`, "html=0")
	for _, shape := range shapeValues(t, kept) {
		if shape["owner"] != typed || shape["label"] != typed+" %owner%" {
			t.Errorf("the quotes are changed: %q and %q", shape["owner"], shape["label"])
		}
	}
	if len(shapeValues(t, kept)) != 1 {
		t.Errorf("want one shape: %s", kept)
	}
}
func TestADrawingWithoutPlaceholdersKeepsItsPercentSigns(t *testing.T) {
	kept := keptObject(t, `label="`+xmlAttr(`<b align="%a%">x</b>`)+`"`, "html=1")
	wantAll(t, kept, "align=&quot;%a%&quot;")
}

func wantAll(t *testing.T, kept string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(kept, part) {
			t.Errorf("want %s in %s", part, kept)
		}
	}
}
