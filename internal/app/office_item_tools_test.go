// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// The tools of office documents for assistants (spec 126, section 11; spec 129, D162).
var officeToolNames = []string{"create_office_document", "read_office_document", "list_office_versions", "upload_office_version"}

func TestAssistantsAreOfferedTheOfficeToolsOnlyWhileThePartIsOn(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := e.team("OFF")
	writer := assistantToken(owner, []string{"content:read", "content:write"}, "")
	offered := func() []string {
		resp, out := e.postMCP(e.client(), toolsListBody, "Authorization", "Bearer "+writer)
		if resp.StatusCode != http.StatusOK || !strings.Contains(out, `"create_page"`) {
			t.Fatalf("the list of tools: %d %s", resp.StatusCode, out)
		}
		return slices.DeleteFunc(slices.Clone(officeToolNames), func(name string) bool { return !strings.Contains(out, `"`+name+`"`) })
	}
	// Whiteboards have no tool of their own, so a token is not told that they are on.
	e.sql(`UPDATE settings SET value = jsonb_set(value, '{on}', '["whiteboards"]') WHERE key = 'experimental'`)
	hasPart := func() bool {
		_, out := e.bearer("GET", "/api/v1/me/credential", writer, "")
		if strings.Contains(out, "whiteboards") {
			t.Errorf("a token is told of a part without tools: %s", out)
		}
		return strings.Contains(out, `"parts":["office_documents"]`)
	}
	if got := offered(); len(got) != 0 || hasPart() {
		t.Errorf("while the part is off %v are offered, and kenwerk mcp is told it is on: %v", got, hasPart())
	}
	e.turnOfficeOn()
	if got := offered(); !slices.Equal(got, officeToolNames) || !hasPart() {
		t.Errorf("while the part is on %v are offered, and kenwerk mcp is told it is on: %v", got, hasPart())
	}
}

// The tool of a part that is off is answered as one that does not exist, and asks no app for more scopes.
func TestAToolOfAPartThatIsOffIsAnsweredAsOneThatDoesNotExist(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := e.team("OFF")
	reader := assistantToken(owner, []string{"content:read"}, "")
	answer := func(tool string) (int, string, string) {
		got, body := e.mcpMessage(reader, "tools/call", tool, map[string]any{"name": tool, "arguments": map[string]any{}})
		return got.status, got.challenge, strings.ReplaceAll(body, tool, "the tool")
	}
	status, challenge, body := answer("upload_office_version")
	noStatus, noChallenge, noBody := answer("no_such_tool")
	if status != noStatus || status == http.StatusForbidden || challenge != "" || noChallenge != "" || body != noBody || body == "" {
		t.Errorf("a call of a tool of a part that is off: %d %q %s\nand of one that does not exist: %d %q %s",
			status, challenge, body, noStatus, noChallenge, noBody)
	}
	e.turnOfficeOn()
	if got := e.toolCall(reader, "upload_office_version"); !got.isChallengeFor("page:write") {
		t.Errorf("a call without the scope while the part is on: %d %q", got.status, got.challenge)
	}
}
