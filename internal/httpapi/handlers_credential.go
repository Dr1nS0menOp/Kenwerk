// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"

	"github.com/google/uuid"
)

// credentialView is what a credential learns about itself: never its secret, and nothing it
// does not hold already.
type credentialView struct {
	// Kind is "token" for a personal access token and "session" for a browser session.
	Kind string `json:"kind"`
	// Scopes are the names the credential holds, with the words of an older token as their bundles.
	Scopes []string `json:"scopes"`
	// Granular are the granular scopes it reaches, and Style says how it was made (spec 129, D8).
	Granular []string `json:"granular"`
	Style    string   `json:"style,omitempty"`
	// Spaces limits the token to these spaces; null is every space its person may see.
	Spaces    []uuid.UUID `json:"spaces"`
	Assistant bool        `json:"assistant"`
	// Parts are the experimental parts that are on and have tools, so kenwerk mcp may offer those. Only
	// an assistant's credential is told them, and no other part that is on.
	Parts []string `json:"parts,omitempty"`
}

// handleMyCredential tells a credential what it holds, so a client such as kenwerk mcp offers
// only the tools it can use (spec 096, AC-13). Every credential reaches it (scope:any); it
// reads nothing from the database but the instance's rules for assistants: on a read-only instance an
// assistant's credential is told only the scopes that read, and it is told which parts with tools are on.
func (s *Server) handleMyCredential(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	if !p.ViaToken {
		writeJSON(w, http.StatusOK, credentialView{Kind: "session", Scopes: []string{}, Granular: []string{}})
		return
	}
	scopes, granular := p.Scopes, p.Granted().Names()
	var parts []string
	if p.Assistant {
		rules, err := s.assistantRules(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		scopes, granular = scopesInMode(scopes, rules.mode), scopesInMode(granular, rules.mode)
		parts = s.catalogue.PartsNamed(rules.parts)
	}
	if scopes == nil {
		scopes = []string{}
	}
	writeJSON(w, http.StatusOK, credentialView{Kind: "token", Scopes: scopes, Granular: granular, Style: p.ScopeStyle(),
		Spaces: p.Spaces, Assistant: p.Assistant, Parts: parts})
}
