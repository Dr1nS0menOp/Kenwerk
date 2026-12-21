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
	// tagOpening finds markup in a value that is not known to be drawn as HTML.
	tagOpening = regexp.MustCompile(`<[a-zA-Z!/?][^<>]*>`)
	// pictureData is a picture inside a label, which does not count as text.
	pictureData = regexp.MustCompile(`data:image/[^"'\s>]*`)
	styleValue  = regexp.MustCompile(`^[a-zA-Z0-9 #%.,()'"+*/_!:-]*$`)
	styleCall   = regexp.MustCompile(`([a-z-]*)\(`)
)

func holdsTag(s string) bool { return tagOpening.MatchString(s) }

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
// only the listed elements and attributes.
func cleanBoardLabel(label string, isHTML bool) (string, error) {
	if utf8.RuneCountInString(pictureData.ReplaceAllString(label, "")) > maxBoardText {
		return "", fmt.Errorf("a text of the board has at most %d characters", maxBoardText)
	}
	if !isHTML || !strings.Contains(label, "<") {
		return label, nil
	}
	clean := cleanLabelHTML(label)
	// A browser can read what was written back in another way than it was built, so the clean
	// form has to stay the same when it is read again. One that does not is kept as words.
	again := cleanLabelHTML(clean)
	if again != clean {
		if cleanLabelHTML(again) != again {
			return html.EscapeString(labelWords(clean)), nil
		}
		clean = again
	}
	return clean, nil
}

func cleanLabelHTML(label string) string {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(label), body)
	if err != nil {
		return html.EscapeString(label)
	}
	var b strings.Builder
	for _, node := range nodes {
		for _, kept := range keptLabelNodes(node) {
			// Writing to a builder cannot fail, and the tree holds only listed elements.
			if err := html.Render(&b, kept); err != nil {
				return html.EscapeString(label)
			}
		}
	}
	return b.String()
}

// keptLabelNodes gives what stays of a node: itself rebuilt, its children, or nothing.
func keptLabelNodes(node *html.Node) []*html.Node {
	switch node.Type {
	case html.TextNode:
		return []*html.Node{{Type: html.TextNode, Data: node.Data}}
	case html.ElementNode:
	default:
		return nil
	}
	if node.Namespace != "" || slices.Contains(droppedElements, node.Data) {
		return nil
	}
	var children []*html.Node
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		children = append(children, keptLabelNodes(child)...)
	}
	if !slices.Contains(labelElements, node.Data) {
		return children
	}
	kept := &html.Node{Type: html.ElementNode, Data: node.Data, DataAtom: atom.Lookup([]byte(node.Data)),
		Attr: keptLabelAttributes(node)}
	if node.Data == "img" && !slices.ContainsFunc(kept.Attr, func(a html.Attribute) bool { return a.Key == "src" }) {
		return nil
	}
	for _, child := range children {
		kept.AppendChild(child)
	}
	return []*html.Node{kept}
}

func keptLabelAttributes(node *html.Node) []html.Attribute {
	var out []html.Attribute
	for _, a := range node.Attr {
		if a.Namespace != "" || !slices.Contains(labelAttributes, a.Key) && !slices.Contains(labelElementAttributes[node.Data], a.Key) {
			continue
		}
		ok := true
		switch a.Key {
		case "style":
			a.Val = cleanStyleAttribute(a.Val)
			ok = a.Val != ""
		case "href":
			a.Val, ok = boardLink(a.Val)
		case "src":
			ok = checkBoardPicture(a.Val, true) == nil
		case "target":
			ok = a.Val == "_blank"
		default:
			ok = !looksLikeAddress(a.Val)
		}
		if ok {
			out = append(out, a)
		}
	}
	return out
}

// cleanStyleAttribute keeps the declarations of a style that set a listed property to a value
// that can load nothing.
func cleanStyleAttribute(style string) string {
	var kept []string
	for declaration := range strings.SplitSeq(style, ";") {
		property, value, ok := strings.Cut(declaration, ":")
		property = strings.ToLower(strings.TrimSpace(property))
		value = strings.TrimSpace(value)
		if !ok || value == "" || !slices.Contains(styleProperties, property) || !safeStyleValue(value) {
			continue
		}
		kept = append(kept, property+": "+value+";")
	}
	return strings.Join(kept, " ")
}

func safeStyleValue(value string) bool {
	// No backslash, so a function cannot be spelled with an escape, and no "//" or comment.
	if !styleValue.MatchString(value) || strings.Contains(value, "//") || strings.Contains(value, "/*") || looksLikeAddress(value) {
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
