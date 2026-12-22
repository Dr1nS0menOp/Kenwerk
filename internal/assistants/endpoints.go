// SPDX-License-Identifier: Apache-2.0

package assistants

import (
	"errors"
	"net/http"
	"strings"

	"authelia.com/provider/oauth2"
)

// ServeToken is the token endpoint: a code with its PKCE verifier, or a refresh token, for an
// access token and a new refresh token. The library writes the answer, in the words of the
// protocol; a token is only ever in this answer.
func (s *Service) ServeToken(w http.ResponseWriter, r *http.Request) {
	ctx := withReuseNote(r.Context())
	session := &oauth2.DefaultSession{}
	ar, err := s.provider.NewAccessRequest(ctx, r, session)
	if err != nil {
		s.noteServerError(err)
		s.provider.WriteAccessError(ctx, w, ar, err)
		return
	}
	response, err := s.provider.NewAccessResponse(ctx, ar)
	if err != nil {
		s.noteServerError(err)
		s.provider.WriteAccessError(ctx, w, ar, err)
		return
	}
	s.provider.WriteAccessResponse(ctx, w, ar, response)
}

// ServeRevoke is the revocation endpoint (RFC 7009): an app ends a token, and with it the
// whole connection. It answers 200 whether or not the token existed, as the RFC asks.
func (s *Service) ServeRevoke(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	err := s.provider.NewRevocationRequest(ctx, r)
	s.noteServerError(err)
	s.provider.WriteRevocationResponse(ctx, w, err)
}

// noteServerError logs what went wrong inside, never what the request carried: the library's
// own error code and the cause, which names no token.
func (s *Service) noteServerError(err error) {
	if err == nil {
		return
	}
	rfc := oauth2.ErrorToRFC6749Error(err)
	if rfc.ErrorField != oauth2.ErrServerError.ErrorField && !errors.Is(err, oauth2.ErrServerError) {
		return
	}
	s.log.Error("the authorization server for assistants failed", "error", rfc.ErrorField, "cause", rfc.DebugField)
}

// AuthorizationServerMetadata is the document of RFC 8414. It is written here from the
// library's configuration, because the library builds it only for an https issuer, and an
// instance on one computer runs on http://localhost. Dynamic client registration is not offered
// (D8); apps that publish their details are (CIMD).
type AuthorizationServerMetadata struct {
	Issuer                            string   `json:"issuer"`
	AuthorizationEndpoint             string   `json:"authorization_endpoint"`
	TokenEndpoint                     string   `json:"token_endpoint"`
	RevocationEndpoint                string   `json:"revocation_endpoint"`
	ScopesSupported                   []string `json:"scopes_supported"`
	ResponseTypesSupported            []string `json:"response_types_supported"`
	ResponseModesSupported            []string `json:"response_modes_supported"`
	GrantTypesSupported               []string `json:"grant_types_supported"`
	TokenEndpointAuthMethodsSupported []string `json:"token_endpoint_auth_methods_supported"`
	RevocationAuthMethodsSupported    []string `json:"revocation_endpoint_auth_methods_supported"`
	CodeChallengeMethodsSupported     []string `json:"code_challenge_methods_supported"`
	ClientIDMetadataDocumentSupported bool     `json:"client_id_metadata_document_supported"`
	IssParameterSupported             bool     `json:"authorization_response_iss_parameter_supported"`
}

// AuthorizationServerMetadata describes this authorization server.
func (s *Service) AuthorizationServerMetadata() AuthorizationServerMetadata {
	urls := s.config.EndpointURLs
	return AuthorizationServerMetadata{
		Issuer: s.origin, AuthorizationEndpoint: urls.Authorization, TokenEndpoint: urls.Token,
		RevocationEndpoint: urls.Revocation, ScopesSupported: OfferedScopes,
		ResponseTypesSupported: []string{"code"}, ResponseModesSupported: []string{"query"},
		GrantTypesSupported:               []string{"authorization_code", "refresh_token"},
		TokenEndpointAuthMethodsSupported: []string{authMethodNone}, RevocationAuthMethodsSupported: []string{authMethodNone},
		CodeChallengeMethodsSupported: []string{"S256"}, ClientIDMetadataDocumentSupported: true, IssParameterSupported: true,
	}
}

// ProtectedResourceMetadata is the document of RFC 9728 for /mcp.
type ProtectedResourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	ScopesSupported        []string `json:"scopes_supported"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
	ResourceName           string   `json:"resource_name"`
}

// ProtectedResourceMetadata describes /mcp as the resource of this authorization server.
func (s *Service) ProtectedResourceMetadata() ProtectedResourceMetadata {
	return ProtectedResourceMetadata{Resource: s.resource, AuthorizationServers: []string{s.origin},
		ScopesSupported: OfferedScopes, BearerMethodsSupported: []string{"header"}, ResourceName: "Kenwerk"}
}

// ProtectedResourceMetadataPath is where RFC 9728 puts the document of /mcp.
const ProtectedResourceMetadataPath = "/.well-known/oauth-protected-resource" + MCPPath

// ResourceMetadataParameter is the part of a challenge at /mcp that names where the document of
// the resource is (RFC 9728), with the comma before it.
func (s *Service) ResourceMetadataParameter() string {
	return `, resource_metadata="` + s.origin + ProtectedResourceMetadataPath + `"`
}

// Challenge is the WWW-Authenticate of a 401 at /mcp: where the document of the resource is, and
// the scopes of a read-only connection, which a client asks for first (spec 096).
func (s *Service) Challenge() string {
	return `Bearer resource_metadata="` + s.origin + ProtectedResourceMetadataPath + `", scope="` +
		strings.Join(proposedScopes, " ") + `"`
}
