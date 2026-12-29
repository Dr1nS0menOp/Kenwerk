// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"io"
	"net/http"
	"slices"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/mcp"
)

// mcpScopesHeld refuses a message that calls a tool or reads a resource whose scopes the
// credential lacks, naming every scope it needs in one challenge, so an app that asks for exactly
// those can then make the call (spec 129, section 8 and D63). The server of the message offers no
// such tool, so without this the client would only learn that the tool is unknown. It answers the
// request when it refuses, and leaves the body for the server to read when it does not.
func (s *Server) mcpScopesHeld(w http.ResponseWriter, r *http.Request, p *identity.Principal, c *mcp.Catalogue) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxMCPMessage+1))
	if err != nil {
		badBody(w, err)
		return false
	}
	// A message over the limit is the server's to refuse, with all of it back in place.
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(raw), r.Body))
	if len(raw) > maxMCPMessage {
		return true
	}
	demand, err := c.Demand(p.Granted(), raw)
	// What is no message, the server refuses in the words of the protocol.
	if err != nil || len(demand.Lacking) == 0 {
		return true
	}
	mode, err := s.assistantsMode(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	// A tool the instance's switch withholds is not worth asking scopes for.
	if len(scopesInMode(demand.Needed, mode)) < len(demand.Needed) {
		return true
	}
	// The refusal stands for the request the tool would have made, so it counts as one.
	call, access := standsFor(r, demand.Needed)
	if limit := s.overLimit(call, access, p); limit != "" {
		s.refuseRate(w, r, p, limit)
		return false
	}
	return s.refuseScopes(w, r, p, scopeRefusal{lacking: demand.Lacking, named: demand.Needed,
		parameter: s.deps.Assistants.ResourceMetadataParameter()})
}

// standsFor is the request and the access by which the limits count a call that needs these
// scopes: a call that only reads is a read though its message is posted, and one that deletes or
// shares counts as such.
func standsFor(r *http.Request, needed []string) (*http.Request, Access) {
	is := func(class identity.ScopeClass) func(string) bool {
		return func(scope string) bool { return identity.ScopeIs(scope, class) }
	}
	if i := slices.IndexFunc(needed, is(identity.ClassRisky)); i >= 0 {
		return r, Access{scope: needed[i]}
	}
	if slices.ContainsFunc(needed, is(identity.ClassChanges)) {
		return r, Access{scope: needed[0]}
	}
	read := r.Clone(r.Context())
	read.Method = http.MethodGet
	return read, Access{scope: needed[0]}
}
