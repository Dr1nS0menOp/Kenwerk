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
func markdownAndRest(raw json.RawMessage) (markdown string, leftOut []string, err error) {
	doc, err := parseStored(raw)
	if err != nil || doc.Type == "" {
		return "", nil, err
	}
	for _, loss := range document.NotInMarkdown(doc) {
		leftOut = append(leftOut, fmt.Sprintf("%s: %d", loss.What, loss.Before))
	}
	return document.ToMarkdownWithMerges(doc, func(id uuid.UUID) string { return attachmentScheme + id.String() }), leftOut, nil
}

// lostBy says what a page held in the version before and holds fewer of in its new text.
func lostBy(before pageFacts, now json.RawMessage) ([]string, error) {
	was, err := parseStored(before.Document)
	if err != nil {
		return nil, err
	}
	is, err := parseStored(now)
	if err != nil {
		return nil, err
	}
	var lost []string
	for _, loss := range document.LostBetween(was, is) {
		lost = append(lost, fmt.Sprintf("The page has fewer %s: %d before, %d now. Version %d in its history still has them.",
			loss.What, loss.Before, loss.After, before.CurrentVersion))
	}
	return lost, nil
}

// documentOf turns Markdown into a document of the editor's format, with the warnings of what
// could not be kept as it was. The API checks the document again when it stores it.
func documentOf(markdown string) (json.RawMessage, []string, error) {
	if len(markdown) > maxMarkdownIn {
		return nil, nil, errMarkdownTooLong
	}
	doc, warnings := document.FromMarkdownWithMerges([]byte(markdown), func(destination string) (uuid.UUID, bool) {
		id, err := uuid.Parse(strings.TrimPrefix(destination, attachmentScheme))
		return id, err == nil && strings.HasPrefix(destination, attachmentScheme)
	})
	raw, err := document.Marshal(doc)
	return raw, warnings, err
}

// parts splits Markdown into parts of at most maxPart bytes, at the end of a line where one
// fits, so a long page can be read part by part.
func parts(markdown string) []string {
	var out []string
	for len(markdown) > maxPart {
		cut := strings.LastIndexByte(markdown[:maxPart], '\n') + 1
		if cut <= 0 {
			cut = maxPart
			for cut > 0 && !isRuneStart(markdown[cut]) {
				cut--
			}
		}
		out = append(out, markdown[:cut])
		markdown = markdown[cut:]
	}
	return append(out, markdown)
}

// isRuneStart says whether b starts a character in UTF-8, so a cut never splits one.
func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }
