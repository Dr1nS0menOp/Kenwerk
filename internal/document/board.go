// SPDX-License-Identifier: Apache-2.0

package document

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// TypeBoard is the one block of a whiteboard: a drawing of draw.io, as its mxfile XML
// (spec 128, D2).
const TypeBoard = "board"

// attrBoardXML holds the drawing of a board block.
const attrBoardXML = "xml"

// Limits of a board (spec 128, 6.3). The drawing as it is stored also stays inside MaxBytes.
const (
	maxBoardPages      = 50
	maxBoardCells      = 20000
	maxBoardText       = 10000
	maxBoardAttributes = 100
	maxBoardIDBytes    = 200
	// boardWrapperBytes is what the document around a board takes of MaxBytes.
	boardWrapperBytes = 4096
)

// The elements of a drawing, as draw.io 32.8.0 writes them (D52), and mxRectangle, which it
// writes for a folded container.
const (
	elFile      = "mxfile"
	elDiagram   = "diagram"
	elModel     = "mxGraphModel"
	elRoot      = "root"
	elCell      = "mxCell"
	elGeometry  = "mxGeometry"
	elPoint     = "mxPoint"
	elRectangle = "mxRectangle"
	elArray     = "Array"
	elObject    = "object"
	elUser      = "UserObject"
)

// emptyBoard is a board with one empty page.
const emptyBoard = `<mxfile host="Kenwerk"><diagram id="page-1" name="Page-1"><mxGraphModel><root>` +
	`<mxCell id="0"></mxCell><mxCell id="1" parent="0"></mxCell></root></mxGraphModel></diagram></mxfile>`

// boardElement is one element of a drawing while it is checked.
type boardElement struct {
	name     string
	attrs    []xml.Attr
	children []*boardElement
	// text is the compressed content of a diagram; no other element holds text.
	text []byte
}

func (e *boardElement) attr(name string) (string, bool) {
	for _, a := range e.attrs {
		if a.Name.Local == name {
			return a.Value, true
		}
	}
	return "", false
}

// boardRule says which elements may sit inside an element and which attributes it keeps.
type boardRule struct {
	children []string
	// attrs is nil for object and UserObject, whose attributes are the data of a shape.
	attrs []string
}

var boardRules = map[string]boardRule{
	elFile:    {children: []string{elDiagram}, attrs: []string{"host", "type", "version", "pages"}},
	elDiagram: {children: []string{elModel}, attrs: []string{"id", "name"}},
	elModel: {children: []string{elRoot}, attrs: []string{"dx", "dy", "grid", "gridSize", "guides", "tooltips", "connect",
		"arrows", "fold", "page", "pageScale", "pageWidth", "pageHeight", "math", "shadow", "background"}},
	elRoot: {children: []string{elCell, elObject, elUser}, attrs: []string{}},
	elCell: {children: []string{elGeometry}, attrs: []string{"id", "value", "style", "vertex", "edge", "parent", "source",
		"target", "connectable", "visible", "collapsed"}},
	elObject:    {children: []string{elCell}},
	elUser:      {children: []string{elCell}},
	elGeometry:  {children: []string{elPoint, elArray, elRectangle}, attrs: []string{"x", "y", "width", "height", "relative", "as"}},
	elArray:     {children: []string{elPoint}, attrs: []string{"as"}},
	elPoint:     {attrs: []string{"x", "y", "as"}},
	elRectangle: {attrs: []string{"x", "y", "width", "height", "as"}},
}

// boardNames are the values of "as", which names the property of its parent that draw.io sets.
var boardNames = map[string][]string{
	elGeometry:  {"geometry"},
	elArray:     {"points"},
	elPoint:     {"", "sourcePoint", "targetPoint", "offset"},
	elRectangle: {"alternateBounds"},
}

// boardIDs are the attributes that hold the id of a cell or a page.
var boardIDs = []string{"id", "parent", "source", "target"}

// boardNumbers are the attributes that hold a number.
var boardNumbers = []string{"dx", "dy", "grid", "gridSize", "guides", "tooltips", "connect", "arrows", "fold", "page",
	"pageScale", "pageWidth", "pageHeight", "math", "shadow", "x", "y", "width", "height", "relative", "vertex", "edge",
	"connectable", "visible", "collapsed"}

// NormalizeBoard is the gate of a drawing (spec 128, D9): every path that stores a board passes
// it. It reads the XML without entities, inflates a compressed page, keeps only the elements and
// attributes of the lists, cleans labels and links, refuses every outside address and writes the
// drawing again from what it read. Its answer passes it unchanged.
//
// Its work grows with the size of the drawing only: all that is compressed in it shares one
// limit of MaxBytes, so a drawing of any content is answered within a few seconds of one core.
func NormalizeBoard(drawing string) (string, error) {
	out, err := cleanDrawing(drawing)
	return out.Drawing, gateError(err)
}

// gateError tells the caller why the gate refused a drawing.
func gateError(err error) error {
	var tooLarge *boardTooLarge
	switch {
	case errors.As(err, &tooLarge):
		return apperr.TooLarge(tooLarge.Error())
	case err != nil:
		return apperr.Invalid(err.Error())
	}
	return nil
}

// boardTooLarge tells a board that is too big from one that is wrong.
type boardTooLarge struct{}

func (*boardTooLarge) Error() string { return "The board is larger than the limit of 5 MiB." }

func cleanDrawing(drawing string) (Board, error) {
	if len(drawing) > MaxBytes {
		return Board{}, &boardTooLarge{}
	}
	if !utf8.ValidString(drawing) {
		return Board{}, errors.New("the board is not valid UTF-8")
	}
	reader := &boardReader{left: MaxBytes}
	file, err := reader.read(drawing, elFile)
	if err != nil {
		return Board{}, err
	}
	if len(file.children) == 0 || len(file.children) > maxBoardPages {
		return Board{}, fmt.Errorf("a board has 1 to %d pages", maxBoardPages)
	}
	for _, page := range file.children {
		if err := reader.open(page); err != nil {
			return Board{}, err
		}
	}
	cleaner := &boardCleaner{reader: reader, placeholders: usesPlaceholders(file), stencils: map[string]error{}, known: map[string]int{}}
	if err := cleaner.element(file); err != nil {
		return Board{}, err
	}
	clean, err := storableBoard(file)
	if err != nil {
		return Board{}, err
	}
	return Board{Drawing: clean, Pictures: cleaner.pictures}, nil
}

// storableBoard writes a checked drawing, and refuses one whose stored form is too large.
func storableBoard(file *boardElement) (string, error) {
	var b strings.Builder
	writeBoardElement(&b, file)
	out := b.String()
	// What is stored is JSON, where <, > and & take six bytes each: that form is measured, so
	// a board that is taken can also be read again.
	stored, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	if len(stored) > MaxBytes-boardWrapperBytes {
		return "", &boardTooLarge{}
	}
	return out, nil
}

// boardReader reads the XML of one board.
type boardReader struct {
	// left is how many bytes all that is compressed may still inflate to, pages and custom
	// shapes together.
	left int
}

// read parses one element, which must be the only one, with the elements allowed inside it.
func (r *boardReader) read(drawing, want string) (*boardElement, error) {
	decoder := xml.NewDecoder(strings.NewReader(drawing))
	tree := boardTree{want: want}
	for first := true; ; first = false {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("the board is not XML that can be read")
		}
		if err := tree.take(token, first); err != nil {
			return nil, err
		}
	}
	if tree.root == nil {
		return nil, fmt.Errorf("a board is one %s element", want)
	}
	return tree.root, nil
}

// boardTree is what has been read of one element so far.
type boardTree struct {
	want string
	root *boardElement
	// open holds the elements not yet closed, the innermost last.
	open []*boardElement
	// cells counts the cells of the page being read.
	cells int
}

// take adds one token. A token of a kind that is not listed, such as a comment, is left out.
func (t *boardTree) take(token xml.Token, first bool) error {
	switch v := token.(type) {
	case xml.Directive:
		return errors.New("a board has no document type or entity declarations")
	case xml.ProcInst:
		if v.Target != "xml" || !first {
			return errors.New("a board has no processing instructions")
		}
	case xml.CharData:
		return boardText(t.open, v)
	case xml.EndElement:
		t.open = t.open[:len(t.open)-1]
	case xml.StartElement:
		return t.start(v)
	}
	return nil
}

// start puts an element in its place, or refuses one that has none.
func (t *boardTree) start(token xml.StartElement) error {
	element, err := startBoardElement(token)
	if err != nil {
		return err
	}
	switch {
	case len(t.open) == 0 && (t.root != nil || element.name != t.want):
		return fmt.Errorf("a board is one %s element", t.want)
	case len(t.open) == 0:
		t.root = element
	default:
		parent := t.open[len(t.open)-1]
		if !slices.Contains(boardRules[parent.name].children, element.name) {
			return fmt.Errorf("%q cannot contain %q", parent.name, truncate(element.name, 40))
		}
		parent.children = append(parent.children, element)
	}
	if element.name == elDiagram {
		t.cells = 0
	}
	if element.name == elCell {
		if t.cells++; t.cells > maxBoardCells {
			return fmt.Errorf("a page of a board has at most %d cells", maxBoardCells)
		}
	}
	t.open = append(t.open, element)
	return nil
}

// boardText takes the text between tags: blank space, or the compressed content of a page.
func boardText(open []*boardElement, data xml.CharData) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if len(open) == 0 || open[len(open)-1].name != elDiagram {
		return errors.New("a board has no text between its elements")
	}
	diagram := open[len(open)-1]
	diagram.text = append(diagram.text, data...)
	return nil
}

func startBoardElement(t xml.StartElement) (*boardElement, error) {
	if _, known := boardRules[t.Name.Local]; !known || t.Name.Space != "" {
		return nil, fmt.Errorf("unknown element %q in a board", truncate(t.Name.Local, 40))
	}
	if len(t.Attr) > maxBoardAttributes {
		return nil, fmt.Errorf("an element of a board has at most %d attributes", maxBoardAttributes)
	}
	seen := map[string]bool{}
	for _, a := range t.Attr {
		if err := checkAttributeName(a.Name); err != nil {
			return nil, err
		}
		if seen[a.Name.Local] {
			return nil, fmt.Errorf("an element of a board holds the attribute %q twice", truncate(a.Name.Local, 40))
		}
		seen[a.Name.Local] = true
	}
	return &boardElement{name: t.Name.Local, attrs: slices.Clone(t.Attr)}, nil
}

// checkAttributeName refuses a name that declares or uses a namespace: it would be written
// back without it, and mean something else.
func checkAttributeName(name xml.Name) error {
	local := name.Local
	if name.Space != "" || local == "xmlns" || strings.HasPrefix(local, ":") || strings.HasSuffix(local, ":") {
		return fmt.Errorf("the attribute %q names a namespace, which a board has none of", truncate(local, 40))
	}
	return nil
}

// open turns a compressed page into its elements, and holds every page to one model.
func (r *boardReader) open(page *boardElement) error {
	if len(page.text) > 0 {
		if len(page.children) > 0 {
			return errors.New("a page of a board is either compressed or not")
		}
		text, err := r.inflate(string(page.text), r.left)
		if err != nil {
			return err
		}
		model, err := r.read(text, elModel)
		if err != nil {
			return err
		}
		page.children, page.text = []*boardElement{model}, nil
	}
	if len(page.children) > 1 {
		return errors.New("a page of a board holds one drawing")
	}
	for _, model := range page.children {
		if len(model.children) != 1 {
			return errors.New("a drawing has one root")
		}
	}
	return nil
}

// inflate is inflate within what the drawing has left, which the result is taken from.
func (r *boardReader) inflate(packed string, limit int) (string, error) {
	text, err := inflate(packed, min(limit, r.left))
	if err != nil {
		return "", err
	}
	r.left -= len(text)
	return text, nil
}

// inflate reads draw.io's compressed form, base64 of raw deflate of URL encoded text, and
// stops at limit bytes.
func inflate(packed string, limit int) (string, error) {
	bad := errors.New("a compressed part of the board cannot be read")
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(packed))
	if err != nil {
		return "", bad
	}
	out, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(raw)), int64(limit)+1))
	if err != nil {
		return "", bad
	}
	if len(out) > limit {
		return "", &boardTooLarge{}
	}
	text, err := url.PathUnescape(string(out))
	if err != nil || !utf8.ValidString(text) {
		return "", bad
	}
	return text, nil
}

// boardCleaner rebuilds the attributes of one drawing that has been read.
type boardCleaner struct {
	reader *boardReader
	// placeholders says a shape of the drawing puts values into its texts, so no value may be
	// part of an element once it is put there.
	placeholders bool
	// stencils holds what each custom shape was found to be, so one that many cells use is
	// read once.
	stencils map[string]error
	// shape is the id of the shape being cleaned, pictures what was let through so far, and known
	// where each stands in it by its hash.
	shape    string
	pictures []BoardPicture
	known    map[string]int
}

// usesPlaceholders says whether any shape below e has draw.io replace %name% in its texts. A
// name can be answered by a shape around it or by the page, so it holds for the whole drawing.
func usesPlaceholders(e *boardElement) bool {
	if e.name == elObject || e.name == elUser {
		if on, ok := e.attr("placeholders"); ok && on != "" && on != "0" {
			return true
		}
	}
	return slices.ContainsFunc(e.children, usesPlaceholders)
}

// element rebuilds the attributes of an element and of everything below it.
func (c *boardCleaner) element(e *boardElement) error {
	// The cell inside a shape with data has no id of its own.
	if id, ok := e.attr("id"); ok && id != "" {
		c.shape = id
	}
	var err error
	switch e.name {
	case elObject, elUser:
		err = c.object(e)
	case elCell:
		err = c.cell(e)
	default:
		err = c.attributes(e)
	}
	if err != nil {
		return err
	}
	for _, child := range e.children {
		if err := c.element(child); err != nil {
			return err
		}
	}
	return nil
}

// attributes keeps the listed attributes of an element and checks their values.
func (c *boardCleaner) attributes(e *boardElement) error {
	listed := boardRules[e.name].attrs
	e.attrs = slices.DeleteFunc(e.attrs, func(a xml.Attr) bool { return !slices.Contains(listed, a.Name.Local) })
	if names, named := boardNames[e.name]; named {
		if as, _ := e.attr("as"); !slices.Contains(names, as) {
			return fmt.Errorf("%q cannot be %q", e.name, truncate(as, 40))
		}
	}
	for i := range e.attrs {
		a := &e.attrs[i]
		// A shape can ask for the name of its page.
		if c.placeholders && e.name == elDiagram && a.Name.Local == "name" {
			a.Value = placeholderEscapes.Replace(a.Value)
		}
		if err := checkBoardValue(a.Name.Local, a.Value); err != nil {
			return err
		}
	}
	return nil
}

// checkBoardValue checks the value of a listed attribute. A label and a style have their own
// cleaning.
func checkBoardValue(name, value string) error {
	switch {
	case slices.Contains(boardNumbers, name):
		return checkBoardNumber(name, value)
	case name == "background":
		if looksLikeAddress(value) {
			return errors.New("the background of a page is a colour")
		}
	case slices.Contains(boardIDs, name):
		return checkBoardID(value)
	case name != "value" && name != "style":
		if utf8.RuneCountInString(value) > maxBoardText {
			return fmt.Errorf("a text of the board has at most %d characters", maxBoardText)
		}
	}
	return nil
}

func checkBoardNumber(name, value string) error {
	if number, err := strconv.ParseFloat(value, 64); err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
		return fmt.Errorf("%q must be a number", name)
	}
	return nil
}

func checkBoardID(id string) error {
	if len(id) > maxBoardIDBytes || strings.ContainsFunc(id, unicode.IsControl) || strings.ContainsAny(id, `<>"'`) {
		return errors.New("an id of the board is too long or holds characters an id has none of")
	}
	return nil
}

// cell checks a cell: its style, and its label by what the style says it is.
func (c *boardCleaner) cell(e *boardElement) error {
	if err := c.attributes(e); err != nil {
		return err
	}
	for i := range e.attrs {
		if e.attrs[i].Name.Local != "style" {
			continue
		}
		clean, err := cleanBoardStyle(e.attrs[i].Value, styleChecks{stencil: c.checkStencil, picture: c.picture})
		if err != nil {
			return err
		}
		e.attrs[i].Value = clean
	}
	style, _ := e.attr("style")
	for i := range e.attrs {
		if e.attrs[i].Name.Local == "value" {
			label, err := c.label(e.attrs[i].Value, isHTMLStyle(style))
			if err != nil {
				return err
			}
			e.attrs[i].Value = label
		}
	}
	return nil
}

// object cleans the data of a shape. Any of its values may be drawn as HTML, in its label or
// in a tooltip.
func (c *boardCleaner) object(e *boardElement) error {
	if len(e.children) > 1 {
		return errors.New("a shape of the board has one cell")
	}
	kept := e.attrs[:0]
	for _, a := range e.attrs {
		if isAddressData(a.Name.Local) {
			continue
		}
		value, keep, err := c.shapeData(a.Name.Local, a.Value)
		if err != nil {
			return err
		}
		if !keep {
			continue
		}
		a.Value = value
		kept = append(kept, a)
	}
	e.attrs = kept
	return nil
}

// isAddressData says whether draw.io reads an attribute of a shape as rules or as where to
// fetch data from.
func isAddressData(name string) bool {
	return strings.HasPrefix(name, "dataSource") || slices.Contains([]string{"styleRules", "dataKey", "dataColumns", "dataMissing"}, name)
}

// shapeData cleans one value of the data of a shape; a link that is not safe is not kept.
func (c *boardCleaner) shapeData(name, value string) (clean string, keep bool, err error) {
	switch name {
	case "link":
		link, ok := boardLink(value)
		return link, ok, nil
	case "id":
		return value, true, checkBoardID(value)
	}
	isText := strings.HasPrefix(name, "label") || strings.HasPrefix(name, "tooltip")
	// Nothing that is put into a text is part of its markup.
	if c.placeholders && !isText {
		clean, err = c.label(placeholderEscapes.Replace(value), false)
		return clean, true, err
	}
	clean, err = c.label(value, opensMarkup(value) || c.placeholders && isText)
	return clean, true, err
}

// filling says what draw.io does with the texts of this drawing.
func (c *boardCleaner) filling() textFilling {
	if c.placeholders {
		return textsFilled
	}
	return textsAsWritten
}

// placeholderEscapes writes the characters an element is made of as ones that only show.
var placeholderEscapes = strings.NewReplacer("<", "&lt;", ">", "&gt;")

// xmlEscapes writes an attribute value, with line breaks kept as they are.
var xmlEscapes = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;",
	"\t", "&#x9;", "\n", "&#xA;", "\r", "&#xD;")

func writeBoardElement(b *strings.Builder, e *boardElement) {
	b.WriteByte('<')
	b.WriteString(e.name)
	for _, a := range e.attrs {
		b.WriteByte(' ')
		b.WriteString(a.Name.Local)
		b.WriteString(`="`)
		b.WriteString(xmlEscapes.Replace(a.Value))
		b.WriteByte('"')
	}
	b.WriteByte('>')
	for _, child := range e.children {
		writeBoardElement(b, child)
	}
	b.WriteString("</")
	b.WriteString(e.name)
	b.WriteByte('>')
}

// EmptyBoard returns the document of a new whiteboard: one board with one empty page.
func EmptyBoard() Node { return boardDocument(emptyBoard) }

// NewBoardDocument passes a drawing through the gate and returns the document that holds it.
func NewBoardDocument(drawing string) (Node, error) {
	out, err := NormalizeBoard(drawing)
	if err != nil {
		return Node{}, err
	}
	return boardDocument(out), nil
}

func boardDocument(drawing string) Node {
	return Node{Type: TypeDoc, Content: []Node{{Type: TypeBoard, Attrs: map[string]any{attrBoardXML: drawing}}}}
}

// HasBoard reports whether a document holds a board. A board only sits at the top.
func HasBoard(n Node) bool {
	return slices.ContainsFunc(n.Content, func(block Node) bool { return block.Type == TypeBoard })
}

// IsBoardDocument reports whether a document is one board and nothing else, which is what the
// text of a whiteboard must be.
func IsBoardDocument(n Node) bool {
	return len(n.Content) == 1 && n.Content[0].Type == TypeBoard
}

// BoardXML returns the drawing of a whiteboard's document.
func BoardXML(n Node) (string, bool) {
	if !IsBoardDocument(n) {
		return "", false
	}
	drawing, ok := n.Content[0].Attrs[attrBoardXML].(string)
	return drawing, ok
}

func cleanBoard(in, out map[string]any) error {
	drawing, ok := in[attrBoardXML].(string)
	if !ok {
		return errors.New("a board needs its drawing")
	}
	clean, err := cleanDrawing(drawing)
	if err != nil {
		return err
	}
	out[attrBoardXML] = clean.Drawing
	return nil
}
