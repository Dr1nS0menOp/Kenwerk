// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The preview of a change of access counts the accounts it reaches: those that work now, by the rule
// that decides access. A person approves the change on the strength of this number.
func TestThePreviewOfAccessCountsEveryoneItReaches(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	member := e.user("member@example.com", identity.PermUseProduct)
	left := e.user("left@example.com", identity.PermUseProduct)
	ended := e.user("ended@example.com", identity.PermUseProduct)
	guest := e.userOfType("guest@example.com", identity.TypeGuest, identity.PermUseProduct)
	e.userOfType("guest2@example.com", identity.TypeGuest, identity.PermUseProduct)
	space, _ := owner.space("ENG")
	group := root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Team"})["id"].(string)
	for _, u := range []*user{member, left, ended, guest} {
		root.ok("PUT", "/api/v1/admin/groups/"+group+"/members/"+u.id, nil)
	}
	e.sql("UPDATE users SET status = 'disabled' WHERE id = $1", left.id)
	e.sql("UPDATE users SET expires_at = now() - interval '1 hour' WHERE id = $1", ended.id)
	members := e.count("SELECT count(*) FROM users WHERE type = 'member' AND status = 'active' AND (expires_at IS NULL OR expires_at > now())")

	roles := []string{roleIDOf(owner, permissions.TemplateViewer)}
	everyone := uuid.Nil.String()
	for name, test := range map[string]struct {
		subject map[string]any
		want    int
	}{
		"all members": {map[string]any{"type": permissions.SubjectAllMembers, "id": everyone}, members},
		"all guests":  {map[string]any{"type": permissions.SubjectAllGuests, "id": everyone}, 2},
		"a group":     {map[string]any{"type": permissions.SubjectGroup, "id": group}, 2},
		"one person":  {map[string]any{"type": permissions.SubjectUser, "id": member.id}, 1},
		// Whether one account works is no news for a preview: the asker may not even see the person.
		"someone who left": {map[string]any{"type": permissions.SubjectUser, "id": left.id}, 1},
	} {
		grants := owner.ok("POST", "/api/v1/spaces/"+space+"/grants/preview",
			map[string]any{"subject": test.subject, "permissions": []string{permissions.SpaceView}})
		assigned := owner.ok("POST", "/api/v1/spaces/"+space+"/role-assignments/preview", map[string]any{"subject": test.subject, "roles": roles})
		if want := float64(test.want); grants["people"] != want || assigned["people"] != want {
			t.Errorf("%s: %v people by permissions and %v by roles, want %d", name, grants["people"], assigned["people"], test.want)
		}
	}
	if members < 3 {
		t.Fatalf("the test needs several members, and has %d", members)
	}
}

// A preview of what the change itself refuses would promise something that cannot happen.
func TestThePreviewOfAccessRefusesAnUnknownKindOfSubject(t *testing.T) {
	e := newEnv(t)
	w := newAuditedSpace(e)
	w.owner.want(http.StatusBadRequest, "POST", "/api/v1/spaces/"+w.space+"/grants/preview",
		map[string]any{"subject": map[string]any{"type": "everybody", "id": uuid.Nil.String()}, "permissions": []string{permissions.SpaceView}})
}

// roleIDOf finds the id of a built-in role of spaces.
func roleIDOf(u *user, builtIn string) string {
	u.e.t.Helper()
	for _, item := range u.ok("GET", "/api/v1/roles?scope=space", nil)["roles"].([]any) {
		if role := item.(map[string]any); role["built_in"] == builtIn {
			return role["id"].(string)
		}
	}
	u.e.t.Fatalf("there is no built-in role %s", builtIn)
	return ""
}
