// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// madeItem answers the creation of an item as the API does and keeps the requests that follow.
func madeItem(req Request) Response {
	if req.Method == http.MethodPost && req.Path == "/api/v1/pages" {
		return jsonAnswer(201, `{"id":"`+pageID1+`","title":"Made","kind":"made"}`)
	}
	return aPage(req)
}

func bodyOf(t *testing.T, req Request) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(req.Body, &body); err != nil {
		t.Fatalf("the body %q is not JSON: %v", req.Body, err)
	}
	return body
}

// createWith calls create_page with a title and a place and the arguments of the case.
func createWith(t *testing.T, api *fakeAPI, extra map[string]any) (string, bool) {
	t.Helper()
	args := map[string]any{"space_id": pageID1, "parent_id": pageID1, "title": "Made"}
	maps.Copy(args, extra)
	return callTool(t, connect(t, api, everyScope), "create_page", args)
}

// A folder, a link entry and a database are published at creation, so nothing follows the one
// request: a publish would conflict with the version they already have (spec 127, D6).
func TestCreatePageMakesAFolderALinkAndADatabaseWithOneRequest(t *testing.T) {
	for name, extra := range map[string]map[string]any{
		"a folder":                     {"kind": "folder"},
		"a link entry":                 {"kind": "link", "link": "https://example.com/handbook"},
		"a database":                   {"kind": "database"},
		"a live document without text": {"kind": "live"},
	} {
		t.Run(name, func(t *testing.T) {
			api := &fakeAPI{answer: madeItem}
			if text, failed := createWith(t, api, extra); failed || !strings.Contains(text, pageID1) {
				t.Fatalf("create_page failed: %s", text)
			}
			sent := api.requests()
			if len(sent) != 1 || sent[0].Method != http.MethodPost || sent[0].Path != "/api/v1/pages" {
				t.Fatalf("create_page sent %+v", sent)
			}
			want := map[string]any{"title": "Made", "space_id": pageID1, "parent_id": pageID1}
			maps.Copy(want, extra)
			if got := bodyOf(t, sent[0]); !maps.Equal(got, want) {
				t.Errorf("the body is %v, want %v", got, want)
			}
		})
	}
}

// A smart link is a link entry shown as a card, so the API gets that kind and how it opens.
func TestCreatePageMakesASmartLinkAsALinkEntryShownAsACard(t *testing.T) {
	api := &fakeAPI{answer: madeItem}
	if text, failed := createWith(t, api, map[string]any{"kind": "smart_link", "link": "https://example.com/handbook"}); failed {
		t.Fatal(text)
	}
	sent := api.requests()
	want := map[string]any{"title": "Made", "space_id": pageID1, "parent_id": pageID1, "kind": "link", "display": "card", "link": "https://example.com/handbook"}
	if len(sent) != 1 || !maps.Equal(bodyOf(t, sent[0]), want) {
		t.Errorf("create_page sent %+v, want one request with %v", sent, want)
	}
}

func TestCreatePageWithoutAKindStillMakesAPageFromMarkdownAndPublishesIt(t *testing.T) {
	api := &fakeAPI{answer: madeItem}
	text, failed := callTool(t, connect(t, api, everyScope), "create_page",
		map[string]any{"space_id": pageID1, "title": "Notes", "markdown": "First."})
	if failed {
		t.Fatal(text)
	}
	sent := api.requests()
	if len(sent) != 2 || sent[1].Path != "/api/v1/pages/"+pageID1+"/publish" {
		t.Fatalf("create_page sent %+v", sent)
	}
	if body := bodyOf(t, sent[0]); body["kind"] != nil || body["link"] != nil {
		t.Errorf("a plain page was sent with a kind or an address: %v", body)
	}
	// The person may have a private draft of a page that a tool writes, and the tool never saw it.
	if sent[1].Query.Get("keep_draft") != "true" {
		t.Errorf("the publish does not leave the draft of the person alone: %v", sent[1].Query)
	}
}

// A live document is published empty as it is made, so its text goes out as the version after
// that one.
func TestCreatePageGivesALiveDocumentItsTextAsTheSecondVersion(t *testing.T) {
	api := &fakeAPI{answer: madeItem}
	if text, failed := createWith(t, api, map[string]any{"kind": "live", "markdown": "First."}); failed {
		t.Fatal(text)
	}
	sent := api.requests()
	if len(sent) != 2 || sent[1].Path != "/api/v1/pages/"+pageID1+"/publish" {
		t.Fatalf("create_page sent %+v", sent)
	}
	if base := bodyOf(t, sent[1])["base_version"]; base != float64(1) {
		t.Errorf("base_version %v, want 1", base)
	}
}

// A call that cannot make sense is refused before anything is sent, with words that say why.
func TestCreatePageRefusesArgumentsThatDoNotGoTogetherBeforeSendingAnything(t *testing.T) {
	for why, tc := range map[string]struct {
		args map[string]any
		said string
	}{
		"a page without text":          {map[string]any{}, "markdown"},
		"a page of a kind named page":  {map[string]any{"kind": "page"}, "markdown"},
		"a link entry without address": {map[string]any{"kind": "link"}, "link"},
		"a smart link without address": {map[string]any{"kind": "smart_link"}, "link"},
		"text on a smart link":         {map[string]any{"kind": "smart_link", "link": "https://example.com", "markdown": "x"}, "markdown"},
		"an address on a page":         {map[string]any{"markdown": "x", "link": "https://example.com"}, "link"},
		"an address on a folder":       {map[string]any{"kind": "folder", "link": "https://example.com"}, "link"},
		"text on a folder":             {map[string]any{"kind": "folder", "markdown": "x"}, "markdown"},
		"text on a link entry":         {map[string]any{"kind": "link", "link": "https://example.com", "markdown": "x"}, "markdown"},
		"a diagram on a page":          {map[string]any{"markdown": "x", "diagram": "<mxfile/>"}, "diagram"},
		"text on a whiteboard":         {map[string]any{"kind": "whiteboard", "markdown": "x"}, "markdown"},
		"a kind that is none":          {map[string]any{"kind": "post", "markdown": "x"}, "kind"},
		"a kind of the wrong case":     {map[string]any{"kind": "Folder"}, "kind"},
	} {
		api := &fakeAPI{answer: madeItem}
		text, failed := createWith(t, api, tc.args)
		if !failed || !strings.Contains(text, tc.said) {
			t.Errorf("%s: not refused in words that name %q: %v %s", why, tc.said, failed, text)
		}
		if sent := api.requests(); len(sent) != 0 {
			t.Errorf("%s: the refused call sent %+v", why, sent)
		}
	}
}

// createPageSchema is the input schema of create_page as an assistant sees it.
func createPageSchema(t *testing.T) (required []string, properties map[string]map[string]any) {
	t.Helper()
	for _, tool := range listTools(t, connect(t, &fakeAPI{answer: aPage}, everyScope)) {
		if tool.Name != "create_page" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Required   []string                  `json:"required"`
			Properties map[string]map[string]any `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		return schema.Required, schema.Properties
	}
	t.Fatal("create_page is not offered")
	return nil, nil
}

func TestCreatePageOffersTheKindsAThePersonCanMake(t *testing.T) {
	required, properties := createPageSchema(t)
	if kinds, _ := properties["kind"]["enum"].([]any); !slices.Equal(kinds, []any{"page", "live", "folder", "link", "smart_link", "database", "whiteboard"}) {
		t.Errorf("the kinds offered are %v", kinds)
	}
	for _, name := range []string{"markdown", "kind", "link", "diagram"} {
		if slices.Contains(required, name) {
			t.Errorf("%s is required for every call, though only some kinds need it", name)
		}
	}
}

func TestCreatePageMakesAWhiteboardWithItsDiagramInOneRequest(t *testing.T) {
	api := &fakeAPI{answer: madeItem}
	text, failed := createWith(t, api, map[string]any{"kind": "whiteboard", "diagram": "<mxfile/>"})
	if failed {
		t.Fatal(text)
	}
	sent := api.requests()
	if len(sent) != 1 {
		t.Fatalf("create_page sent %+v", sent)
	}
	if body := bodyOf(t, sent[0]); body["kind"] != "whiteboard" || body["diagram"] != "<mxfile/>" {
		t.Errorf("the body is %v", body)
	}
}

func TestAddToWhiteboardSendsItsElementsInOneRequest(t *testing.T) {
	api := &fakeAPI{answer: madeItem}
	elements := []any{map[string]any{"kind": "note", "text": "Buy milk"}}
	text, failed := callTool(t, connect(t, api, everyScope), "add_to_whiteboard", map[string]any{"page_id": pageID1, "elements": elements})
	if failed {
		t.Fatal(text)
	}
	sent := api.requests()
	if len(sent) != 1 || sent[0].Method != "POST" || sent[0].Path != "/api/v1/whiteboards/"+pageID1+"/elements" {
		t.Fatalf("add_to_whiteboard sent %+v", sent)
	}
	if list, _ := bodyOf(t, sent[0])["elements"].([]any); len(list) != 1 {
		t.Errorf("the body holds %v", list)
	}
	if _, failed := callTool(t, connect(t, api, everyScope), "add_to_whiteboard", map[string]any{"page_id": pageID1, "elements": "a note"}); !failed {
		t.Error("elements that are no list are sent")
	}
}

func TestReadWhiteboardReadsTheDrawingOnlyWhenAsked(t *testing.T) {
	const board = "/api/v1/whiteboards/" + pageID1
	for _, tc := range []struct {
		args  map[string]any
		paths []string
	}{
		{map[string]any{"page_id": pageID1}, []string{board + "/text"}},
		{map[string]any{"page_id": pageID1, "diagram": false}, []string{board + "/text"}},
		{map[string]any{"page_id": pageID1, "diagram": true, "version": 2}, []string{board + "/text", board + "/diagram"}},
	} {
		api := &fakeAPI{answer: madeItem}
		text, failed := callTool(t, connect(t, api, everyScope), "read_whiteboard", tc.args)
		if failed {
			t.Fatal(text)
		}
		var paths []string
		for _, r := range api.requests() {
			paths = append(paths, r.Path)
			if _, asked := tc.args["version"]; asked && r.Query.Get("version") != "2" {
				t.Errorf("%s was read without the version", r.Path)
			}
		}
		if !slices.Equal(paths, tc.paths) {
			t.Errorf("%v: read %v, want %v", tc.args, paths, tc.paths)
		}
	}
}
