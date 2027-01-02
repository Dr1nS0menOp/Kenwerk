// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

// generatedShapes reads the file as the generator wrote it, without what is written by hand.
func generatedShapes(t *testing.T) apiShapes {
	t.Helper()
	var s apiShapes
	if err := json.Unmarshal(shapesJSON, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// saysNothing reports whether a schema leaves open what the value is. A missing schema is no body,
// which says much.
func saysNothing(schema map[string]any) bool {
	if schema == nil {
		return false
	}
	if len(schema) == 0 {
		return true
	}
	switch schema["type"] {
	case "object":
		values, open := schema["additionalProperties"].(map[string]any)
		return open && saysNothing(values)
	case "array":
		items, _ := schema["items"].(map[string]any)
		return saysNothing(items)
	}
	members, _ := schema["anyOf"].([]any)
	return slices.ContainsFunc(members, func(member any) bool {
		s, _ := member.(map[string]any)
		return saysNothing(s)
	})
}

// silences names what a route takes or answers without saying what it is.
func (r routeShape) silences() []string {
	var out []string
	if saysNothing(r.Body) || (r.Body == nil && r.OtherBody == jsonMedia) {
		out = append(out, "body")
	}
	for status, schema := range r.Answers {
		if saysNothing(schema) {
			out = append(out, "answer "+status)
		}
	}
	slices.Sort(out)
	return out
}

// needless names what an entry written by hand says that the handler already shows. Where the
// generator could not read a part, the entry may say all of it.
func needless(shown, hand routeShape) []string {
	var out []string
	if !slices.Contains(shown.Gaps, "body") {
		out = needlessBody(shown, hand)
	}
	out = append(out, needlessQuery(shown, hand)...)
	if !slices.Contains(shown.Gaps, "answer") {
		out = append(out, needlessAnswers(shown, hand)...)
	}
	slices.Sort(out)
	return out
}

func needlessBody(shown, hand routeShape) []string {
	var out []string
	if hand.Body != nil && shown.Body != nil && !saysNothing(shown.Body) {
		out = append(out, "body")
	}
	if hand.OtherBody != "" && (hand.OtherBody == shown.OtherBody || shown.Body != nil) {
		out = append(out, "kind of body")
	}
	return out
}

func needlessQuery(shown, hand routeShape) []string {
	var out []string
	for _, q := range hand.Query {
		if slices.ContainsFunc(shown.Query, func(had queryShape) bool { return had.Name == q.Name }) {
			out = append(out, "parameter "+q.Name)
		}
	}
	return out
}

func needlessAnswers(shown, hand routeShape) []string {
	var out []string
	for status, schema := range hand.Answers {
		had, ok := shown.Answers[status]
		switch {
		case !ok:
		case schema != nil && had != nil && !saysNothing(had):
			out = append(out, "answer "+status)
		case schema == nil && len(hand.Media[status]) == 0:
			out = append(out, "status "+status)
		}
	}
	return append(out, needlessKinds(shown, hand)...)
}

func needlessKinds(shown, hand routeShape) []string {
	var out []string
	for status, kinds := range hand.Media {
		for _, kind := range kinds {
			if slices.Contains(shown.Media[status], kind) {
				out = append(out, kind)
			}
		}
	}
	return out
}
func TestOnlyWhatAHandlerDoesNotShowIsDescribedByHand(t *testing.T) {
	generated := generatedShapes(t)
	for pattern, hand := range shapesByHand() {
		shown, exists := generated.Routes[pattern]
		if !exists {
			t.Errorf("%s is described by hand and is no route", pattern)
		}
		if extra := needless(shown, hand); len(extra) > 0 {
			t.Errorf("the handler of %s shows its %v: take it out of the descriptions by hand", pattern, extra)
		}
	}
}

func TestAnEntryByHandThatIsNotNeededIsSeen(t *testing.T) {
	text := map[string]any{"type": "string"}
	shown := routeShape{Body: text, OtherBody: jsonMedia, Query: []queryShape{{"q", text}},
		Answers: map[string]map[string]any{"200": text, "201": {}}, Media: map[string][]string{"200": {"text/csv"}}}
	hand := answerOf("200", "text/csv").taking(text)
	hand.Query, hand.Answers["200"] = []queryShape{{"q", text}}, text
	if got := needless(shown, hand); !slices.Equal(got, []string{"answer 200", "body", "parameter q", "text/csv"}) {
		t.Errorf("got %v", got)
	}
	if got := needless(shown, answerOf("201", "text/plain")); len(got) > 0 {
		t.Errorf("a silent answer may be named: %v", got)
	}
	shown.Gaps = []string{"answer", "body"}
	hand.Query = nil
	if got := needless(shown, hand); len(got) > 0 {
		t.Errorf("a part that could not be read may be named: %v", got)
	}
}

// A form that the generator cannot read is refused, and never described with less than it holds.
func TestAPartThatCannotBeReadIsFilledByHandOrRefused(t *testing.T) {
	gapped := routeShape{Gaps: []string{"answer", "body", "query"}}
	if got := gapped.or(routeShape{}).Gaps; !slices.Equal(got, gapped.Gaps) {
		t.Errorf("nothing was written, and %v is left", got)
	}
	hand := answerOf("200", "text/csv").takingOther("text/csv")
	if got := gapped.or(hand).Gaps; !slices.Equal(got, []string{"query"}) {
		t.Errorf("got %v", got)
	}
	route := Route{Pattern: "GET /api/v1/gap", Access: Authenticated()}
	shape := routeShape{Answers: map[string]map[string]any{"204": nil}, Gaps: []string{"query"}}
	_, err := describedPaths([]Route{route}, apiShapes{Routes: map[string]routeShape{route.Pattern: shape}})
	if err == nil || !strings.Contains(err.Error(), "cannot tell the [query] of GET /api/v1/gap") {
		t.Errorf("got %v", err)
	}
}

// What the generator cannot see is named by hand, never left open.
func TestNoRouteLeavesOpenWhatItTakesOrAnswers(t *testing.T) {
	shapes, err := readShapes()
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range slices.Sorted(maps.Keys(shapes.Routes)) {
		// A route that only another listener serves is not in the description, and is held here.
		if strings.Contains(pattern, " ") && !shapes.Routes[pattern].described() {
			t.Errorf("the API description knows nothing of the answer of %s", pattern)
		}
		if gaps := shapes.Routes[pattern].Gaps; len(gaps) > 0 {
			t.Errorf("%s cannot be read as to its %v: write it in openapi_by_hand.go, or write the handler so that it can be read", pattern, gaps)
		}
		if silent := shapes.Routes[pattern].silences(); len(silent) > 0 {
			t.Errorf("%s does not say its %v: name it in openapi_by_hand.go", pattern, silent)
		}
	}
}

func TestASchemaThatLeavesAllOpenIsSeen(t *testing.T) {
	open := map[string]any{}
	route := routeShape{OtherBody: jsonMedia, Answers: map[string]map[string]any{
		"200": {"type": "object", "additionalProperties": open},
		"201": {"type": "array", "items": open},
		"204": nil}}
	if got := route.silences(); !slices.Equal(got, []string{"answer 200", "answer 201", "body"}) {
		t.Errorf("got %v", got)
	}
}

func TestARouteWithoutADescriptionIsRefused(t *testing.T) {
	_, err := OpenAPI([]Route{{Pattern: "GET /api/v1/nobody-described-this", Access: Authenticated()}})
	if err == nil || !strings.Contains(err.Error(), "nobody-described-this") {
		t.Fatalf("a route without a description went unseen: %v", err)
	}
}

func TestTheDescriptionSaysWhatARouteTakesAndAnswers(t *testing.T) {
	raw, err := OpenAPI([]Route{
		{Pattern: "PUT /api/v1/pages/{id}/draft", Access: Object("page.edit")},
		{Pattern: "GET /api/v1/pages/{id}/attachments.zip", Access: Object("page.view")},
		{Pattern: "GET /scim/v2/Users", Access: ScimToken()}})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Parameters  []struct{ Name, In string }
			RequestBody struct {
				Content map[string]struct{ Schema map[string]any }
			}
			Responses map[string]struct {
				Content map[string]struct{ Schema map[string]any }
			}
		}
		Components struct{ Schemas map[string]map[string]any }
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	save := doc.Paths["/api/v1/pages/{id}/draft"]["put"]
	fields, _ := save.RequestBody.Content[jsonMedia].Schema["properties"].(map[string]any)
	if fields["base_version"] == nil || save.Responses["200"].Content[jsonMedia].Schema == nil {
		t.Errorf("saving a draft: %+v", save)
	}
	if doc.Components.Schemas["ErrorBody"] == nil {
		t.Error("the description of an error is missing")
	}
	if _, isZip := doc.Paths["/api/v1/pages/{id}/attachments.zip"]["get"].Responses["200"].Content["application/zip"]; !isZip {
		t.Error("the files of a page are no archive")
	}
	people := doc.Paths["/scim/v2/Users"]["get"]
	if len(people.Parameters) != 3 || people.Responses["default"].Content != nil {
		t.Errorf("the people of provisioning: %+v", people)
	}
}

// Every name the description refers to is in it, or a reader of it stops.
func TestEveryReferenceOfTheDescriptionLeadsSomewhere(t *testing.T) {
	shapes, err := readShapes()
	if err != nil {
		t.Fatal(err)
	}
	const at = `"$ref":"#/components/schemas/`
	raw, err := json.Marshal(shapes)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(string(raw), at)
	if len(parts) < 100 {
		t.Fatalf("only %d references", len(parts)-1)
	}
	for _, part := range parts[1:] {
		name, _, _ := strings.Cut(part, `"`)
		if shapes.Schemas[name] == nil {
			t.Errorf("%s is named and not described", name)
		}
	}
}

func TestAnAnswerKeepsEveryKind(t *testing.T) {
	both := response("200", map[string]any{"type": "object"}, []string{"text/csv"})
	kinds, _ := both["content"].(map[string]any)
	if kinds["text/csv"] == nil || kinds[jsonMedia] == nil {
		t.Errorf("got %v", both)
	}
}
