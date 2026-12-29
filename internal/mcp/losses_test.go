// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// aRichPage is a page with a merged cell and a chart, which Markdown has no notation for.
func aRichPage(req Request) Response {
	if req.Method == http.MethodPost {
		return jsonAnswer(200, `{"id":"`+pageID1+`","current_version":4}`)
	}
	return jsonAnswer(200, `{"id":"`+pageID1+`","title":"Services","current_version":3,"document":{"type":"doc","content":[
		{"type":"table","content":[
			{"type":"tableRow","content":[{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"Service"}]}]},
				{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"Status"}]}]}]},
			{"type":"tableRow","content":[{"type":"tableCell","attrs":{"rowspan":2},"content":[{"type":"paragraph","content":[{"type":"text","text":"Mail"}]}]},
				{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"Test: fine"}]}]}]},
			{"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"Production: down"}]}]}]}]},
		{"type":"chart","attrs":{"table":"abcdefgh","kind":"bar"}}]}}`)
}

// toolAnswer calls a tool and reads the JSON of its answer, after the line that marks it as content.
func toolAnswer(t *testing.T, api Caller, name string, arguments map[string]any) map[string]any {
	t.Helper()
	text, failed := callTool(t, connect(t, api, everyScope), name, arguments)
	start := strings.IndexByte(text, '{')
	if failed || start < 0 {
		t.Fatalf("%s: %s", name, text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text[start:]), &out); err != nil {
		t.Fatalf("%s: %v in %s", name, err, text)
	}
	return out
}

func listOf(v any) string {
	list, _ := v.([]any)
	raw, _ := json.Marshal(list) // it came from JSON
	return string(raw)
}

func TestAPageSaysWhatItsMarkdownLeavesOut(t *testing.T) {
	got := toolAnswer(t, &fakeAPI{answer: aRichPage}, "get_page", map[string]any{"page_id": pageID1})
	if markdown, _ := got["markdown"].(string); !strings.Contains(markdown, "| {merged up} | Production: down |") {
		t.Errorf("the value is not under its own column:\n%s", markdown)
	}
	if left := listOf(got["not_in_markdown"]); left != `["charts: 1"]` {
		t.Errorf("left out: %s", left)
	}
	plain := toolAnswer(t, &fakeAPI{answer: aPage}, "get_page", map[string]any{"page_id": pageID1})
	if _, there := plain["not_in_markdown"]; there {
		t.Errorf("a page of plain text says it lost something: %v", plain)
	}
}

func TestAnEarlierVersionSaysWhatItsMarkdownLeavesOut(t *testing.T) {
	got := toolAnswer(t, &fakeAPI{answer: aRichPage}, "get_page_version", map[string]any{"page_id": pageID1, "version": 3})
	if left := listOf(got["not_in_markdown"]); left != `["charts: 1"]` {
		t.Errorf("left out: %s", left)
	}
}

func TestAWriteSaysWhatThePageLost(t *testing.T) {
	read, _ := toolAnswer(t, &fakeAPI{answer: aRichPage}, "get_page", map[string]any{"page_id": pageID1})["markdown"].(string)
	update := func(markdown string) string {
		return listOf(toolAnswer(t, &fakeAPI{answer: aRichPage}, "update_page",
			map[string]any{"page_id": pageID1, "base_version": 3, "markdown": markdown})["warnings"])
	}
	if same := update(read); strings.Contains(same, "merged") || !strings.Contains(same, "fewer charts: 1 before, 0 now. Version 3") {
		t.Errorf("the page written back as it was read: %s", same)
	}
	without := strings.ReplaceAll(read, "{merged up}", "")
	if lost := update(without); !strings.Contains(lost, "fewer merged table cells: 1 before, 0 now. Version 3") {
		t.Errorf("a merge went without a word: %s", lost)
	}
}

func TestACommentSaysWhatCouldNotBeKept(t *testing.T) {
	arguments := map[string]any{"page_id": pageID1, "markdown": "Fact[^1].\n\n[^1]: Source\n"}
	got := toolAnswer(t, &fakeAPI{answer: aRichPage}, "add_comment", arguments)
	if said := listOf(got["warnings"]); !strings.Contains(said, "footnote") {
		t.Errorf("warnings: %s", said)
	}
	arguments["markdown"] = "Fine."
	if _, there := toolAnswer(t, &fakeAPI{answer: aRichPage}, "add_comment", arguments)["warnings"]; there {
		t.Error("a plain comment comes with warnings")
	}
}

func TestAPageResourceSaysWhatItsMarkdownLeavesOut(t *testing.T) {
	cs := connect(t, &fakeAPI{answer: aRichPage}, everyScope)
	got, err := cs.ReadResource(context.Background(), &sdk.ReadResourceParams{URI: pageResourcePrefix + pageID1})
	if err != nil || !strings.Contains(got.Contents[0].Text, "Not in this Markdown: charts: 1.") {
		t.Fatalf("%v %+v", err, got)
	}
}

// aListInACell is a page whose table holds a list, which Markdown cannot show in a cell.
func aListInACell(Request) Response {
	return jsonAnswer(200, `{"id":"`+pageID1+`","title":"Home","current_version":3,"document":{"type":"doc","content":[{"type":"table","content":[
		{"type":"tableRow","content":[{"type":"tableHeader","content":[{"type":"bulletList","content":[{"type":"listItem","content":[
			{"type":"paragraph","content":[{"type":"text","text":"one"}]}]}]}]}]}]}]}}`)
}

func TestAListInACellIsNamedWhenItIsReadAndWhenItIsLost(t *testing.T) {
	read := toolAnswer(t, &fakeAPI{answer: aListInACell}, "get_page", map[string]any{"page_id": pageID1})
	if left := listOf(read["not_in_markdown"]); !strings.Contains(left, "in table cells: 1") {
		t.Errorf("left out: %s", left)
	}
	written := toolAnswer(t, &fakeAPI{answer: aListInACell}, "update_page", map[string]any{"page_id": pageID1, "base_version": 3, "markdown": read["markdown"]})
	if lost := listOf(written["warnings"]); !strings.Contains(lost, "in table cells: 1 before, 0 now") {
		t.Errorf("warnings: %s", lost)
	}
}

// A text that cannot be read would become one block of code over the page, or an empty new page.
func TestAPageTextPastALimitIsRefusedBeforeAnythingIsSent(t *testing.T) {
	table := strings.Repeat("a|", 999) + "a\n" + strings.Repeat("-|", 999) + "-\n" + strings.Repeat("a\n", 99)
	for limit, markdown := range map[string]string{
		"100000 cells": table,
		"100 levels":   strings.Repeat(">", 101) + " a",
		"16384":        strings.Repeat("[", 16385),
		"512 kB":       strings.Repeat("x", maxMarkdownIn+1),
	} {
		for tool, arguments := range map[string]map[string]any{
			"update_page": {"page_id": pageID1, "base_version": 3, "markdown": markdown},
			"create_page": {"space_id": pageID1, "title": "New", "markdown": markdown},
		} {
			api := &fakeAPI{answer: aRichPage}
			if text, failed := callTool(t, connect(t, api, everyScope), tool, arguments); !failed || !strings.Contains(text, limit) {
				t.Errorf("%s past %s: %.300s", tool, limit, text)
			}
			if sent := api.requests(); len(sent) != 0 {
				t.Errorf("%s past %s sent %d requests, the first %s %s", tool, limit, len(sent), sent[0].Method, sent[0].Path)
			}
		}
	}
}
