// SPDX-License-Identifier: Apache-2.0

package apishape_test

import (
	"encoding/json"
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
		"GET /api/things/{id}/file":  `{"answers":{"200":{"contentMediaType":"text/csv; charset=utf-8","type":"string"}}}`,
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
