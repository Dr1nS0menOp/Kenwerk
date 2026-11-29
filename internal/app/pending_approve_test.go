// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// What an approval guarantees at the moment it is given (spec 096, wave MC5b): the credential
// that asked still works at that moment, a service account's request runs within the account's
// own rights, its four eyes can be shown, and a passkey confirms this approval.

// approvingDuringChange keeps change open in a transaction of its own while approve runs times
// at once, until every approval has answered or one waits for that transaction; then it commits
// the change and returns the answers. A check that does not wait for the change reads the world
// from before it, so the order a race would pick at random is pinned here.
func (e *env) approvingDuringChange(change string, arg any, times int, approve func() (int, string)) []int {
	e.t.Helper()
	ctx := context.Background()
	// Connections of their own, for the change and for watching: the waiting approvals may hold
	// every connection of the pool.
	conn, watcher := e.ownConnection(), e.ownConnection()
	tx, err := conn.Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, change, arg); err != nil {
		_ = tx.Rollback(ctx)
		e.t.Fatal(err)
	}
	statuses := make([]int, times)
	var wg sync.WaitGroup
	for i := range statuses {
		wg.Go(func() { statuses[i], _ = approve() })
	}
	answered := make(chan struct{})
	go func() { wg.Wait(); close(answered) }()
	if err := untilAnsweredOrWaiting(watcher, answered); err != nil {
		_ = tx.Rollback(ctx)
		e.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		e.t.Fatal(err)
	}
	wg.Wait()
	return statuses
}

// untilAnsweredOrWaiting returns once answered is closed or a connection of the test's database
// waits for a lock, watching through watcher; it gives up after 30 seconds.
func untilAnsweredOrWaiting(watcher *pgx.Conn, answered <-chan struct{}) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		select {
		case <-answered:
			return nil
		default:
		}
		var blocked int
		if err := watcher.QueryRow(context.Background(),
			"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&blocked); err != nil {
			return err
		}
		if blocked > 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the approvals neither answered nor waited for the change")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// ownConnection is a connection to the test's database outside the app's pool, closed when the
// test ends.
func (e *env) ownConnection() *pgx.Conn {
	e.t.Helper()
	conn, err := pgx.Connect(context.Background(), e.app.Pool().Config().ConnString())
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func (e *env) credentialOf(pendingID string) string {
	e.t.Helper()
	return e.scalar("SELECT credential_id::text FROM pending_actions WHERE id = $1", pendingID)
}

// TestATokenRevokedWhileItsActionIsApprovedNeverRuns: the check that the token still works and
// the claim of its action are one step, so a revocation that lands in between stops the run.
func TestATokenRevokedWhileItsActionIsApprovedNeverRuns(t *testing.T) {
	w := newPendingWorld(t)
	body := `{"kind":"edit","subjects":[{"type":"user","id":"` + w.owner.id + `"}]}`
	asked := w.e.ask(w.token, "PUT", "/api/v1/pages/"+w.page+"/restrictions", body)
	statuses := w.e.approvingDuringChange("UPDATE api_tokens SET revoked_at = now() WHERE id = $1", w.e.credentialOf(asked.ID), 8,
		func() (int, string) { return w.owner.approve(asked.ID, map[string]any{}) })
	if n := countOf(statuses, http.StatusConflict); n != len(statuses) {
		t.Fatalf("eight approvals during the revocation answered %v, want only 409", statuses)
	}
	if n := w.e.count("SELECT count(*) FROM page_restrictions WHERE page_id = $1", w.page); n != 0 || w.e.pendingStatus(asked.ID) != "pending" {
		t.Fatal("the action of a token revoked during its approval ran")
	}
}

// TestAConnectionEndedWhileItsActionIsApprovedNeverRuns: as for a token, for the connection of an
// app.
func TestAConnectionEndedWhileItsActionIsApprovedNeverRuns(t *testing.T) {
	w := newPendingWorld(t)
	conn := w.trustedApp().connect(w.owner, []string{"content:read", "admin:read", "admin:write"}, nil)
	waiting, _ := w.approvingMCPClient(conn.access, "2026-07-28", false)
	if _, err := waiting.CallTool(context.Background(), &sdk.CallToolParams{Name: "call_api", Arguments: featuresOffCall}); err != nil {
		t.Fatal(err)
	}
	id := w.e.scalar("SELECT id::text FROM pending_actions WHERE status = 'pending'")
	code := w.code()
	statuses := w.e.approvingDuringChange("UPDATE assistant_grants SET ended_at = now() WHERE id = $1", w.e.credentialOf(id), 1,
		func() (int, string) { return w.owner.approve(id, map[string]any{"code": code}) })
	if statuses[0] != http.StatusConflict || w.blogOff() || w.e.pendingStatus(id) != "pending" {
		t.Fatalf("an approval while the connection ended: %v, blog off %v", statuses, w.blogOff())
	}
}

// serviceAccount makes a service account as maker, with a token of it made from tokenBody, and
// returns the account's id and the token's secret.
func serviceAccount(maker *user, tokenBody map[string]any) (string, string) {
	maker.e.t.Helper()
	account := maker.ok("POST", "/api/v1/admin/service-accounts", map[string]any{"name": "Deploy"})["id"].(string)
	made, out := maker.do("POST", "/api/v1/admin/service-accounts/"+account+"/tokens", tokenBody)
	var token struct {
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal([]byte(out), &token); err != nil || made != http.StatusCreated {
		maker.e.t.Fatalf("a token of the service account: %d %s", made, out)
	}
	return account, token.Secret
}

// administrationAccount makes a service account as maker that holds administrator, with a token
// that may ask for changes of Administration.
func administrationAccount(maker *user) (string, string) {
	maker.e.t.Helper()
	account, secret := serviceAccount(maker, map[string]any{"name": "deploy", "scopes": []string{"admin:read", "admin:write"}})
	// The account itself must hold the right it asks to use, as any person (AC-2).
	maker.e.sql("SELECT rbac_add_permissions(NULL, 'user', $1::uuid, ARRAY['administrator'])", account)
	return account, secret
}

// TestAServiceAccountsTokenWithoutAKnownMakerCannotAsk (D70): four eyes cannot be shown for a
// token whose maker is not known, so its request is refused, and says how to go on.
func TestAServiceAccountsTokenWithoutAKnownMakerCannotAsk(t *testing.T) {
	w := newPendingWorld(t)
	w.e.user("other@example.com", identity.PermUseProduct, identity.PermAdministrator)
	_, secret := administrationAccount(w.owner)
	w.e.sql("UPDATE api_tokens SET created_by = NULL WHERE user_id IN (SELECT id FROM users WHERE type = 'service')")
	status, out := w.e.bearer("PUT", "/api/v1/admin/features", secret, `{"off":["blog"],"new_off":[]}`)
	if status != http.StatusForbidden || !strings.Contains(out, "token_maker_unknown") || !strings.Contains(out, "new token") {
		t.Fatalf("a token without a known maker asked: %d %s", status, out)
	}
	if n := w.e.pendingRows(); n != 0 {
		t.Fatalf("%d actions wait that nobody can approve", n)
	}
}

// TestAWaitingActionOfATokenWithoutAKnownMakerIsNotApproved (D70): an action that waits already
// is refused at approval, audited, and nothing runs.
func TestAWaitingActionOfATokenWithoutAKnownMakerIsNotApproved(t *testing.T) {
	w := newPendingWorld(t)
	other := w.e.user("other@example.com", identity.PermUseProduct, identity.PermAdministrator)
	_, secret := administrationAccount(w.owner)
	asked := w.e.ask(secret, "PUT", "/api/v1/admin/features", `{"off":["blog"],"new_off":[]}`)
	w.e.sql("UPDATE api_tokens SET created_by = NULL WHERE user_id IN (SELECT id FROM users WHERE type = 'service')")
	status, out := other.approve(asked.ID, map[string]any{"code": nextCode(t, unusedCodes(other))})
	if status != http.StatusForbidden || !strings.Contains(out, "token_maker_unknown") {
		t.Fatalf("approving the action of a token without a known maker: %d %s", status, out)
	}
	if w.blogOff() || w.e.pendingStatus(asked.ID) != "pending" || w.e.refusedApprovals("token_maker_unknown") != 1 {
		t.Fatal("it ran, or the refusal is not in the audit log")
	}
}

// TestAServiceAccountsApprovedRequestRunsWithinTheAccountsOwnRights (D71): the approving
// administrator reaches a page the account does not, and the request still does not reach it.
func TestAServiceAccountsApprovedRequestRunsWithinTheAccountsOwnRights(t *testing.T) {
	w := newPendingWorld(t)
	other := w.e.user("other@example.com", identity.PermUseProduct, identity.PermAdministrator)
	_, secret := serviceAccount(other, map[string]any{"name": "sharer", "scopes": []string{"content:read", "content:share"}, "assistant": true})
	body := `{"kind":"edit","subjects":[{"type":"user","id":"` + w.owner.id + `"}]}`
	asked := w.e.ask(secret, "PUT", "/api/v1/pages/"+w.page+"/restrictions", body)
	status, out := w.owner.approve(asked.ID, map[string]any{})
	if status != http.StatusOK || strings.Contains(out, `"result_status":204`) {
		t.Fatalf("approving a request outside the account's rights: %d %s", status, out)
	}
	if n := w.e.count("SELECT count(*) FROM page_restrictions WHERE page_id = $1", w.page); n != 0 {
		t.Fatal("the account's request reached a page through its approver's rights")
	}
}

// TestAServiceAccountThatLostItsRightIsNotRunThroughItsApprover (D71): the account's rights at the
// moment it runs decide, as a person's do.
func TestAServiceAccountThatLostItsRightIsNotRunThroughItsApprover(t *testing.T) {
	w := newPendingWorld(t)
	other := w.e.user("other@example.com", identity.PermUseProduct, identity.PermAdministrator)
	account, secret := administrationAccount(w.owner)
	asked := w.e.ask(secret, "PUT", "/api/v1/admin/features", `{"off":["blog"],"new_off":[]}`)
	w.e.sql("SELECT rbac_set_exact(NULL, 'user', $1::uuid, ARRAY[]::text[])", account)
	status, out := other.approve(asked.ID, map[string]any{"code": nextCode(t, unusedCodes(other))})
	if status != http.StatusOK || !strings.Contains(out, `"result_status":403`) || w.blogOff() {
		t.Fatalf("approving the request of an account that lost administrator: %d %s", status, out)
	}
}

// TestAnApproverNeedsTheRightOfTheRouteForAServiceAccount (D71): the approver must hold the
// global permission of the route as well, so system administration needs a system administrator.
func TestAnApproverNeedsTheRightOfTheRouteForAServiceAccount(t *testing.T) {
	w := newPendingWorld(t)
	other := w.e.user("other@example.com", identity.PermUseProduct, identity.PermAdministrator)
	account, secret := administrationAccount(w.owner)
	w.e.sql("SELECT rbac_add_permissions(NULL, 'user', $1::uuid, ARRAY['system_administrator'])", account)
	asked := w.e.ask(secret, "PUT", "/api/v1/admin/settings/assistants/confirmed",
		`{"settings":{"mode":"on","administration":false},"reason":"Close it again"}`)
	status, out := other.approve(asked.ID, map[string]any{"code": nextCode(t, unusedCodes(other))})
	if status != http.StatusForbidden || w.e.pendingStatus(asked.ID) != "pending" {
		t.Fatalf("an administrator without system administration approved it: %d %s", status, out)
	}
}

// TestATokenMadeInAnAccountsApprovedRequestIsTheApproversMake (D71): the account acts in the run,
// but the person who approved it gave the new token its power, so four eyes hold for that token
// too.
func TestATokenMadeInAnAccountsApprovedRequestIsTheApproversMake(t *testing.T) {
	w := newPendingWorld(t)
	other := w.e.user("other@example.com", identity.PermUseProduct, identity.PermAdministrator)
	_, secret := administrationAccount(w.owner)
	target := w.owner.ok("POST", "/api/v1/admin/service-accounts", map[string]any{"name": "Nightly"})["id"].(string)
	asked := w.e.ask(secret, "POST", "/api/v1/admin/service-accounts/"+target+"/tokens", `{"name":"nightly","scopes":["admin:read"]}`)
	if status, out := other.approve(asked.ID, map[string]any{"code": nextCode(t, unusedCodes(other))}); status != http.StatusOK ||
		!strings.Contains(out, `"result_status":201`) {
		t.Fatalf("approving a token for another account: %d %s", status, out)
	}
	if maker := w.e.scalar("SELECT created_by::text FROM api_tokens WHERE user_id = $1", target); maker != other.id {
		t.Fatalf("the new token's maker is %q, want the approving administrator %s", maker, other.id)
	}
}

// passkeyLogin signs u in on a new client with the password and then the passkey, as a person
// whose only second factor is a passkey does.
func (e *env) passkeyLogin(u *user, key *softKey) *user {
	e.t.Helper()
	c := e.client()
	_, step := passwordLogin(e.t, e, c, u.email)
	if !step.MFARequired {
		e.t.Fatalf("the password alone signed in a person with a passkey: %+v", step)
	}
	signedIn := &user{e: e, c: c, email: u.email, id: u.id}
	begun := signedIn.ok("POST", "/api/v1/auth/login/passkey/begin", map[string]any{"mfa_token": step.MFAToken})
	signedIn.ok("POST", "/api/v1/auth/login/passkey/finish", map[string]any{"mfa_token": step.MFAToken, "token": begun["token"],
		"response": key.assert(e.t, begun["options"].(map[string]any), true)})
	return signedIn
}

// TestAPasskeyOnlyPersonConfirmsTheApprovalWithAPasskey (AC-5, D49, D72): the passkey of the
// sign-in does not confirm an approval of Administration; one confirmed for it does, and until
// then the person is told to use the passkey.
func TestAPasskeyOnlyPersonConfirmsTheApprovalWithAPasskey(t *testing.T) {
	e := newEnv(t)
	owner := e.user("keyed@example.com", identity.PermUseProduct, identity.PermAdministrator)
	key := e.addSoftPasskey(owner)
	confirmedChange(e, "assistants", map[string]any{"mode": "on", "administration": true})
	asked := e.ask(assistantToken(owner, everyScopeWithAdministration, ""), "PUT", "/api/v1/admin/features", `{"off":["blog"],"new_off":[]}`)
	signedIn := e.passkeyLogin(owner, key)
	for _, body := range []map[string]any{{}, {"code": "123456"}} {
		if status, out := signedIn.approve(asked.ID, body); status != http.StatusForbidden || !strings.Contains(out, "passkey_confirmation_required") {
			t.Fatalf("approved with the passkey of the sign-in alone (%v): %d %s", body, status, out)
		}
	}
	if e.refusedApprovals("passkey_confirmation_required") != 2 || e.pendingStatus(asked.ID) != "pending" {
		t.Fatal("the refusals are not in the audit log, or the action changed")
	}
	begun := signedIn.ok("POST", "/api/v1/auth/reauth/passkey/begin", nil)
	signedIn.want(http.StatusNoContent, "POST", "/api/v1/auth/reauth/passkey/finish", map[string]any{"token": begun["token"],
		"response": key.assert(t, begun["options"].(map[string]any), true)})
	if status, out := signedIn.approve(asked.ID, map[string]any{}); status != http.StatusOK {
		t.Fatalf("approving after confirming with the passkey: %d %s", status, out)
	}
	if off, _ := owner.ok("GET", "/api/v1/admin/features", nil)["off"].([]any); len(off) != 1 {
		t.Fatalf("the approved change did not run: %v", off)
	}
}
