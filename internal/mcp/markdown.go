// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/document"
)

// attachmentScheme names a file of a page in Markdown, so a page read and written back keeps
// its files: get_attachment_text takes the id behind it.
const attachmentScheme = "attachment:"

// maxMarkdownIn is the most Markdown a tool takes. The API limits the document it becomes; this
// keeps the conversion here small as well.
const maxMarkdownIn = 512 << 10

// maxPart is the most Markdown one result of get_page holds (spec 096: a page longer than 200 kB
// comes in parts).
const maxPart = 200 << 10

var errMarkdownTooLong = errors.New("the Markdown is longer than 512 kB; split the change into smaller pages")

// parseStored reads a stored document; a page without one gives an empty document.
func parseStored(raw json.RawMessage) (document.Node, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return document.Node{}, nil
	}
	return document.Parse(raw)
}

// markdownOf writes a stored document as Markdown, or "" for a page without one.
func markdownOf(raw json.RawMessage) (string, error) {
	markdown, _, err := markdownAndRest(raw)
	return markdown, err
}

// markdownAndRest is markdownOf with a list of what the document holds and its Markdown does not.
// A live block stands in the text as code that names it, which pageTextOf turns back.
func markdownAndRest(raw json.RawMessage) (markdown string, leftOut []string, err error) {
	doc, err := parseStored(raw)
	if err != nil || doc.Type == "" {
		return "", nil, err
	}
	doc = document.LiveBlocksAsCode(doc)
	for _, loss := range document.NotInMarkdown(doc) {
		leftOut = append(leftOut, fmt.Sprintf("%s: %d", loss.What, loss.Before))
	}
	return document.ToMarkdownWithMerges(doc, func(id uuid.UUID) string { return attachmentScheme + id.String() }), leftOut, nil
}

// checkPageMarkdown refuses the text of a page that cannot be read as Markdown, before anything is
// sent: read all the same, it would replace the page with one block of code.
func checkPageMarkdown(markdown string) error {
	if len(markdown) > maxMarkdownIn {
		return errMarkdownTooLong
	}
	if limit := document.PastReaderLimit([]byte(markdown)); limit != "" {
		return fmt.Errorf("nothing was stored, because this Markdown is too large to read: %s; split it or make it simpler", limit)
	}
	return nil
}

// readMarkdown turns Markdown into a document of the editor's format, with the warnings of what
// could not be kept as it was. The API checks the document again when it stores it.
func readMarkdown(markdown string) (document.Node, []string, error) {
	if len(markdown) > maxMarkdownIn {
		return document.Node{}, nil, errMarkdownTooLong
	}
	doc, warnings := document.FromMarkdownWithMerges([]byte(markdown), func(destination string) (uuid.UUID, bool) {
		id, err := uuid.Parse(strings.TrimPrefix(destination, attachmentScheme))
		return id, err == nil && strings.HasPrefix(destination, attachmentScheme)
	})
	return doc, warnings, nil
}

// documentOf is readMarkdown for a comment, which holds no live blocks.
func documentOf(markdown string) (json.RawMessage, []string, error) {
	doc, warnings, err := readMarkdown(markdown)
	if err != nil {
		return nil, nil, err
	}
	raw, err := document.Marshal(doc)
	return raw, warnings, err
}

// errPageTooLarge refuses a text that reads well and makes a larger document than a page may hold.
var errPageTooLarge = fmt.Errorf("nothing was stored, because the page would be larger than the %d MB a page may hold; split it over several pages", document.MaxBytes>>20)

// newPageText is pageTextOf for a page that is still to be made.
func newPageText(markdown string) (pageText, error) {
	if err := checkPageMarkdown(markdown); err != nil {
		return pageText{}, err
	}
	return pageTextOf(markdown, pageFacts{})
}

// pageTextOf is readMarkdown for the next version of a page: live blocks come back, and the
// warnings also say what the version before held and the new text holds fewer of.
func pageTextOf(markdown string, before pageFacts) (pageText, error) {
	doc, warnings, err := readMarkdown(markdown)
	if err != nil {
		return pageText{}, err
	}
	was, err := parseStored(before.Document)
	if err != nil {
		return pageText{}, err
	}
	doc, untaken := document.LiveBlocksFromCode(doc, was)
	warnings = append(warnings, untaken...)
	for _, loss := range document.LostBetween(was, doc) {
		warnings = append(warnings, fmt.Sprintf("The page has fewer %s: %d before, %d now. Version %d in its history still has them.",
			loss.What, loss.Before, loss.After, before.CurrentVersion))
	}
	raw, err := document.Marshal(doc)
	if len(raw) > document.MaxBytes {
		err = errPageTooLarge
	}
	return pageText{raw, warnings}, err
}

// parts splits Markdown into parts of at most maxPart bytes, at the end of a line where one
// fits, so a long page can be read part by part.
func parts(markdown string) []string {
	var out []string
	for len(markdown) > maxPart {
		part := cutAt(markdown, maxPart)
		out = append(out, part)
		markdown = markdown[len(part):]
	}
	return append(out, markdown)
}

// cutAt is the start of a text of more than limit bytes, up to the end of a line where one fits.
func cutAt(text string, limit int) string {
	if cut := strings.LastIndexByte(text[:limit], '\n') + 1; cut > 0 {
		return text[:cut]
	}
	for limit > 0 && !isRuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// isRuneStart says whether b starts a character in UTF-8, so a cut never splits one.
func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }
