// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

const personHeader = "X-Person"

// openToAnotherPerson is written out here, so a route that leaves the check shows up in a test too.
var openToAnotherPerson = []string{
	"GET /api/v1/me", "GET /api/v1/appearance", "GET /api/v1/auth/providers", "GET /api/v1/setup",
	"POST /api/v1/auth/login", "POST /api/v1/auth/login/totp",
	"POST /api/v1/auth/login/passkey/begin", "POST /api/v1/auth/login/passkey/finish",
	"POST /api/v1/auth/passkey/begin", "POST /api/v1/auth/passkey/finish",
	"POST /api/v1/auth/forgot", "POST /api/v1/auth/signup",
}

func isPersonChanged(resp *http.Response, body string) bool {
	return resp.StatusCode == http.StatusConflict && strings.Contains(body, `"person_changed"`)
}

func TestEveryRouteRefusesATabOfAnotherPerson(t *testing.T) {
	e := newEnv(t)
	ann := e.user("ann@example.com", identity.PermUseProduct)
	bob := e.user("bob@example.com", identity.PermUseProduct)
	open := 0
	for _, route := range e.app.Routes() {
		method, path, ok := strings.Cut(route.Pattern, " ")
		// The web app itself has no method, and /mcp takes no session cookie.
		if !ok || path == "/mcp" {
			continue
		}
		if slices.Contains(openToAnotherPerson, route.Pattern) {
			open++
			continue
		}
		path = strings.NewReplacer("{", "", "}", "").Replace(path)
		resp, body := e.do(bob.c, method, path, "{}", personHeader, ann.id)
		if !isPersonChanged(resp, body) && method != http.MethodHead {
			t.Errorf("%s answered a tab of another person with %d", route.Pattern, resp.StatusCode)
		}
		if slices.ContainsFunc([]string{"bob", bob.id, ann.id}, func(name string) bool { return strings.Contains(body, name) }) {
			t.Errorf("%s names a person: %s", route.Pattern, body)
		}
	}
	if open != len(openToAnotherPerson) {
		t.Errorf("%d of the %d open routes exist", open, len(openToAnotherPerson))
	}
}

func TestTheLoginScreensAnswerATabOfAnotherPerson(t *testing.T) {
	e := newEnv(t)
	ann := e.user("ann@example.com", identity.PermUseProduct)
	bob := e.user("bob@example.com", identity.PermUseProduct)
	for _, pattern := range openToAnotherPerson {
		method, path, _ := strings.Cut(pattern, " ")
		body := ""
		if method == http.MethodPost {
			body = "{}"
		}
		if resp, out := e.do(bob.c, method, path, body, personHeader, ann.id); isPersonChanged(resp, out) {
			t.Errorf("%s refused a tab of another person", pattern)
		}
	}
}

func TestOnlyWhoeverNamesAnotherPersonIsRefused(t *testing.T) {
	e := newEnv(t)
	bob := e.user("bob@example.com", identity.PermUseProduct)
	for _, c := range []struct {
		name    string
		headers []string
		refused bool
	}{
		{"the person of the session", []string{personHeader, bob.id}, false},
		{"nobody, as an older tab", nil, false},
		{"something that is no id", []string{personHeader, "bob"}, true},
		{"an empty name", []string{personHeader, ""}, true},
		{"the same person and another", []string{personHeader, bob.id + "," + bob.id}, true},
	} {
		resp, body := e.do(bob.c, "GET", "/api/v1/me/preferences", "", c.headers...)
		if isPersonChanged(resp, body) != c.refused {
			t.Errorf("%s: %d %s", c.name, resp.StatusCode, body)
		}
	}
}

// What one person typed is not kept under the name of the next: the draft of a page, a comment and a file.
func TestNothingOfATabIsStoredForTheNextPerson(t *testing.T) {
	e := newEnv(t)
	ann := e.user("ann@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	bob := e.user("bob@example.com", identity.PermUseProduct)
	space, _ := ann.space("TAB")
	ann.grant(space, "user", bob.id, permissions.TemplateEditor)
	page := ann.page(space, nil, "Shared", "x")
	stored := func() int {
		return e.count(`SELECT (SELECT count(*) FROM comments) + (SELECT count(*) FROM attachments)
			+ (SELECT count(*) FROM drafts WHERE user_id = $1)`, bob.id)
	}
	before := stored()
	for _, call := range [][2]string{
		{"PUT", "/api/v1/pages/" + page + "/draft"},
		{"POST", "/api/v1/pages/" + page + "/comments"},
		{"POST", "/api/v1/pages/" + page + "/attachments?filename=a.txt"},
	} {
		resp, body := e.do(bob.c, call[0], call[1], `{"title":"Words of ann"}`, personHeader, ann.id)
		if !isPersonChanged(resp, body) {
			t.Errorf("%s %s: %d %s", call[0], call[1], resp.StatusCode, body)
		}
	}
	if got := stored(); got != before {
		t.Fatalf("something of ann was stored for bob: %d rows, %d before", got, before)
	}
}

func TestASocketOpenedForOnePersonGetsNoTicketOfTheNext(t *testing.T) {
	c := newCollabTeam(t)
	status, reached := c.connect(c.editor.c, c.page+"&person="+c.reader.id)
	if reached != nil || status != http.StatusConflict {
		t.Fatalf("a socket for another person: %d, passed on %v", status, reached != nil)
	}
	if _, reached = c.connect(c.editor.c, c.page+"&person="+c.editor.id); reached == nil {
		t.Fatal("the socket of the person of the session was refused")
	}
	if _, reached = c.connect(c.editor.c, c.page); reached == nil {
		t.Fatal("the socket of an older tab was refused")
	}
}
