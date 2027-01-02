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
	"strings"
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
	// Answers holds the JSON of each status, and nil for a status that answers no JSON.
	Answers map[string]map[string]any `json:"answers"`
	// Media are the kinds of answer that are no JSON, by status.
	Media map[string][]string `json:"media"`
	// Gaps are the parts that neither the generator nor an entry by hand describes.
	Gaps []string `json:"gaps"`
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
	r.Answers, r.Media = r.answersWith(hand), r.mediaWith(hand)
	r.Gaps = slices.DeleteFunc(slices.Clone(r.Gaps), hand.covers)
	r.Failure = hand.Failure
	return r
}

func (r routeShape) answersWith(hand routeShape) map[string]map[string]any {
	out := maps.Clone(r.Answers)
	if out == nil {
		out = map[string]map[string]any{}
	}
	for status, schema := range hand.Answers {
		if _, had := out[status]; !had || schema != nil {
			out[status] = schema
		}
	}
	return out
}

func (r routeShape) mediaWith(hand routeShape) map[string][]string {
	out := maps.Clone(r.Media)
	if out == nil {
		out = map[string][]string{}
	}
	for status, kinds := range hand.Media {
		out[status] = append(slices.Clip(out[status]), kinds...)
	}
	return out
}

// covers reports whether the entry says of a part of a route what the generator could not read.
func (r routeShape) covers(gap string) bool {
	switch gap {
	case "query":
		return len(r.Query) > 0
	case "body":
		return r.Body != nil || r.OtherBody != ""
	}
	return len(r.Answers) > 0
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

const jsonMedia = "application/json"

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
		out[status] = response(status, schema, r.Media[status])
	}
	return out
}

// response is one answer: its JSON, and the other kinds it can have.
func response(status string, schema map[string]any, media []string) map[string]any {
	kinds, as := map[string]any{}, []string{}
	if schema != nil {
		maps.Copy(kinds, content(jsonMedia, schema))
		as = append(as, "JSON")
	}
	for _, kind := range media {
		if _, had := kinds[kind]; !had {
			maps.Copy(kinds, content(kind, nil))
			as = append(as, kind)
		}
	}
	if len(kinds) == 0 {
		return map[string]any{"description": answerWords(status, "without a body")}
	}
	return map[string]any{"description": answerWords(status, "as "+strings.Join(as, " or ")), "content": kinds}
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
