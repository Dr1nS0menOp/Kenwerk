// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// descriptionPath is the route of the API description, which describe_api reads.
const descriptionPath = "/api/v1/openapi.json"

// maxCallBody is the largest body call_api sends, as large as the largest document.
const maxCallBody = 6 << 20

// describeAPI lists the routes the connection may reach. It reads the description the server
// makes from its own route table, so it is never behind the server it talks to.
var describeAPI = toolSpec{name: "describe_api",
	description: "List the routes of the Kenwerk API this connection may reach with call_api, with the scope and rule of each. Without a tag it lists the tags and how many routes each has; with a tag, the routes of that tag with the names of what each takes; with a path, all that the routes at that path take and answer. Give a tag or a path, not both; a tag that has no route is refused.",
	routes:      []string{"GET " + descriptionPath}, run: runDescribe, plain: true,
	args: []arg{
		{name: "tag", kind: argText, place: inTool, about: "The first part of the path after /api/v1/, such as pages or spaces."},
		{name: "path", kind: argText, place: inTool, about: "The path of a route as the list of its tag gives it, such as /api/v1/pages/{id}."}}}

// callAPI runs any route of the API as an inner request, under its rules (spec 096). The never
// list is refused before anything is sent; a route of the approval class is sent, and waits for
// the person's approval in Kenwerk (wave MC5).
var callAPI = toolSpec{name: "call_api",
	description: "Call any route of the Kenwerk API that describe_api lists, as the person, under every rule the API has. Use a task tool where one exists. Sharing, access changes, deleting for good, exports and changes to the Administration wait for the person's approval in Kenwerk: the person gets an address to open, checks the request there and approves it with a fresh login. Signing, read confirmations and the person's own sign-in and credentials are never done by an assistant.",
	methods:     callMethods, run: runCallAPI, args: callArgs(callMethods)}

// callAPIReadOnly is call_api for a connection that can only read: it sends GET alone.
var callAPIReadOnly = toolSpec{name: "call_api",
	description: "Read any route of the Kenwerk API that describe_api lists, as the person, under every rule the API has. This connection can only read, so only GET is sent. Use a task tool where one exists.",
	methods:     readMethods, run: runCallAPIReadOnly, args: callArgs(readMethods)}

var (
	callMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	readMethods = []string{http.MethodGet}
)

func callArgs(methods []string) []arg {
	return []arg{
		{name: "method", kind: argText, place: inTool, required: true, about: "One of " + strings.Join(methods, ", ") + "."},
		{name: "path", kind: argText, place: inTool, required: true, about: "The path, such as /api/v1/pages/<id>, with the ids filled in and without a query."},
		{name: "query", kind: argObject, place: inTool, about: "The query parameters, each a string."},
		{name: "body", kind: argAny, place: inTool, about: "The JSON body, for POST, PUT and PATCH."},
		{name: "reason", kind: argText, place: inTool, about: "Why you make this call, in one line of at most 500 characters. A request that waits for approval shows it to the person as your words."},
	}
}

var errBadPath = errors.New("the path must start with /api/v1/, be clean, and hold no query, %, # or space")

// cleanAPIPath refuses a path that is not one plain route address, so what is classified is
// what the server routes.
func cleanAPIPath(p string) error {
	if !strings.HasPrefix(p, apiPrefix) || path.Clean(p) != p || strings.ContainsAny(p, "?#%\\ \t\r\n") {
		return errBadPath
	}
	return nil
}

var errWholeDescription = errors.New("the description of the whole API is too large to answer with: call describe_api, with a tag or a path")

// callablePath refuses a path that is not one plain route address, and the one whose answer is too
// large for a model.
func callablePath(method, p string) error {
	if method == http.MethodGet && p == descriptionPath {
		return errWholeDescription
	}
	return cleanAPIPath(p)
}

// callRequest checks one call of call_api and builds its request.
func callRequest(a args, methods []string) (Request, error) {
	method, p := strings.ToUpper(a.text("method")), a.text("path")
	if !slices.Contains(methods, method) {
		return Request{}, fmt.Errorf("the method must be one of %s", strings.Join(methods, ", "))
	}
	if err := callablePath(method, p); err != nil {
		return Request{}, err
	}
	if reach := Classify(method, p); reach.Class != ClassCallAPI {
		return Request{}, errors.New(reach.Reason)
	}
	req := Request{Method: method, Path: p, Query: url.Values{}, Reason: a.text("reason")}
	query, _ := a["query"].(map[string]any)
	for key, value := range query {
		req.Query.Set(key, queryValue(value))
	}
	if body, ok := a["body"]; ok && method != http.MethodGet {
		raw, err := json.Marshal(body)
		if err != nil {
			return Request{}, err
		}
		if len(raw) > maxCallBody {
			return Request{}, errors.New("the body is larger than 6 MB")
		}
		req.Body = raw
	}
	return req, nil
}

func runCall(ctx context.Context, s *session, a args, methods []string) (any, error) {
	req, err := callRequest(a, methods)
	if err != nil {
		return nil, err
	}
	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, err
	}
	return answerOf(resp)
}

func runCallAPI(ctx context.Context, s *session, a args) (any, error) {
	return runCall(ctx, s, a, callMethods)
}

func runCallAPIReadOnly(ctx context.Context, s *session, a args) (any, error) {
	return runCall(ctx, s, a, readMethods)
}

// apiRoute is one route as describe_api lists it. Asks says that the route waits for the
// person's approval in Kenwerk when this connection calls it.
type apiRoute struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Scope  string `json:"scope"`
	// ClassicScope is the classic scope the route's granular scope lies inside (spec 129).
	ClassicScope string `json:"classic_scope"`
	Rule         string `json:"rule"`
	Asks         bool   `json:"asks"`
	// AsksWhen says which requests of the route wait for approval, when only some of them do.
	AsksWhen string `json:"asks_when,omitempty"`
	// Query and Fields name the query parameters and the fields at the top of the JSON body.
	Query  []string `json:"query,omitempty"`
	Fields []string `json:"fields,omitempty"`
}

// reachable lists the routes this connection may call: its scopes hold the route's, a token may
// reach it, and call_api sends it.
func (d apiDescription) reachable(held []string) []apiRoute {
	var out []apiRoute
	for p, methods := range d.Paths {
		for method, op := range methods {
			r := apiRoute{Method: strings.ToUpper(method), Path: p, Scope: op.Scope, ClassicScope: op.ClassicScope, Rule: op.Access,
				Asks: op.Asks, AsksWhen: op.AsksWhen, Query: op.queryNames(), Fields: d.bodyNames(op)}
			if r.reachable(held) {
				out = append(out, r)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path+out[i].Method < out[j].Path+out[j].Method })
	return out
}

// reachable says whether a connection holding these scopes may call the route: a token reaches
// it, or it asks, which a session-only route does through the person's approval. held names
// classic and granular scopes alike, so the route's granular scope or its classic scope will do.
func (r apiRoute) reachable(held []string) bool {
	tokenMay := r.Asks || (!strings.HasPrefix(r.Rule, "session-only") && !strings.HasPrefix(r.Rule, "sensitive"))
	scopeHeld := r.Scope == identity.ScopeAny || slices.Contains(held, r.Scope) || slices.Contains(held, r.ClassicScope)
	return tokenMay && scopeHeld && Classify(r.Method, r.Path).Class == ClassCallAPI
}

func tagOf(p string) string {
	tag, _, _ := strings.Cut(strings.TrimPrefix(p, apiPrefix), "/")
	return tag
}

func runDescribe(ctx context.Context, s *session, a args) (any, error) {
	resp, err := s.do(ctx, Request{Method: http.MethodGet, Path: descriptionPath})
	if err != nil {
		return nil, err
	}
	description, err := s.parsed.of(resp.Body)
	if err != nil {
		return nil, err
	}
	routes := description.reachable(s.scopes)
	p, tag := a.text("path"), a.text("tag")
	switch {
	case p != "" && tag != "":
		return nil, errTagAndPath
	case p != "":
		return description.ofPath(routes, p)
	case tag != "":
		return ofTag(routes, tag)
	}
	return map[string]any{"tags": tagCounts(routes), "next": "Call describe_api with one of these tags to see its routes."}, nil
}

// tagCounts is how many routes each tag has.
func tagCounts(routes []apiRoute) map[string]int {
	tags := map[string]int{}
	for _, r := range routes {
		tags[tagOf(r.Path)]++
	}
	return tags
}

// ofTag lists the routes of one tag.
func ofTag(routes []apiRoute, tag string) (any, error) {
	var mine []apiRoute
	for _, r := range routes {
		if tagOf(r.Path) == tag {
			mine = append(mine, r)
		}
	}
	if len(mine) == 0 {
		return nil, fmt.Errorf("no route this connection may reach has the tag %q: the tags are %s",
			tag, strings.Join(slices.Sorted(maps.Keys(tagCounts(routes))), ", "))
	}
	return map[string]any{"tag": tag, "routes": mine,
		"next": "Call describe_api with the path of a route to see what it takes and answers."}, nil
}

var errTagAndPath = errors.New("give a tag or a path, not both")

var errNoSuchRoute = errors.New("no route this connection may reach has that path: give it as the list of its tag does, such as /api/v1/pages/{id}")

// ofPath tells all that is known of the routes at one path.
func (d apiDescription) ofPath(routes []apiRoute, p string) (any, error) {
	var shapes []shapeOf
	for _, r := range routes {
		if r.Path == p {
			shapes = append(shapes, d.shape(r, d.Paths[p][strings.ToLower(r.Method)]))
		}
	}
	if len(shapes) == 0 {
		return nil, errNoSuchRoute
	}
	parts, leftOut, err := d.parts(shapes, maxShapes)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"routes": shapes, "schemas": parts,
		"errors": `A failure answers {"error": {"code", "message"}}; a refused body also has "fields", each with what is wrong. ` +
			`A request that waits for the person answers 403 with the code approval_required and "pending_action".`}
	if len(leftOut) > 0 {
		out["left_out"] = leftOut
	}
	return out, nil
}
