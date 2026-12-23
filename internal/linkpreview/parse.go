// SPDX-License-Identifier: Apache-2.0

package linkpreview

import (
	"bytes"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
)

const (
	// maxWords bounds each text a preview keeps, in characters.
	maxWords = 300
	// maxTokens bounds the work on the head of a page; a page with a longer head gives what was
	// found by then.
	maxTokens = 20_000

	// The two characters nobody sees that carry meaning: scripts such as Persian and Hindi, and joined
	// emoji, are written with them.
	zeroWidthNonJoiner = '\u200c'
	zeroWidthJoiner    = '\u200d'
)

// described is what a page says of itself, as plain text, and the address of its picture as the page
// wrote it, which nobody checked yet.
type described struct {
	title, description, siteName string
	picture                      string
}

// describe reads the head of a page: its title, its description, and the title, description, site
// name and picture it gives to those who show a card of it (the Open Graph names). The rest of the
// page is not read, nothing of it is run, and no markup is kept.
func describe(page []byte, contentType string) described {
	encoding, _, _ := charset.DetermineEncoding(page, contentType)
	z := html.NewTokenizer(encoding.NewDecoder().Reader(bytes.NewReader(page)))
	title, named := "", map[string]string{}
	for range maxTokens {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		if !isTag(kind) {
			continue
		}
		tag := z.Token()
		if endsHead(tag) {
			break
		}
		if tag.Type == html.EndTagToken {
			continue
		}
		if tag.DataAtom == atom.Title && title == "" && z.Next() == html.TextToken {
			title = plain(z.Token().Data)
		}
		if tag.DataAtom == atom.Meta {
			keepNamed(named, tag.Attr)
		}
	}
	return described{title: firstOf(plain(named["og:title"]), title),
		description: plain(firstOf(named["og:description"], named["description"])),
		siteName:    plain(named["og:site_name"]), picture: strings.TrimSpace(named["og:image"])}
}

func isTag(kind html.TokenType) bool {
	return kind == html.StartTagToken || kind == html.SelfClosingTagToken || kind == html.EndTagToken
}

func endsHead(t html.Token) bool {
	return t.DataAtom == atom.Body || (t.DataAtom == atom.Head && t.Type == html.EndTagToken)
}

// keepNamed keeps the content of a meta element under its name; the first of a name counts.
func keepNamed(named map[string]string, attributes []html.Attribute) {
	name, content := "", ""
	for _, a := range attributes {
		switch a.Key {
		case "name", "property":
			name = strings.ToLower(strings.TrimSpace(a.Val))
		case "content":
			content = a.Val
		}
	}
	switch name {
	case "description", "og:title", "og:description", "og:site_name", "og:image":
		if named[name] == "" {
			named[name] = content
		}
	}
}

func firstOf(texts ...string) string {
	for _, t := range texts {
		if t != "" {
			return t
		}
	}
	return ""
}

// plain makes one line of plain text: no control characters, nothing that turns the reading order,
// every run of white space one space, and at most maxWords characters.
func plain(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		if unicode.Is(unicode.Cf, r) && r != zeroWidthNonJoiner && r != zeroWidthJoiner {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > maxWords {
		text = strings.TrimSpace(string(runes[:maxWords-1])) + "\u2026"
	}
	return text
}
