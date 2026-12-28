// SPDX-License-Identifier: Apache-2.0

// Package assistants is the authorization server through which the app of an assistant connects
// to Kenwerk over OAuth 2.1 (spec 096, wave MC4b): the apps that may connect, the consent of a
// person, and the connections (grants) with their codes and tokens. The protocol is the library
// authelia.com/provider/oauth2 under its OAuth 2.1 profile: PKCE with S256 only, single-use
// codes, refresh tokens that rotate and end their whole connection when one comes back, RFC 8707
// resource indicators and RFC 9207 iss. This package keeps the state in PostgreSQL and decides
// what a connection may do; the library decides the protocol.
//
// A grant is a credential with limits like a token made For an assistant: the person, the scopes
// and the spaces they approved. Its access tokens work only at /mcp, and every request through
// them meets the rules of the API unchanged.
package assistants

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"authelia.com/provider/oauth2"
	"authelia.com/provider/oauth2/compose"
	hoauth2 "authelia.com/provider/oauth2/handler/oauth2"
	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// The lifetimes of spec 096 (D14).
const (
	// AccessTokenLife is how long an access token works; the app refreshes it after that.
	AccessTokenLife = time.Hour
	// refreshUnused is how long a refresh token works unused: a connection unused this long stops
	// refreshing, and the person connects again.
	refreshUnused = 14 * 24 * time.Hour
	// codeLife is how long an authorization code may wait for its exchange.
	codeLife = time.Minute
	// maxGrantDays and maxAdminGrantDays bound how long a connection may last.
	maxGrantDays      = 90
	maxAdminGrantDays = 30
	// consentTicketLife is how long a consent screen may stay open before it must be reloaded.
	consentTicketLife = 10 * time.Minute
)

// tokenPrefix makes every code and token start with kenwerk_ and its kind (ac, at, rt), so a
// secret scanner finds a leaked one, as it finds a personal token.
const tokenPrefix = "kenwerk_%s_" //nolint:gosec // G101: the format of a prefix, no credential

// AccessTokenPrefix starts every access token of a connection.
const AccessTokenPrefix = "kenwerk_at_" //nolint:gosec // G101: a prefix, no credential

// Options are what the service needs.
type Options struct {
	Pool db.Pool
	// Origin is the public address of the instance: the issuer, and with /mcp the one resource.
	Origin string
	// TokenKey signs codes and tokens; every node has the same one (keys.AssistantTokenKey).
	TokenKey []byte
	Settings *settings.Service
	// Outward decides which addresses a published client document may be fetched from.
	Outward outward.Options
	// MetadataClient fetches published client documents. Left out, it is the outward client of
	// the instance; a test gives one that trusts its own TLS server.
	MetadataClient *http.Client
	Log            *slog.Logger
}

// Service is the authorization server.
type Service struct {
	pool     db.Pool
	origin   string
	resource string
	config   *oauth2.Config
	provider oauth2.Provider
	strategy *hoauth2.HMACCoreStrategy
	store    *store
	settings *settings.Service
	ticket   []byte
	log      *slog.Logger
	// rests says whether a person's credentials rest, as identity rules (spec 117, D7).
	rests func(context.Context, uuid.UUID) (bool, error)
}

// RestWith sets the rule that lets a person's connections rest, such as one of an account of
// the identity provider that has not signed in through it for a while (spec 117, D7).
func (s *Service) RestWith(rests func(context.Context, uuid.UUID) (bool, error)) { s.rests = rests }

// NewService builds the authorization server on the OAuth 2.1 profile of the library. A
// configuration that falls short of the profile is a programmer's error and stops the start.
func NewService(o Options) (*Service, error) {
	if len(o.TokenKey) < 32 {
		return nil, errors.New("assistants: the token key needs 32 bytes")
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	s := &Service{pool: o.Pool, origin: o.Origin, resource: o.Origin + MCPPath, settings: o.Settings,
		ticket: derive(o.TokenKey, "consent ticket"), log: o.Log}
	s.store = &store{pool: o.Pool, resource: s.resource}
	s.config = newConfig(o)
	s.store.config = s.config
	s.strategy = hoauth2.NewHMACCoreStrategy(s.config, tokenPrefix)
	s.provider = compose.Compose(s.config, s.store, s.strategy,
		compose.OAuth2AuthorizeExplicitFactory,
		compose.OAuth2RefreshTokenGrantFactory,
		compose.OAuth2PKCEFactory,
		compose.OAuth2TokenRevocationFactory,
	)
	// After Compose: the resolver checks a published document against what the composed
	// handlers support.
	resolver, err := s.metadataResolver(o)
	if err != nil {
		return nil, err
	}
	s.config.ClientIDMetadataDocumentResolver = resolver
	if err := compose.ValidateOAuth21Profile(context.Background(), s.config); err != nil {
		return nil, err
	}
	return s, nil
}

// newConfig is the configuration of the library: the lifetimes of spec 096, exact matching of
// scopes, audiences and the one resource, public apps that prove themselves with PKCE, and the
// OAuth 2.1 profile.
func newConfig(o Options) *oauth2.Config {
	config := &oauth2.Config{
		Issuer:                o.Origin,
		AccessTokenLifespan:   AccessTokenLife,
		RefreshTokenLifespan:  refreshUnused,
		AuthorizeCodeLifespan: codeLife,
		GlobalSecret:          derive(o.TokenKey, "token signatures"),
		ScopeStrategy:         oauth2.ExactScopeStrategy,
		AudienceStrategy:      oauth2.ExactAudienceStrategy,
		ResourceStrategy:      oauth2.ExactResourceStrategy,
		// Every connection gets a refresh token: the person chose how long it lasts.
		RefreshTokenScopes:       []string{},
		RedirectSecureChecker:    secureRedirect,
		TokenEndpointAuthMethods: []string{authMethodNone},
		EndpointURLs: oauth2.EndpointURLs{
			Authorization: o.Origin + AuthorizePath,
			Token:         o.Origin + TokenPath,
			Revocation:    o.Origin + RevokePath,
		},
	}
	compose.ApplyOAuth21Profile(config)
	// The profile caps a rotated refresh token at the life of the first one, 14 days here. The
	// end of a connection is the date the person chose instead, set at consent as the deadline of
	// its session, which the library holds every token to.
	config.RefreshTokenMaximumLifespan = maxGrantDays * 24 * time.Hour
	return config
}

// The addresses of the authorization server and of the one resource it issues tokens for.
const (
	MCPPath       = "/mcp"
	AuthorizePath = "/oauth/authorize"
	TokenPath     = "/oauth/token" //nolint:gosec // G101: an address, no credential
	RevokePath    = "/oauth/revoke"
)

// authMethodNone is how every app authenticates at the token endpoint: it is a public client,
// which proves itself with PKCE.
const authMethodNone = "none"

// Resource is the one resource a connection's tokens work for: the instance's /mcp.
func (s *Service) Resource() string { return s.resource }

// secureRedirect lets a redirect address through only over https, or over http to the computer
// the app runs on, as the MCP specification asks, and never one that names a user, which could
// pass for the host in front of a person.
func secureRedirect(_ context.Context, u *url.URL) bool {
	return u.User == nil && (u.Scheme == "https" || (u.Scheme == "http" && oauth2.IsLocalhost(u)))
}
