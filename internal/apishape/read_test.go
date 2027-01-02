// SPDX-License-Identifier: Apache-2.0

package apishape_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/apishape"
)

// asJSON is v in one line, with its members in order.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestARouteIsDescribedByItsHandler(t *testing.T) {
	d, err := apishape.Read(".", "./testdata/sample", nil)
	if err != nil {
		t.Fatal(err)
	}
	const thing = `{"$ref":"#/components/schemas/sample.Thing"}`
	for pattern, want := range map[string]string{
		"GET /api/things": `{"query":[{"name":"label","schema":{"items":{"type":"string"},"type":"array"}},` +
			`{"name":"limit","schema":{"type":"integer"}},{"name":"since","schema":{"format":"date-time","type":"string"}}],` +
			`"answers":{"200":{"properties":{"things":{"items":` + thing + `,"type":"array"},"total":{"type":"integer"}},"type":"object"}}}`,
		"POST /api/things": `{"body":{"properties":{"name":{"type":"string"}},"type":"object"},"other_body":"application/json",` +
			`"answers":{"201":{"properties":{"name":{"type":"string"},"ready":{"type":"boolean"}},"type":"object"}}}`,
		"GET /api/things/{id}":       `{"answers":{"200":` + thing + `}}`,
		"DELETE /api/things/{id}":    `{"answers":{"204":null}}`,
		"GET /api/things/{id}/file":  `{"answers":{"200":null},"media":{"200":["text/csv; charset=utf-8"]}}`,
		"GET /api/things/{id}/count": `{"answers":{"200":{"properties":{"count":{"type":"integer"}},"type":"object"}}}`,
		"GET /api/things/silent":     `{"answers":{}}`,
		"GET /api/things/{id}/run":   `{"answers":{"202":{"properties":{"things":{"items":` + thing + `,"type":"array"}},"type":"object"}}}`,
	} {
		if d.Routes[pattern] == nil {
			t.Errorf("%s is not described", pattern)
			continue
		}
		if got := asJSON(t, d.Routes[pattern]); got != want {
			t.Errorf("%s:\n got %s\nwant %s", pattern, got, want)
		}
	}
}

// The members are those encoding/json writes: a field of the type itself goes before one of a type
// embedded in it, and a type that holds itself ends.
func TestATypeIsDescribedAsItIsWritten(t *testing.T) {
	d, err := apishape.Read(".", "./testdata/sample", nil)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"properties":{"id":{"format":"uuid","type":"string"},"kind":{"type":"integer"},` +
		`"made":{"format":"date-time","type":["string","null"]},"parts":{"items":{"$ref":"#/components/schemas/sample.Part"},"type":"array"},"raw":{}},"type":"object"}`
	if got := asJSON(t, d.Schemas["sample.Thing"]); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if got := asJSON(t, d.Schemas["sample.Part"]); !strings.Contains(got, `"anyOf":[{"$ref":"#/components/schemas/sample.Thing"},{"type":"null"}]`) {
		t.Errorf("a type that holds itself: %s", got)
	}
}

// A type the handler hands on as any is named beside it, and only then.
func TestATypeIsNamedWhereTheHandlerDoesNotShowIt(t *testing.T) {
	const sample = "github.com/kenwerk/kenwerk/internal/apishape/testdata/sample"
	part := []string{sample + ".Part"}
	d, err := apishape.Read(".", "./testdata/sample", map[string]apishape.Named{"GET /api/things/{id}/wired": {Answer: part}})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"answers":{"200":{"$ref":"#/components/schemas/sample.Part"}}}`
	if got := asJSON(t, d.Routes["GET /api/things/{id}/wired"]); got != want {
		t.Errorf("got %s", got)
	}
	for pattern, reason := range map[string]string{
		"GET /api/things/{id}": "shows this itself",
		"GET /api/nothing":     "is no route",
	} {
		_, err := apishape.Read(".", "./testdata/sample", map[string]apishape.Named{pattern: {Answer: part}})
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: %v", pattern, err)
		}
	}
	_, err = apishape.Read(".", "./testdata/sample", map[string]apishape.Named{"GET /api/things/{id}/wired": {Answer: []string{sample + ".Gone"}}})
	if err == nil || !strings.Contains(err.Error(), "no type") {
		t.Errorf("a type that is not there: %v", err)
	}
}

// none is a route that answers without a body.
const none = `"answers":{"204":null}`

func query(params ...string) string {
	var out []string
	for i := 0; i+1 < len(params); i += 2 {
		out = append(out, `{"name":"`+params[i]+`","schema":`+params[i+1]+`}`)
	}
	return `"query":[` + strings.Join(out, ",") + `]`
}

// The schemas that the expected routes are written with.
const (
	textShape  = `{"type":"string"}`
	dayShape   = `{"format":"date","type":"string"}`
	whenShape  = `{"format":"date-time","type":"string"}`
	countShape = `{"type":"integer"}`
	thingRef   = `{"$ref":"#/components/schemas/sample.Thing"}`
	partRef    = `{"$ref":"#/components/schemas/sample.Part"}`
)

// Every form here was once described with less than it takes or answers.
func TestNoFormIsDescribedWithLessThanItHolds(t *testing.T) {
	d, err := apishape.Read(".", "./testdata/sample", nil)
	if err != nil {
		t.Fatal(err)
	}
	wanted := wantedOfWhatIsTaken()
	maps.Copy(wanted, wantedOfWhatIsAnswered())
	for route, want := range wanted {
		if d.Routes[route] == nil {
			t.Errorf("%s is not described", route)
		} else if got := asJSON(t, d.Routes[route]); got != want {
			t.Errorf("%s:\n got %s\nwant %s", route, got, want)
		}
	}
}

func wantedOfWhatIsTaken() map[string]string {
	return map[string]string{
		"GET /api/things/{id}/period": `{` + query("from", dayShape, "min", countShape, "since", whenShape, "to", dayShape, "until", whenShape) + `,` + none + `}`,
		"GET /api/things/{id}/unread": `{` + none + `,"gaps":["query"]}`,
		"GET /api/things/{id}/ranged": `{` + none + `,"gaps":["query"]}`,
		"GET /api/things/{id}/passed": `{` + none + `,"gaps":["query"]}`,
		"GET /api/things/{id}/raw":    `{` + none + `,"gaps":["query"]}`,
		"GET /api/things/{id}/asked":  `{` + none + `,"gaps":["query"]}`,
		"GET /api/things/{id}/parsed": `{` + none + `,"gaps":["query"]}`,
		"POST /api/things/{id}/form":  `{"other_body":"application/x-www-form-urlencoded",` + none + `}`,
		"PUT /api/things/{id}/inner":  `{` + none + `}`,
	}
}

func wantedOfWhatIsAnswered() map[string]string {
	media := func(kinds string) string { return `{"answers":{"200":null},"media":{"200":[` + kinds + `]}}` }
	object := func(properties string) string {
		return `{"answers":{"200":{"properties":{` + properties + `},"type":"object"}}}`
	}
	return map[string]string{
		"GET /api/things/{id}/export":   `{` + query("format", textShape) + `,"answers":{"200":` + thingRef + `},"media":{"200":["text/csv"]}}`,
		"GET /api/things/{id}/computed": media(`"*/*"`),
		"GET /api/things/{id}/either":   media(`"application/jsonl","text/csv"`),
		"GET /api/things/{id}/content":  `{"answers":{"200":null,"206":null},"media":{"200":["*/*"],"206":["*/*"]}}`,
		"GET /api/things/{id}/status":   `{"answers":{},"gaps":["answer"]}`,
		"GET /api/things/{id}/deep":     `{"answers":{},"gaps":["answer","body","query"]}`,
		"POST /api/things/{id}/kept":    `{` + none + `,"gaps":["body"]}`,
		"POST /api/things/{id}/upload":  `{"other_body":"application/octet-stream",` + none + `}`,
		"GET /api/things/{id}/look": object(`"font":{"anyOf":[{"type":"null"},` + partRef + `]},"name":` + textShape +
			`,"revision":` + textShape),
		"GET /api/things/{id}/hidden": `{"answers":{"200":{"properties":{"revision":` + textShape + `},"type":"object"}},"gaps":["answer"]}`,
		"GET /api/things/{id}/next":   object(`"next":{"anyOf":[{"type":"null"},` + countShape + `]}`),
	}
}

// A form whose answer or parameters cannot be told is a gap, which the description refuses.
func TestAFormThatCannotBeReadIsAGap(t *testing.T) {
	d, err := apishape.Read(".", "./testdata/sample", nil)
	if err != nil {
		t.Fatal(err)
	}
	for route, want := range map[string]string{
		"GET /api/things/{id}/keys":     apishape.GapAnswer,
		"GET /api/things/{id}/function": apishape.GapQuery,
		"GET /api/things/{id}/headers":  apishape.GapAnswer,
		"POST /api/things/{id}/held":    apishape.GapBody,
	} {
		if d.Routes[route] == nil || !slices.Equal(d.Routes[route].Gaps, []string{want}) {
			t.Errorf("%s: want the gap %s, got %+v", route, want, d.Routes[route])
		}
	}
}
