// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kenwerk/kenwerk/internal/identity"
)

func offered(t *testing.T, scopes []string) []builtTool {
	t.Helper()
	tools, err := offeredTools(scopes)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func TestTheCatalogueIsBuiltOnceAndEveryServerOffersTheSameTools(t *testing.T) {
	first, second := offered(t, everyScope), offered(t, everyScope)
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("%d and %d tools are offered", len(first), len(second))
	}
	for i := range first {
		if first[i].tool != second[i].tool || first[i].resolved != second[i].resolved {
			t.Fatalf("tool %s was built again for another server", first[i].spec.name)
		}
	}
	if got, want := len(first), len(ToolsFor(everyScope)); got != want {
		t.Fatalf("%d tools are offered, ToolsFor names %d", got, want)
	}
	if reader := offered(t, []string{identity.ScopeContentRead}); len(reader) >= len(first) {
		t.Fatalf("a credential that only reads is offered %d of %d tools", len(reader), len(first))
	}
}

// The tools are shared, the session is not: each message's tools call the API of its own credential,
// also when messages arrive at the same time.
func TestServersOfTheSameCatalogueNeverMixTheirCredentials(t *testing.T) {
	const connections, callsEach = 24, 5
	apis := make([]*fakeAPI, connections)
	sessions := make([]*sdk.ClientSession, connections)
	for i := range connections {
		apis[i] = &fakeAPI{answer: aPage}
		sessions[i] = connect(t, apis[i], everyScope)
	}
	var wg sync.WaitGroup
	failures := make(chan string, connections*callsEach)
	for _, cs := range sessions {
		wg.Go(func() {
			for range callsEach {
				res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "get_page", Arguments: map[string]any{"page_id": pageID1}})
				if err != nil || res.IsError {
					failures <- fmt.Sprintf("get_page: %v %+v", err, res)
				}
			}
		})
	}
	wg.Wait()
	close(failures)
	for f := range failures {
		t.Error(f)
	}
	for i, api := range apis {
		if sent := api.requests(); len(sent) != callsEach {
			t.Errorf("the server of connection %d sent %d requests, want %d", i, len(sent), callsEach)
		}
	}
}

func TestAnArgumentAgainstTheSchemaIsStillRefusedBeforeAnyRequest(t *testing.T) {
	api := &fakeAPI{answer: aPage}
	cs := connect(t, api, everyScope)
	for range 2 {
		if text, failed := callTool(t, cs, "get_page", map[string]any{"page_id": "not an id"}); !failed {
			t.Fatalf("a bad id was accepted: %s", text)
		}
	}
	if sent := api.requests(); len(sent) != 0 {
		t.Fatalf("a refused call still sent %+v", sent)
	}
}

// A result is encoded once: the text is the indented form of the same JSON the structured content
// holds, and both keep the notice and the cleaned content.
func TestAResultHoldsTheSameContentAsTextAndAsStructuredContent(t *testing.T) {
	api := &fakeAPI{answer: func(Request) Response {
		return jsonAnswer(200, `{"title":"A <b> & c","token":"hide me","items":[1,2,{"a":null}]}`)
	}}
	res, err := connect(t, api, everyScope).CallTool(context.Background(), &sdk.CallToolParams{Name: "call_api",
		Arguments: map[string]any{"method": "GET", "path": "/api/v1/me"}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	text := res.Content[0].(*sdk.TextContent).Text
	notice, body, found := strings.Cut(text, "\n\n")
	if !found || notice != ContentNotice {
		t.Fatalf("the text does not start with the notice: %s", text)
	}
	content := indentedContentOf(t, body)
	if got := structuredContentOf(t, res); !equalJSON(t, got, content) {
		t.Fatalf("the structured content is %v, the text holds %v", got, content)
	}
	if strings.Contains(text, "hide me") || !strings.Contains(body, `"[hidden]"`) {
		t.Fatalf("the secret was not hidden: %s", text)
	}
}

// indentedContentOf reads the JSON of body and checks that body is exactly its indented form.
func indentedContentOf(t *testing.T, body string) any {
	t.Helper()
	var content any
	if err := json.Unmarshal([]byte(body), &content); err != nil {
		t.Fatal(err)
	}
	wantBody, err := json.MarshalIndent(content, "", " ")
	if err != nil || string(wantBody) != body {
		t.Fatalf("the text is not indented JSON of its content:\n%s\n%s", body, wantBody)
	}
	return content
}

// structuredContentOf gives the content of a result's structured content, after checking that its
// notice is the one of the text.
func structuredContentOf(t *testing.T, res *sdk.CallToolResult) any {
	t.Helper()
	structured, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var shaped struct {
		Notice  string `json:"notice"`
		Content any    `json:"content"`
	}
	if err := json.Unmarshal(structured, &shaped); err != nil {
		t.Fatal(err)
	}
	if shaped.Notice != ContentNotice {
		t.Fatalf("the structured content is %s", structured)
	}
	return shaped.Content
}

func equalJSON(t *testing.T, a, b any) bool {
	t.Helper()
	left, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	right, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Equal(left, right)
}
