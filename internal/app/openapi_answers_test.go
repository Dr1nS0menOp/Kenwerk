// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// described is what the API description says of the value of an answer.
type described struct {
	Ref        string                     `json:"$ref"`
	AnyOf      []described                `json:"anyOf"`
	Properties map[string]json.RawMessage `json:"properties"`
}

type answersDescription struct {
	Paths map[string]map[string]struct {
		Responses map[string]struct {
			Content map[string]struct{ Schema described }
		}
	}
	Components struct{ Schemas map[string]described }
}

// shapesOf lists the objects an answer may be.
func (d answersDescription) shapesOf(s described) []described {
	if s.Ref != "" {
		return d.shapesOf(d.Components.Schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")])
	}
	if len(s.AnyOf) == 0 {
		return []described{s}
	}
	var out []described
	for _, member := range s.AnyOf {
		out = append(out, d.shapesOf(member)...)
	}
	return out
}

// unnamed gives the members of an answer that no shape of the route names, the fewest over its shapes.
func (d answersDescription) unnamed(route string, answer map[string]any) []string {
	shapes := d.shapesOf(d.Paths[route]["get"].Responses["200"].Content["application/json"].Schema)
	var fewest []string
	for i, shape := range shapes {
		missing := missingFrom(shape, answer)
		if i == 0 || len(missing) < len(fewest) {
			fewest = missing
		}
	}
	return fewest
}

func missingFrom(shape described, answer map[string]any) []string {
	var out []string
	for name := range answer {
		if _, ok := shape.Properties[name]; !ok {
			out = append(out, name)
		}
	}
	return out
}

func readAnswersDescription(t *testing.T) answersDescription {
	t.Helper()
	raw, err := os.ReadFile("../../docs/api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var d answersDescription
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// anAdministrator is a new installation's administrator, signed in.
func anAdministrator(t *testing.T) *user {
	t.Helper()
	e := newEnv(t)
	e.createUser("admin@example.com", identity.AllGlobalPermissions...)
	return e.admin()
}

// The types of these answers are named by hand, as their handlers hand them on without naming them.
// So the answers themselves are held against the description.
func TestTheAnswersNamedByHandAreThoseTheServerGives(t *testing.T) {
	d := readAnswersDescription(t)
	admin := anAdministrator(t)
	routes := map[string]string{
		"/api/v1/admin/audit-overview": "", "/api/v1/admin/cryptography": "", "/api/v1/admin/events": "",
		"/api/v1/admin/log-level": "", "/api/v1/admin/office-editor/state": "", "/api/v1/admin/system": "",
		"/api/v1/admin/upgrades": "", "/api/v1/admin/workers": "",
	}
	for _, section := range []string{"general", "features", "access", "retention", "look", "backups", "health", "assistants", "login"} {
		routes["/api/v1/admin/settings/"+section] = "/api/v1/admin/settings/{section}"
	}
	for path, route := range routes {
		if route == "" {
			route = path
		}
		var answer map[string]any
		if err := json.Unmarshal([]byte(admin.want(200, "GET", path, nil)), &answer); err != nil {
			t.Fatal(err)
		}
		if len(answer) == 0 {
			t.Errorf("%s answers nothing to compare", path)
		}
		if missing := d.unnamed(route, answer); len(missing) > 0 {
			t.Errorf("%s answers %v, which the description does not name", path, missing)
		}
	}
}

// The state of the system is a map in the application, written out by hand in the description: both
// hold the same members.
func TestTheStateOfTheSystemHoldsTheMembersDescribed(t *testing.T) {
	d := readAnswersDescription(t)
	var answer map[string]any
	if err := json.Unmarshal([]byte(anAdministrator(t).want(200, "GET", "/api/v1/admin/system", nil)), &answer); err != nil {
		t.Fatal(err)
	}
	shape := d.shapesOf(d.Paths["/api/v1/admin/system"]["get"].Responses["200"].Content["application/json"].Schema)[0]
	for name := range shape.Properties {
		if _, ok := answer[name]; !ok {
			t.Errorf("%s is described and not answered", name)
		}
	}
	if len(answer) != len(shape.Properties) {
		t.Errorf("%d members answered, %d described", len(answer), len(shape.Properties))
	}
}
