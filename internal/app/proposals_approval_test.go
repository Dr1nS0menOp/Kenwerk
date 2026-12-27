// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"
)

// Spec 105, wave SG6: an assistant decides on proposals only when its person approves it, and nobody
// is asked to approve what could never run.

// decidingAssistant is a page with one open proposal, and the token of an assistant of its editor.
func decidingAssistant(t *testing.T) (collabTeam, string) {
	t.Helper()
	c := newCollabTeam(t)
	c.mustStore(proposedText(c.editor.id, proposalID(1)), c.editor.id)
	return c, assistantToken(c.editor, []string{"content:read", "content:write"}, "")
}

func TestAnAssistantAsksBeforeItDecidesOnAProposal(t *testing.T) {
	c, assistant := decidingAssistant(t)
	for _, list := range []string{"accept", "reject", "withdraw"} {
		c.e.ask(assistant, "POST", decisionsPath(c.page), `{"`+list+`":["`+proposalID(1)+`"]}`)
	}
	c.wantProposal(proposalID(1), "-", "-", "open")
}

func TestDecisionsThatCouldNeverRunAreRefusedNotAsked(t *testing.T) {
	c, assistant := decidingAssistant(t)
	one := `["` + proposalID(1) + `"]`
	tooMany := `["` + strings.Join(strings.Fields(strings.Repeat(proposalID(2)+" ", 501)), `","`) + `"]`
	for _, refused := range []struct{ name, body, code string }{
		{"applied", `{"accept":` + one + `,"applied":true}`, "applied_from_a_browser_only"},
		{"not applied", `{"accept":` + one + `,"applied":false}`, "applied_from_a_browser_only"},
		{"all", `{"accept":"all"}`, "name_the_proposals"},
		{"all to withdraw", `{"withdraw":"all"}`, "name_the_proposals"},
		{"an id in two lists", `{"accept":` + one + `,"reject":` + one + `}`, "invalid_input"},
		{"too many ids", `{"accept":` + tooMany + `}`, "invalid_input"},
		{"a decider named", `{"accept":` + one + `,"decided_by":"` + c.reader.id + `"}`, "bad_request"},
	} {
		if status, out := c.e.bearer("POST", decisionsPath(c.page), assistant, refused.body); status != http.StatusBadRequest ||
			!strings.Contains(out, refused.code) {
			t.Errorf("%s: %d %s", refused.name, status, out)
		}
	}
	setSuggestMode(admin(c.e), false)
	status, out := c.e.bearer("POST", decisionsPath(c.page), assistant, `{"accept":`+one+`}`)
	wantRefusal(t, status, out, http.StatusNotFound, "experimental_off")
	if n := c.e.pendingRows(); n != 0 {
		t.Fatalf("%d actions wait that could never run", n)
	}
}

func TestDecisionsTooLargeToWaitAreRefusedForTheirSize(t *testing.T) {
	c, assistant := decidingAssistant(t)
	body := `{"accept":["` + proposalID(1) + `"]` + strings.Repeat(" ", 70<<10) + `}`
	status, out := c.e.bearer("POST", decisionsPath(c.page), assistant, body)
	wantRefusal(t, status, out, http.StatusRequestEntityTooLarge, "approval_body_too_large")
}

func TestAScriptsTokenDecidesWithoutAsking(t *testing.T) {
	c, _ := decidingAssistant(t)
	script := c.editor.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"read", "write"}})["secret"].(string)
	_, out := c.e.bearer("POST", decisionsPath(c.page), script, `{"accept":["`+proposalID(1)+`"]}`)
	if strings.Contains(out, "approval_required") || c.e.pendingRows() != 0 {
		t.Fatalf("a script had to ask: %s", out)
	}
}
