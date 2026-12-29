// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

const liveInText = "```kenwerk-block\n{\"kind\":\"child_pages\",\"settings\":{\"max\":5}}\n```"

// aLivePage holds two live blocks; answers is what the route of their results gives.
func aLivePage(status int, answers string) *fakeAPI {
	return &fakeAPI{answer: func(req Request) Response {
		if strings.HasSuffix(req.Path, "/block-answers") {
			return jsonAnswer(status, answers)
		}
		return jsonAnswer(200, `{"id":"`+pageID1+`","title":"Home","current_version":3,"document":{"type":"doc","content":[
			{"type":"dynamic","attrs":{"kind":"child_pages","settings":{"max":5}}},
			{"type":"dynamic","attrs":{"kind":"embedded_page","settings":{"page":"`+pageID1+`"}}}]}}`)
	}}
}

const twoAnswers = `{"blocks":[{"kind":"child_pages","answer":{"rows":[{"id":"x","title":"Child"}]}},
	{"kind":"embedded_page","answer":{"rows":[],"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Shown words"}]}]}}}]}`

func TestGetPageGivesWhatLiveBlocksShowBesideTheText(t *testing.T) {
	got := toolAnswer(t, aLivePage(200, twoAnswers), "get_page", map[string]any{"page_id": pageID1})
	markdown, _ := got["markdown"].(string)
	if !strings.HasPrefix(markdown, liveInText) || strings.Contains(markdown, "Child\"") || strings.Contains(markdown, "Shown words") {
		t.Errorf("the text holds\n%s", markdown)
	}
	raw, _ := json.Marshal(got["live_blocks"])
	if want := `[{"answer":{"rows":[{"id":"x","title":"Child"}]},"kind":"child_pages"},{"answer":{"markdown":"Shown words\n"},"kind":"embedded_page"}]`; string(raw) != want {
		t.Errorf("live_blocks: %s", raw)
	}
	if left, there := got["not_in_markdown"]; there {
		t.Errorf("the blocks are in the text, yet left out: %v", left)
	}
}

func TestAPageWithoutLiveBlocksAsksForNoAnswers(t *testing.T) {
	api := &fakeAPI{answer: aPage}
	if got := toolAnswer(t, api, "get_page", map[string]any{"page_id": pageID1}); got["live_blocks"] != nil || len(api.requests()) != 1 {
		t.Fatalf("%v after %d requests", got, len(api.requests()))
	}
}

// The page itself was read, so a fault in its blocks is told and does not hide the page.
func TestAFaultInTheAnswersLeavesThePageReadable(t *testing.T) {
	got := toolAnswer(t, aLivePage(500, `{"error":{"code":"internal","message":"Something went wrong."}}`), "get_page", map[string]any{"page_id": pageID1})
	said, _ := got["live_blocks"].(string)
	if markdown, _ := got["markdown"].(string); !strings.HasPrefix(markdown, liveInText) || !strings.Contains(said, "could not be read") {
		t.Fatalf("got %v", got)
	}
}

func TestALongPageThatABlockShowsIsCut(t *testing.T) {
	long := `{"blocks":[{"kind":"embedded_page","answer":{"rows":[],"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"` +
		strings.Repeat("\u00e9", maxBlockText) + `"}]}]}}}]}`
	blocks, _ := toolAnswer(t, aLivePage(200, long), "get_page", map[string]any{"page_id": pageID1})["live_blocks"].([]any)
	answer, _ := blocks[0].(map[string]any)["answer"].(map[string]any)
	if text, _ := answer["markdown"].(string); len(text) > maxBlockText || len(text) < maxBlockText-2 || strings.ContainsRune(text, '\uFFFD') || answer["cut"] != true {
		t.Fatalf("%d bytes, cut %v", len(text), answer["cut"])
	}
}

// sentDocument is the document the last request of a tool stores.
func sentDocument(t *testing.T, api *fakeAPI) string {
	t.Helper()
	sent := api.requests()
	var body struct {
		Document json.RawMessage `json:"document"`
		Body     json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(sent[len(sent)-1].Body, &body); err != nil {
		t.Fatal(err)
	}
	return string(body.Document) + string(body.Body)
}

func TestAPageWrittenBackKeepsItsLiveBlocks(t *testing.T) {
	api := aLivePage(200, twoAnswers)
	read, _ := toolAnswer(t, api, "get_page", map[string]any{"page_id": pageID1})["markdown"].(string)
	got := toolAnswer(t, api, "update_page", map[string]any{"page_id": pageID1, "base_version": 3, "markdown": read})
	if doc := sentDocument(t, api); strings.Count(doc, `"type":"dynamic"`) != 2 || strings.Contains(doc, "codeBlock") || got["warnings"] != nil {
		t.Errorf("warnings %v, stored %s", got["warnings"], doc)
	}
	got = toolAnswer(t, api, "update_page", map[string]any{"page_id": pageID1, "base_version": 3, "markdown": "Child\n"})
	if said := listOf(got["warnings"]); !strings.Contains(said, "fewer live blocks: 2 before, 0 now") {
		t.Errorf("the blocks went without a word: %s", said)
	}
}

func TestACommentKeepsTheTextOfALiveBlockAsCode(t *testing.T) {
	api := aLivePage(200, twoAnswers)
	toolAnswer(t, api, "add_comment", map[string]any{"page_id": pageID1, "markdown": liveInText})
	if doc := sentDocument(t, api); strings.Contains(doc, `"dynamic"`) || !strings.Contains(doc, `"codeBlock"`) {
		t.Fatalf("stored %s", doc)
	}
}

func TestBlocksWithoutAnAnswerAreCounted(t *testing.T) {
	got := toolAnswer(t, aLivePage(200, `{"blocks":[{"kind":"toc","no_answer":"drawn_in_the_browser"}],"left_out":30}`), "get_page", map[string]any{"page_id": pageID1})
	if got["live_blocks_left_out"] != float64(30) {
		t.Errorf("got %v", got)
	}
}

// Many small cells are a short text and a large document. Refused after the page is made, they would
// leave an empty page behind.
func TestAPageThatWouldBeTooLargeIsNotMade(t *testing.T) {
	markdown := strings.Repeat("a|", 999) + "a\n" + strings.Repeat("-|", 999) + "-\n" + strings.Repeat(strings.Repeat("a|", 999)+"a\n", 90)
	api := &fakeAPI{answer: aPage}
	text, failed := callTool(t, connect(t, api, everyScope), "create_page", map[string]any{"space_id": pageID1, "title": "New", "markdown": markdown})
	if !failed || !strings.Contains(text, "5 MB") || len(api.requests()) != 0 {
		t.Errorf("%d requests: %.300s", len(api.requests()), text)
	}
}
