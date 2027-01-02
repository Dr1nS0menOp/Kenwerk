// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// builtTool is a tool with what does not change from one message to the next: how the SDK lists it,
// and its input schema resolved for checking arguments. Both are read only once built, and the SDK
// itself keeps one resolved schema for calls that come in at the same time.
type builtTool struct {
	spec     toolSpec
	tool     *sdk.Tool
	resolved *jsonschema.Resolved
}

// Catalogue is every tool and resource with the scopes the route table gives their routes (spec
// 129, D60). It is built once and only read; a message picks what its credential may use from it,
// and builds only what belongs to the message (spec 122, PF2f, M8).
type Catalogue struct {
	tools []builtTool
	// pageScope and treeScope are the scopes of the two resources.
	pageScope, treeScope string
	// parsed is the one part that changes: the description as describe_api last read it. Every
	// ForParts copy shares it.
	parsed *parsedDescription
}

// The routes the two resources read.
const (
	pageResourceRoute = "GET /api/v1/pages/{id}"
	treeResourceRoute = "GET /api/v1/spaces/{id}/tree"
)

// NewCatalogue builds the catalogue. routeScope names the granular scope of a route pattern, as
// the router's table does (httpapi.RouteScope). A tool that calls a route without one is a
// mistake in the code, returned here so that nothing starts with it.
func NewCatalogue(routeScope func(pattern string) string) (*Catalogue, error) {
	return newCatalogue(allTools(), routeScope)
}

func newCatalogue(tools []toolSpec, routeScope func(pattern string) string) (*Catalogue, error) {
	c := &Catalogue{parsed: &parsedDescription{}}
	for _, t := range tools {
		// Without routes a tool would need no scope and be offered to every credential. Only
		// call_api names methods instead: it is offered by what a credential can change.
		if len(t.routes) == 0 && t.methods == nil {
			return nil, fmt.Errorf("tool %s: names neither routes nor methods", t.name)
		}
		scopes, err := scopesOf(t.routes, routeScope)
		if err != nil {
			return nil, fmt.Errorf("tool %s: %w", t.name, err)
		}
		t.scopes = scopes
		resolved, err := t.schema().Resolve(nil)
		if err != nil {
			return nil, fmt.Errorf("tool %s: %w", t.name, err)
		}
		c.tools = append(c.tools, builtTool{spec: t, tool: t.sdkTool(), resolved: resolved})
	}
	for _, r := range []struct {
		route string
		scope *string
	}{{pageResourceRoute, &c.pageScope}, {treeResourceRoute, &c.treeScope}} {
		scopes, err := scopesOf([]string{r.route}, routeScope)
		if err != nil {
			return nil, fmt.Errorf("resource: %w", err)
		}
		*r.scope = scopes[0]
	}
	return c, nil
}

// ForParts is the catalogue of an installation where the experimental parts in on are on: without the
// tools of the others, as if they did not exist.
func (c *Catalogue) ForParts(on []string) *Catalogue {
	there := *c
	there.tools = slices.DeleteFunc(slices.Clone(c.tools), func(t builtTool) bool {
		return t.spec.part != "" && !slices.Contains(on, t.spec.part)
	})
	return &there
}

// PartsNamed are those of the parts in on that a tool belongs to, which is all a client needs to know
// to leave the tools of the others out.
func (c *Catalogue) PartsNamed(on []string) []string {
	return slices.DeleteFunc(slices.Clone(on), func(part string) bool {
		return !slices.ContainsFunc(c.tools, func(t builtTool) bool { return t.spec.part == part })
	})
}

// scopesOf are the scopes of the routes, each once, the granular ones in the catalogue's order
// and after them the mark of a route every credential reaches.
func scopesOf(routes []string, routeScope func(pattern string) string) ([]string, error) {
	var named []string
	for _, pattern := range routes {
		scope := routeScope(pattern)
		if scope != identity.ScopeAny && !identity.IsGranularScope(scope) {
			return nil, fmt.Errorf("the route %q has no scope a credential can hold", pattern)
		}
		named = append(named, scope)
	}
	out := identity.GrantedScopes(named).Names()
	if slices.Contains(named, identity.ScopeAny) {
		out = append(out, identity.ScopeAny)
	}
	return out, nil
}

// Tools describes every tool, both forms of call_api included, for tests and documentation.
func (c *Catalogue) Tools() []ToolInfo {
	out := make([]ToolInfo, 0, len(c.tools))
	for _, t := range c.tools {
		out = append(out, t.spec.info())
	}
	return out
}

// offeredTools are the tools a credential holding scopes can use: those whose every scope it
// holds, and call_api in its read-only form when it can change nothing (AC-13).
func (c *Catalogue) offeredTools(scopes []string) []builtTool {
	held, changes := identity.GrantedScopes(scopes), canChange(scopes)
	var out []builtTool
	for _, t := range c.tools {
		if t.spec.offered(held, changes) {
			out = append(out, t)
		}
	}
	return out
}

// ToolsFor names the tools a credential holding scopes is offered.
func (c *Catalogue) ToolsFor(scopes []string) []string {
	var out []string
	for _, t := range c.offeredTools(scopes) {
		out = append(out, t.spec.name)
	}
	return out
}

// ResourcesFor names the resource templates a credential holding scopes is offered.
func (c *Catalogue) ResourcesFor(scopes []string) []string {
	held := identity.GrantedScopes(scopes)
	var out []string
	if held.Contains(c.pageScope) {
		out = append(out, pageResource)
	}
	if held.Contains(c.treeScope) {
		out = append(out, treeResource)
	}
	return out
}

// errNoMessage is a body that is not one message.
var errNoMessage = errors.New("mcp: not one message")

// readMessage takes the method of one message and the name of what it asks for: the tool of a
// call, the address of a resource read, "" for anything else. Keys match exactly, as the library
// that serves the message matches them: encoding/json would let "Name" stand in for "name" in a
// struct, so a message could show one tool here and call another. Only the field the method needs
// is decoded.
func readMessage(raw []byte) (method, named string, err error) {
	var message map[string]json.RawMessage
	if err := json.Unmarshal(raw, &message); err != nil {
		return "", "", err
	}
	if err := decodeKey(message, "method", &method); err != nil {
		return "", "", err
	}
	key := map[string]string{"tools/call": "name", "resources/read": "uri"}[method]
	if key == "" {
		return method, "", nil
	}
	var params map[string]json.RawMessage
	if err := decodeKey(message, "params", &params); err != nil {
		return "", "", err
	}
	if err := decodeKey(params, key, &named); err != nil {
		return "", "", err
	}
	return method, named, nil
}

// decodeKey decodes object[key] into out, and leaves out as it is when the key is not there.
func decodeKey(object map[string]json.RawMessage, key string, out any) error {
	raw, held := object[key]
	if !held {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Demand is what one message asks of a credential: every granular scope of the tool or the
// resource it names, and those of them the credential lacks, both in the catalogue's order.
type Demand struct {
	Needed, Lacking []string
}

// Demand reads the tool call or resource read in raw. It is empty for any other message, for a
// tool that does not exist and for call_api, which is offered in one of its forms to every
// credential.
func (c *Catalogue) Demand(held identity.ScopeSet, raw []byte) (Demand, error) {
	method, named, err := readMessage(raw)
	if err != nil {
		return Demand{}, fmt.Errorf("%w: %w", errNoMessage, err)
	}
	var needed []string
	switch method {
	case "tools/call":
		for _, t := range c.tools {
			if t.spec.name == named {
				needed = t.spec.needed()
			}
		}
	case "resources/read":
		if scope := c.resourceScope(named); scope != "" {
			needed = []string{scope}
		}
	}
	lacking := slices.DeleteFunc(slices.Clone(needed), held.Contains)
	return Demand{Needed: needed, Lacking: lacking}, nil
}

// resourceScope is the scope of the resource at uri, "" for an address that is none.
func (c *Catalogue) resourceScope(uri string) string {
	if strings.HasPrefix(uri, pageResourcePrefix) {
		return c.pageScope
	}
	if strings.HasPrefix(uri, spaceResourcePrefix) && strings.HasSuffix(uri, treeResourceSuffix) {
		return c.treeScope
	}
	return ""
}
