// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"
)

// An import from an uploaded backup asks, as that of a site does, whether its person still is an
// administrator: when it starts, and when its job begins.

func TestSomeoneWhoIsNoAdministratorAnyMoreCannotRunABackupImport(t *testing.T) {
	e, admin := confluenceSetup(t)
	id, _ := readyConfluenceRun(t, admin)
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

func TestAQueuedBackupImportWhoseRoleWentMakesNoSpace(t *testing.T) {
	e, admin := confluenceSetup(t)
	id, _ := readyConfluenceRun(t, admin)
	before := e.count(spacesThere)
	admin.ok("POST", runPath(id), map[string]any{})
	e.demote(admin)
	e.runJobs()
	if got := e.count(spacesThere); got != before {
		t.Fatalf("%d spaces, want %d", got, before)
	}
	if e.runState(id) != "failed" || !strings.Contains(e.runReason(id), "not an administrator any more") {
		t.Fatalf("the run is %s: %s", e.runState(id), e.runReason(id))
	}
}
