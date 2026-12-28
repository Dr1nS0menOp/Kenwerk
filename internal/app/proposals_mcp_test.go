// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// wantCall calls a tool that must succeed or fail as failed says, with an answer that holds the words.
func (c *mcpClient) wantCall(name string, arguments map[string]any, failed bool, words ...string) {
	c.e.t.Helper()
	text, got := c.call(name, arguments)
	missing := slices.DeleteFunc(words, func(word string) bool { return strings.Contains(text, word) })
	if got != failed || len(missing) > 0 {
		c.e.t.Fatalf("%s failed: %v, want %v, without %q in: %s", name, got, failed, missing, text)
	}
}

// pendingFor is the id of the request that an assistant made for a reason.
func (e *env) pendingFor(reason string) string {
	e.t.Helper()
	var id string
	if err := e.app.Pool().QueryRow(e.t.Context(), "SELECT id FROM pending_actions WHERE reason = $1", reason).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// Spec 105, wave SG6, section 5.4: an assistant reads the proposals of a page through /mcp, asks to
// decide on one, and hears what its person made of it.
func TestAnAssistantDecidesThroughMCPOnceItsPersonApproves(t *testing.T) {
	const asked, answered = "decide_proposals", "get_pending_action"
	p := sharedTwo(t)
	c := p.e.httpMCPClient(assistantToken(p.bruno, []string{"content:read", "content:write"}, ""))
	c.wantCall("list_proposals", map[string]any{"page_id": p.page, "state": "open"}, false, proposalID(1))
	c.wantCall("get_page_with_proposals", map[string]any{"page_id": p.page}, false, "word01", `"without_proposals": "Start.`, `"total": 2`)
	c.wantCall(asked, map[string]any{"page_id": p.page, "accept": []string{proposalID(1)}, "reason": "It reads better."}, true, "/pending/")
	p.wantState(proposalID(1), "open")
	id := p.e.pendingFor("It reads better.")
	if status, out := p.bruno.approve(id, map[string]any{}); status != http.StatusOK {
		t.Fatalf("approving: %d %s", status, out)
	}
	c.wantCall(answered, map[string]any{"pending_action_id": id}, false, `"accepted": 1`)
	p.wantState(proposalID(1), "accepted")
	p.wantState(proposalID(2), "open")
	// What it named is closed now, and the approved run says so.
	c.wantCall(asked, map[string]any{"page_id": p.page, "reject": []string{proposalID(1)}, "reason": "Changed my mind."}, true, "/pending/")
	id = p.e.pendingFor("Changed my mind.")
	p.bruno.approve(id, map[string]any{})
	c.wantCall(answered, map[string]any{"pending_action_id": id}, true, "proposal_closed")
}

func TestAssistantsAreOfferedTheToolsForProposalsOnlyWhileSuggestModeIsOn(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := e.team("SUG")
	token := assistantToken(owner, []string{"content:read", "content:write"}, "")
	tools := []string{"list_proposals", "get_page_with_proposals", "decide_proposals"}
	offered := func() []string {
		resp, out := e.postMCP(e.client(), toolsListBody, "Authorization", "Bearer "+token)
		if resp.StatusCode != http.StatusOK || !strings.Contains(out, `"create_page"`) {
			t.Fatalf("the list of tools: %d %s", resp.StatusCode, out)
		}
		return slices.DeleteFunc(slices.Clone(tools), func(name string) bool { return !strings.Contains(out, `"`+name+`"`) })
	}
	turn := func(on string) {
		e.sql(`UPDATE settings SET value = jsonb_set(value, '{on}', '` + on + `') WHERE key = 'experimental'`)
	}
	turn(`["whiteboards"]`)
	if got := offered(); len(got) != 0 {
		t.Errorf("while suggest mode is off %v are offered", got)
	}
	turn(`["whiteboards", "suggest_mode"]`)
	if got := offered(); !slices.Equal(got, tools) {
		t.Errorf("while suggest mode is on %v are offered", got)
	}
}
