// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"sync"
)

// maxShapes is how much describe_api tells of the parts one route refers to. What does not fit is
// named and left out, never cut in the middle.
const maxShapes = 150 << 10

// componentRef finds the parts a piece of the description refers to.
var componentRef = regexp.MustCompile(`"#/components/schemas/([^"]+)"`)

// apiDescription is what describe_api reads of the server's openapi.json.
type apiDescription struct {
	Paths      map[string]map[string]apiOperation `json:"paths"`
	Components struct {
		Schemas map[string]json.RawMessage `json:"schemas"`
	} `json:"components"`
}

// parsedDescription parses the description once, and again only when the server answers with
// another. Every call still asks the server, so the route's own rules hold for it.
type parsedDescription struct {
	mu     sync.Mutex
	raw    []byte
	parsed apiDescription
}

// of is the description that raw holds. Nothing changes what it returns.
func (p *parsedDescription) of(raw []byte) (apiDescription, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.raw != nil && bytes.Equal(p.raw, raw) {
		return p.parsed, nil
	}
	var d apiDescription
	if err := json.Unmarshal(raw, &d); err != nil {
		return apiDescription{}, err
	}
	p.raw, p.parsed = bytes.Clone(raw), d
	return d, nil
}

type apiOperation struct {
	Scope        string `json:"x-scope"`
	ClassicScope string `json:"x-classic-scope"`
	Access       string `json:"x-access"`
	Asks         bool   `json:"x-ask"`
	AsksWhen     string `json:"x-ask-when"`

	Parameters  []json.RawMessage          `json:"parameters"`
	RequestBody json.RawMessage            `json:"requestBody"`
	Responses   map[string]json.RawMessage `json:"responses"`
}

// queryNames are the query parameters of a route, by name.
func (o apiOperation) queryNames() []string {
	var out []string
	for _, raw := range o.Parameters {
		var p struct{ Name, In string }
		if json.Unmarshal(raw, &p) == nil && p.In == "query" {
			out = append(out, p.Name)
		}
	}
	return out
}

// bodyNames are the fields at the top of the JSON body of a route.
func (d apiDescription) bodyNames(o apiOperation) []string {
	var body struct {
		Content map[string]struct {
			Schema json.RawMessage `json:"schema"`
		} `json:"content"`
	}
	if len(o.RequestBody) == 0 || json.Unmarshal(o.RequestBody, &body) != nil {
		return nil
	}
	schema := body.Content["application/json"].Schema
	var fields struct {
		Ref        string                     `json:"$ref"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if len(schema) == 0 || json.Unmarshal(schema, &fields) != nil {
		return nil
	}
	if named := componentRef.FindSubmatch(schema); fields.Ref != "" && named != nil {
		if json.Unmarshal(d.Components.Schemas[string(named[1])], &fields) != nil {
			return nil
		}
	}
	return slices.Sorted(maps.Keys(fields.Properties))
}

// shapeOf is one route with all it takes and answers. An error looks the same for every route, so it
// is told once, in the text beside the routes.
type shapeOf struct {
	apiRoute
	Parameters []json.RawMessage          `json:"parameters"`
	Body       json.RawMessage            `json:"request_body,omitempty"`
	Answers    map[string]json.RawMessage `json:"responses"`
}

func (d apiDescription) shape(r apiRoute, o apiOperation) shapeOf {
	answers := maps.Clone(o.Responses)
	delete(answers, "default")
	return shapeOf{apiRoute: r, Parameters: o.Parameters, Body: o.RequestBody, Answers: answers}
}

// parts gives what the shapes refer to, and what those parts refer to in turn, nearest first and up
// to limit bytes. leftOut names the parts that did not fit.
func (d apiDescription) parts(shapes []shapeOf, limit int) (parts map[string]json.RawMessage, leftOut []string, err error) {
	raw, err := json.Marshal(shapes)
	if err != nil {
		return nil, nil, err
	}
	parts = map[string]json.RawMessage{}
	size := 0
	for waiting := refsIn(raw); len(waiting) > 0; waiting = waiting[1:] {
		name := waiting[0]
		part, exists := d.Components.Schemas[name]
		if _, had := parts[name]; had || !exists || slices.Contains(leftOut, name) {
			continue
		}
		shown, err := json.MarshalIndent(part, "  ", " ")
		if err != nil {
			return nil, nil, err
		}
		if size+len(shown) > limit {
			leftOut = append(leftOut, name)
			continue
		}
		size += len(shown)
		parts[name] = part
		waiting = append(waiting, refsIn(part)...)
	}
	return parts, leftOut, nil
}

func refsIn(raw []byte) []string {
	var out []string
	for _, m := range componentRef.FindAllSubmatch(raw, -1) {
		out = append(out, string(m[1]))
	}
	return out
}
