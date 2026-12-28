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
	hasPart := func() bool {
		_, out := e.bearer("GET", "/api/v1/me/credential", writer, "")
		return strings.Contains(out, `"office_documents"`)
	}
	if got := offered(); len(got) != 0 || hasPart() {
		t.Errorf("while the part is off %v are offered, and kenwerk mcp is told it is on: %v", got, hasPart())
	}
	// It is answered as a tool that does not exist, and asks no app for more scopes.
	reader := assistantToken(owner, []string{"content:read"}, "")
	unknown := e.toolCall(reader, "no_such_tool")
	if got := e.toolCall(reader, "upload_office_version"); got.status != unknown.status || got.status == http.StatusForbidden || got.challenge != "" {
		t.Errorf("a call of a tool of a part that is off: %d %q, and of one that does not exist: %d", got.status, got.challenge, unknown.status)
	}
	e.turnOfficeOn()
	if got := offered(); !slices.Equal(got, officeToolNames) || !hasPart() {
		t.Errorf("while the part is on %v are offered, and kenwerk mcp is told it is on: %v", got, hasPart())
	}
	if got := e.toolCall(reader, "upload_office_version"); !got.isChallengeFor("page:write") {
		t.Errorf("a call without the scope while the part is on: %d %q", got.status, got.challenge)
	}
}
