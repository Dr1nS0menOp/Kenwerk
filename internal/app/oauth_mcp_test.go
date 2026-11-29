// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/kenwerk/kenwerk/internal/audit"
)

// TestAnMCPClientConnectsThroughOAuth: the official Go SDK's client finds the authorization
// server from the challenge of /mcp, runs the code flow with PKCE, resource and iss through the
// consent screen of a signed-in person, and reads a page as that person, the audit naming the
// connection and its app (spec 096, MC4b).
func TestAnMCPClientConnectsThroughOAuth(t *testing.T) {
	e := newEnv(t)
	w := e.twoSpaces()
	app := e.registerApp(admin(e))
	consented := 0
	c := e.oauthMCPClient(app.clientID, func(query string) url.Values {
		consented++
		return answer(t, decide(w.owner, query, true, []string{"content:read"}, []string{w.inside}))
	})
	if text, failed := c.call("get_page", map[string]any{"page_id": w.pageIn}); failed || !strings.Contains(text, "findme") {
		t.Fatalf("get_page through the connection: %v %s", failed, text)
	}
	if text, failed := c.call("get_page", map[string]any{"page_id": w.pageOut}); !failed || strings.Contains(text, "findme") {
		t.Fatalf("get_page outside the connection's space: %v %s", failed, text)
	}
	if consented != 1 {
		t.Fatalf("the person was asked %d times", consented)
	}
	e.anEventNamesTheConnection(app.clientID)
}

// oauthMCPClient connects the SDK's MCP client to /mcp through OAuth as a pre-registered app;
// consent answers the consent screen of the query the client sends the browser to. The public
// address of the instance is http://localhost, so every connection goes to the test server.
func (e *env) oauthMCPClient(clientID string, consent func(query string) url.Values) *mcpClient {
	e.t.Helper()
	addr := e.srv.Listener.Addr().String()
	reach := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}}
	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		PreregisteredClient: &oauthex.ClientCredentials{ClientID: clientID},
		RedirectURL:         appRedirect,
		Client:              reach,
		AuthorizationCodeFetcher: func(_ context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			u, err := url.Parse(args.URL)
			if err != nil {
				return nil, err
			}
			back := consent(u.RawQuery)
			return &auth.AuthorizationResult{Code: back.Get("code"), State: back.Get("state"), Iss: back.Get("iss")}, nil
		},
	})
	if err != nil {
		e.t.Fatal(err)
	}
	transport := &sdk.StreamableClientTransport{Endpoint: mcpResource, HTTPClient: reach, OAuthHandler: handler,
		DisableStandaloneSSE: true, MaxRetries: -1}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), transport, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = cs.Close() })
	return &mcpClient{e: e, cs: cs}
}

// anEventNamesTheConnection checks that the use of a connection is audited with the
// connection and its app (AC-10).
func (e *env) anEventNamesTheConnection(clientID string) {
	e.t.Helper()
	events, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: "assistant.grant_used", Limit: 10})
	if err != nil {
		e.t.Fatal(err)
	}
	if !slices.ContainsFunc(events, func(ev audit.Stored) bool {
		return ev.Via != nil && ev.Via.Kind == audit.ViaGrant && ev.Via.ClientID == clientID && ev.Via.ClientName == "Test assistant"
	}) {
		e.t.Fatalf("no event names the connection: %+v", events)
	}
}
