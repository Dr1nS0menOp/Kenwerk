// SPDX-License-Identifier: Apache-2.0

package document

import (
	"cmp"
	"encoding/xml"
	"fmt"
	"html"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// Limits of the simple form (spec 128, D90).
const (
	maxAddedElements = 100
	maxBoardPlace    = 1_000_000
	maxElementSize   = 10_000
)

// The kinds of element of the simple form.
const (
	elementNote      = "note"
	elementText      = "text"
	elementShape     = "shape"
	elementContainer = "container"
	elementConnector = "connector"
)

// BoardElement is one element of the simple form, which needs no knowledge of draw.io
// (spec 128, section 12).
type BoardElement struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
	// Shape is the outline of a shape: rectangle when empty, ellipse or diamond.
	Shape  string  `json:"shape"`
	Colour string  `json:"colour"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	// From and To are the ids of the two shapes a connector joins.
	From string `json:"from"`
	To   string `json:"to"`
}

// boardFill is a colour of the simple form: its fill, and the shade a note runs into.
type boardFill struct{ fill, shade string }

var boardFills = map[string]boardFill{
	"yellow": {"#FFF9B2", "#FFF2A1"},
	"green":  {"#D5F2C8", "#C2E8B0"},
	"blue":   {"#CFE5FA", "#B9D8F5"},
	"pink":   {"#FAD4E2", "#F5C0D3"},
	"orange": {"#FFE0B8", "#FFD39C"},
	"purple": {"#E5D8F7", "#D6C4F1"},
	"white":  {"#FFFFFF", "#F2F2F2"},
}

// boardShapes are the outlines of a shape, as draw.io's general styles name them.
var boardShapes = map[string]string{"rectangle": "rounded=0", "ellipse": "ellipse", "diamond": "rhombus"}

// sketchFont is the font of a new shape in draw.io's Sketch theme (D46, D47).
const sketchFont = "fontFamily=Architects Daughter;fontSource=" + boardFontSource + ";"

// elementLook is the style and the size an element gets when it names no size.
type elementLook struct {
	style         string
	width, height float64
}

// look answers how an element is drawn, and refuses a kind, a shape or a colour it does not know.
func (e BoardElement) look() (elementLook, error) {
	usual := "white"
	if e.Kind == elementNote {
		usual = "yellow"
	}
	fill, known := boardFills[cmp.Or(e.Colour, usual)]
	if !known {
		return elementLook{}, fmt.Errorf("a colour is one of: %s", strings.Join(slices.Sorted(maps.Keys(boardFills)), ", "))
	}
	switch e.Kind {
	case elementNote:
		return elementLook{width: 140, height: 160, style: "shape=note;whiteSpace=wrap;html=1;backgroundOutline=1;fontColor=#000000;" +
			"darkOpacity=0.05;fillColor=" + fill.fill + ";strokeColor=none;fillStyle=solid;direction=west;gradientDirection=north;" +
			"gradientColor=" + fill.shade + ";shadow=1;size=20;autosizeText=1;" + sketchFont}, nil
	case elementText:
		return elementLook{width: 160, height: 40, style: "text;html=1;whiteSpace=wrap;strokeColor=none;fillColor=none;align=left;verticalAlign=middle;" + sketchFont}, nil
	case elementShape:
		outline, known := boardShapes[cmp.Or(e.Shape, "rectangle")]
		if !known {
			return elementLook{}, fmt.Errorf("a shape is one of: %s", strings.Join(slices.Sorted(maps.Keys(boardShapes)), ", "))
		}
		return elementLook{width: 120, height: 60, style: outline + ";whiteSpace=wrap;html=1;fillColor=" + fill.fill + ";" + sketchFont}, nil
	case elementContainer:
		return elementLook{width: 320, height: 240, style: "swimlane;whiteSpace=wrap;html=1;startSize=30;fillColor=" + fill.fill + ";" + sketchFont}, nil
	case elementConnector:
		return elementLook{style: "edgeStyle=orthogonalEdgeStyle;rounded=0;html=1;" + sketchFont}, nil
	}
	return elementLook{}, fmt.Errorf("an element is a %s, %s, %s, %s or %s", elementNote, elementText, elementShape, elementContainer, elementConnector)
}

// AddBoardElements puts elements of the simple form on the first page of a stored drawing. It
// answers the new drawing and the ids of what it made, in order. The drawing still has to pass the
// gate, as every drawing that is stored does.
func AddBoardElements(drawing string, elements []BoardElement) (string, []string, error) {
	if len(elements) == 0 || len(elements) > maxAddedElements {
		return "", nil, apperr.Invalid(fmt.Sprintf("Add 1 to %d elements at a time.", maxAddedElements))
	}
	reader := &boardReader{left: MaxBytes}
	file, err := reader.read(drawing, elFile)
	if err != nil {
		return "", nil, err
	}
	page, err := firstBoardPage(file)
	if err != nil {
		return "", nil, err
	}
	made := make([]string, 0, len(elements))
	for i, element := range elements {
		cell, err := page.cellOf(element)
		if err != nil {
			return "", nil, apperr.Invalid(fmt.Sprintf("Element %d: %s.", i+1, err))
		}
		id, _ := cell.attr("id")
		made = append(made, id)
		page.root.children = append(page.root.children, cell)
	}
	var b strings.Builder
	writeBoardElement(&b, file)
	return b.String(), made, nil
}

// boardLayer is where new cells of a page go.
type boardLayer struct {
	root *boardElement
	// id is the layer: the first cell inside the root cell.
	id string
	// shapes are the ids a connector can join.
	shapes map[string]bool
}

// firstBoardPage finds the layer of the first page, and gives an empty page one.
func firstBoardPage(file *boardElement) (boardLayer, error) {
	layer := boardLayer{shapes: map[string]bool{}}
	if len(file.children) == 0 {
		return layer, apperr.Invalid("This board has no page to add to.")
	}
	page := file.children[0]
	if len(page.children) == 0 {
		page.children = []*boardElement{{name: elModel, children: []*boardElement{{name: elRoot}}}}
	}
	layer.root = page.children[0].children[0]
	if len(layer.root.children) == 0 {
		layer.root.children = []*boardElement{{name: elCell, attrs: boardAttrs("id", "0")}, {name: elCell, attrs: boardAttrs("id", "1", "parent", "0")}}
	}
	if layer.readCells(); layer.id == "" {
		return layer, apperr.Invalid("The first page of this board has no layer to add to.")
	}
	return layer, nil
}

// readCells finds the layer and the shapes among the cells of the page.
func (l *boardLayer) readCells() {
	top := ""
	for _, element := range l.root.children {
		id, _ := element.attr("id")
		cell := element
		if element.name != elCell && len(element.children) > 0 {
			cell = element.children[0]
		}
		parent, hasParent := cell.attr("parent")
		switch vertex, _ := cell.attr("vertex"); {
		case vertex == "1":
			l.shapes[id] = true
		case !hasParent && top == "":
			top = id
		case hasParent && parent == top && l.id == "":
			l.id = id
		}
	}
}

// cellOf writes one element as a cell of draw.io, with an id of our own.
func (l boardLayer) cellOf(e BoardElement) (*boardElement, error) {
	look, err := e.look()
	if err != nil {
		return nil, err
	}
	if !utf8.ValidString(e.Text) || utf8.RuneCountInString(e.Text) > maxBoardText {
		return nil, fmt.Errorf("a text of the board has at most %d characters", maxBoardText)
	}
	// The label is drawn as HTML, so what the caller wrote goes in as words.
	label := strings.ReplaceAll(html.EscapeString(strings.ReplaceAll(e.Text, "\r\n", "\n")), "\n", "<br>")
	attrs := []string{"id", uuid.NewString(), "value", label, "style", look.style, "parent", l.id}
	if e.Kind == elementConnector {
		if !l.shapes[e.From] || !l.shapes[e.To] {
			return nil, fmt.Errorf("a connector goes from and to a shape on the first page")
		}
		return &boardElement{name: elCell, attrs: boardAttrs(append(attrs, "edge", "1", "source", e.From, "target", e.To)...),
			children: []*boardElement{{name: elGeometry, attrs: boardAttrs("relative", "1", "as", "geometry")}}}, nil
	}
	geometry, err := e.geometry(look)
	if err != nil {
		return nil, err
	}
	return &boardElement{name: elCell, attrs: boardAttrs(append(attrs, "vertex", "1")...), children: []*boardElement{geometry}}, nil
}

// geometry is where an element stands and how large it is.
func (e BoardElement) geometry(look elementLook) (*boardElement, error) {
	width, height := e.Width, e.Height
	if width == 0 {
		width = look.width
	}
	if height == 0 {
		height = look.height
	}
	if math.Abs(e.X) > maxBoardPlace || math.Abs(e.Y) > maxBoardPlace {
		return nil, fmt.Errorf("x and y lie between -%d and %d", maxBoardPlace, maxBoardPlace)
	}
	if width < 1 || height < 1 || width > maxElementSize || height > maxElementSize {
		return nil, fmt.Errorf("width and height lie between 1 and %d", maxElementSize)
	}
	number := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return &boardElement{name: elGeometry, attrs: boardAttrs("x", number(e.X), "y", number(e.Y),
		"width", number(width), "height", number(height), "as", "geometry")}, nil
}

// boardAttrs makes attributes of names and values that follow each other.
func boardAttrs(pairs ...string) []xml.Attr {
	out := make([]xml.Attr, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, xml.Attr{Name: xml.Name{Local: pairs[i]}, Value: pairs[i+1]})
	}
	return out
}
