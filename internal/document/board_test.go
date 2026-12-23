// SPDX-License-Identifier: Apache-2.0

package document_test

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/document"
)

// The note style of draw.io 32.8.0's Sketch theme (spec 128 D46), with the one outside address
// the gate allows (D47).
const boardNoteStyle = "shape=note;whiteSpace=wrap;html=1;backgroundOutline=1;fontColor=#000000;darkOpacity=0.05;" +
	"fillColor=#FFF9B2;strokeColor=none;fillStyle=solid;direction=west;gradientDirection=north;gradientColor=#FFF2A1;" +
	"shadow=1;size=20;autosizeText=1;fontFamily=Architects Daughter;" +
	"fontSource=https%3A%2F%2Ffonts.googleapis.com%2Fcss%3Ffamily%3DArchitects%2BDaughter;"

// A 1x1 PNG.
const boardPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func boardOf(cells string) string {
	return `<mxfile host="drawio-policy"><diagram id="d1" name="Page-1"><mxGraphModel dx="1176" dy="766" grid="0" gridSize="10" ` +
		`guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="0" pageScale="1" pageWidth="850" pageHeight="1100" math="0" shadow="0">` +
		`<root><mxCell id="0"/><mxCell id="1" parent="0"/>` + cells + `</root></mxGraphModel></diagram></mxfile>`
}

func vertex(id, value, style string) string {
	return `<mxCell id="` + id + `" value="` + xmlAttr(value) + `" style="` + xmlAttr(style) +
		`" vertex="1" parent="1"><mxGeometry x="10" y="20" width="80" height="40" as="geometry"/></mxCell>`
}

// xmlAttr writes a value as an XML attribute.
func xmlAttr(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(value)
}

func htmlCell(label string) string {
	return `<mxCell id="2" value="` + xmlAttr(label) + `" style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="1">` +
		`<mxGeometry x="1" y="2" width="3" height="4" as="geometry"/></mxCell>`
}

func compressed(t testing.TB, xml string) string {
	t.Helper()
	var b bytes.Buffer
	w, err := flate.NewWriter(&b, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(url.PathEscape(xml))); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

const emptyModel = `<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/></root></mxGraphModel>`

// refusedBoards are boards no path may store (spec 128, 6.3 and 20).
var refusedBoards = map[string]func(t testing.TB) string{
	"a document type declaration": func(testing.TB) string { return `<!DOCTYPE mxfile>` + boardOf("") },
	"an entity declaration": func(testing.TB) string {
		return `<!DOCTYPE mxfile [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;">]>` + boardOf(vertex("2", "&b;", ""))
	},
	"an undeclared entity": func(testing.TB) string {
		return strings.Replace(boardOf(vertex("2", "x", "")), `value="x"`, `value="&xxe;"`, 1)
	},
	"a processing instruction": func(testing.TB) string { return `<?xml-stylesheet href="https://e.example/x.css"?>` + boardOf("") },
	"no mxfile":                func(testing.TB) string { return emptyModel },
	"two roots":                func(testing.TB) string { return boardOf("") + boardOf("") },
	"text after the root":      func(testing.TB) string { return boardOf("") + "tail" },
	"text between elements":    func(testing.TB) string { return boardOf("hello") },
	"an element not listed":    func(testing.TB) string { return boardOf(`<script/>`) },
	"an element out of place":  func(testing.TB) string { return boardOf(`<mxGeometry as="geometry"/>`) },
	"a namespaced element": func(testing.TB) string {
		return boardOf(`<x:mxCell xmlns:x="urn:x" id="2"/>`)
	},
	"a prefixed element": func(testing.TB) string { return boardOf(`<x:mxCell id="2"/>`) },
	"a namespace declaration": func(testing.TB) string {
		return boardOf(`<mxCell id="2" xmlns=""/>`)
	},
	"a namespaced attribute": func(testing.TB) string { return boardOf(`<mxCell id="2" xml:space="preserve"/>`) },
	"a duplicate attribute":  func(testing.TB) string { return boardOf(`<mxCell id="2" vertex="1" vertex="1"/>`) },
	"a geometry under another name": func(testing.TB) string {
		return boardOf(`<mxCell id="2"><mxGeometry as="__proto__"/></mxCell>`)
	},
	"a number that is none": func(testing.TB) string {
		return boardOf(`<mxCell id="2"><mxGeometry x="url(" as="geometry"/></mxCell>`)
	},
	"an outside picture":       func(testing.TB) string { return boardOf(vertex("2", "", "shape=image;image=https://t.example/a.png")) },
	"a protocol-relative one":  func(testing.TB) string { return boardOf(vertex("2", "", "shape=image;image=//t.example/a.png")) },
	"a relative one elsewhere": func(testing.TB) string { return boardOf(vertex("2", "", "image=/api/v1/me")) },
	"a library path upwards":   func(testing.TB) string { return boardOf(vertex("2", "", "image=img/lib/../../x.png")) },
	"another font source": func(testing.TB) string {
		return boardOf(vertex("2", "", "fontSource=https%3A%2F%2Ft.example%2Fcss%3Ffamily%3DT"))
	},
	"the font address in another key": func(testing.TB) string {
		return boardOf(vertex("2", "", "gradientColor=https%3A%2F%2Ffonts.googleapis.com%2Fcss"))
	},
	"an address encoded twice": func(testing.TB) string { return boardOf(vertex("2", "", "foo=https%253A%252F%252Ft.example")) },
	"an address with a backslash": func(testing.TB) string {
		return boardOf(vertex("2", "", `foo=\\t.example\a`))
	},
	"a url function":  func(testing.TB) string { return boardOf(vertex("2", "", "fillColor=url(x.png)")) },
	"a script scheme": func(testing.TB) string { return boardOf(vertex("2", "", "foo=javascript:alert(1)")) },
	"a picture that is none": func(testing.TB) string {
		return boardOf(vertex("2", "", "image=data:image/png,"+base64.StdEncoding.EncodeToString([]byte("<html></html>"))))
	},
	"a picture of another type": func(testing.TB) string {
		return boardOf(vertex("2", "", "image=data:text/html,"+boardPNG))
	},
	"a picture that is no base64": func(testing.TB) string { return boardOf(vertex("2", "", "image=data:image/png,***")) },
	"an SVG that is none": func(testing.TB) string {
		return boardOf(vertex("2", "", "image=data:image/svg+xml,"+boardPNG))
	},
	"a picture over 2 MiB": func(testing.TB) string {
		big := append(mustBase64(boardPNG), make([]byte, 2<<20)...)
		return boardOf(vertex("2", "", "image=data:image/png,"+base64.StdEncoding.EncodeToString(big)))
	},
	"a stencil with a picture": func(t testing.TB) string {
		return boardOf(vertex("2", "", "shape=stencil("+compressed(t, `<shape><foreground><image src="https://t.example/a.png"/></foreground></shape>`)+")"))
	},
	"a stencil with a picture of its own folder": func(t testing.TB) string {
		return boardOf(vertex("2", "", "shape=stencil("+compressed(t, `<shape><foreground><image src="a.png"/></foreground></shape>`)+")"))
	},
	"a stencil that cannot be read": func(testing.TB) string { return boardOf(vertex("2", "", "shape=stencil(bm90IGRlZmxhdGU=)")) },
	"a stencil over 64 KiB": func(t testing.TB) string {
		return stencilOf(t, `<shape name="`+incompressible(70000)+`"/>`)
	},
	"a stencil that unpacks past its limit": func(t testing.TB) string {
		return stencilOf(t, `<shape>`+strings.Repeat("a", 300<<10)+`</shape>`)
	},
	"a stencil with a document type": func(t testing.TB) string { return stencilOf(t, `<!DOCTYPE shape><shape/>`) },
	"a stencil with an address":      func(t testing.TB) string { return stencilOf(t, `<shape a="//t.example"/>`) },
	"a stencil that is not XML":      func(t testing.TB) string { return stencilOf(t, `<shape>`) },
	"a label over 10000 characters":  func(testing.TB) string { return boardOf(vertex("2", strings.Repeat("a", 10001), "")) },
	"more than 50 pages": func(testing.TB) string {
		return `<mxfile>` + strings.Repeat(`<diagram>`+emptyModel+`</diagram>`, 51) + `</mxfile>`
	},
	"more than 20000 cells": func(testing.TB) string { return boardOf(strings.Repeat(`<mxCell/>`, 20000)) },
	"a board over the limit": func(testing.TB) string {
		return boardOf(strings.Repeat(vertex("2", strings.Repeat("a", 9000), ""), 600))
	},
	// The stored form is JSON, in which < > and & take six bytes each.
	"a board whose stored form is over the limit": func(testing.TB) string {
		return boardOf(strings.Repeat(vertex("2", strings.Repeat(">", 9000), ""), 110))
	},
	"a compressed diagram that inflates past the cap": func(t testing.TB) string {
		bomb := compressed(t, `<mxGraphModel><root>`+strings.Repeat(" ", document.MaxBytes)+`</root></mxGraphModel>`)
		return `<mxfile><diagram>` + bomb + `</diagram></mxfile>`
	},
	"compressed diagrams that together pass the cap": func(t testing.TB) string {
		// The comment is left out of the board, so only what was unpacked is too much.
		most := compressed(t, `<mxGraphModel><root><!--`+strings.Repeat("a", document.MaxBytes*6/10)+`--></root></mxGraphModel>`)
		return `<mxfile><diagram>` + most + `</diagram><diagram>` + most + `</diagram></mxfile>`
	},
	"a compressed diagram inside a compressed one": func(t testing.TB) string {
		return `<mxfile><diagram>` + compressed(t, `<diagram>`+compressed(t, emptyModel)+`</diagram>`) + `</diagram></mxfile>`
	},
	"a hostile element inside a compressed diagram": func(t testing.TB) string {
		return `<mxfile><diagram>` + compressed(t, `<mxGraphModel><root><image/></root></mxGraphModel>`) + `</diagram></mxfile>`
	},
	"a diagram that is text":  func(testing.TB) string { return `<mxfile><diagram>nonsense</diagram></mxfile>` },
	"a diagram that is both":  func(testing.TB) string { return `<mxfile><diagram>abc` + emptyModel + `</diagram></mxfile>` },
	"two models in a diagram": func(testing.TB) string { return `<mxfile><diagram>` + emptyModel + emptyModel + `</diagram></mxfile>` },
	"no diagram":              func(testing.TB) string { return `<mxfile/>` },
	"another character set":   func(testing.TB) string { return `<?xml version="1.0" encoding="utf-7"?>` + boardOf("") },
	"a broken document":       func(testing.TB) string { return `<mxfile><diagram>` },
	"an input over the limit": func(testing.TB) string {
		return boardOf(`<!--` + strings.Repeat("a", document.MaxBytes) + `-->`)
	},
	"bytes that are not UTF-8": func(testing.TB) string { return boardOf("<!--\xff-->") },
	"too many attributes": func(testing.TB) string {
		var b strings.Builder
		for i := range 101 {
			fmt.Fprintf(&b, ` a%d="1"`, i)
		}
		return boardOf(`<mxCell` + b.String() + `/>`)
	},
	"a declared namespace": func(testing.TB) string { return boardOf(`<mxCell xmlns:y="urn:y"/>`) },
	"two roots in a drawing": func(testing.TB) string {
		return `<mxfile><diagram><mxGraphModel><root/><root/></mxGraphModel></diagram></mxfile>`
	},
	"two cells in a shape":     func(testing.TB) string { return boardOf(`<object id="2"><mxCell/><mxCell/></object>`) },
	"a number that is not one": func(testing.TB) string { return boardOf(`<mxCell><mxGeometry x="NaN" as="geometry"/></mxCell>`) },
	"a number without an end":  func(testing.TB) string { return boardOf(`<mxCell><mxGeometry x="Inf" as="geometry"/></mxCell>`) },
	"an id that is too long":   func(testing.TB) string { return boardOf(`<mxCell id="` + strings.Repeat("a", 201) + `"/>`) },
	"an id with a control":     func(testing.TB) string { return boardOf(`<mxCell parent="a&#x9;b"/>`) },
	"an id with a bracket":     func(testing.TB) string { return boardOf(`<mxCell id="a&lt;b"/>`) },
	"a background with an address": func(testing.TB) string {
		return strings.Replace(boardOf(""), `shadow="0"`, `shadow="0" background="url(x.png)"`, 1)
	},
	"a style with a control": func(testing.TB) string {
		return strings.Replace(boardOf(vertex("2", "", "a=b~")), "~", "&#x9;", 1)
	},
	"an address without a scheme":  func(testing.TB) string { return boardOf(vertex("2", "", "foo=//t.example")) },
	"an address encoded too often": func(testing.TB) string { return boardOf(vertex("2", "", "foo=%2525252541")) },
	"an indicator picture from elsewhere": func(testing.TB) string {
		return boardOf(vertex("2", "", "indicatorImage=https://t.example/a.png"))
	},
	"a background picture from elsewhere": func(testing.TB) string {
		return boardOf(vertex("2", "", "backgroundImage=https://t.example/a.png"))
	},
	"html written as 01":  func(testing.TB) string { return boardOf(vertex("2", "", "html=01")) },
	"html written as 1.0": func(testing.TB) string { return boardOf(vertex("2", "", "html=1.0")) },
}

// stencilOf is a board whose one cell draws the custom shape given.
func stencilOf(t testing.TB, shape string) string {
	return boardOf(vertex("2", "", "shape=stencil("+compressed(t, shape)+")"))
}

// refusalReasons is what the answer for each refused board must say, so that no case passes
// because of another check than the one it is about.
var refusalReasons = map[string]string{
	"a document type declaration": "no document type", "an entity declaration": "no document type",
	"an undeclared entity": "not XML", "a processing instruction": "processing instructions",
	"no mxfile": "one mxfile element", "two roots": "one mxfile element", "text after the root": "no text between",
	"text between elements": "no text between", "an element not listed": "unknown element",
	"an element out of place": "cannot contain", "a namespaced element": "unknown element",
	"a prefixed element": "unknown element", "a namespace declaration": "names a namespace",
	"a declared namespace": "names a namespace", "a namespaced attribute": "names a namespace",
	"a duplicate attribute": "twice", "a geometry under another name": "cannot be",
	"a number that is none": "must be a number", "a number that is not one": "must be a number",
	"a number without an end": "must be a number", "an outside picture": "a picture of a board",
	"a protocol-relative one": "a picture of a board", "a relative one elsewhere": "a picture of a board",
	"a library path upwards": "a picture of a board", "another font source": "load a font",
	"the font address in another key": "holds an address", "an address encoded twice": "holds an address",
	"an address with a backslash": "holds an address", "a url function": "holds an address",
	"a script scheme": "holds an address", "a picture that is none": "a picture of a board",
	"a picture of another type": "a picture of a board", "a picture that is no base64": "a picture of a board",
	"an SVG that is none": "a picture of a board", "a picture over 2 MiB": "a picture of a board",
	"a stencil with a picture": "holds a picture", "a stencil with a picture of its own folder": "holds a picture",
	"a stencil that cannot be read": "cannot be unpacked", "a stencil over 64 KiB": "larger than 64 KiB",
	"a stencil that unpacks past its limit": "cannot be unpacked", "a stencil with a document type": "document type declaration",
	"a stencil with an address": "holds an address", "a stencil that is not XML": "not XML",
	"a label over 10000 characters": "at most 10000", "more than 50 pages": "1 to 50 pages",
	"more than 20000 cells": "at most 20000 cells", "a board over the limit": "larger than the limit",
	"a board whose stored form is over the limit":     "larger than the limit",
	"a compressed diagram that inflates past the cap": "larger than the limit",
	"compressed diagrams that together pass the cap":  "larger than the limit",
	"a compressed diagram inside a compressed one":    "one mxGraphModel element",
	"a hostile element inside a compressed diagram":   "unknown element",
	"a diagram that is text":                          "cannot be read", "a diagram that is both": "either compressed or not",
	"two models in a diagram": "holds one drawing", "no diagram": "1 to 50 pages", "another character set": "not XML",
	"a broken document": "not XML", "an input over the limit": "larger than the limit",
	"bytes that are not UTF-8": "not valid UTF-8", "too many attributes": "at most 100 attributes",
	"two roots in a drawing": "a drawing has one root", "two cells in a shape": "has one cell",
	"an id that is too long": "an id of the board", "an id with a control": "an id of the board",
	"an id with a bracket": "an id of the board", "a background with an address": "the background of a page",
	"a style with a control": "control characters", "an address without a scheme": "holds an address",
	"an address encoded too often": "holds an address", "an indicator picture from elsewhere": "a picture of a board",
	"a background picture from elsewhere": "a picture of a board", "html written as 01": "0 or 1",
	"html written as 1.0": "0 or 1",
}

// TestABoardBombIsNotReadToItsEnd measures what the gate allocates for a page that inflates far
// past the limit: refusing it after reading all of it would still take the memory.
func TestABoardBombIsNotReadToItsEnd(t *testing.T) {
	const bombBytes, allowedBytes = 64 << 20, 48 << 20
	bomb := `<mxfile><diagram>` + compressed(t, strings.Repeat("a", bombBytes)) + `</diagram></mxfile>`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := document.NormalizeBoard(bomb)
	runtime.ReadMemStats(&after)
	if err == nil {
		t.Fatal("a bomb was taken")
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > allowedBytes {
		t.Errorf("refusing it allocated %d bytes, want at most %d", used, allowedBytes)
	}
}
func mustBase64(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func TestTheBoardGateRefuses(t *testing.T) {
	for name, board := range refusedBoards {
		t.Run(name, func(t *testing.T) {
			reason, named := refusalReasons[name]
			if !named {
				t.Fatal("the case names no reason")
			}
			out, err := document.NormalizeBoard(board(t))
			if err == nil {
				t.Fatalf("taken: %.300s", out)
			}
			wantRefusal(t, err, reason)
		})
	}
}

// Labels, links and data lose their dangerous part before the board is stored.
func TestTheBoardGateCleansLabelsAndLinks(t *testing.T) {
	cases := map[string]string{
		"a script":                htmlCell(`<script>top.x=1</script>kept`),
		"an event attribute":      htmlCell(`<p onclick="top.x=4">kept</p>`),
		"a picture with onerror":  htmlCell(`<img src=x onerror="top.x=2">kept`),
		"an outside picture":      htmlCell(`<img src="https://t.example/label.png">kept`),
		"an svg":                  htmlCell(`<svg onload="top.x=3"><image href="https://t.example/s.png"/></svg>kept`),
		"math":                    htmlCell(`<math><mtext><img src="https://t.example/m.png"></mtext></math>kept`),
		"a frame":                 htmlCell(`<iframe src="about:blank"></iframe>kept`),
		"a form":                  htmlCell(`<form action="/x"><input value="top.x"></form>kept`),
		"a style element":         htmlCell(`<style>b{background:url(https://t.example/c)}</style>kept`),
		"a style with an address": htmlCell(`<b style="background-image:url(https://t.example/b)">kept</b>`),
		"an escaped style":        htmlCell(`<b style="background: u\72l(//t.example/b)">kept</b>`),
		"a script link":           htmlCell(`<a href="javascript:top.x=5">kept</a>`),
		"a data action":           htmlCell(`<a href="data:action/json,{&quot;actions&quot;:[]}">kept</a>`),
		"a custom link action": `<UserObject id="2" label="kept" link="data:action/json,{&quot;actions&quot;:[{&quot;open&quot;:{}}]}">` +
			`<mxCell vertex="1" parent="1"/></UserObject>`,
		"a script link on a shape": `<UserObject id="2" label="kept" link="javascript:alert(1)"><mxCell vertex="1" parent="1"/></UserObject>`,
		"data of a shape":          `<object id="2" label="kept" extra="&lt;img src=x onerror=top.x&gt;"><mxCell vertex="1" parent="1"/></object>`,
		"a tooltip":                `<object id="2" label="kept" tooltip="&lt;script&gt;top.x&lt;/script&gt;"><mxCell vertex="1" parent="1"/></object>`,
		"a wrapped label":          `<mxCell id="2" value="&lt;img src=x onerror=top.x&gt;kept" style="whiteSpace=wrap" vertex="1" parent="1"/>`,
	}
	for name, cells := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := document.NormalizeBoard(boardOf(cells))
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{"top.x", "t.example", "javascript", "data:action", "onerror", "onclick", "alert", "&lt;svg", "&lt;form", "&lt;iframe", "&lt;style&gt;"} {
				if strings.Contains(out, bad) {
					t.Fatalf("%q is still there: %s", bad, out)
				}
			}
			if !strings.Contains(out, "kept") {
				t.Fatalf("the words were lost: %s", out)
			}
		})
	}
}

// What draw.io writes for a harmless label and drawing stays.
func TestTheBoardGateKeepsWhatDrawIOWrites(t *testing.T) {
	cells := htmlCell(`<b>bold</b> <i>it</i> <font color="#ff0000">red</font><br><ul><li>one</li></ul><a href="https://example.org/a" target="_blank">a</a>`+
		`<div style="text-align: left; color: rgb(10, 20, 30);">left</div><img src="data:image/png;base64,`+boardPNG+`">`) +
		vertex("3", "Note", boardNoteStyle) +
		vertex("4", "a < b & c<d", "rounded=1") +
		vertex("5", "", "shape=image;image=data:image/png,"+boardPNG) +
		vertex("6", "", "shape=image;image=img/lib/clip_art/computers/Laptop_128x128.png") +
		vertex("7", "", "shape=image;image=data:image/svg+xml,"+base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))) +
		`<UserObject id="8" label="Page two" link="data:page/id,d2"><mxCell vertex="1" parent="1"/></UserObject>` +
		`<object id="9" label="%who%" who="Ann" placeholders="1" link="https://example.org/x"><mxCell vertex="1" parent="1"/></object>` +
		`<mxCell id="10" style="edgeStyle=orthogonalEdgeStyle;html=1;" edge="1" parent="1" source="3" target="4"><mxGeometry relative="1" as="geometry">` +
		`<mxPoint x="1" y="2" as="sourcePoint"/><Array as="points"><mxPoint x="3" y="4"/></Array></mxGeometry></mxCell>` +
		`<mxCell id="11" value="Lane" style="swimlane;" vertex="1" collapsed="1" parent="1"><mxGeometry width="10" height="10" as="geometry">` +
		`<mxRectangle width="100" height="30" as="alternateBounds"/></mxGeometry></mxCell>`
	out, err := document.NormalizeBoard(boardOf(cells))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"&lt;b&gt;bold&lt;/b&gt;", "&lt;li&gt;one&lt;/li&gt;", "href=&quot;https://example.org/a&quot;", "text-align: left", "rgb(10, 20, 30)",
		"data:image/png;base64," + boardPNG,
		"fontSource=https%3A%2F%2Ffonts.googleapis.com%2Fcss%3Ffamily%3DArchitects%2BDaughter", "shape=note",
		`value="a &lt; b &amp; c&lt;d"`, "image=data:image/png," + boardPNG, "img/lib/clip_art/computers/Laptop_128x128.png",
		"data:image/svg+xml,", `link="data:page/id,d2"`, `who="Ann"`, `link="https://example.org/x"`, `as="sourcePoint"`,
		`<Array as="points">`, `as="alternateBounds"`, `collapsed="1"`, `pageWidth="850"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is gone: %s", want, out)
		}
	}
	again, err := document.NormalizeBoard(out)
	if err != nil {
		t.Fatal(err)
	}
	if again != out {
		t.Fatalf("a second pass changed the board:\n%s\n%s", out, again)
	}
}

// What is not on the list of attributes is dropped: draw.io reads some of them as addresses.
func TestTheBoardGateDropsUnknownAttributes(t *testing.T) {
	out, err := document.NormalizeBoard(`<mxfile vars="{&quot;a&quot;:&quot;b&quot;}" etag="e"><diagram id="d" name="n"><mxGraphModel ` +
		`backgroundImage="{&quot;src&quot;:&quot;https://t.example/b.png&quot;}" extFonts="T^https://t.example/f" background="#ffffff">` +
		`<root><mxCell id="0" onload="x"/><!-- a comment --></root></mxGraphModel></diagram></mxfile>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"vars", "etag", "backgroundImage", "extFonts", "onload", "t.example", "comment"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q was kept: %s", bad, out)
		}
	}
	if !strings.Contains(out, `background="#ffffff"`) {
		t.Errorf("the background colour is gone: %s", out)
	}
}

// draw.io lets the last of two equal keys win, so the gate keeps that one and checks it.
func TestTheBoardGateKeepsTheLastOfARepeatedStyleKey(t *testing.T) {
	out, err := document.NormalizeBoard(boardOf(vertex("2", "", "html=1;fillColor=red;html=1;fillColor=blue;")))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `style="html=1;fillColor=blue;"`) {
		t.Fatalf("style: %s", out)
	}
	if _, err := document.NormalizeBoard(boardOf(vertex("2", "", "image=data:image/png,"+boardPNG+";image=https://t.example/a"))); err == nil {
		t.Fatal("an outside picture that wins was taken")
	}
}

func TestACompressedBoardIsStoredInflated(t *testing.T) {
	out, err := document.NormalizeBoard(`<mxfile><diagram id="c1" name="Packed">` +
		compressed(t, `<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0" value="50% + packed"/></root></mxGraphModel>`) +
		`</diagram></mxfile>`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `value="50% + packed"`) || !strings.Contains(out, "<mxGraphModel>") {
		t.Fatalf("not inflated: %s", out)
	}
}

func TestTheEmptyBoardPassesItsOwnGate(t *testing.T) {
	doc := document.EmptyBoard()
	xml, ok := document.BoardXML(doc)
	if !ok || !document.IsBoardDocument(doc) || !document.HasBoard(doc) {
		t.Fatal("the empty board is no board document")
	}
	out, err := document.NormalizeBoard(xml)
	if err != nil || out != xml {
		t.Fatalf("%v: %s", err, out)
	}
}

// The words of a board are its pages and, per page, the labels: by container, then from top
// to bottom and left to right (spec 128, 6.3).
func TestTheWordsOfABoardAreInReadingOrder(t *testing.T) {
	at := func(id, value, parent string, x, y int) string {
		return fmt.Sprintf(`<mxCell id=%q value=%q style="html=1" vertex="1" parent=%q><mxGeometry x="%d" y="%d" as="geometry"/></mxCell>`,
			id, value, parent, x, y)
	}
	board := `<mxfile><diagram name="Plan"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>` +
		at("low", "low", "1", 0, 500) + at("box", "box", "1", 0, 100) + at("right", "right", "box", 300, 10) +
		at("left", "left", "box", 10, 10) + at("top", "&lt;b&gt;to&lt;/b&gt;p&lt;br&gt;line", "1", 0, 0) +
		`<UserObject id="t" label="tipped" tooltip="the tip" link="https://example.org"><mxCell vertex="1" parent="1">` +
		`<mxGeometry x="0" y="900" as="geometry"/></mxCell></UserObject>` +
		at("loopa", "loop a", "loopb", 0, 0) + at("loopb", "loop b", "loopa", 0, 0) +
		`</root></mxGraphModel></diagram><diagram name="Second"><mxGraphModel><root>` + at("z", "last", "0", 0, 0) +
		`</root></mxGraphModel></diagram></mxfile>`
	out, err := document.NormalizeBoard(board)
	if err != nil {
		t.Fatal(err)
	}
	pages := document.BoardPages(out)
	var got []string
	for _, p := range pages {
		got = append(got, "# "+p.Name)
		for _, l := range p.Lines {
			got = append(got, l.Text+"|"+l.Link)
		}
	}
	want := []string{"# Plan", "top line|", "box|", "left|", "right|", "low|", "tipped|https://example.org", "the tip|", "loop a|", "loop b|", "# Second", "last|"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func boardDocument(t *testing.T, xml string) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"type": "doc", "content": []any{map[string]any{"type": "board", "attrs": map[string]any{"xml": xml}}}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Every path that stores a document passes the board through its gate, and search reads it.
func TestTheDocumentGatePassesABoardThroughItsOwn(t *testing.T) {
	for _, gate := range []func([]byte) (document.Node, error){document.Normalize} {
		if _, err := gate(boardDocument(t, boardOf(vertex("2", "", "image=https://t.example/a.png")))); err == nil {
			t.Fatal("a hostile board passed the document gate")
		}
		doc, err := gate(boardDocument(t, boardOf(vertex("2", "Findable word", "")+vertex("3", "<b>x", "html=1"))))
		if err != nil {
			t.Fatal(err)
		}
		if xml, _ := document.BoardXML(doc); strings.Contains(xml, "&lt;b&gt;x\"") {
			t.Fatal("the label was not cleaned")
		}
		if text := document.Text(doc); !strings.Contains(text, "Findable word") || !strings.Contains(text, "Page-1") || strings.Contains(text, "mxCell") {
			t.Fatalf("text for search: %q", text)
		}
	}
}

// A board is only ever a whole block at the top, and it needs a drawing.
func TestABoardSitsOnlyAtTheTop(t *testing.T) {
	inQuote := `{"type":"doc","content":[{"type":"blockquote","content":[{"type":"board","attrs":{"xml":""}}]}]}`
	for _, raw := range []string{inQuote, `{"type":"doc","content":[{"type":"board"}]}`, `{"type":"doc","content":[{"type":"board","attrs":{"xml":7}}]}`} {
		if _, err := document.Normalize([]byte(raw)); err == nil {
			t.Errorf("taken: %s", raw)
		}
	}
}

// A board near the limit survives being stored and read back through the gate.
func TestABoardNearTheLimitCanBeStoredAndReadAgain(t *testing.T) {
	cells := htmlCell(strings.Repeat("<i>a</i>&", 500))
	var taken string
	for n := 100; n < 2000; n += 20 {
		out, err := document.NormalizeBoard(boardOf(strings.Repeat(cells, n)))
		if err != nil {
			break
		}
		taken = out
	}
	if len(taken) < 1<<20 {
		t.Fatalf("the largest board taken is only %d bytes", len(taken))
	}
	doc, err := document.Normalize(boardDocument(t, taken))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := document.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := document.Normalize(stored); err != nil {
		t.Fatalf("the stored form of %d bytes is refused: %v", len(stored), err)
	}
}

// offTheList reads a board again, on its own, and names what should not be in it.
func offTheList(board string) error {
	listed := []string{"mxfile", "diagram", "mxGraphModel", "root", "mxCell", "mxGeometry", "mxPoint", "mxRectangle", "Array", "object", "UserObject"}
	decoder := xml.NewDecoder(strings.NewReader(board))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := token.(type) {
		case xml.Directive, xml.ProcInst, xml.Comment:
			return fmt.Errorf("a %T", t)
		case xml.StartElement:
			if t.Name.Space != "" || !slices.Contains(listed, t.Name.Local) {
				return fmt.Errorf("the element %v", t.Name)
			}
		}
	}
}

// FuzzNormalizeBoard: the gate never panics, stays within the limit, gives the same answer for
// its own output, and its output parses into nothing off the lists.
func FuzzNormalizeBoard(f *testing.F) {
	f.Add(boardOf(vertex("2", "Note", boardNoteStyle)))
	f.Add(boardOf(htmlCell("<b>" + strings.Repeat(`"`, 3000) + "</b>")))
	f.Add(boardOf(htmlCell(`<p onclick=x>a<table><li><a href="javascript:x">b</a></table><math><style>`)))
	f.Add(`<mxfile><diagram>` + compressed(f, emptyModel) + `</diagram></mxfile>`)
	f.Add(boardOf(`<object id="2" label="a" x="&lt;b&gt;"><mxCell style="html=1" vertex="1"/></object>`))
	for _, shape := range placeholderCases {
		f.Add(boardOf(shape))
	}
	for _, board := range refusedBoards {
		if in := board(f); len(in) < 4096 {
			f.Add(in)
		}
	}
	f.Fuzz(func(t *testing.T, in string) {
		out, err := document.NormalizeBoard(in)
		if err != nil {
			return
		}
		if len(out) > document.MaxBytes {
			t.Fatalf("%d bytes came out", len(out))
		}
		again, err := document.NormalizeBoard(out)
		if err != nil {
			t.Fatalf("the output is refused: %v: %q", err, out)
		}
		if again != out {
			t.Fatalf("a second pass changes it:\n%q\n%q", out, again)
		}
		if err := offTheList(out); err != nil {
			t.Fatalf("%v: %q", err, out)
		}
		checkDrawnTexts(t, out)
		_ = document.BoardPages(out)
	})
}

// What a label keeps is listed: each of these is cleaned by one rule of its own.
func TestTheBoardGateCleansEachPartOfALabel(t *testing.T) {
	picture := "data:image/png;base64," + boardPNG
	for name, c := range map[string]struct{ label, gone, stays string }{
		"an attribute holding an address": {`<img src="` + picture + `" alt="https://t.example/x">`, "t.example", "img"},
		"a target that is not a new one":  {`<a href="https://example.org/a" target="_top">a</a>`, "_top", "href"},
		"a property that is not listed":   {`<b style="position: fixed; color: red">a</b>`, "position", "color: red"},
		"a function that is not listed":   {`<b style="width: calc(1px); color: red">a</b>`, "calc", "color: red"},
		"a comment in a style":            {`<b style="color: red /*x; width: 1px">a</b>`, "/*", "width: 1px"},
		"characters no value has":         {`<b style="color: a=b; width: 1px">a</b>`, "a=b", "width: 1px"},
		"a form that reads another way":   {`<h1><listing><h1>word</h1></h1>`, "h1", "word"},
		"a reference to a control":        {`<b>a&#1;b</b>`, "\x01", "ab"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := document.NormalizeBoard(boardOf(htmlCell(c.label)))
			if err != nil {
				t.Fatal(err)
			}
			_, value, _ := strings.Cut(out, `value="`)
			value, _, _ = strings.Cut(value, `"`)
			if strings.Contains(value, c.gone) || !strings.Contains(value, c.stays) {
				t.Errorf("%s became %s", c.label, value)
			}
			if again, err := document.NormalizeBoard(out); err != nil || again != out {
				t.Errorf("a second pass: %v", err)
			}
		})
	}
}

func TestALinkToAPageWithAnIDThatIsNoneIsDropped(t *testing.T) {
	out, err := document.NormalizeBoard(boardOf(`<object id="2" label="a" link="data:page/id,a b"><mxCell vertex="1" parent="1"/></object>`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "link=") {
		t.Errorf("the link stays: %s", out)
	}
}
