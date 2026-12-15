// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"fmt"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// builtTool is a tool with what does not change from one message to the next: how the SDK lists it,
// and its input schema resolved for checking arguments. Both are read only once built, and the SDK
// itself keeps one resolved schema for calls that come in at the same time.
type builtTool struct {
	spec     toolSpec
	tool     *sdk.Tool
	resolved *jsonschema.Resolved
}

// builtCatalogue is every tool, built on first use and the same for every message and every token
// after that (spec 122, PF2f, M8). A message picks the tools its credential may use from it, and
// builds only what belongs to the message: the server and the handlers that hold its session. It is
// logically constant data, which is why it is a package variable.
var builtCatalogue = sync.OnceValues(func() ([]builtTool, error) {
	var out []builtTool
	for _, t := range allTools() {
		resolved, err := t.schema().Resolve(nil)
		if err != nil {
			return nil, fmt.Errorf("tool %s: %w", t.name, err)
		}
		out = append(out, builtTool{spec: t, tool: t.sdkTool(), resolved: resolved})
	}
	return out, nil
})

// offeredTools are the built tools a credential holding scopes can use.
func offeredTools(scopes []string) ([]builtTool, error) {
	all, err := builtCatalogue()
	if err != nil {
		return nil, err
	}
	changes := canChange(scopes)
	var out []builtTool
	for _, t := range all {
		if t.spec.offered(scopes, changes) {
			out = append(out, t)
		}
	}
	return out, nil
}
