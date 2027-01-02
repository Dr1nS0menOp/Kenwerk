// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/kenwerk/kenwerk/internal/assistants"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// openAPIVersion is the version of the description, which grows with the API.
const openAPIVersion = "1.0.0"

var pathParameter = regexp.MustCompile(`\{([a-z]+)\}`)

func operation(method, path string, a Access, shape routeShape) map[string]any {
	parts := strings.Split(strings.TrimPrefix(path, "/api/v1/"), "/")
	parameters := []any{}
	for _, m := range pathParameter.FindAllStringSubmatch(path, -1) {
		parameters = append(parameters, map[string]any{"name": m[1], "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
	}
	op := map[string]any{
		"operationId": strings.ToLower(method) + " " + path,
		"tags":        []string{parts[0]},
		"parameters":  append(parameters, shape.queryParameters()...),
		"x-access":    a.String(),
		"responses":   shape.responses(),
	}
	if body := shape.requestBody(); body != nil {
		op["requestBody"] = body
	}
	if a.Scope() != "" {
		// The granular scope a token needs, and the classic scope it lies inside (spec 129);
		// GET /api/v1/scopes lists them, docs/api/README.md the old words.
		op["x-scope"] = a.Scope()
		op["x-classic-scope"] = a.ClassicScope()
	}
	if a.Asks() {
		// The route runs only when a person approves it (spec 096, wave MC5); describe_api reads it.
		op["x-ask"] = true
	}
	if a.AsksWhen() != "" {
		// Only some requests wait for a person: say which, for an assistant that calls the route.
		op["x-ask-when"] = a.AsksWhen()
	}
	return op
}

// describedPaths is the paths of the description. Its error names every route that has none.
func describedPaths(routes []Route, shapes apiShapes) (map[string]map[string]any, error) {
	paths := map[string]map[string]any{}
	var unknown []error
	for _, r := range routes {
		method, path, found := strings.Cut(r.Pattern, " ")
		if !found {
			continue // the static web app has no method
		}
		shape := shapes.Routes[r.Pattern]
		if len(shape.Gaps) > 0 {
			unknown = append(unknown, fmt.Errorf("the API description cannot tell the %v of %s", shape.Gaps, r.Pattern))
			continue
		}
		if !shape.described() {
			unknown = append(unknown, fmt.Errorf("the API description knows nothing of the answer of %s", r.Pattern))
			continue
		}
		if paths[path] == nil {
			paths[path] = map[string]any{}
		}
		paths[path][strings.ToLower(method)] = operation(method, path, r.Access, shape)
	}
	return paths, errors.Join(unknown...)
}

// appScheme is how an app of an assistant connects, with the words of every scope it may ask for
// (spec 129, section 12).
func appScheme() map[string]any {
	words := map[string]string{}
	for _, info := range identity.Catalogue() {
		if slices.Contains(assistants.OfferedScopes, info.Name) {
			words[info.Name] = info.Words
		}
	}
	return map[string]any{"type": "oauth2",
		"description": "An app of an assistant connects with a person's consent. Its access tokens work at /mcp only, not on the routes below /api/v1.",
		"flows": map[string]any{"authorizationCode": map[string]any{"authorizationUrl": assistants.AuthorizePath,
			"tokenUrl": assistants.TokenPath, "refreshUrl": assistants.TokenPath, "scopes": words}}}
}

// OpenAPI describes the API from the route table, so no route can go missing and no
// entry can outlive its route (spec 015, D19). What a route takes and answers comes from its
// handler; a route of which nothing is known is an error, which a test finds.
func OpenAPI(routes []Route) ([]byte, error) {
	shapes, err := readShapes()
	if err != nil {
		return nil, err
	}
	paths, err := describedPaths(routes, shapes)
	if err != nil {
		return nil, err
	}
	raw, err := json.MarshalIndent(map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{"title": "Kenwerk API", "version": openAPIVersion,
			"description": "See docs/api/README.md for what stays stable."},
		"servers": []any{map[string]any{"url": "/"}},
		"components": map[string]any{"schemas": shapes.Schemas, "securitySchemes": map[string]any{
			"token":   map[string]any{"type": "http", "scheme": "bearer"},
			"session": map[string]any{"type": "apiKey", "in": "cookie", "name": "kenwerk_session"},
			"app":     appScheme()}},
		"paths": paths,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	raw, err := OpenAPI(s.Routes())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(raw); err != nil {
		s.deps.Log.Error("writing the API description failed", "error", err, "request_id", RequestIDFrom(r.Context()))
	}
}
