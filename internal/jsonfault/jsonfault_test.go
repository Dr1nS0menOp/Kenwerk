// SPDX-License-Identifier: Apache-2.0

package jsonfault

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

type inner struct {
	Deep int `json:"deep"`
}

type shared struct {
	Common bool `json:"common"`
}

type outer struct {
	shared
	Name    string            `json:"name"`
	At      *time.Time        `json:"at"`
	Owner   uuid.UUID         `json:"owner"`
	Items   []inner           `json:"items"`
	Named   map[string]inner  `json:"named"`
	Raw     json.RawMessage   `json:"raw"`
	Picture []byte            `json:"picture"`
	Labels  map[string]string `json:"labels"`
	Ratio   float64           `json:"ratio"`
	Seats   uint              `json:"seats"`
	Hidden  string            `json:"-"`
}

// refusalOf decodes raw as a handler does and explains the failure.
func refusalOf(t *testing.T, raw string) *apperr.Error {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	var v outer
	err := dec.Decode(&v)
	if err == nil {
		t.Fatalf("%s is valid: %+v", raw, v)
	}
	return Explain([]byte(raw), err, reflect.TypeFor[outer]())
}

func TestAFaultNamesTheInnermostField(t *testing.T) {
	for raw, want := range map[string]apperr.FieldProblem{
		`{"name":7}`:                          {Field: "name", Problem: "wrong_type", Message: "must be text"},
		`{"common":"yes"}`:                    {Field: "common", Problem: "wrong_type", Message: "must be true or false"},
		`{"at":"tomorrow"}`:                   {Field: "at", Problem: "wrong_type", Message: "must be a date and time such as 2026-01-31T09:00:00Z"},
		`{"owner":"me"}`:                      {Field: "owner", Problem: "wrong_type", Message: "must be an id"},
		`{"items":{}}`:                        {Field: "items", Problem: "wrong_type", Message: "must be a list"},
		`{"items":[{"deep":1},{"deep":"x"}]}`: {Field: "items[1].deep", Problem: "wrong_type", Message: "must be a whole number"},
		`{"items":[{"deeper":1}]}`:            {Field: "items[0].deeper", Problem: "unknown_field", Message: "is an unknown field, the known ones are: deep"},
		`{"named":{"a":{"deep":1.5}}}`:        {Field: "named.a.deep", Problem: "wrong_type", Message: "must be a whole number"},
		`{"named":[]}`:                        {Field: "named", Problem: "wrong_type", Message: "must be an object"},
		`{"picture":"%"}`:                     {Field: "picture", Problem: "wrong_type", Message: "must be text in base64"},
		`{"ratio":"x"}`:                       {Field: "ratio", Problem: "wrong_type", Message: "must be a number"},
		`{"seats":-1}`:                        {Field: "seats", Problem: "wrong_type", Message: "must be a whole number of 0 or more"},
	} {
		got := refusalOf(t, raw)
		if got.Code != "bad_request" || !reflect.DeepEqual(got.Fields, []apperr.FieldProblem{want}) {
			t.Errorf("%s: %q %+v, want %+v", raw, got.Code, got.Fields, want)
		}
		if !strings.Contains(got.Message, want.Field+" "+want.Message) {
			t.Errorf("%s: the message leaves the field out: %s", raw, got.Message)
		}
	}
}

func TestAnUnknownFieldComesWithTheKnownOnes(t *testing.T) {
	got := refusalOf(t, `{"nam":"x"}`)
	if len(got.Fields) != 1 || got.Fields[0].Field != "nam" {
		t.Fatalf("the refusal: %+v", got)
	}
	_, known, _ := strings.Cut(got.Fields[0].Message, "are: ")
	if known != "at, common, items, labels, name, named, owner, picture, ratio, raw, seats" {
		t.Errorf("the known fields: %s", known)
	}
}

// What was sent may be a secret, also when it stands where a name belongs. Only an unknown name with
// the shape of a field name is repeated, because it is most likely a field spelled wrong.
func TestAFaultRepeatsNothingThatWasSent(t *testing.T) {
	const secret = "hunter2 is my password"
	for _, raw := range []string{
		`{"owner":"` + secret + `"}`,
		`{"` + secret + `":1}`,
		`{"labels":{"` + secret + `":1}}`,
		`{"name":"` + secret + `",}`,
		`{"name":"` + secret,
		`"` + secret + `"`,
	} {
		got := refusalOf(t, raw)
		if text := got.Message + mustJSON(t, got.Fields); strings.Contains(text, "hunter2") {
			t.Errorf("%s: the answer repeats it: %s", raw, text)
		}
	}
}

// A token has the shape of a field name, so only the place where it stands keeps it out of the
// answer: a value is never repeated.
func TestAFaultNeverRepeatsAValueThatLooksLikeAToken(t *testing.T) {
	const token = "kenwerk_aaaabbbbccccdddd"
	for _, raw := range []string{
		`{"owner":"` + token + `"}`,
		`{"at":"` + token + `"}`,
		`{"ratio":"` + token + `"}`,
		`{"picture":"` + token + `"}`,
		`{"items":"` + token + `"}`,
		`{"items":[{"deep":"` + token + `"}]}`,
		`{"labels":{"a":["` + token + `"]}}`,
		`{"secret":"` + token + `"}`,
		`{"name":"` + token + `",}`,
	} {
		got := refusalOf(t, raw)
		if text := got.Message + mustJSON(t, got.Fields); strings.Contains(text, token) {
			t.Errorf("%s: the answer repeats it: %s", raw, text)
		}
	}
}

// The sender chooses how much a body holds, also on a route without a login, so what comes after the
// last fault an answer names costs no search.
func TestTheSearchEndsAtTheLastFaultItNames(t *testing.T) {
	const many = 50 * maxFaults
	unknown := make([]string, many)
	for i := range unknown {
		unknown[i] = fmt.Sprintf(`"k%d":1`, i)
	}
	for name, raw := range map[string]string{
		"unknown members": `{` + strings.Join(unknown, ",") + `}`,
		"wrong items":     `[` + strings.TrimSuffix(strings.Repeat(`"x",`, many), ",") + `]`,
	} {
		at := place{t: reflect.TypeFor[outer]()}
		if raw[0] == '[' {
			at.t = reflect.TypeFor[[]int]()
		}
		var f faults
		f.look(at, json.RawMessage(raw))
		if len(f.found) != maxFaults || f.looked != maxFaults {
			t.Errorf("%s: %d faults after looking at %d, want %d of both", name, len(f.found), f.looked, maxFaults)
		}
	}
}

func TestTheFieldsOfAStructAreReadOnce(t *testing.T) {
	var f faults
	if first := f.fieldsOf(reflect.TypeFor[outer]()); first != f.fieldsOf(reflect.TypeFor[outer]()) {
		t.Error("the fields are read again for the same struct")
	}
}

func TestJSONThatDoesNotParseSaysWhere(t *testing.T) {
	for raw, want := range map[string]string{
		``:              "The request body is empty. Send a JSON object.",
		`{"name":"a"`:   "The request body is not valid JSON: it ends too early.",
		`{"name":"a",}`: "The request body is not valid JSON: it goes wrong at byte 13.",
		`[1]`:           "The request body must be a JSON object.",
		`"text"`:        "The request body must be a JSON object.",
	} {
		if got := refusalOf(t, raw); got.Message != want || len(got.Fields) != 0 {
			t.Errorf("%q: %s %+v", raw, got.Message, got.Fields)
		}
	}
}

func TestARefusalNamesAtMostTenFields(t *testing.T) {
	items := strings.TrimSuffix(strings.Repeat(`{"deep":"x"},`, maxFaults+5), ",")
	if got := refusalOf(t, `{"items":[`+items+`]}`); len(got.Fields) != maxFaults {
		t.Errorf("%d fields named", len(got.Fields))
	}
}

// Only the start of a large body is kept, and a cut body cannot be searched.
func TestACutBodyIsRefusedWithoutAField(t *testing.T) {
	const raw = `{"name":7}`
	var v outer
	err := json.Unmarshal([]byte(raw), &v)
	if got := Explain([]byte(raw[:5]), err, reflect.TypeFor[outer]()); got.Message != invalid || len(got.Fields) != 0 {
		t.Errorf("the refusal: %+v", got)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
