// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Spec 105, wave SG6, section 5.4: an assistant reads the proposals of a page through /mcp, asks to
// decide on one, and hears what its person made of it.
func TestAnAssistantDecidesThroughMCPOnceItsPersonApproves(t *testing.T) {
	p := sharedTwo(t)
	c := p.e.httpMCPClient(assistantToken(p.bruno, []string{"content:read", "content:write"}, ""))
	if text, failed := c.call("list_proposals", map[string]any{"page_id": p.page, "state": "open"}); failed || !strings.Contains(text, proposalID(1)) {
		t.Fatalf("list_proposals: %s", text)
	}
	text, failed := c.call("get_page_with_proposals", map[string]any{"page_id": p.page})
	if failed || !strings.Contains(text, "word01") || !strings.Contains(text, `"without_proposals": "Start.`) || !strings.Contains(text, `"total": 2`) {
		t.Fatalf("get_page_with_proposals: %s", text)
	}
	text, failed = c.call("decide_proposals", map[string]any{"page_id": p.page, "accept": []string{proposalID(1)}, "reason": "It reads better."})
	if !failed || !strings.Contains(text, "/pending/") {
		t.Fatalf("decide_proposals: %v %s", failed, text)
	}
	p.wantState(proposalID(1), "open")
	var id string
	if err := p.e.app.Pool().QueryRow(t.Context(), "SELECT id FROM pending_actions WHERE reason = 'It reads better.'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if status, out := p.bruno.approve(id, map[string]any{}); status != http.StatusOK {
		t.Fatalf("approving: %d %s", status, out)
	}
	if text, failed := c.call("get_pending_action", map[string]any{"pending_action_id": id}); failed || !strings.Contains(text, `"accepted": 1`) {
		t.Fatalf("the outcome: %v %s", failed, text)
	}
	p.wantState(proposalID(1), "accepted")
	p.wantState(proposalID(2), "open")
	// What it named is closed now, and the approved run says so.
	if text, failed = c.call("decide_proposals", map[string]any{"page_id": p.page, "reject": []string{proposalID(1)}, "reason": "Changed my mind."}); !failed {
		t.Fatalf("decided without asking: %s", text)
	}
	if err := p.e.app.Pool().QueryRow(t.Context(), "SELECT id FROM pending_actions WHERE reason = 'Changed my mind.'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	p.bruno.approve(id, map[string]any{})
	if text, failed := c.call("get_pending_action", map[string]any{"pending_action_id": id}); !failed || !strings.Contains(text, "proposal_closed") {
		t.Fatalf("the outcome of a decision that no longer fits: %v %s", failed, text)
	}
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
