// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// Changing one's own address (spec 108): a link at the new address, a notice at the old one,
// and an administrator's proposal the holder accepts while mail is not set up.

// mailsOf lists the mails of one kind, oldest first.
func (f *fakeMail) mailsOf(kind string) []identity.AccountMail {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []identity.AccountMail
	for _, m := range f.sent {
		if m.Kind == kind {
			out = append(out, m)
		}
	}
	return out
}

// tokenOf reads the token of the last mail of one kind.
func (f *fakeMail) tokenOf(t *testing.T, kind string) string {
	t.Helper()
	sent := f.mailsOf(kind)
	if len(sent) == 0 {
		t.Fatalf("no %s mail was sent", kind)
	}
	u, err := url.Parse(sent[len(sent)-1].Link)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("token")
}

func (u *user) askNewAddress(address string) {
	u.e.t.Helper()
	u.want(http.StatusAccepted, "POST", "/api/v1/me/email", map[string]any{"email": address})
}

func (u *user) confirmAddress(token string) (int, string) {
	u.e.t.Helper()
	return u.do("POST", "/api/v1/me/email/confirm", map[string]any{"token": token})
}

func (e *env) addressOf(id string) string {
	e.t.Helper()
	var email string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT email FROM users WHERE id = $1", id).Scan(&email); err != nil {
		e.t.Fatal(err)
	}
	return email
}

func wantLinkInvalid(t *testing.T, what string, status int, out string) {
	t.Helper()
	if status != http.StatusConflict || !strings.Contains(out, "link_invalid") {
		t.Fatalf("%s: %d %s", what, status, out)
	}
}

func TestAnAddressLinkThatIsWrongExpiredReplacedOrUsedIsRefused(t *testing.T) {
	e := newEnv(t)
	mail := withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)

	anna.askNewAddress("anna@new.example.com")
	first := mail.tokenOf(t, identity.MailEmailChangeConfirm)
	status, out := anna.confirmAddress("not-a-token")
	wantLinkInvalid(t, "a wrong link", status, out)

	e.sql("UPDATE auth_challenges SET expires_at = now() - interval '1 second' WHERE kind = 'email_change'")
	status, out = anna.confirmAddress(first)
	wantLinkInvalid(t, "an expired link", status, out)

	anna.askNewAddress("anna@new.example.com")
	second := mail.tokenOf(t, identity.MailEmailChangeConfirm)
	anna.askNewAddress("anna@newer.example.com")
	third := mail.tokenOf(t, identity.MailEmailChangeConfirm)
	status, out = anna.confirmAddress(second)
	wantLinkInvalid(t, "a replaced link", status, out)

	if status, out := anna.confirmAddress(third); status != http.StatusNoContent {
		t.Fatalf("the waiting link: %d %s", status, out)
	}
	status, out = anna.confirmAddress(third)
	wantLinkInvalid(t, "a used link", status, out)
	if got := e.addressOf(anna.id); got != "anna@newer.example.com" {
		t.Fatalf("the address is %q", got)
	}
}

// Without the session of the account that asked, a stranger who clicks a link would hand their
// address to someone else's account (D2).
func TestALinkConfirmsOnlyInTheSessionOfTheAccountThatAsked(t *testing.T) {
	e := newEnv(t)
	mail := withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	bob := e.user("bob@example.com", identity.PermUseProduct)

	anna.askNewAddress("anna@new.example.com")
	token := mail.tokenOf(t, identity.MailEmailChangeConfirm)
	status, out := bob.confirmAddress(token)
	wantLinkInvalid(t, "another account's session", status, out)
	if got := e.addressOf(bob.id); got != "bob@example.com" {
		t.Fatalf("bob's address became %q", got)
	}
	if status, _ := publicPost(e, "/api/v1/me/email/confirm", map[string]any{"token": token}); status != http.StatusUnauthorized {
		t.Fatalf("without a session: %d", status)
	}
	if status, out := anna.confirmAddress(token); status != http.StatusNoContent {
		t.Fatalf("the refusals must not use the link up: %d %s", status, out)
	}
}

func TestAnAddressTakenByTheTimeOfTheLinkIsRefusedAndTheRequestSaysNothing(t *testing.T) {
	e := newEnv(t)
	mail := withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	e.user("bob@example.com", identity.PermUseProduct)

	taken := anna.want(http.StatusAccepted, "POST", "/api/v1/me/email", map[string]any{"email": "BOB@example.com"})
	free := anna.want(http.StatusAccepted, "POST", "/api/v1/me/email", map[string]any{"email": "free@example.com"})
	if strings.Contains(taken, "taken") || strings.Contains(free, "taken") {
		t.Fatalf("the answer tells a taken address apart: %s %s", taken, free)
	}
	anna.askNewAddress("bob@example.com")
	status, out := anna.confirmAddress(mail.tokenOf(t, identity.MailEmailChangeConfirm))
	if status != http.StatusConflict || !strings.Contains(out, "email_taken") {
		t.Fatalf("a taken address: %d %s", status, out)
	}
	if got := e.addressOf(anna.id); got != "anna@example.com" {
		t.Fatalf("the address is %q", got)
	}
}

func TestAnAddressThatIsNoAddressOrTheSameOrReservedIsRefused(t *testing.T) {
	e := newEnv(t)
	withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	for _, address := range []string{"", "not an address", "anna@example.com", " ANNA@example.com ", "x@former.invalid"} {
		anna.want(http.StatusBadRequest, "POST", "/api/v1/me/email", map[string]any{"email": address})
	}
	if e.auditActions("user.email_change_requested") != 0 {
		t.Fatal("a refused request was audited as asked")
	}
}

func TestTheIdentityProviderOwnsTheAddressOfItsAccounts(t *testing.T) {
	e := newEnv(t)
	withMail(e)
	root := admin(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	e.sql("UPDATE users SET source = 'oidc' WHERE id = $1", anna.id)

	out := anna.want(http.StatusConflict, "POST", "/api/v1/me/email", map[string]any{"email": "anna@new.example.com"})
	if !strings.Contains(out, "managed_by_provider") {
		t.Fatalf("a provider account: %s", out)
	}
	e.app.Identity().SetMailer(nil, "http://example.test")
	out = root.want(http.StatusConflict, "POST", "/api/v1/admin/users/"+anna.id+"/email-proposal", map[string]any{"email": "anna@new.example.com"})
	if !strings.Contains(out, "managed_by_provider") {
		t.Fatalf("a proposal for a provider account: %s", out)
	}
}

func TestWithoutMailAPersonCannotAskForANewAddressThemselves(t *testing.T) {
	e := newEnv(t)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	out := anna.want(http.StatusConflict, "POST", "/api/v1/me/email", map[string]any{"email": "anna@new.example.com"})
	if !strings.Contains(out, "mail_not_set_up") {
		t.Fatalf("a request without mail: %s", out)
	}
	anna.want(http.StatusNotFound, "POST", "/api/v1/me/email/proposal/accept", nil)
	anna.want(http.StatusForbidden, "POST", "/api/v1/admin/users/"+anna.id+"/email-proposal", map[string]any{"email": "anna@new.example.com"})
}

func (u *user) proposeAddress(id, address string) {
	u.e.t.Helper()
	u.want(http.StatusNoContent, "POST", "/api/v1/admin/users/"+id+"/email-proposal", map[string]any{"email": address})
}

// The old address stays the one for login until the holder accepts with a fresh login (D9).
func TestAProposalWaitsUntilTheHolderAcceptsItWithAFreshLogin(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	root.proposeAddress(anna.id, "anna@new.example.com")
	state := anna.ok("GET", "/api/v1/me/email", nil)
	if proposal, _ := state["proposal"].(map[string]any); proposal == nil || proposal["email"] != "anna@new.example.com" {
		t.Fatalf("the proposal is not shown: %v", state)
	}
	if got := e.login(e.client(), "anna@new.example.com", adminPassword); got == http.StatusOK || e.addressOf(anna.id) != "anna@example.com" {
		t.Fatal("a proposal changed the address before it was accepted")
	}

	e.sql("UPDATE sessions SET created_at = now() - interval '11 minutes' WHERE user_id = $1", anna.id)
	if out := anna.want(http.StatusForbidden, "POST", "/api/v1/me/email/proposal/accept", nil); !strings.Contains(out, "reauth_required") {
		t.Fatalf("accepting needs a fresh login: %s", out)
	}
	anna.ok("POST", "/api/v1/auth/reauth", map[string]any{"password": adminPassword})
	anna.want(http.StatusNoContent, "POST", "/api/v1/me/email/proposal/accept", nil)
	if got := e.login(e.client(), "anna@new.example.com", adminPassword); got != http.StatusOK || e.addressOf(anna.id) != "anna@new.example.com" {
		t.Fatalf("the accepted address does not log in: %d", got)
	}
	if e.auditActions("user.email_proposed") != 1 || e.auditActions("user.email_changed") != 1 {
		t.Fatal("a proposal and its acceptance must be audited")
	}
}

func TestAProposalCanBeDeclined(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	anna.want(http.StatusNotFound, "DELETE", "/api/v1/me/email/proposal", nil)
	root.proposeAddress(anna.id, "anna@new.example.com")
	anna.want(http.StatusNoContent, "DELETE", "/api/v1/me/email/proposal", nil)
	if state := anna.ok("GET", "/api/v1/me/email", nil); state["proposal"] != nil {
		t.Fatalf("a declined proposal stays: %v", state)
	}
	anna.want(http.StatusNotFound, "POST", "/api/v1/me/email/proposal/accept", nil)
	if e.auditActions("user.email_proposal_declined") != 1 {
		t.Fatal("declining must be audited")
	}
}

func TestProposingAnAddressNeedsAFreshLogin(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	e.sql("UPDATE sessions SET created_at = now() - interval '11 minutes' WHERE user_id = $1", root.id)
	out := root.want(http.StatusForbidden, "POST", "/api/v1/admin/users/"+anna.id+"/email-proposal", map[string]any{"email": "anna@new.example.com"})
	if !strings.Contains(out, "reauth_required") {
		t.Fatalf("a stale login: %s", out)
	}
}

// With mail the new address proves itself by a link, so an administrator proposes none (D9).
func TestNoAddressIsProposedWhileMailIsSetUp(t *testing.T) {
	e := newEnv(t)
	withMail(e)
	root := admin(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	out := root.want(http.StatusConflict, "POST", "/api/v1/admin/users/"+anna.id+"/email-proposal", map[string]any{"email": "anna@new.example.com"})
	if !strings.Contains(out, "mail_set_up") {
		t.Fatalf("a proposal while mail is set up: %s", out)
	}
}

func TestAskingForANewAddressNeedsAFreshLogin(t *testing.T) {
	e := newEnv(t)
	withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	e.sql("UPDATE sessions SET created_at = now() - interval '11 minutes' WHERE user_id = $1", anna.id)
	out := anna.want(http.StatusForbidden, "POST", "/api/v1/me/email", map[string]any{"email": "anna@new.example.com"})
	if !strings.Contains(out, "reauth_required") {
		t.Fatalf("a stale login: %s", out)
	}
}

func TestAProposalThatExpiredOrWhoseAddressChangedIsNotAccepted(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	propose := func(address string) {
		root.want(http.StatusNoContent, "POST", "/api/v1/admin/users/"+anna.id+"/email-proposal", map[string]any{"email": address})
	}
	propose("anna@new.example.com")
	e.sql("UPDATE auth_challenges SET expires_at = now() - interval '1 second' WHERE kind = 'email_proposal'")
	anna.want(http.StatusNotFound, "POST", "/api/v1/me/email/proposal/accept", nil)

	propose("anna@new.example.com")
	e.sql("UPDATE users SET email = 'anna@other.example.com' WHERE id = $1", anna.id)
	out := anna.want(http.StatusConflict, "POST", "/api/v1/me/email/proposal/accept", nil)
	if !strings.Contains(out, "proposal_invalid") {
		t.Fatalf("a proposal for an address that changed: %s", out)
	}
	if got := e.addressOf(anna.id); got != "anna@other.example.com" {
		t.Fatalf("the address: %q", got)
	}
}

// A reset link an administrator handed over before the change went to the old address (D4).
func TestAnAcceptedProposalEndsWaitingResetLinks(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	sent := root.ok("POST", "/api/v1/admin/users/"+anna.id+"/reset-password", nil)
	link, _ := sent["link"].(string)
	u, err := url.Parse(link)
	if err != nil || u.Query().Get("token") == "" {
		t.Fatalf("no reset link: %v %v", sent, err)
	}
	root.want(http.StatusNoContent, "POST", "/api/v1/admin/users/"+anna.id+"/email-proposal", map[string]any{"email": "anna@new.example.com"})
	anna.want(http.StatusNoContent, "POST", "/api/v1/me/email/proposal/accept", nil)
	status, out := publicPost(e, "/api/v1/auth/reset", map[string]any{"token": u.Query().Get("token"), "password": "a brand new long passphrase"})
	wantLinkInvalid(t, "a reset link from before the change", status, out)
}

// Changing an account's address is as strong as resetting its sign-in, so an administrator who
// is no system administrator cannot propose one for a system administrator.
func TestOnlyASystemAdministratorProposesAnAddressForOne(t *testing.T) {
	e := newEnv(t)
	plain := e.user("plain@example.com", identity.PermUseProduct, identity.PermAdministrator)
	system := e.user("system@example.com", identity.PermUseProduct, identity.PermAdministrator, identity.PermSystemAdministrator)
	out := plain.want(http.StatusConflict, "POST", "/api/v1/admin/users/"+system.id+"/email-proposal", map[string]any{"email": "system@new.example.com"})
	if !strings.Contains(out, "needs_system_administrator") {
		t.Fatalf("a proposal for a system administrator: %s", out)
	}
}

func TestAProposalCannotTakeAnAddressInUse(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	e.user("bob@example.com", identity.PermUseProduct)
	root.want(http.StatusNoContent, "POST", "/api/v1/admin/users/"+anna.id+"/email-proposal", map[string]any{"email": "bob@example.com"})
	out := anna.want(http.StatusConflict, "POST", "/api/v1/me/email/proposal/accept", nil)
	if !strings.Contains(out, "email_taken") {
		t.Fatalf("a taken address: %s", out)
	}
}

func TestAFloodOfAddressChangesIsRefused(t *testing.T) {
	e := newEnv(t)
	withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	for _, address := range []string{"a1@example.com", "a2@example.com", "a3@example.com"} {
		anna.askNewAddress(address)
	}
	anna.want(http.StatusTooManyRequests, "POST", "/api/v1/me/email", map[string]any{"email": "a4@example.com"})

	// The new address has its own count, whoever asks (SEC-190).
	bob := e.user("bob@example.com", identity.PermUseProduct)
	carol := e.user("carol@example.com", identity.PermUseProduct)
	bob.askNewAddress("shared@example.com")
	bob.askNewAddress("shared@example.com")
	carol.askNewAddress("shared@example.com")
	carol.want(http.StatusTooManyRequests, "POST", "/api/v1/me/email", map[string]any{"email": "shared@example.com"})
}

func TestARefusedRequestDoesNotCountAgainstTheLimit(t *testing.T) {
	e := newEnv(t)
	withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	for range 4 {
		anna.want(http.StatusBadRequest, "POST", "/api/v1/me/email", map[string]any{"email": "anna@example.com"})
	}
	anna.askNewAddress("anna@new.example.com")
}

func TestAResetCancelsAWaitingChangeAndAChangeEndsWaitingResetLinks(t *testing.T) {
	e := newEnv(t)
	mail := withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)

	anna.askNewAddress("anna@new.example.com")
	change := mail.tokenOf(t, identity.MailEmailChangeConfirm)
	publicPost(e, "/api/v1/auth/forgot", map[string]any{"email": "anna@example.com"})
	next := "a brand new long passphrase"
	waitForMail(t, mail, identity.MailReset, 1)
	if status, out := publicPost(e, "/api/v1/auth/reset", map[string]any{"token": mail.tokenOf(t, identity.MailReset), "password": next}); status != http.StatusNoContent {
		t.Fatalf("reset: %d %s", status, out)
	}
	again := &user{e: e, c: e.client(), email: "anna@example.com", id: anna.id}
	if got := e.login(again.c, "anna@example.com", next); got != http.StatusOK {
		t.Fatalf("login after the reset: %d", got)
	}
	status, out := again.confirmAddress(change)
	wantLinkInvalid(t, "a change from before a reset", status, out)

	publicPost(e, "/api/v1/auth/forgot", map[string]any{"email": "anna@example.com"})
	waitForMail(t, mail, identity.MailReset, 2)
	reset := mail.tokenOf(t, identity.MailReset)
	again.askNewAddress("anna@new.example.com")
	if status, out := again.confirmAddress(mail.tokenOf(t, identity.MailEmailChangeConfirm)); status != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", status, out)
	}
	status, out = publicPost(e, "/api/v1/auth/reset", map[string]any{"token": reset, "password": next + " again"})
	wantLinkInvalid(t, "a reset link sent to the old address", status, out)
}

// waitForMail waits for the work that the forgot route runs beside its answer.
func waitForMail(t *testing.T, mail *fakeMail, kind string, n int) {
	t.Helper()
	waitFor(t, kind+" mail", func() bool { return len(mail.mailsOf(kind)) >= n })
}

// Asking changes nothing yet: the link goes to the new address, a notice to the old one (D3).
func TestAskingForANewAddressMailsBothAndChangesNothingYet(t *testing.T) {
	e := newEnv(t)
	mail := withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)

	anna.askNewAddress("Anna@New.example.com")
	link := mail.mailsOf(identity.MailEmailChangeConfirm)
	told := mail.mailsOf(identity.MailEmailChangeRequested)
	if len(link) != 1 || link[0].To != "anna@new.example.com" || !strings.Contains(link[0].Link, "/me/email?token=") {
		t.Fatalf("the link: %+v", link)
	}
	if len(told) != 1 || told[0].To != "anna@example.com" || told[0].Link != "" {
		t.Fatalf("the notice to the old address: %+v", told)
	}
	state := anna.ok("GET", "/api/v1/me/email", nil)
	if pending, _ := state["pending"].(map[string]any); pending == nil || pending["email"] != "anna@new.example.com" {
		t.Fatalf("the waiting change: %v", state)
	}
	if got := e.login(e.client(), "anna@new.example.com", adminPassword); got == http.StatusOK {
		t.Fatal("the new address logs in before the link")
	}
}

func TestAChangeTellsBothAddressesAndMovesTheLogin(t *testing.T) {
	e := newEnv(t)
	mail := withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)

	anna.askNewAddress("anna@new.example.com")
	if status, out := anna.confirmAddress(mail.tokenOf(t, identity.MailEmailChangeConfirm)); status != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", status, out)
	}
	done := mail.mailsOf(identity.MailEmailChanged)
	if len(done) != 1 || done[0].To != "anna@example.com" || strings.Contains(done[0].Link, "new.example.com") {
		t.Fatalf("the notice that it changed: %+v", done)
	}
	anna.want(http.StatusOK, "GET", "/api/v1/me", nil)
	if old, next := e.login(e.client(), "anna@example.com", adminPassword), e.login(e.client(), "anna@new.example.com", adminPassword); old == http.StatusOK || next != http.StatusOK {
		t.Fatalf("logins after the change: the old address %d, the new one %d", old, next)
	}
	if e.auditActions("user.email_change_requested") != 1 || e.auditActions("user.email_changed") != 1 || e.outboxCount("user.email_changed") != 1 {
		t.Fatal("a change must be audited and reach the outbox")
	}
}

func TestAWaitingChangeCanBeCancelled(t *testing.T) {
	e := newEnv(t)
	mail := withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	anna.want(http.StatusNotFound, "DELETE", "/api/v1/me/email/pending", nil)
	anna.askNewAddress("anna@new.example.com")
	anna.want(http.StatusNoContent, "DELETE", "/api/v1/me/email/pending", nil)
	status, out := anna.confirmAddress(mail.tokenOf(t, identity.MailEmailChangeConfirm))
	wantLinkInvalid(t, "a cancelled change", status, out)
	if state := anna.ok("GET", "/api/v1/me/email", nil); state["pending"] != nil {
		t.Fatalf("the cancelled change stays: %v", state)
	}
	if e.auditActions("user.email_change_cancelled") != 1 {
		t.Fatal("cancelling must be audited")
	}
}

// A link is checked against the account as it is when it is followed, not as it was asked (D4).
func TestALinkIsRefusedWhenTheAccountChangedSinceItWasAsked(t *testing.T) {
	e := newEnv(t)
	mail := withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)

	anna.askNewAddress("anna@new.example.com")
	token := mail.tokenOf(t, identity.MailEmailChangeConfirm)
	e.sql("UPDATE users SET email = 'anna@other.example.com' WHERE id = $1", anna.id)
	status, out := anna.confirmAddress(token)
	wantLinkInvalid(t, "an address that changed meanwhile", status, out)

	e.sql("UPDATE users SET email = 'anna@example.com' WHERE id = $1", anna.id)
	anna.askNewAddress("anna@new.example.com")
	token = mail.tokenOf(t, identity.MailEmailChangeConfirm)
	e.sql("UPDATE users SET source = 'scim' WHERE id = $1", anna.id)
	status, out = anna.confirmAddress(token)
	wantLinkInvalid(t, "an account a provider took over", status, out)
	if got := e.addressOf(anna.id); got != "anna@example.com" {
		t.Fatalf("the address: %q", got)
	}
}

// Through a token a change asks the person, and a link is never followed (D10).
func TestATokenAsksForAChangeOfAddressAndNeverFollowsTheLink(t *testing.T) {
	e := newEnv(t)
	mail := withMail(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	token := e.tokenWith(anna, []string{identity.ScopeAccountRead, identity.ScopeAccountWrite}, "")
	bearer := func(method, path, body string) (int, string) {
		resp, out := e.do(e.client(), method, path, body, "Authorization", "Bearer "+token, "Content-Type", "application/json")
		return resp.StatusCode, out
	}
	if _, out := bearer("POST", "/api/v1/me/email", `{"email":"anna@new.example.com"}`); !strings.Contains(out, "approval_required") {
		t.Fatalf("a token's request must ask: %s", out)
	}
	if n := len(mail.mailsOf(identity.MailEmailChangeConfirm)); n != 0 {
		t.Fatalf("an unapproved request sent %d links", n)
	}
	anna.askNewAddress("anna@new.example.com")
	status, out := bearer("POST", "/api/v1/me/email/confirm", `{"token":"`+mail.tokenOf(t, identity.MailEmailChangeConfirm)+`"}`)
	if status != http.StatusForbidden || !strings.Contains(out, "session_only") {
		t.Fatalf("a token followed a link: %d %s", status, out)
	}
	if status, out := bearer("GET", "/api/v1/me/email", ""); status != http.StatusOK || !strings.Contains(out, "anna@new.example.com") {
		t.Fatalf("a token reads the waiting change: %d %s", status, out)
	}
}

func TestAServiceAccountHasNoAddressToChange(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	m := root.ok("POST", "/api/v1/admin/service-accounts", map[string]any{"name": "Robot"})
	id, _ := m["id"].(string)
	out := root.want(http.StatusConflict, "POST", "/api/v1/admin/users/"+id+"/email-proposal", map[string]any{"email": "robot@example.com"})
	if !strings.Contains(out, "not_allowed") {
		t.Fatalf("a service account: %s", out)
	}
}
