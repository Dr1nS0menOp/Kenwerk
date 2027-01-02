// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// theDescription is the description of the API as the repository holds it, which a test keeps equal
// to what the server answers.
func theDescription(t *testing.T) Response {
	t.Helper()
	raw, err := os.ReadFile("../../docs/api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	return Response{Status: 200, ContentType: "application/json", Body: raw}
}

// described asks describe_api, which reads the description the repository holds.
func described(t *testing.T, question map[string]any) (string, bool) {
	t.Helper()
	description := theDescription(t)
	return callTool(t, connect(t, &fakeAPI{answer: func(Request) Response { return description }}, everyScope), "describe_api", question)
}

func TestDescribeAPINamesWhatTheRoutesOfATagTake(t *testing.T) {
	text, failed := described(t, map[string]any{"tag": "pages"})
	var list struct{ Routes []apiRoute }
	if err := json.Unmarshal([]byte(text), &list); err != nil || failed {
		t.Fatalf("%v %.300s", err, text)
	}
	at := slices.IndexFunc(list.Routes, func(r apiRoute) bool { return r.Method == "PUT" && r.Path == "/api/v1/pages/{id}/draft" })
	if at < 0 || !slices.Contains(list.Routes[at].Fields, "base_version") {
		t.Fatalf("the fields of a draft are not named: %.600s", text)
	}
	if !slices.ContainsFunc(list.Routes, func(r apiRoute) bool { return len(r.Query) > 0 }) {
		t.Error("no route names a query parameter")
	}
}

func TestDescribeAPITellsAllOfOnePath(t *testing.T) {
	text, failed := described(t, map[string]any{"path": "/api/v1/pages/{id}/draft"})
	if failed {
		t.Fatalf("the shapes of a draft: %.600s", text)
	}
	for _, part := range []string{`"request_body"`, `"responses"`, `"schemas"`} {
		if !strings.Contains(text, part) {
			t.Errorf("no %s: %.600s", part, text)
		}
	}
	if text, failed = described(t, map[string]any{"path": "/api/v1/nowhere"}); !failed {
		t.Fatalf("a path of no route: %.300s", text)
	}
}

func TestDescribeAPIRefusesWhatItCannotAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		question map[string]any
		says     string
	}{
		"an unknown tag":     {map[string]any{"tag": "nowhere"}, "pages"},
		"a path and a tag":   {map[string]any{"path": "/api/v1/pages/{id}/draft", "tag": "pages"}, "not both"},
	} {
		if text, failed := described(t, c.question); !failed || !strings.Contains(text, c.says) {
			t.Errorf("%s: failed %v: %.300s", name, failed, text)
		}
	}
	text, _ := described(t, map[string]any{"path": "/api/v1/pages/{id}/draft"})
	for _, word := range []string{"approval_required", "pending_action"} {
		if !strings.Contains(text, word) {
			t.Errorf("the words on errors do not name %s", word)
		}
	}
}

// The description is too large for a model to read whole.
func TestCallAPISendsAModelToDescribeAPIForTheDescription(t *testing.T) {
	api := &fakeAPI{answer: func(Request) Response { return theDescription(t) }}
	text, failed := callTool(t, connect(t, api, everyScope), "call_api", map[string]any{"method": "GET", "path": "/api/v1/openapi.json"})
	if !failed || !strings.Contains(text, "describe_api") || len(api.requests()) != 0 {
		t.Errorf("failed %v, %d requests: %.300s", failed, len(api.requests()), text)
	}
}

// allScopes is every scope a connection can hold, those of Administration too.
func allScopes() []string {
	return append(slices.Clone(everyScope), identity.ScopeAdminRead, identity.ScopeAdminWrite, identity.ScopeAdminAudit, identity.ScopeAdminSystem)
}

// questions is every question describe_api can be asked about this description.
func questions(t *testing.T, description Response) []map[string]any {
	t.Helper()
	var d apiDescription
	if err := json.Unmarshal(description.Body, &d); err != nil {
		t.Fatal(err)
	}
	out := []map[string]any{{}}
	seen := map[string]bool{}
	for _, r := range d.reachable(allScopes()) {
		for key, value := range map[string]string{"path": r.Path, "tag": tagOf(r.Path)} {
			if !seen[key+" "+value] {
				seen[key+" "+value] = true
				out = append(out, map[string]any{key: value})
			}
		}
	}
	return out
}

// An answer must fit in what a model reads at once, so it stays under what call_api shows of a text.
func TestEveryAnswerOfDescribeAPIStaysSmall(t *testing.T) {
	description := theDescription(t)
	cs := connect(t, &fakeAPI{answer: func(Request) Response { return description }}, allScopes())
	asked := questions(t, description)
	if len(asked) < 200 {
		t.Fatalf("only %d questions", len(asked))
	}
	largest, of := 0, map[string]any{}
	for _, question := range asked {
		text, failed := callTool(t, cs, "describe_api", question)
		if failed || len(text) > maxTextAnswer {
			t.Errorf("%v: %d bytes, failed %v", question, len(text), failed)
		}
		if len(text) > largest {
			largest, of = len(text), question
		}
		var out struct {
			LeftOut []string `json:"left_out"`
		}
		if json.Unmarshal([]byte(text), &out) == nil && len(out.LeftOut) > 0 {
			t.Logf("%v leaves parts out", question)
		}
	}
	t.Logf("%d questions, the largest answer %d bytes: %v; the description %d bytes", len(asked), largest, of, len(description.Body))
}

func TestWhatDoesNotFitIsNamedAndNotCut(t *testing.T) {
	var d apiDescription
	const big = `{"type":"object","properties":{"next":{"$ref":"#/components/schemas/Far"},"self":{"$ref":"#/components/schemas/Near"}}}`
	if err := json.Unmarshal([]byte(`{"components":{"schemas":{"Near":`+big+`,"Far":{"type":"string","enum":["`+strings.Repeat("x", 400)+`"]}}}}`), &d); err != nil {
		t.Fatal(err)
	}
	shapes := []shapeOf{{Body: json.RawMessage(`{"$ref":"#/components/schemas/Near"}`)}}
	parts, leftOut, err := d.parts(shapes, 300)
	if err != nil || len(parts) != 1 || parts["Near"] == nil || !slices.Equal(leftOut, []string{"Far"}) {
		t.Fatalf("%v %v %v", parts, leftOut, err)
	}
	if parts, leftOut, err = d.parts(shapes, 3000); err != nil || len(parts) != 2 || len(leftOut) != 0 {
		t.Fatalf("with room: %v %v %v", parts, leftOut, err)
	}
}

func TestTheDescriptionIsParsedOnceUntilItChanges(t *testing.T) {
	var kept parsedDescription
	one := []byte(`{"paths":{"/api/v1/a":{}}}`)
	first, err := kept.of(one)
	if err != nil {
		t.Fatal(err)
	}
	first.Paths["/api/v1/mark"] = nil
	if again, err := kept.of(bytes.Clone(one)); err != nil || len(again.Paths) != 2 {
		t.Errorf("the same description was parsed again: %v, %v", again.Paths, err)
	}
	if other, err := kept.of([]byte(`{"paths":{}}`)); err != nil || len(other.Paths) != 0 {
		t.Errorf("another description was not parsed: %v, %v", other.Paths, err)
	}
}
