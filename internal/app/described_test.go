// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kenwerk/kenwerk/internal/httpapi"
)

// Every request that env.do answers with success is held against docs/api/openapi.json: the names
// of its query, the status, the kind of the answer and the members of its JSON. This catches what
// the generator of that file did not see, on the routes these tests call.

// sentOnPurpose is what a test sends or is answered that the description rightly leaves out, by route.
var sentOnPurpose = map[string]bool{
	// A walk over every list sends q, which this route ignores.
	"GET /api/v1/me/tasks query q": true,
	// This route has no limit, though a test sends one and reads the newest events.
	"GET /api/v1/spaces/{id}/audit query limit": true,
	// This route has no form as a file, though a test sends format=csv and reads the JSON.
	"GET /api/v1/spaces/{id}/insights/people query format": true,
	// The stand-in of the collaboration service answers 202 where the service upgrades with 101.
	"GET /collab status 202": true,
}

type wireDescription struct {
	Paths      map[string]map[string]wireOperation `json:"paths"`
	Components struct {
		Schemas map[string]any `json:"schemas"`
	} `json:"components"`
}

type wireOperation struct {
	Parameters []struct{ Name, In string } `json:"parameters"`
	Responses  map[string]wireResponse     `json:"responses"`
}

type wireResponse struct {
	Content map[string]struct {
		Schema any `json:"schema"`
	} `json:"content"`
}

// theDescription is the file as it is committed, which another test holds equal to the routes.
var theDescription = sync.OnceValues(func() (wireDescription, error) {
	var d wireDescription
	raw, err := os.ReadFile("../../docs/api/openapi.json")
	if err != nil {
		return d, err
	}
	return d, json.Unmarshal(raw, &d)
})

// holdToDescription fails the test for everything of one answered request that the description
// does not say.
func (e *env) holdToDescription(req *http.Request, resp *http.Response, body string) {
	e.t.Helper()
	if resp.StatusCode >= http.StatusMultipleChoices {
		return
	}
	e.routesBuilt.Do(func() { e.routes = routeMux(e.app.Routes()) })
	_, pattern := e.routes.Handler(req)
	method, path, found := strings.Cut(pattern, " ")
	if !found {
		return // the static web app
	}
	d, err := theDescription()
	if err != nil {
		e.t.Fatal(err)
	}
	op, ok := d.Paths[path][strings.ToLower(method)]
	if !ok {
		return // the routes of another listener, and HEAD of a GET
	}
	for _, missing := range d.missing(op, req.URL.Query(), resp, body) {
		if !sentOnPurpose[pattern+" "+missing] {
			e.t.Errorf("UNDESCRIBED %s %s", pattern, missing)
		}
	}
}

// routeMux tells which route a request belongs to.
func routeMux(routes []httpapi.Route) *http.ServeMux {
	mux := http.NewServeMux()
	for _, r := range routes {
		if strings.Contains(r.Pattern, " ") {
			mux.Handle(r.Pattern, http.NotFoundHandler())
		}
	}
	return mux
}

// missing names what the request sent, and the answer holds, that op does not say.
func (d wireDescription) missing(op wireOperation, query url.Values, resp *http.Response, body string) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(query)) {
		known := slices.ContainsFunc(op.Parameters, func(p struct{ Name, In string }) bool { return p.In == "query" && p.Name == name })
		if !known {
			out = append(out, "query "+name)
		}
	}
	answer, ok := op.Responses[strconv.Itoa(resp.StatusCode)]
	if !ok {
		return append(out, "status "+strconv.Itoa(resp.StatusCode))
	}
	kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || body == "" {
		return out
	}
	return append(out, d.missingOfKind(answer, kind, body)...)
}

func (d wireDescription) missingOfKind(answer wireResponse, kind, body string) []string {
	for declared, content := range answer.Content {
		if base, _, err := mime.ParseMediaType(declared); err == nil && base == kind {
			var value any
			if content.Schema == nil || json.Unmarshal([]byte(body), &value) != nil {
				return nil
			}
			return d.members(content.Schema, value, "member ")
		}
	}
	if _, whatever := answer.Content["*/*"]; whatever {
		return nil
	}
	return []string{"kind " + kind}
}

// members names the members of value that schema does not have.
func (d wireDescription) members(schema, value any, at string) []string {
	s, ok := schema.(map[string]any)
	if !ok || len(s) == 0 {
		return nil
	}
	if ref, ok := s["$ref"].(string); ok {
		return d.members(d.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")], value, at)
	}
	if choices, ok := s["anyOf"].([]any); ok {
		return d.fewestMembers(choices, value, at)
	}
	switch v := value.(type) {
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, d.members(s["items"], item, at+"[]")...)
		}
		slices.Sort(out)
		return slices.Compact(out)
	case map[string]any:
		return d.membersOfObject(s, v, at)
	}
	return nil
}

func (d wireDescription) membersOfObject(s, value map[string]any, at string) []string {
	properties, known := s["properties"].(map[string]any)
	others, mapped := s["additionalProperties"]
	if !known && !mapped {
		return nil // an object of which nothing more is said
	}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(value)) {
		member, has := properties[name]
		switch {
		case has:
			out = append(out, d.members(member, value[name], at+name+".")...)
		case mapped && others != false:
			out = append(out, d.members(others, value[name], at+"*.")...)
		default:
			out = append(out, at+name)
		}
	}
	return out
}

// fewestMembers is the answer of the choice that fits best. A value that is no object or array fits
// any.
func (d wireDescription) fewestMembers(choices []any, value any, at string) []string {
	var best []string
	first := true
	for _, choice := range choices {
		if s, _ := choice.(map[string]any); s["type"] == "null" {
			continue
		}
		if got := d.members(choice, value, at); first || len(got) < len(best) {
			best, first = got, false
		}
	}
	return best
}

func TestWhatTheDescriptionLacksIsSeen(t *testing.T) {
	var d wireDescription
	if err := json.Unmarshal([]byte(`{"components":{"schemas":{"P":{"type":"object","properties":{"id":{}}}}}}`), &d); err != nil {
		t.Fatal(err)
	}
	var op wireOperation
	if err := json.Unmarshal([]byte(`{"parameters":[{"name":"q","in":"query"}],"responses":{"200":{"content":{
		"application/json":{"schema":{"type":"object","properties":{"list":{"type":"array","items":{"anyOf":[{"type":"null"},{"$ref":"#/components/schemas/P"}]}}}}}}}}}`), &op); err != nil {
		t.Fatal(err)
	}
	answered := func(status int, kind string) *http.Response {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {kind}}}
	}
	for _, c := range []struct {
		query string
		resp  *http.Response
		body  string
		want  []string
	}{
		{"q=1", answered(200, "application/json; charset=utf-8"), `{"list":[{"id":1},null]}`, nil},
		{"z=1", answered(200, "application/json"), `{"list":[{"id":1,"x":2}],"y":0}`, []string{"query z", "member list.[]x", "member y"}},
		{"", answered(201, "application/json"), `{}`, []string{"status 201"}},
		{"", answered(200, "text/csv"), `a,b`, []string{"kind text/csv"}},
	} {
		query, err := url.ParseQuery(c.query)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.missing(op, query, c.resp, c.body); !slices.Equal(got, c.want) {
			t.Errorf("%s %s: got %q, want %q", c.query, c.body, got, c.want)
		}
	}
}
