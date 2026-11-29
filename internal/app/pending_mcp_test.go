// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"path"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Approvals through /mcp (spec 096, wave MC5, Test 4): call_api sends a route that asks, the
// server keeps it, the tool hands its address to the client as a URL-mode elicitation, and the
// call comes back with what the person approved.

// approvingMCPClient connects to /mcp with token at revision, and answers an elicitation by
// approving the action as the person would in the browser, when approve is set.
func (w pendingWorld) approvingMCPClient(token, revision string, approve bool) (*sdk.ClientSession, *[]string) {
	w.e.t.Helper()
	var urls []string
	opts := &sdk.ClientOptions{
		Capabilities: &sdk.ClientCapabilities{Elicitation: &sdk.ElicitationCapabilities{URL: &sdk.URLElicitationCapabilities{}}},
		ElicitationHandler: func(_ context.Context, req *sdk.ElicitRequest) (*sdk.ElicitResult, error) {
			urls = append(urls, req.Params.URL)
			if approve {
				if status, out := w.owner.approve(path.Base(req.Params.URL), map[string]any{"code": w.code()}); status != http.StatusOK {
					w.e.t.Errorf("the person's approval: %d %s", status, out)
				}
			}
			return &sdk.ElicitResult{Action: "accept"}, nil
		}}
	transport := &sdk.StreamableClientTransport{Endpoint: w.e.srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}},
		DisableStandaloneSSE: true, MaxRetries: -1}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, opts).Connect(context.Background(), transport,
		&sdk.ClientSessionOptions{ProtocolVersion: revision})
	if err != nil {
		w.e.t.Fatal(err)
	}
	w.e.t.Cleanup(func() { _ = cs.Close() })
	return cs, &urls
}

func toolText(res *sdk.CallToolResult) string {
	var out []string
	for _, c := range res.Content {
		if text, ok := c.(*sdk.TextContent); ok {
			out = append(out, text.Text)
		}
	}
	return strings.Join(out, "\n")
}

var featuresOffCall = map[string]any{"method": "PUT", "path": "/api/v1/admin/features",
	"body": map[string]any{"off": []string{"blog"}, "new_off": []string{}}, "reason": "The person asked to turn the blog off."}

func TestCallAPIOverMCPAsksForApprovalByURL(t *testing.T) {
	w := newPendingWorld(t)
	cs, urls := w.approvingMCPClient(w.token, "2026-07-28", true)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "call_api", Arguments: featuresOffCall})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || !strings.Contains(toolText(res), `"approved": true`) || !strings.Contains(toolText(res), `"status": 204`) {
		t.Fatalf("the call after approval: %v %s", res.IsError, toolText(res))
	}
	if len(*urls) != 1 || !strings.Contains((*urls)[0], "/pending/") || !w.blogOff() {
		t.Fatalf("the address asked for: %v, blog off %v", *urls, w.blogOff())
	}
	if n := w.e.count("SELECT count(*) FROM pending_actions WHERE reason = 'The person asked to turn the blog off.'"); n != 1 {
		t.Fatal("the assistant's reason was not kept for the page")
	}
}

func TestACallThatComesBackBeforeTheApprovalIsNotSentAgain(t *testing.T) {
	w := newPendingWorld(t)
	cs, _ := w.approvingMCPClient(w.token, "2026-07-28", false)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "call_api", Arguments: featuresOffCall})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || !strings.Contains(toolText(res), "has not decided yet") || !strings.Contains(toolText(res), "get_pending_action") {
		t.Fatalf("a call that came back before the approval: %v %s", res.IsError, toolText(res))
	}
	if n := w.e.pendingRows(); n != 1 {
		t.Fatalf("%d pending actions, want 1: the call came back and was sent again", n)
	}
}

// TestAClientWithoutURLModeGetsTheAddress (D56): the stateless /mcp cannot ask an older client
// from its side, so the address comes as a tool error, and get_pending_action tells what became
// of it.
func TestAClientWithoutURLModeGetsTheAddress(t *testing.T) {
	w := newPendingWorld(t)
	c := w.e.httpMCPClient(w.token)
	text, failed := c.call("call_api", featuresOffCall)
	if !failed || !strings.Contains(text, "Ask the person to open this address in Kenwerk: http") || !strings.Contains(text, "/pending/") {
		t.Fatalf("a client without URL mode: %v %s", failed, text)
	}
	var id string
	if err := w.e.app.Pool().QueryRow(t.Context(), "SELECT id FROM pending_actions").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if text, _ := c.call("get_pending_action", map[string]any{"pending_action_id": id}); !strings.Contains(text, "has not decided yet") {
		t.Fatalf("while it waits: %s", text)
	}
	w.owner.approve(id, map[string]any{"code": w.code()})
	if text, failed := c.call("get_pending_action", map[string]any{"pending_action_id": id}); failed || !strings.Contains(text, `"approved": true`) {
		t.Fatalf("once approved: %v %s", failed, text)
	}
}

func TestAnOlderRevisionGetsTheAddressToo(t *testing.T) {
	w := newPendingWorld(t)
	cs, urls := w.approvingMCPClient(w.token, "2025-11-25", true)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "call_api", Arguments: featuresOffCall})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(toolText(res), "/pending/") || len(*urls) != 0 {
		t.Fatalf("revision 2025-11-25: %v %s, asked %v", res.IsError, toolText(res), *urls)
	}
}

// TestDescribeAPIListsWhatAsks: the one table of the router tells describe_api which routes
// wait for approval, session-only changes of Administration among them (D44).
func TestDescribeAPIListsWhatAsks(t *testing.T) {
	w := newPendingWorld(t)
	c := w.e.httpMCPClient(w.token)
	text, failed := c.call("describe_api", map[string]any{"tag": "admin"})
	if failed || !strings.Contains(text, `"path": "/api/v1/admin/features"`) || !strings.Contains(text, `"asks": true`) {
		t.Fatalf("describe_api of admin: %v %.400s", failed, text)
	}
}
