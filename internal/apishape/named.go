// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"errors"
	"fmt"
	"go/types"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Named names the types of a body or an answer that a handler hands on without naming them, such as
// what a function wired in at start gives as any. Each type is written as its import path, a dot and
// its name; with more than one, the value is one of them.
type Named struct {
	Body []string
	// Status is the status of the answer, 200 when it is not given.
	Status int
	Answer []string
}

const (
	module   = "github.com/kenwerk/kenwerk/"
	appPkg   = module + "internal/app."
	settings = module + "internal/settings."
)

// APINamed are the routes of the API whose types the handlers do not show.
func APINamed() map[string]Named {
	var sections []string
	for _, name := range []string{"General", "Features", "Access", "Retention", "Look", "Backups", "Health", "Assistants", "Login"} {
		sections = append(sections, settings+name)
	}
	login := []string{settings + "Login"}
	answers := func(name string) Named { return Named{Answer: []string{appPkg + name}} }
	return map[string]Named{
		"GET /api/v1/admin/audit-overview":               answers("AuditArea"),
		"GET /api/v1/admin/cryptography":                 answers("CryptographyPage"),
		"GET /api/v1/admin/events":                       answers("EventsState"),
		"GET /api/v1/admin/log-level":                    answers("LogLevelArea"),
		"GET /api/v1/admin/office-editor/state":          answers("OfficeEditorState"),
		"GET /api/v1/admin/upgrades":                     answers("Upgrades"),
		"GET /api/v1/admin/virus-scanner":                answers("VirusScannerView"),
		"GET /api/v1/admin/workers":                      answers("WorkersArea"),
		"GET /api/v1/admin/settings/{section}":           {Answer: sections},
		"PUT /api/v1/admin/settings/{section}":           {Body: sections, Answer: sections},
		"PUT /api/v1/admin/settings/{section}/confirmed": {Answer: sections},
		"PUT /api/v1/admin/settings/login":               {Body: login, Answer: login},
	}
}

// packagesOf lists the packages the named types are in.
func packagesOf(named map[string]Named) []string {
	found := map[string]bool{}
	for _, n := range named {
		for _, ref := range append(slices.Clone(n.Body), n.Answer...) {
			found[ref[:strings.LastIndex(ref, ".")]] = true
		}
	}
	return slices.Sorted(maps.Keys(found))
}

// name fills in the named types. Its error names every entry that is for no route, that says what
// the handler already shows, or that names no type.
func (c *code) name(s *schemas, named map[string]Named, routes map[string]*Route) error {
	var problems []error
	for _, pattern := range slices.Sorted(maps.Keys(named)) {
		route := routes[pattern]
		if route == nil {
			problems = append(problems, fmt.Errorf("%s is named by hand and is no route", pattern))
			continue
		}
		if err := c.fill(s, named[pattern], route); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", pattern, err))
		}
	}
	return errors.Join(problems...)
}

var errShown = errors.New("the handler shows this itself: take it out of the named types")

func (c *code) fill(s *schemas, n Named, route *Route) error {
	if len(n.Body) > 0 {
		if !saysNothing(route.Body) && route.Body != nil {
			return errShown
		}
		body, err := c.oneOf(s, n.Body)
		if err != nil {
			return err
		}
		route.Body, route.OtherBody = body, jsonBody
		route.closeGap(GapBody)
	}
	if len(n.Answer) == 0 {
		return nil
	}
	return c.fillAnswer(s, n, route)
}

func (c *code) fillAnswer(s *schemas, n Named, route *Route) error {
	status := strconv.Itoa(max(n.Status, http.StatusOK))
	if had, ok := route.Answers[status]; ok && !saysNothing(had) && !slices.Contains(route.Gaps, GapAnswer) {
		return errShown
	}
	answer, err := c.oneOf(s, n.Answer)
	route.Answers[status] = answer
	route.closeGap(GapAnswer)
	return err
}

// oneOf is the schema of a value that has one of the types.
func (c *code) oneOf(s *schemas, refs []string) (Schema, error) {
	var out Schema
	for _, ref := range refs {
		t, err := c.lookup(ref)
		if err != nil {
			return nil, err
		}
		schema, err := s.of(t)
		if err != nil {
			return nil, err
		}
		out = either(out, schema)
	}
	return out, nil
}

func (c *code) lookup(ref string) (types.Type, error) {
	dot := strings.LastIndex(ref, ".")
	pkg, err := c.packageAt(ref[:dot])
	if err != nil {
		return nil, err
	}
	found, ok := pkg.Scope().Lookup(ref[dot+1:]).(*types.TypeName)
	if !ok {
		return nil, fmt.Errorf("there is no type %s", ref)
	}
	return found.Type(), nil
}

// packageAt gives the checked package itself for its own path: imported again, its types would be
// others than those the handlers use.
func (c *code) packageAt(path string) (*types.Package, error) {
	if path == c.pkg.Path() {
		return c.pkg, nil
	}
	pkg, err := c.imports.Import(path)
	if err != nil {
		return nil, fmt.Errorf("import %s: %w", path, err)
	}
	return pkg, nil
}

// saysNothing reports whether a schema leaves open what the value is.
func saysNothing(schema Schema) bool {
	if schema == nil {
		return false
	}
	if len(schema) == 0 {
		return true
	}
	if members, ok := schema["anyOf"].([]Schema); ok {
		return slices.ContainsFunc(members, saysNothing)
	}
	switch schema["type"] {
	case "object":
		values, open := schema["additionalProperties"].(Schema)
		return open && saysNothing(values)
	case "array":
		items, _ := schema["items"].(Schema)
		return saysNothing(items)
	}
	return false
}
