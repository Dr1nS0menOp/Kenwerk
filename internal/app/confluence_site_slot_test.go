// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// Who may start the write of a space read from a site, and when (spec 125, D17).

func runPath(id string) string { return "/api/v1/imports/" + id + "/run" }

func (u *user) refusedAsBusy(id string) {
	u.e.t.Helper()
	if out := u.want(http.StatusConflict, "POST", runPath(id), map[string]any{}); !strings.Contains(out, "site_import_busy") {
		u.e.t.Fatal(out)
	}
}

func TestASecondWriteFromASiteDoesNotStartBesideAWrite(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	first, second := readRun(t, admin, d), readRun(t, admin, d)
	admin.setToken(first)
	admin.setToken(second)
	admin.ok("POST", runPath(first), map[string]any{})
	admin.refusedAsBusy(second)
	if got := e.runState(second); got != "ready" {
		t.Fatalf("the refused run is %s", got)
	}
}

func TestAWriteFromASiteDoesNotStartBesideARead(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	first := readRun(t, admin, d)
	admin.setToken(first)
	admin.startRead(d)
	admin.refusedAsBusy(first)
	if got := e.runState(first); got != "ready" {
		t.Fatalf("the refused run is %s", got)
	}
}

const spacesThere = `SELECT count(*) FROM spaces`

func (e *env) demote(u *user) {
	e.t.Helper()
	e.sql(`DELETE FROM global_grants WHERE subject_type = 'user' AND subject_id = $1 AND permission = $2`, u.id, identity.PermAdministrator)
}

func TestSomeoneWhoIsNoAdministratorAnyMoreCannotStartTheWrite(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	admin.setToken(id)
	before := e.count(spacesThere)
	e.demote(admin)
	if status, out := admin.do("POST", runPath(id), map[string]any{}); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Fatal(status, out)
	}
	e.runJobs()
	if got := e.count(spacesThere); got != before || e.runState(id) != "ready" {
		t.Fatalf("%d spaces, the run is %s", got, e.runState(id))
	}
}

// The role or the token may go between the request and the job: no space is made then.
func TestAWriteThatMayNotStartMakesNoSpace(t *testing.T) {
	for name, c := range map[string]struct {
		take   func(e *env, admin *user, id string)
		reason string
	}{
		"the role is gone": {func(e *env, admin *user, _ string) { e.demote(admin) }, "not an administrator any more"},
		"the token is gone": {func(e *env, _ *user, id string) { e.sql(`DELETE FROM import_connections WHERE id = $1`, id) },
			"Give a token to go on."},
	} {
		t.Run(name, func(t *testing.T) {
			e, admin, d, _ := importSiteEnv(t)
			id := readRun(t, admin, d)
			admin.setToken(id)
			before := e.count(spacesThere)
			admin.ok("POST", runPath(id), map[string]any{})
			c.take(e, admin, id)
			e.runJobs()
			if got := e.count(spacesThere); got != before {
				t.Fatalf("%d spaces, want %d", got, before)
			}
			if e.runState(id) != "failed" || !strings.Contains(e.runReason(id), c.reason) {
				t.Fatalf("the run is %s: %s", e.runState(id), e.runReason(id))
			}
		})
	}
}

// A connection that something else removes while its job writes, such as the clean-up of a node of the
// release before, ends the write, which can go on with a new token.
func TestAWriteWhoseTokenIsRemovedEndsAndCanGoOn(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	admin.setToken(id)
	admin.ok("POST", runPath(id), map[string]any{})
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/wiki/api/v2/pages/9101/restriction-state" {
			e.sql(`DELETE FROM import_connections WHERE id = $1`, id)
		}
		return false
	})
	e.runJobs()
	if e.runState(id) != "failed" || !strings.Contains(e.runReason(id), "Give a token to go on.") {
		t.Fatalf("the run is %s: %s", e.runState(id), e.runReason(id))
	}
	d.setOverride(nil)
	if run := admin.writeRun(id); run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
}
