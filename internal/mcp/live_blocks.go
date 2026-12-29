// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"

	"github.com/kenwerk/kenwerk/internal/document"
)

// maxBlockText is the most Markdown get_page gives of a page that a live block shows.
const maxBlockText = 8 << 10

// liveBlocks gives what the live blocks of a page show now to the person of this session, in the
// order of the text, or says why it cannot. It is no part of the Markdown of the page: written back
// there, it would no longer be live.
func liveBlocks(ctx context.Context, s *session, path string) any {
	var of struct {
		Blocks []map[string]any `json:"blocks"`
	}
	if err := s.getInto(ctx, path+"/block-answers", &of); err != nil {
		return "What the live blocks show could not be read: " + err.Error()
	}
	for _, block := range of.Blocks {
		if answer, ok := block["answer"].(map[string]any); ok {
			block["answer"] = withoutDocument(answer)
		}
	}
	return of.Blocks
}

// withoutDocument gives the page that a block shows as Markdown, and leaves out empty rows.
func withoutDocument(answer map[string]any) map[string]any {
	if rows, _ := answer["rows"].([]any); len(rows) == 0 && (answer["document"] != nil || answer["people"] != nil) {
		delete(answer, "rows")
	}
	if answer["document"] == nil {
		return answer
	}
	raw, _ := json.Marshal(answer["document"]) // it came from JSON
	delete(answer, "document")
	text, err := markdownOf(raw)
	if err != nil {
		answer["markdown"] = "The text could not be read."
		return answer
	}
	if len(text) > maxBlockText {
		text = cutAt(text, maxBlockText)
		answer["cut"] = true
	}
	answer["markdown"] = text
	return answer
}

// hasLiveBlocks says whether a stored document holds a live block.
func hasLiveBlocks(raw json.RawMessage) (bool, error) {
	doc, err := parseStored(raw)
	return len(document.LiveBlocks(doc)) > 0, err
}
