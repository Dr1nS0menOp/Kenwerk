// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
)

// shapesJSON says what each route takes and answers. It is generated from the handlers by
// internal/apishape, and a test there fails when it is behind them.
//
//go:embed openapi_shapes.json
var shapesJSON []byte

// routeShape is what one route takes and answers, as internal/apishape writes it.
type routeShape struct {
	Body      map[string]any            `json:"body"`
	OtherBody string                    `json:"other_body"`
	Query     []queryShape              `json:"query"`
	Answers   map[string]map[string]any `json:"answers"`
	// Failure says how a failure looks, where it is not the error of this API.
	Failure string `json:"-"`
}

// described reports whether anything is known of what the route answers.
func (r routeShape) described() bool { return len(r.Answers) > 0 || r.Failure != "" }

// or completes what the handler shows with what is written by hand, which goes before it.
func (r routeShape) or(hand routeShape) routeShape {
	if hand.Body != nil {
		r.Body, r.OtherBody = hand.Body, jsonMedia
	}
	if hand.OtherBody != "" {
		r.OtherBody = hand.OtherBody
	}
	r.Query = append(slices.Clip(r.Query), hand.Query...)
	answers := maps.Clone(r.Answers)
	if answers == nil {
		answers = map[string]map[string]any{}
	}
	maps.Copy(answers, hand.Answers)
	r.Answers, r.Failure = answers, hand.Failure
	return r
}

type queryShape struct {
	Name   string         `json:"name"`
	Schema map[string]any `json:"schema"`
}

type apiShapes struct {
	Routes  map[string]routeShape     `json:"routes"`
	Schemas map[string]map[string]any `json:"schemas"`
}

// readShapes reads the generated file once.
var readShapes = sync.OnceValues(func() (apiShapes, error) {
	var s apiShapes
	if err := json.Unmarshal(shapesJSON, &s); err != nil {
		return s, fmt.Errorf("read the shapes of the API: %w", err)
	}
	for pattern, hand := range shapesByHand() {
		s.Routes[pattern] = s.Routes[pattern].or(hand)
	}
	return s, nil
})

const (
	jsonMedia = "application/json"
	// mediaKey holds, in the schema of an answer that is not described as JSON, what kind it is.
	mediaKey = "contentMediaType"
)

// queryParameters are the query parameters of a route, as OpenAPI writes them.
func (r routeShape) queryParameters() []any {
	out := make([]any, 0, len(r.Query))
	for _, q := range r.Query {
		out = append(out, map[string]any{"name": q.Name, "in": "query", "schema": q.Schema})
	}
	return out
}

// requestBody is the body of a route, or nil when it reads none.
func (r routeShape) requestBody() map[string]any {
	switch {
	case r.Body != nil:
		return map[string]any{"content": content(jsonMedia, r.Body)}
	case r.OtherBody != "":
		return map[string]any{"content": content(r.OtherBody, nil)}
	}
	return nil
}

func content(media string, schema map[string]any) map[string]any {
	if schema == nil {
		return map[string]any{media: map[string]any{}}
	}
	return map[string]any{media: map[string]any{"schema": schema}}
}

// responses are the answers of a route. A failure looks the same everywhere, but for the routes of
// a protocol of its own.
func (r routeShape) responses() map[string]any {
	failure := map[string]any{"description": "An error.",
		"content": content(jsonMedia, map[string]any{"$ref": "#/components/schemas/ErrorBody"})}
	if r.Failure != "" {
		failure = map[string]any{"description": r.Failure}
	}
	out := map[string]any{"default": failure}
	for status, schema := range r.Answers {
		media, notDescribed := schema[mediaKey].(string)
		switch {
		case schema == nil:
			out[status] = map[string]any{"description": answerWords(status, "without a body")}
		case notDescribed:
			out[status] = map[string]any{"description": answerWords(status, "as "+media), "content": content(media, nil)}
		default:
			out[status] = map[string]any{"description": answerWords(status, "as JSON"), "content": content(jsonMedia, schema)}
		}
	}
	return out
}

func answerWords(status, what string) string {
	switch status {
	case strconv.Itoa(http.StatusFound), strconv.Itoa(http.StatusSeeOther):
		return "Goes on at another address."
	case strconv.Itoa(http.StatusSwitchingProtocols):
		return "Goes on as a WebSocket."
	}
	return "Done, " + what + "."
}
