// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// documentedScopes reads the scope of each route from the route table as it is documented, which
// a test of internal/httpapi holds to the router's own. This package cannot import the router.
func documentedScopes(t *testing.T) func(string) string {
	t.Helper()
	raw, err := os.ReadFile("../../docs/api/routes.txt")
	if err != nil {
		t.Fatal(err)
	}
	table := map[string]string{}
	for line := range strings.Lines(string(raw)) {
		fields := strings.Fields(line)
		if len(fields) < 3 || strings.HasPrefix(line, "#") {
			continue
		}
		for _, field := range fields[2:] {
			if scope, found := strings.CutPrefix(field, "scope:"); found {
				table[fields[0]+" "+fields[1]] = scope
			}
		}
	}
	return func(pattern string) string { return table[pattern] }
}

// testCatalogue is the catalogue of the documented route table.
func testCatalogue(t *testing.T) *Catalogue {
	t.Helper()
	c, err := NewCatalogue(documentedScopes(t))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A tool cannot be built for a route that names no scope a credential can hold: it would be
// offered to every credential.
func TestACatalogueIsNotBuiltForARouteWithoutAScope(t *testing.T) {
	table := documentedScopes(t)
	for _, scope := range []string{"", "content:read", identity.ScopeNone, "page:reed"} {
		for _, route := range []string{"GET /api/v1/search", treeResourceRoute} {
			_, err := NewCatalogue(func(pattern string) string {
				if pattern == route {
					return scope
				}
				return table(pattern)
			})
			if err == nil {
				t.Errorf("a catalogue was built with the scope %q on %s", scope, route)
			}
		}
	}
}

func TestEachResourceNeedsTheScopeOfItsOwnRoute(t *testing.T) {
	c := testCatalogue(t)
	for held, want := range map[string][]string{
		"page:read":    {"page"},
		"space:read":   {"space-tree"},
		"content:read": {"page", "space-tree"},
		"page:write":   nil,
		"account:read": nil,
	} {
		if got := c.ResourcesFor([]string{held}); !slices.Equal(got, want) {
			t.Errorf("%s: resources %v, want %v", held, got, want)
		}
		res, err := connect(t, &fakeAPI{answer: aPage}, []string{held}).ListResourceTemplates(context.Background(), nil)
		if err != nil {
			// A server without resources does not offer the method at all.
			if len(want) == 0 {
				continue
			}
			t.Fatal(err)
		}
		if len(res.ResourceTemplates) != len(want) {
			t.Errorf("%s: the server lists %d resources, want %d", held, len(res.ResourceTemplates), len(want))
		}
	}
}

func TestOnlyACallOrAReadThatLacksAScopeNamesOne(t *testing.T) {
	c := testCatalogue(t)
	held := identity.GrantedScopes([]string{"page:read"})
	for message, want := range map[string][]string{
		`{"method":"tools/call","params":{"name":"update_page"}}`:                          {"page:write"},
		`{"method":"tools/call","params":{"name":"get_page"}}`:                             nil,
		`{"method":"tools/call","params":{"name":"call_api"}}`:                             nil,
		`{"method":"tools/call","params":{"name":"get_pending_action"}}`:                   nil,
		`{"method":"tools/call","params":{"name":"no_such_tool"}}`:                         nil,
		`{"method":"tools/list","params":{"name":"update_page"}}`:                          nil,
		`{"method":"resources/read","params":{"uri":"kenwerk://spaces/x/tree"}}`:           {"space:read"},
		`{"method":"resources/read","params":{"uri":"kenwerk://pages/x"}}`:                 nil,
		`{"method":"resources/read","params":{"uri":"kenwerk://spaces/x"}}`:                nil,
		`{"method":"resources/read","params":{"uri":"https://example.com/spaces/x/tree"}}`: nil,
	} {
		got, err := c.Demand(held, []byte(message))
		if err != nil || !slices.Equal(got.Lacking, want) {
			t.Errorf("%s: %v %v, want %v", message, got.Lacking, err, want)
		}
	}
	// What the call needs holds what is held too, so a challenge can name it.
	got, err := c.Demand(held, []byte(`{"method":"tools/call","params":{"name":"update_page"}}`))
	if err != nil || !slices.Equal(got.Needed, []string{"page:read", "page:write"}) {
		t.Errorf("what update_page needs: %v %v", got.Needed, err)
	}
}

// TestAMessageIsReadByItsExactKeys: a second spelling of a key neither hides a call nor makes one,
// and only what the method needs is read.
func TestAMessageIsReadByItsExactKeys(t *testing.T) {
	c := testCatalogue(t)
	held := identity.GrantedScopes([]string{"page:read"})
	for message, want := range map[string][]string{
		`{"method":"tools/call","params":{"name":"delete_page","Name":"get_page"}}`:                          {"page:delete"},
		`{"method":"tools/call","params":{"Name":"delete_page"}}`:                                            nil,
		`{"Method":"tools/call","params":{"name":"delete_page"}}`:                                            nil,
		`{"method":"tools/call","Params":{"name":"delete_page"}}`:                                            nil,
		`{"method":"tools/call","params":{"name":"delete_page","uri":7}}`:                                    {"page:delete"},
		`{"method":"resources/read","params":{"uri":"kenwerk://spaces/x/tree","URI":"kenwerk://pages/x"}}`:   {"space:read"},
		`{"method":"resources/read","params":{"uri":"kenwerk://spaces/x/tree","name":["not","a","string"]}}`: {"space:read"},
	} {
		got, err := c.Demand(held, []byte(message))
		if err != nil || !slices.Equal(got.Lacking, want) {
			t.Errorf("%s: %v %v, want %v", message, got.Lacking, err, want)
		}
	}
}

// TestWhatIsNoMessageNamesNoScope: also when what the method needs has the wrong type; the server
// of the protocol refuses it itself.
func TestWhatIsNoMessageNamesNoScope(t *testing.T) {
	c := testCatalogue(t)
	held := identity.GrantedScopes([]string{"page:read"})
	for _, broken := range []string{`{"method":"resources/read","params":{"uri":7}}`,
		`{"method":"tools/call","params":{"name":{}}}`, `{"method":7}`, `{"method":"tools/call","params":[]}`} {
		if got, err := c.Demand(held, []byte(broken)); err == nil || got.Needed != nil {
			t.Errorf("%s was read as a message: %v", broken, got)
		}
	}
	for _, broken := range []string{"", "{", `[{"method":"tools/call"}]`} {
		if got, err := c.Demand(held, []byte(broken)); err == nil || got.Needed != nil || got.Lacking != nil {
			t.Errorf("%q was read as a message: %v", broken, got)
		}
	}
}

func TestTheCatalogueIsBuiltOnceAndEveryServerOffersTheSameTools(t *testing.T) {
	c := testCatalogue(t)
	first, second := c.offeredTools(everyScope), c.offeredTools(everyScope)
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("%d and %d tools are offered", len(first), len(second))
	}
	for i := range first {
		if first[i].tool != second[i].tool || first[i].resolved != second[i].resolved {
			t.Fatalf("tool %s was built again for another server", first[i].spec.name)
		}
	}
	if got, want := len(first), len(c.ToolsFor(everyScope)); got != want {
		t.Fatalf("%d tools are offered, ToolsFor names %d", got, want)
	}
	if reader := c.offeredTools([]string{identity.ScopeContentRead}); len(reader) >= len(first) {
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

// TestACatalogueIsNotBuiltForAToolWithoutRoutesOrMethods: such a tool would need no scope.
func TestACatalogueIsNotBuiltForAToolWithoutRoutesOrMethods(t *testing.T) {
	scopeOf := func(string) string { return "page:read" }
	bare := toolSpec{name: "reaches_nothing", description: "A tool without routes."}
	if _, err := newCatalogue([]toolSpec{bare}, scopeOf); err == nil || !strings.Contains(err.Error(), "reaches_nothing") {
		t.Errorf("a tool without routes or methods: %v", err)
	}
}
