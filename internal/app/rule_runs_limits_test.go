// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// What a credential limited to some spaces may do with the rules of the instance, and what a cursor
// that points past the end of a step's pages is answered (spec 121, wave AU2, D96 and D97).

// rulesScopes are what a token needs to read, change and delete a rule, so a refusal is the rule's and not the scope's.
var rulesScopes = []string{"content:read", "content:write", "content:delete", "spaces:manage"}

func TestACredentialLimitedToSpacesReadsAndChangesNoRuleOfTheInstance(t *testing.T) {
	e := newEnv(t)
	admin := e.user("limited-rules@example.com", identity.PermUseProduct, identity.PermCreateSpace, identity.PermAdministrator)
	inside, _ := admin.space("INS")
	instance := admin.instanceRule("Everywhere", onComment(map[string]any{"type": "add_label", "label": "x"}))
	run := e.logRun(runRow{rule: instance, state: "done", steps: `[{"key":"0","action":"add_label","state":"done"}]`})
	limited := admin.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "one space",
		"scopes": rulesScopes, "spaces": []string{inside}})["secret"].(string)
	open := admin.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "open", "scopes": rulesScopes})["secret"].(string)

	reads := []string{"/api/v1/rules/" + instance, runsPath(instance), runsPath(instance, "/", run), runsPath(instance, "/", run, "/steps/0/pages")}
	for _, path := range reads {
		if status, out := e.bearer("GET", path, open, ""); status != http.StatusOK {
			t.Fatalf("a token without a limit reads %s: %d %s", path, status, out)
		}
		if status, out := e.bearer("GET", path, limited, ""); status != http.StatusForbidden && status != http.StatusNotFound {
			t.Errorf("GET %s with a token limited to one space: %d %s, want it refused", path, status, out)
		}
	}
	rule := "/api/v1/rules/" + instance
	if status, out := e.bearer("PUT", rule, limited, `{"name":"Changed","enabled":false,"definition":{"trigger":{"kind":"page.commented"},"actions":[{"type":"add_label","label":"x"}]}}`); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Errorf("PUT %s with a limited token: %d %s, want it refused", rule, status, out)
	}
	if status, out := e.bearer("DELETE", rule, limited, ""); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Errorf("DELETE %s with a limited token: %d %s, want it refused", rule, status, out)
	}
	if kept := get(admin, "/api/v1/rules/"+instance, nil); kept["name"] != "Everywhere" {
		t.Errorf("the rule of the instance was changed or deleted by a limited token: %v", kept)
	}
}

func TestACursorPastTheEndOfTheStepsPagesIsRefusedAndNeverGivesANegativeNext(t *testing.T) {
	e := newEnv(t)
	w := newAutomationWorld(t, e)
	rule := tagRule(w, "Tag")
	page := w.manager.page(w.space, nil, "Only", "x")
	run := e.logRun(runRow{rule: rule, state: "done", steps: `[{"key":"1:` + page + `","action":"archive","state":"done","page_id":"` + page + `"}]`})
	path := runsPath(rule, "/", run, "/steps/1/pages")

	// The end itself is an empty page, and anything beyond it is not a page this run gave.
	if end := get(w.manager, path, url.Values{"cursor": {"1"}}); len(end["pages"].([]any)) != 0 || end["next"] != "" {
		t.Fatalf("the cursor at the end: %v", end)
	}
	for _, cursor := range []string{"2", "51", strconv.Itoa(1 << 62), "9223372036854775807", "9223372036854775800"} {
		w.manager.want(http.StatusBadRequest, "GET", path+"?cursor="+cursor, nil)
	}
}
