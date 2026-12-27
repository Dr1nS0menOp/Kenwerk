// SPDX-License-Identifier: Apache-2.0

package document

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// What the addresses of a board may be (spec 128, 6.3, D47, D52).
const (
	// boardFontSource is the one outside address a style may hold: draw.io's handwriting font,
	// which the editor answers from its own origin.
	boardFontSource = "https%3A%2F%2Ffonts.googleapis.com%2Fcss%3Ffamily%3DArchitects%2BDaughter"
	// boardPageLink is draw.io's link to another page of the same board.
	boardPageLink = "data:page/id,"

	maxBoardPicture = 2 << 20
	maxStencil      = 64 << 10
	maxStencilText  = 256 << 10
	// maxDecodes is how many layers of percent encoding are looked through for an address.
	maxDecodes = 3
)

var (
	addressScheme  = regexp.MustCompile(`(?i)(^|[^a-z0-9])(https?|ftp|file|data|blob|javascript|vbscript|wss?|mailto)\s*:`)
	libraryPicture = regexp.MustCompile(`^img/[A-Za-z0-9_. /-]+\.(png|jpg|jpeg|gif|svg)$`)
	boardPageID    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
	pictureTypes   = []string{"image/png", "image/jpeg", "image/gif", "image/webp", svgType}
)

const svgType = "image/svg+xml"

// styleAddressKeys are the keys of a style that draw.io fetches a picture from.
var styleAddressKeys = []string{"image", "indicatorImage", "backgroundImage"}

// styleChecks are the checks of what a style can hold besides words and numbers.
type styleChecks struct {
	stencil, picture func(string) error
}

// cleanBoardStyle checks the style of a cell. draw.io lets the last of two equal keys win, so
// only that one is kept, and every kept value is checked.
func cleanBoardStyle(style string, checks styleChecks) (string, error) {
	if strings.ContainsFunc(style, unicode.IsControl) {
		return "", errors.New("a style of the board holds control characters")
	}
	parts := strings.Split(style, ";")
	last := map[string]int{}
	for i, part := range parts {
		key, _, _ := strings.Cut(part, "=")
		last[key] = i
	}
	kept := make([]string, 0, len(parts))
	for i, part := range parts {
		key, value, pair := strings.Cut(part, "=")
		if part == "" || last[key] != i {
			continue
		}
		if !pair {
			value = key
		}
		if err := checkStyleValue(key, value, pair, checks); err != nil {
			return "", err
		}
		kept = append(kept, part)
	}
	out := strings.Join(kept, ";")
	if out != "" && strings.HasSuffix(style, ";") {
		out += ";"
	}
	return out, nil
}

func checkStyleValue(key, value string, pair bool, checks styleChecks) error {
	if pair {
		switch {
		case slices.Contains(styleAddressKeys, key):
			return checks.picture(value)
		case key == "html":
			return checkStyleSwitch(value)
		case key == "fontSource":
			return checkBoardFont(value)
		case key == "shape" && strings.HasPrefix(value, "stencil("):
			return checks.stencil(value)
		}
	}
	if looksLikeAddress(value) {
		return errors.New("a style of the board holds an address")
	}
	return nil
}

// checkStyleSwitch holds html to 0 or 1, so that the gate and draw.io agree on which labels
// are HTML.
func checkStyleSwitch(value string) error {
	if value != "0" && value != "1" {
		return errors.New("html in a style of the board is 0 or 1")
	}
	return nil
}

func checkBoardFont(value string) error {
	if value != boardFontSource {
		return errors.New("a board cannot load a font from elsewhere")
	}
	return nil
}

// isHTMLStyle says whether draw.io draws the label of a cell with this style as HTML.
func isHTMLStyle(style string) bool {
	for part := range strings.SplitSeq(style, ";") {
		if part == "html=1" || part == "whiteSpace=wrap" {
			return true
		}
	}
	return false
}

// looksLikeAddress says whether a value names something elsewhere, also behind percent encoding.
func looksLikeAddress(value string) bool {
	for range maxDecodes {
		lower := strings.ToLower(value)
		if strings.Contains(lower, "//") || strings.Contains(lower, `\`) || strings.Contains(lower, "url(") ||
			addressScheme.MatchString(lower) {
			return true
		}
		decoded, err := url.PathUnescape(value)
		if err != nil || decoded == value {
			return false
		}
		value = decoded
	}
	return true // encoded more often than anything has a reason to be
}

// checkBoardPicture says whether a board can hold a picture; see readBoardPicture.
func checkBoardPicture(source string, label bool) error {
	_, err := readBoardPicture(source, label)
	return err
}

// readBoardPicture takes a picture that is inside the drawing, or one of draw.io's own library.
// A style cannot hold ";", so draw.io writes a picture there without its ";base64" mark; a label
// may carry the mark.
func readBoardPicture(source string, label bool) (decodedPicture, error) {
	bad := errors.New("a picture of a board is part of the drawing: PNG, JPEG, GIF, WebP or SVG of at most 2 MiB")
	if isLibraryPicture(source) {
		return decodedPicture{}, nil
	}
	rest, ok := strings.CutPrefix(source, "data:")
	if !ok {
		return decodedPicture{}, bad
	}
	declared, data, ok := strings.Cut(rest, ",")
	if label {
		declared = strings.TrimSuffix(declared, ";base64")
	}
	if !ok || !slices.Contains(pictureTypes, declared) || len(data) > base64.StdEncoding.EncodedLen(maxBoardPicture) {
		return decodedPicture{}, bad
	}
	raw, err := decodeBase64(data)
	if err != nil || !isPictureOfType(raw, declared) {
		return decodedPicture{}, bad
	}
	return decodedPicture{mediaType: declared, data: raw}, nil
}

// isLibraryPicture says whether a picture is one of draw.io's own library, which draw.io serves.
func isLibraryPicture(source string) bool {
	return libraryPicture.MatchString(source) && !strings.Contains(source, "..") && !strings.Contains(source, "//")
}

// isPictureOfType says whether the content of a picture is what it says it is.
func isPictureOfType(raw []byte, declared string) bool {
	if len(raw) > maxBoardPicture {
		return false
	}
	if declared == svgType {
		return isSVG(raw)
	}
	return http.DetectContentType(raw) == declared
}

func isSVG(raw []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		if start, ok := token.(xml.StartElement); ok {
			return start.Name.Local == "svg"
		}
	}
}

// checkStencil reads a shape that the drawing defines itself, once per shape.
func (c *boardCleaner) checkStencil(value string) error {
	found, known := c.stencils[value]
	if !known {
		found = c.readStencil(value)
		c.stencils[value] = found
	}
	return found
}

// readStencil unpacks a custom shape. draw.io draws it on its own origin, and it can name a
// picture, so one that does is refused.
func (c *boardCleaner) readStencil(value string) error {
	packed, ok := strings.CutSuffix(strings.TrimPrefix(value, "stencil("), ")")
	if !ok || len(packed) > maxStencil {
		return errors.New("a custom shape of the board is larger than 64 KiB or not closed")
	}
	text, err := c.reader.inflate(packed, maxStencilText)
	if err != nil {
		return errors.New("a custom shape of the board cannot be unpacked within its limit")
	}
	return checkStencilXML(text)
}

// checkStencilXML says whether a stencil reads as XML that names no picture and no address.
func checkStencilXML(text string) error {
	decoder := xml.NewDecoder(strings.NewReader(text))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errors.New("a custom shape of the board is not XML that can be read")
		}
		switch t := token.(type) {
		case xml.Directive:
			return errors.New("a custom shape of the board has a document type declaration")
		case xml.StartElement:
			if strings.EqualFold(t.Name.Local, "image") {
				return errors.New("a custom shape of the board holds a picture")
			}
			if slices.ContainsFunc(t.Attr, func(a xml.Attr) bool { return looksLikeAddress(a.Value) }) {
				return errors.New("a custom shape of the board holds an address")
			}
		}
	}
}

var linkEscapes = strings.NewReplacer("<", "%3C", ">", "%3E", `"`, "%22", "'", "%27")

// boardLink takes a link of a shape or a label: a link of a document, or one to another page of
// the board. Anything else, a custom action of draw.io among them, is left out.
func boardLink(link string) (string, bool) {
	if id, ok := strings.CutPrefix(link, boardPageLink); ok {
		return link, boardPageID.MatchString(id)
	}
	// What an element is made of is percent encoded: a link can be put into a text.
	safe, err := SafeHref(linkEscapes.Replace(link))
	return safe, err == nil
}
