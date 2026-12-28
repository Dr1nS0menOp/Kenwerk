// SPDX-License-Identifier: Apache-2.0

package document

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	// markupOpening is what an HTML parser reads as the start of something: an element, its
	// end or a comment. It need not be closed within the value.
	markupOpening = regexp.MustCompile(`<[a-zA-Z!/?]`)
	// pictureData is a picture inside a label, which does not count as text.
	pictureData = regexp.MustCompile(`data:image/[^"'\s<>]*`)
	// pictureSource is such a picture as the gate writes it; a quote in the words of a label is
	// written as &#34;, so words cannot look like it.
	pictureSource = regexp.MustCompile(`src="data:image/[^"]*"`)
	styleValue    = regexp.MustCompile(`^[a-zA-Z0-9 #%.,()'"+*/_!:-]*$`)
	styleCall     = regexp.MustCompile(`([a-z-]*)\(`)
	// placeholder is what draw.io replaces in a text: a name between percent signs, or a date
	// mask. It takes more than draw.io 32.8.0 does, which also leaves a name with a quote, "="
	// or ";" alone, and a mask with a brace in it.
	placeholder = regexp.MustCompile(`%(date\{.*\}|[^%{}]+)%`)
	// dateMaskOverMarkup is a date mask with an element inside it.
	dateMaskOverMarkup = regexp.MustCompile(`%date\{.*<.*\}%`)
)

// dateMaskOpening starts a date mask, which draw.io rewrites letter by letter.
const dateMaskOpening = "%date{"

// textFilling says whether draw.io puts values into the texts of a drawing.
type textFilling int

const (
	textsAsWritten textFilling = iota
	textsFilled
)

// mayHold says whether an attribute of a label may have a value: where texts are
// filled, a placeholder stands only in the text of a label.
func (f textFilling) mayHold(value string) bool {
	return f == textsAsWritten || !placeholder.MatchString(value) && !strings.Contains(value, dateMaskOpening)
}

func opensMarkup(s string) bool { return markupOpening.MatchString(s) }

// The elements a label keeps. Others are left out and their words kept, except those of
// droppedElements, which go with everything in them.
var labelElements = []string{"a", "b", "blockquote", "br", "code", "col", "colgroup", "div", "em", "font", "h1", "h2", "h3",
	"h4", "h5", "h6", "hr", "i", "img", "li", "ol", "p", "pre", "s", "span", "strike", "strong", "sub", "sup", "table",
	"tbody", "td", "tfoot", "th", "thead", "tr", "u", "ul"}

var droppedElements = []string{"applet", "audio", "base", "button", "embed", "frame", "frameset", "head", "iframe", "input",
	"link", "math", "meta", "noembed", "noframes", "noscript", "object", "plaintext", "script", "select", "source", "style",
	"svg", "template", "textarea", "title", "video", "xmp", "form"}

// The attributes a label keeps, on every element and on some.
var (
	labelAttributes        = []string{"align", "dir", "style"}
	labelElementAttributes = map[string][]string{
		"a":     {"href", "target"},
		"font":  {"color", "face", "size"},
		"img":   {"src", "alt", "width", "height"},
		"ol":    {"start", "type"},
		"table": {"border", "cellpadding", "cellspacing", "width", "height", "bgcolor"},
		"tr":    {"valign", "bgcolor"},
		"td":    {"colspan", "rowspan", "width", "height", "valign", "bgcolor"},
		"th":    {"colspan", "rowspan", "width", "height", "valign", "bgcolor"},
		"col":   {"width", "span"},
	}
)

var styleProperties = []string{"background", "background-color", "border", "border-bottom", "border-collapse", "border-color",
	"border-left", "border-radius", "border-right", "border-spacing", "border-style", "border-top", "border-width",
	"box-sizing", "color", "direction", "display", "float", "font", "font-family", "font-size", "font-style", "font-weight",
	"height", "letter-spacing", "line-height", "list-style-type", "margin", "margin-bottom", "margin-left", "margin-right",
	"margin-top", "max-width", "min-width", "opacity", "overflow", "overflow-wrap", "padding", "padding-bottom",
	"padding-left", "padding-right", "padding-top", "text-align", "text-decoration", "text-indent", "vertical-align",
	"white-space", "width", "word-break", "word-wrap"}

// styleFunctions are the functions a value of a style may call: none of them loads anything.
var styleFunctions = []string{"", "rgb", "rgba", "hsl", "hsla", "light-dark"}

// cleanBoardLabel checks the length of a text of a shape and, when it is drawn as HTML, keeps
// only the listed elements and attributes. What it gives back passes it unchanged. It also gives the
// source of every picture that stays, as a browser reads it.
func cleanBoardLabel(label string, isHTML bool, filling textFilling) (string, []string, error) {
	drawn := isHTML && opensMarkup(label)
	// Checked before cleaning, so that the parser is never given more.
	if err := checkLabelLength(label, pictureData, drawn); err != nil {
		return "", nil, err
	}
	if !isHTML || !strings.Contains(label, "<") {
		return label, nil, nil
	}
	clean := xmlText((&labelCleaner{filling: filling}).html(label))
	// A browser can read what was written back in another way than it was built, so the clean
	// form has to stay the same when it is read again. One that does not is kept as words.
	again := &labelCleaner{filling: filling}
	if again.html(clean) != clean {
		clean, again.pictures = html.EscapeString(labelWords(clean)), nil
	}
	// A date mask is rewritten as a whole, so none may reach over an element.
	if filling == textsFilled {
		clean = withoutMasksOverMarkup(clean)
	}
	// Cleaning can write a text longer than it was, a quote as &#34; for one.
	return clean, again.pictures, checkLabelLength(clean, pictureSource, opensMarkup(clean))
}

// withoutMasksOverMarkup takes the percent sign off every date mask of a label in which one
// holds an element.
func withoutMasksOverMarkup(label string) string {
	if !dateMaskOverMarkup.MatchString(label) {
		return label
	}
	// Taking one off can leave another behind it.
	for strings.Contains(label, dateMaskOpening) {
		label = strings.ReplaceAll(label, dateMaskOpening, dateMaskOpening[1:])
	}
	return label
}

// checkLabelLength counts the characters of a label; in one drawn as HTML a picture that
// matches picture does not count.
func checkLabelLength(label string, picture *regexp.Regexp, drawn bool) error {
	if drawn {
		label = picture.ReplaceAllString(label, "")
	}
	if utf8.RuneCountInString(label) > maxBoardText {
		return fmt.Errorf("a text of the board has at most %d characters", maxBoardText)
	}
	return nil
}

// xmlText leaves out the characters XML cannot hold: an HTML reference can name one.
func xmlText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, s)
}

// labelCleaner reads one label drawn as HTML and keeps what is listed.
type labelCleaner struct {
	filling textFilling
	// pictures are the sources of the pictures it kept.
	pictures []string
}

func (c *labelCleaner) html(label string) string {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(label), body)
	if err != nil {
		return html.EscapeString(label)
	}
	var b strings.Builder
	for _, node := range nodes {
		for _, kept := range c.keptNodes(node) {
			// Writing to a builder cannot fail, and the tree holds only listed elements.
			if err := html.Render(&b, kept); err != nil {
				return html.EscapeString(label)
			}
		}
	}
	return b.String()
}

// keptNodes gives what stays of a node: itself rebuilt, its children, or nothing.
func (c *labelCleaner) keptNodes(node *html.Node) []*html.Node {
	switch node.Type {
	case html.TextNode:
		return []*html.Node{{Type: html.TextNode, Data: node.Data}}
	case html.ElementNode:
	default:
		return nil
	}
	// Only svg and math open another namespace, and both are on the list.
	if slices.Contains(droppedElements, node.Data) {
		return nil
	}
	var children []*html.Node
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		children = append(children, c.keptNodes(child)...)
	}
	if !slices.Contains(labelElements, node.Data) {
		return children
	}
	kept := &html.Node{Type: html.ElementNode, Data: node.Data, DataAtom: atom.Lookup([]byte(node.Data)),
		Attr: c.keptAttributes(node)}
	if node.Data == "img" && !slices.ContainsFunc(kept.Attr, func(a html.Attribute) bool { return a.Key == "src" }) {
		return nil
	}
	for _, child := range children {
		kept.AppendChild(child)
	}
	return []*html.Node{kept}
}

func (c *labelCleaner) keptAttributes(node *html.Node) []html.Attribute {
	var out []html.Attribute
	for _, a := range node.Attr {
		if !slices.Contains(labelAttributes, a.Key) && !slices.Contains(labelElementAttributes[node.Data], a.Key) {
			continue
		}
		var ok bool
		a.Val, ok = cleanLabelAttribute(a, c.filling)
		// A style is held to the rule declaration by declaration, as two percentages in two of
		// them are no placeholder.
		if !ok || a.Key != "style" && !c.filling.mayHold(a.Val) {
			continue
		}
		out = append(out, a)
		if a.Key == "src" {
			c.pictures = append(c.pictures, a.Val)
		}
	}
	return out
}

// cleanLabelAttribute gives what a listed attribute keeps of its value, and whether it stays.
func cleanLabelAttribute(a html.Attribute, filling textFilling) (string, bool) {
	switch a.Key {
	case "style":
		style := cleanStyleAttribute(a.Val, filling)
		return style, style != ""
	case "href":
		return boardLink(a.Val)
	case "src":
		return a.Val, checkBoardPicture(a.Val, true) == nil
	case "target":
		return a.Val, a.Val == "_blank"
	default:
		return a.Val, !looksLikeAddress(a.Val)
	}
}

// cleanStyleAttribute keeps the declarations of a style that set a listed property to a value
// that can load nothing.
func cleanStyleAttribute(style string, filling textFilling) string {
	var kept []string
	for declaration := range strings.SplitSeq(style, ";") {
		property, value, ok := strings.Cut(declaration, ":")
		property = strings.ToLower(strings.TrimSpace(property))
		value = strings.TrimSpace(value)
		if !ok || value == "" || !slices.Contains(styleProperties, property) || !safeStyleValue(value) || !filling.mayHold(value) {
			continue
		}
		kept = append(kept, property+": "+value+";")
	}
	return strings.Join(kept, " ")
}

func safeStyleValue(value string) bool {
	// No backslash, so a function cannot be spelled with an escape, and no comment.
	if !styleValue.MatchString(value) || strings.Contains(value, "/*") || looksLikeAddress(value) {
		return false
	}
	for _, call := range styleCall.FindAllStringSubmatch(strings.ToLower(value), -1) {
		if !slices.Contains(styleFunctions, call[1]) {
			return false
		}
	}
	return true
}

// labelWords gives the text of a label drawn as HTML, on one line.
func labelWords(label string) string {
	var b strings.Builder
	tokens := html.NewTokenizer(strings.NewReader(label))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return strings.Join(strings.Fields(b.String()), " ")
		case html.TextToken:
			b.Write(tokens.Text())
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := tokens.TagName()
			// Inline formatting splits no word; every other element does.
			if !slices.Contains([]string{"a", "b", "code", "em", "font", "i", "s", "span", "strike", "strong", "sub", "sup", "u"}, string(name)) {
				b.WriteByte(' ')
			}
		}
	}
}
