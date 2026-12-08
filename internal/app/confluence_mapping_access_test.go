// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// The choices of the people step decide who may read a space after an import and who may open
// what was restricted (spec 119, D35, D36). They need an administrator, an administration scope,
// and for an assistant the approval of the person (spec 096, the approval class).

// readyConfluenceRun reads a synthetic backup and returns the path of its mapping and its id.
func readyConfluenceRun(t *testing.T, admin *user) (id, mapping string) {
	t.Helper()
	id = admin.confluenceRead(newSyntheticSpace().b)["id"].(string)
	return id, "/api/v1/imports/" + id + "/mapping"
}

func TestTheChoicesOfAnImportNeedAnAdministratorAtTheRoute(t *testing.T) {
	e, _ := confluenceSetup(t)
	editor := e.user("editor@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, _ := editor.space("MD")
	run := editor.report(space, "a.zip", zipOf(t, map[string]string{"a.md": "# A\n\ntext\n"}))
	path := "/api/v1/imports/" + run["id"].(string) + "/mapping"
	editor.want(http.StatusForbidden, "GET", path, nil)
	editor.want(http.StatusForbidden, "PUT", path, map[string]any{"space_key": "NOPE"})
}

func TestATokenWithoutAnAdministrationScopeNeitherSetsNorRunsTheChoicesOfAConfluenceImport(t *testing.T) {
	e, admin := confluenceSetup(t)
	id, path := readyConfluenceRun(t, admin)
	content := e.tokenWith(admin, []string{"content:read", "content:write", "people:read"}, "")
	for _, call := range []struct{ method, path string }{
		{"GET", path}, {"PUT", path}, {"POST", "/api/v1/imports/" + id + "/run"},
	} {
		status, out := e.bearer(call.method, call.path, content, `{"space_key":"TOKENED"}`)
		if status != http.StatusForbidden || !strings.Contains(out, "token_scope") {
			t.Errorf("%s %s with a content token: %d %s", call.method, call.path, status, out)
		}
	}
	if got := admin.ok("GET", path, nil); got["space_key"] != nil && got["space_key"] != "" {
		t.Fatalf("a refused token set the choices: %+v", got)
	}
	if run := admin.ok("GET", "/api/v1/imports/"+id, nil); run["state"] != "ready" {
		t.Fatalf("a refused token started the run: %+v", run)
	}
}

func TestATokenWithAnAdministrationScopeSetsTheChoicesButRunsOnlyWithContentWriteToo(t *testing.T) {
	e, admin := confluenceSetup(t)
	id, path := readyConfluenceRun(t, admin)
	both := e.tokenWith(admin, []string{"admin:read", "admin:write", "content:write"}, "")
	if status, out := e.bearer("PUT", path, both, `{"space_key":"BYTOKEN"}`); status != http.StatusOK {
		t.Fatalf("a token with admin:write: %d %s", status, out)
	}
	if status, out := e.bearer("GET", path, both, ""); status != http.StatusOK || !strings.Contains(out, "BYTOKEN") {
		t.Fatalf("a token with admin:read: %d %s", status, out)
	}
	adminOnly := e.tokenWith(admin, []string{"admin:read", "admin:write"}, "")
	// Without content:write the token reads only, as far as the route is concerned.
	if status, out := e.bearer("POST", "/api/v1/imports/"+id+"/run", adminOnly, `{}`); status != http.StatusForbidden {
		t.Fatalf("a token without content:write ran the import: %d %s", status, out)
	}
	if status, out := e.bearer("POST", "/api/v1/imports/"+id+"/run", both, `{}`); status != http.StatusAccepted {
		t.Fatalf("a token with both scopes: %d %s", status, out)
	}
}

func TestAnAssistantAsksBeforeItSetsTheChoicesOrRunsAConfluenceImport(t *testing.T) {
	e, admin := confluenceSetup(t)
	id, path := readyConfluenceRun(t, admin)
	assistant := assistantToken(admin, []string{"content:read", "content:write", "admin:read", "admin:write"}, "")
	e.ask(assistant, "PUT", path, `{"space_key":"ASKED"}`)
	e.ask(assistant, "POST", "/api/v1/imports/"+id+"/run", `{}`)
	if got := admin.ok("GET", path, nil); got["space_key"] != nil && got["space_key"] != "" {
		t.Fatalf("a request that waits for approval set the choices: %+v", got)
	}
	if run := admin.ok("GET", "/api/v1/imports/"+id, nil); run["state"] != "ready" {
		t.Fatalf("a request that waits for approval started the run: %+v", run)
	}
}

func TestAnAssistantWithContentScopesAloneIsRefusedTheChoicesAtOnce(t *testing.T) {
	e, admin := confluenceSetup(t)
	_, path := readyConfluenceRun(t, admin)
	assistant := assistantToken(admin, []string{"content:read", "content:write", "content:share", "spaces:manage"}, "")
	status, out := e.bearer("PUT", path, assistant, `{"space_key":"STEERED","groups":{}}`)
	if status != http.StatusForbidden || !strings.Contains(out, "token_scope") {
		t.Fatalf("an assistant without admin:write: %d %s", status, out)
	}
}

func TestAnEditorsTokenStillRunsAMarkdownImport(t *testing.T) {
	e, owner, space := importSetup(t)
	token := e.tokenWith(owner, []string{"content:read", "content:write"}, "")
	run := owner.report(space, "a.zip", zipOf(t, map[string]string{"a.md": "# Fine\n\ntext\n"}))
	if status, out := e.bearer("POST", "/api/v1/imports/"+run["id"].(string)+"/run", token, `{}`); status != http.StatusAccepted {
		t.Fatalf("an editor's token did not run a Markdown import: %d %s", status, out)
	}
}

func TestTheChoicesOfARunThatHasStartedAreRefused(t *testing.T) {
	e, admin := confluenceSetup(t)
	id, path := readyConfluenceRun(t, admin)
	admin.ok("PUT", path, map[string]any{"space_key": "BEFORE"})
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	admin.want(http.StatusConflict, "PUT", path, map[string]any{"space_key": "AFTER"})
	e.runJobs()
	if got := admin.ok("GET", "/api/v1/imports/"+id, nil); got["state"] != "done" {
		t.Fatalf("%+v", got)
	}
	if n := e.count(`SELECT count(*) FROM spaces WHERE key = 'AFTER'`); n != 0 {
		t.Fatalf("the run made a space of the choices it was refused")
	}
}

// TestTheChoicesAreReadAgainWithTheRunLocked holds the run in another transaction while the
// choices are sent, and starts the run there: the choices must wait, see the run has started, and
// be refused, instead of being written over a run that went on with the earlier ones (D17).
func TestTheChoicesAreReadAgainWithTheRunLocked(t *testing.T) {
	e, admin := confluenceSetup(t)
	id, path := readyConfluenceRun(t, admin)
	ctx := context.Background()
	tx, err := e.app.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	answered := make(chan int, 1)
	go func() {
		status, _ := admin.do("PUT", path, map[string]any{"space_key": "RACED"})
		answered <- status
	}()
	waitForALockWaiter(t, e)
	if _, err := tx.Exec(ctx, `UPDATE import_runs SET state = 'running' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if status := <-answered; status != http.StatusConflict {
		t.Fatalf("choices sent while the run started: %d", status)
	}
	if got := storedChoices(t, e, id); strings.Contains(got, "RACED") {
		t.Fatalf("the choices were written over a run that had started: %s", got)
	}
}

// waitForALockWaiter returns once a query waits for a lock, so a test knows its request is held.
func waitForALockWaiter(t *testing.T, e *env) {
	t.Helper()
	for range 100 {
		if e.count(`SELECT count(*) FROM pg_locks WHERE NOT granted`) > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("no request waited for the lock")
}

func TestAMappingPastTheBodyLimitIsTooLargeNotInvalid(t *testing.T) {
	_, admin := confluenceSetup(t)
	_, path := readyConfluenceRun(t, admin)
	huge := map[string]any{"names": map[string]any{strings.Repeat("a", 9<<20): "x"}}
	admin.want(http.StatusRequestEntityTooLarge, "PUT", path, huge)
	admin.want(http.StatusBadRequest, "PUT", path, map[string]any{"nothing": "known"})
}
