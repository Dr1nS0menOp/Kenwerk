// SPDX-License-Identifier: Apache-2.0

package nextcloud

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// A return without the flow cookie is refused, and the state is spent: the same state with the
// right cookie afterwards finds nothing, and Nextcloud is never asked for tokens.
func TestAReturnWithoutTheFlowCookieIsRefusedAndSpendsTheState(t *testing.T) {
	w := newWorld(t)
	st, state := w.started(w.ann)
	code := w.stub.issueCode("ann")
	path, err := w.svc.Callback(w.ctx, Return{State: state, Code: code})
	if err != nil || path.Kind != LandingLinkFailed {
		t.Fatalf("a return without the cookie ended at %v: %v", path, err)
	}
	if got := w.audited(ActionLinkRefused); len(got) != 1 || !strings.Contains(got[0], "bad_binding") {
		t.Errorf("the refusal was not audited with its reason: %v", got)
	}
	path, err = w.svc.Callback(w.ctx, Return{State: state, Code: code, Binding: st.Binding})
	if err != nil || path.Kind != LandingLinkFailed {
		t.Fatalf("the spent state was admitted: %v %v", path, err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Errorf("%d accounts were stored", n)
	}
	if w.stub.exchanged() != 0 {
		t.Errorf("Nextcloud was asked %d times for tokens", w.stub.exchanged())
	}
}

// A return whose flow cookie belongs to another browser's flow is refused: an attacker cannot slip
// their own Nextcloud account into someone else's Kenwerk.
func TestAReturnWithAForeignFlowCookieIsRefused(t *testing.T) {
	w := newWorld(t)
	other, _ := w.started(w.admin)
	_, state := w.started(w.ann)
	path, err := w.svc.Callback(w.ctx, Return{State: state, Code: w.stub.issueCode("mallory"), Binding: other.Binding})
	if err != nil || path.Kind != LandingLinkFailed {
		t.Fatalf("a foreign cookie ended at %v: %v", path, err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Errorf("%d accounts were stored", n)
	}
}

// A return that already linked the account is refused when it comes again: the state works once.
func TestAReplayedReturnIsRefused(t *testing.T) {
	w := newWorld(t)
	st, state := w.started(w.ann)
	in := Return{State: state, Code: w.stub.issueCode("ann"), Binding: st.Binding}
	if path, err := w.svc.Callback(w.ctx, in); err != nil || path.Kind != LandingLinkConfirm {
		t.Fatalf("the first return ended at %v: %v", path, err)
	}
	if path, err := w.svc.Callback(w.ctx, in); err != nil || path.Kind != LandingLinkFailed {
		t.Fatalf("the replay ended at %v: %v", path, err)
	}
	if w.stub.exchanged() != 1 {
		t.Errorf("the code was presented %d times", w.stub.exchanged())
	}
}

// A state older than ten minutes is refused.
func TestAnExpiredStateIsRefused(t *testing.T) {
	w := newWorld(t)
	st, state := w.started(w.ann)
	if _, err := w.pool.Pool.Exec(w.ctx, "UPDATE auth_challenges SET expires_at = now() - interval '1 second' WHERE kind = $1",
		challengeKind); err != nil {
		t.Fatal(err)
	}
	if path, _ := w.svc.Callback(w.ctx, Return{State: state, Code: w.stub.issueCode("ann"), Binding: st.Binding}); path.Kind != LandingLinkFailed {
		t.Fatalf("an expired state ended at %v", path)
	}
	if w.stub.exchanged() != 0 {
		t.Error("an expired state reached Nextcloud")
	}
}

// Anyone can send a return with a made-up state: it is logged without the code, never audited,
// since that would let anyone fill the audit log, and never reaches Nextcloud.
func TestAnUnknownStateIsLoggedWithoutTheCodeAndNotAudited(t *testing.T) {
	w := newWorld(t)
	code := w.stub.issueCode("ann")
	path, err := w.svc.Callback(w.ctx, Return{State: random("state"), Code: code, Binding: random("b")})
	if err != nil || path.Kind != LandingLinkFailed {
		t.Fatalf("an unknown state ended at %v: %v", path, err)
	}
	if got := w.audited(ActionLinkRefused); len(got) != 0 {
		t.Errorf("an unknown state was audited: %v", got)
	}
	w.mustNotContain("the log", w.logs.String(), code)
	if !strings.Contains(w.logs.String(), "bad_state") {
		t.Error("the refusal was not logged")
	}
}

// Nextcloud's refusal is kept by its OAuth code only; anything else in its place becomes unknown.
func TestARefusalOfNextcloudIsRecordedByItsCodeOnly(t *testing.T) {
	w := newWorld(t)
	for _, sent := range []string{"access_denied", "<script>alert(1)</script>"} {
		st, state := w.started(w.ann)
		if path, _ := w.svc.Callback(w.ctx, Return{State: state, ProviderError: sent, Binding: st.Binding}); path.Kind != LandingLinkFailed {
			t.Fatalf("a refusal ended at %v", path)
		}
	}
	got := strings.Join(w.audited(ActionLinkRefused), " ")
	if !strings.Contains(got, "provider_error:access_denied") || !strings.Contains(got, "provider_error:unknown") || strings.Contains(got, "script") {
		t.Errorf("the refusals were recorded as %s", got)
	}
}

// A link started for one connection cannot finish on another, made since.
func TestALinkStartedForAnotherConnectionIsRefused(t *testing.T) {
	w := newWorld(t)
	st, state := w.started(w.ann)
	if err := w.svc.Remove(w.ctx, w.caller(w.admin), w.conn.ID); err != nil {
		t.Fatal(err)
	}
	w.add(w.change())
	if path, _ := w.svc.Callback(w.ctx, Return{State: state, Code: w.stub.issueCode("ann"), Binding: st.Binding}); path.Kind != LandingLinkFailed {
		t.Fatalf("the return ended at %v", path)
	}
	if got := strings.Join(w.audited(ActionLinkRefused), " "); !strings.Contains(got, "other_connection") {
		t.Errorf("the refusal said %s", got)
	}
}

// Who may link is checked when the link starts and again when Nextcloud sends the person back: a
// guest may not by default, nor someone outside the chosen groups, nor someone who left meanwhile.
func TestOnlyPeopleTheConnectionLetsInMayLink(t *testing.T) {
	w := newWorld(t)
	guest := w.person("guest@example.com", identity.TypeGuest)
	if _, err := w.svc.StartLink(w.ctx, w.caller(guest)); !isForbidden(err) {
		t.Errorf("a guest started a link: %v", err)
	}
	group, err := w.people.CreateGroup(w.ctx, w.caller(w.admin), identity.NewGroup{Name: "Files people"})
	if err != nil {
		t.Fatal(err)
	}
	ch := w.change()
	ch.ClientSecret.Action, ch.ClientSecret.Value = "keep", ""
	ch.LinkWho, ch.LinkGroups = LinkChosenGroups, []uuid.UUID{group.ID}
	if _, err := w.svc.Change(w.ctx, w.caller(w.admin), w.conn.ID, ch); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.StartLink(w.ctx, w.caller(w.ann)); !isForbidden(err) {
		t.Errorf("someone outside the chosen groups started a link: %v", err)
	}
	if err := w.people.AddGroupMember(w.ctx, w.caller(w.admin), group.ID, w.ann); err != nil {
		t.Fatal(err)
	}
	st, state := w.started(w.ann)
	if err := w.people.SetUserStatus(w.ctx, w.caller(w.admin), w.ann, identity.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if path, _ := w.svc.Callback(w.ctx, Return{State: state, Code: w.stub.issueCode("ann"), Binding: st.Binding}); path.Kind != LandingLinkFailed {
		t.Fatalf("someone who left finished a link: %v", path)
	}
	if w.stub.exchanged() != 0 {
		t.Error("the return of someone who left reached Nextcloud")
	}
}

// After a link, the tokens are sealed in the database, and neither the person's own list, the
// audit nor the log holds them.
func TestTokensAreSealedAndShownNowhere(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	var access, refreshToken []byte
	if err := w.pool.Pool.QueryRow(w.ctx, "SELECT access_token_sealed, refresh_token_sealed FROM tool_accounts WHERE user_id = $1",
		w.ann).Scan(&access, &refreshToken); err != nil {
		t.Fatal(err)
	}
	var secrets []string
	for token := range w.stub.accesses {
		secrets = append(secrets, token)
	}
	for token := range w.stub.refreshes {
		secrets = append(secrets, token)
	}
	secrets = append(secrets, w.stub.clientSecret)
	w.mustNotContain("the sealed access token", string(access), secrets...)
	w.mustNotContain("the sealed refresh token", string(refreshToken), secrets...)
	mine, err := w.svc.Mine(w.ctx, w.caller(w.ann))
	if err != nil {
		t.Fatal(err)
	}
	listed, _ := json.Marshal(mine)
	w.mustNotContain("Connected tools", string(listed), secrets...)
	if len(mine) != 1 || mine[0].Account == nil || mine[0].Account.RemoteUser != "ann" {
		t.Errorf("Connected tools shows %s", listed)
	}
	conns, err := w.svc.List(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	shown, _ := json.Marshal(conns)
	w.mustNotContain("the list of connections", string(shown), secrets...)
	all := strings.Join(append(append(w.audited(ActionLinked), w.audited(ActionConnectionAdded)...), w.audited(ActionConnectionChanged)...), " ")
	w.mustNotContain("the audit", all, secrets...)
	w.mustNotContain("the log", w.logs.String(), secrets...)
}

// A sealed token opens only in its own place: the access token of one person is no refresh token,
// and is no token of another person.
func TestASealedTokenOpensOnlyInItsOwnPlace(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	var access []byte
	if err := w.pool.Pool.QueryRow(w.ctx, "SELECT access_token_sealed FROM tool_accounts WHERE user_id = $1", w.ann).Scan(&access); err != nil {
		t.Fatal(err)
	}
	c, p := w.conn.ID.String(), w.ann.String()
	if _, err := w.ring.Open(access, AccessTokenContext(c, p)); err != nil {
		t.Fatalf("the access token does not open in its place: %v", err)
	}
	for _, purpose := range []string{RefreshTokenContext(c, p), AccessTokenContext(c, w.admin.String()), ClientSecretContext(c)} {
		if _, err := w.ring.Open(access, purpose); err == nil {
			t.Errorf("the access token opened as %q", purpose)
		}
	}
}

// Unlinking deletes the tokens at once; unlinking with nothing linked says so.
func TestUnlinkingDeletesTheTokens(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	if err := w.svc.Unlink(w.ctx, w.caller(w.ann)); err != nil {
		t.Fatal(err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Errorf("%d accounts are left", n)
	}
	if len(w.audited(ActionUnlinked)) != 1 {
		t.Error("unlinking was not audited")
	}
	if err := w.svc.Unlink(w.ctx, w.caller(w.ann)); !apperr.IsNotFound(err) {
		t.Errorf("unlinking again answered %v", err)
	}
}

// Removing the connection deletes every person's tokens, in the same step, says how many people
// had linked, and tells the other modules.
func TestRemovingTheConnectionDeletesEveryAccount(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.link(w.admin, "admin")
	if err := w.svc.Remove(w.ctx, w.caller(w.admin), w.conn.ID); err != nil {
		t.Fatal(err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Errorf("%d accounts are left", n)
	}
	if got := w.audited(ActionConnectionRemoved); len(got) != 1 || !strings.Contains(got[0], `"linked_accounts":2`) {
		t.Errorf("the removal was audited as %v", got)
	}
	if n := w.count("SELECT count(*) FROM outbox_events WHERE type = $1", ActionConnectionRemoved); n != 1 {
		t.Errorf("%d outbox events of the removal", n)
	}
}

// Moving the connection to another server or another OAuth client needs the client secret again
// and removes every account: no other server receives the stored secret or anyone's tokens (D50).
func TestMovingTheConnectionNeedsTheSecretAndRemovesTheAccounts(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	moved := w.change()
	moved.Address = "https://cloud.example.org"
	moved.ClientSecret.Action, moved.ClientSecret.Value = "keep", ""
	if _, err := w.svc.Change(w.ctx, w.caller(w.admin), w.conn.ID, moved); err == nil {
		t.Fatal("the connection moved with the stored secret")
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 1 {
		t.Fatalf("a refused change removed accounts: %d left", n)
	}
	moved.ClientSecret.Action, moved.ClientSecret.Value = "set", random("secret")
	if _, err := w.svc.Change(w.ctx, w.caller(w.admin), w.conn.ID, moved); err != nil {
		t.Fatal(err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Errorf("%d accounts went along to the other server", n)
	}
	renamed := w.change()
	renamed.Address, renamed.Name = moved.Address, "Files of the office"
	renamed.ClientSecret.Action, renamed.ClientSecret.Value = "keep", ""
	if _, err := w.svc.Change(w.ctx, w.caller(w.admin), w.conn.ID, renamed); err != nil {
		t.Errorf("a new name on the same server needed the secret: %v", err)
	}
}

// While the operator's setting holds the client secret, the connection does not move to another
// server or client: that secret belongs to the current one, and the first check would post it to the
// new server. Once the setting is removed, the secret stored before still belongs to the current
// address only, and a move needs a new one (D50).
func TestAConnectionDoesNotMoveWhileTheOperatorHoldsTheSecret(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	locked := w.service()
	locked.o.SecretLock = &settings.Lock{Setting: "KENWERK_NEXTCLOUD_CLIENT_SECRET", Source: "environment"}
	locked.o.EnvironmentSecret = w.stub.clientSecret
	other := newStub(t)
	toServer, toClient := w.change(), w.change()
	toServer.Address, toClient.ClientID = other.srv.URL, other.clientID
	for what, moved := range map[string]Change{"another server": toServer, "another client": toClient} {
		moved.ClientSecret.Action, moved.ClientSecret.Value = "keep", ""
		if _, err := locked.Change(w.ctx, w.caller(w.admin), w.conn.ID, moved); !errors.Is(err, errMovedUnderLock) {
			t.Errorf("a move to %s under the setting answered %v", what, err)
		}
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 1 {
		t.Fatalf("a refused move removed accounts: %d left", n)
	}
	renamed := w.change()
	renamed.Name, renamed.ClientSecret.Action, renamed.ClientSecret.Value = "Files of the office", "keep", ""
	if _, err := locked.Change(w.ctx, w.caller(w.admin), w.conn.ID, renamed); err != nil {
		t.Fatalf("a new name under the setting was refused: %v", err)
	}
	// The setting is removed: the stored secret still works where it was given.
	w.checkWorks(w.svc, w.stub)
	stay := toServer
	stay.ClientSecret.Action, stay.ClientSecret.Value = "keep", ""
	if _, err := w.svc.Change(w.ctx, w.caller(w.admin), w.conn.ID, stay); err == nil {
		t.Fatal("after the setting went, the connection moved with the stored secret")
	}
	toServer.ClientID, toServer.ClientSecret.Value = other.clientID, other.clientSecret
	if _, err := w.svc.Change(w.ctx, w.caller(w.admin), w.conn.ID, toServer); err != nil {
		t.Fatal(err)
	}
	w.checkWorks(w.svc, other)
}

// checkWorks runs a check of the connection with the administrator's account at stub, which
// accepts only its own client secret.
func (w *world) checkWorks(svc *Service, stub *stubNextcloud) {
	w.t.Helper()
	st, err := svc.StartCheck(w.ctx, w.caller(w.admin), w.conn.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	landed, err := svc.Callback(w.ctx, Return{State: stateOf(w.t, st.Redirect), Code: stub.issueCode("admin"), Binding: st.Binding})
	if err != nil || landed.Kind != LandingCheckWorked {
		w.t.Fatalf("the check ended at %v: %v", landed.Kind, err)
	}
}

// One Nextcloud per instance in these waves (D24).
func TestASecondNextcloudIsRefused(t *testing.T) {
	w := newWorld(t)
	_, err := w.svc.Add(w.ctx, w.caller(w.admin), w.change())
	if e, ok := apperr.As(err); !ok || e.Code != "connection_exists" {
		t.Errorf("a second Nextcloud answered %v", err)
	}
}

// A connection needs a secret: without one, nothing is stored.
func TestAConnectionWithoutASecretIsRefused(t *testing.T) {
	w := newWorld(t)
	if err := w.svc.Remove(w.ctx, w.caller(w.admin), w.conn.ID); err != nil {
		t.Fatal(err)
	}
	ch := w.change()
	ch.ClientSecret.Action, ch.ClientSecret.Value = "keep", ""
	if _, err := w.svc.Add(w.ctx, w.caller(w.admin), ch); !errors.Is(err, errNeedsSecret) {
		t.Errorf("a connection without a secret answered %v", err)
	}
}

// Check proves the sign-in with the administrator's own account and keeps no token; a wrong
// secret makes the status Refused.
func TestACheckProvesTheSignInAndKeepsNoToken(t *testing.T) {
	w := newWorld(t)
	conn, err := w.svc.Check(w.ctx, w.caller(w.admin), w.conn.ID)
	if err != nil || conn.Version != "31.0.4" {
		t.Fatalf("the check read %q: %v", conn.Version, err)
	}
	st, err := w.svc.StartCheck(w.ctx, w.caller(w.admin), w.conn.ID)
	if err != nil {
		t.Fatal(err)
	}
	path, err := w.svc.Callback(w.ctx, Return{State: stateOf(t, st.Redirect), Code: w.stub.issueCode("admin"), Binding: st.Binding})
	if err != nil || path.Kind != LandingCheckWorked {
		t.Fatalf("the check ended at %v: %v", path, err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Errorf("a check kept %d accounts", n)
	}
	list, _ := w.svc.List(w.ctx)
	if list[0].Status != StatusWorking {
		t.Errorf("the status is %s", list[0].Status)
	}
	w.stub.set(func(s *stubNextcloud) { s.clientSecret = random("rotated") })
	st, _ = w.svc.StartCheck(w.ctx, w.caller(w.admin), w.conn.ID)
	if path, _ := w.svc.Callback(w.ctx, Return{State: stateOf(t, st.Redirect), Code: w.stub.issueCode("admin"), Binding: st.Binding}); path.Kind != LandingCheckFailed {
		t.Fatalf("a check with a wrong secret ended at %v", path)
	}
	list, _ = w.svc.List(w.ctx)
	if list[0].Status != StatusRefused {
		t.Errorf("the status after a wrong secret is %s", list[0].Status)
	}
}

// A check that a person who is no system administrator any more returns from is refused.
func TestTheReturnOfACheckNeedsASystemAdministrator(t *testing.T) {
	w := newWorld(t)
	st, err := w.svc.StartCheck(w.ctx, w.caller(w.ann), w.conn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if path, _ := w.svc.Callback(w.ctx, Return{State: stateOf(t, st.Redirect), Code: w.stub.issueCode("ann"), Binding: st.Binding}); path.Kind != LandingCheckFailed {
		t.Fatalf("the check ended at %v", path)
	}
	if w.stub.exchanged() != 0 {
		t.Error("the check reached Nextcloud")
	}
}

// The status says Not reachable only after three failed checks in a row.
func TestTheStatusChangesOnlyAfterThreeFailedChecks(t *testing.T) {
	w := newWorld(t)
	w.stub.set(func(s *stubNextcloud) { s.statusDown = true })
	for i := 1; i <= 3; i++ {
		conn, err := w.svc.Check(w.ctx, w.caller(w.admin), w.conn.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := StatusNotChecked
		if i == 3 {
			want = StatusNotReachable
		}
		if conn.Status != want {
			t.Errorf("after %d failed checks the status is %s", i, conn.Status)
		}
	}
	w.stub.set(func(s *stubNextcloud) { s.statusDown = false })
	if conn, _ := w.svc.Check(w.ctx, w.caller(w.admin), w.conn.ID); conn.Status != StatusNotChecked {
		t.Errorf("after an answer the status is %s", conn.Status)
	}
}

// A person who may not link and has no account sees no tool; one who may sees it unlinked.
func TestConnectedToolsShowsWhatThePersonMayLink(t *testing.T) {
	w := newWorld(t)
	guest := w.person("guest@example.com", identity.TypeGuest)
	if mine, err := w.svc.Mine(w.ctx, w.caller(guest)); err != nil || len(mine) != 0 {
		t.Errorf("a guest sees %v: %v", mine, err)
	}
	mine, err := w.svc.Mine(w.ctx, w.caller(w.ann))
	if err != nil || len(mine) != 1 || !mine[0].MayLink || mine[0].Account != nil {
		t.Errorf("a member sees %+v: %v", mine, err)
	}
}

// A link whose code is being exchanged while the world changes stores nothing: the person was
// disabled, so their tokens would outlive their leaving, or the connection moved to another
// server or client, which the tokens do not belong to (D50, D53).
func TestALinkFinishingAfterTheWorldChangedStoresNothing(t *testing.T) {
	changes := map[string]string{
		"the person was disabled":           "UPDATE users SET status = 'disabled' WHERE id = $1",
		"the connection has another client": "UPDATE tool_connections SET client_id = 'another' WHERE $1::uuid IS NOT NULL",
		"the connection was removed":        "DELETE FROM tool_connections WHERE $1::uuid IS NOT NULL",
	}
	for what, change := range changes {
		t.Run(what, func(t *testing.T) {
			w := newWorld(t)
			st, state := w.started(w.ann)
			w.stub.set(func(s *stubNextcloud) {
				s.onExchange = func() {
					if _, err := w.pool.Pool.Exec(w.ctx, change, w.ann); err != nil {
						t.Error(err)
					}
				}
			})
			landed, err := w.svc.Callback(w.ctx, Return{State: state, Code: w.stub.issueCode("ann"), Binding: st.Binding})
			if err != nil || landed.Kind != LandingLinkConfirm {
				t.Fatalf("the link ended at %v: %v", landed, err)
			}
			if err := w.svc.Confirm(w.ctx, w.caller(w.ann), landed.Offer); !errors.Is(err, errLinkNotFinished) {
				t.Fatalf("confirming after %s answered %v", what, err)
			}
			if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
				t.Fatalf("%d account(s) stored after %s", n, what)
			}
			if len(w.audited(ActionLinked)) != 0 {
				t.Fatal("a link was audited as done")
			}
		})
	}
}
