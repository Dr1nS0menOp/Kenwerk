// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// sessionsOf counts the sessions a person has.
func sessionsOf(u *user) int {
	u.e.t.Helper()
	return u.e.count("SELECT count(*) FROM sessions WHERE user_id = $1", u.id)
}

func logoutsOf(u *user) int {
	u.e.t.Helper()
	return u.e.audited("action = 'auth.logout' AND actor_id = $1", u.id)
}

func TestSigningInEndsTheSessionTheBrowserHeld(t *testing.T) {
	e := newEnv(t)
	ann := e.user("ann@example.com", identity.PermUseProduct)
	bob := e.user("bob@example.com", identity.PermUseProduct)
	elsewhere := e.client()
	if got := e.login(elsewhere, ann.email, adminPassword); got != http.StatusOK {
		t.Fatalf("a second browser of ann: %d", got)
	}
	bobsBefore := sessionsOf(bob)

	if got := e.login(ann.c, bob.email, adminPassword); got != http.StatusOK {
		t.Fatalf("bob on the browser of ann: %d", got)
	}
	if n := sessionsOf(ann); n != 1 {
		t.Fatalf("ann has %d sessions, want only the one of her other browser", n)
	}
	if resp, _ := e.do(elsewhere, "GET", "/api/v1/me", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("the other browser of ann was signed out: %d", resp.StatusCode)
	}
	if n := logoutsOf(ann); n != 1 {
		t.Fatalf("the audit log holds %d logouts of ann, want 1", n)
	}
	if n := sessionsOf(bob); n != bobsBefore+1 {
		t.Fatalf("bob has %d sessions, want %d", n, bobsBefore+1)
	}
}

func TestASignInThatFailsEndsNoSession(t *testing.T) {
	e := newEnv(t)
	ann := e.user("ann@example.com", identity.PermUseProduct)
	if got := e.login(ann.c, "bob@example.com", "not the password at all"); got != http.StatusUnauthorized {
		t.Fatalf("a wrong password got %d", got)
	}
	ann.ok("GET", "/api/v1/me", nil)
	if n := logoutsOf(ann); n != 0 {
		t.Fatalf("a wrong password signed ann out: %d logouts", n)
	}
}

func TestASignInThatStillWaitsForItsSecondFactorEndsNoSession(t *testing.T) {
	e := newEnv(t)
	ann := e.user("ann@example.com", identity.PermUseProduct)
	bob := e.user("bob@example.com", identity.PermUseProduct)
	secret, _ := bob.enrolTOTP()
	answer := ann.ok("POST", "/api/v1/auth/login", map[string]string{"email": bob.email, "password": adminPassword})
	if answer["mfa_required"] != true {
		t.Fatalf("no second factor was asked for: %v", answer)
	}
	ann.ok("GET", "/api/v1/me", nil)

	ann.want(http.StatusUnauthorized, "POST", "/api/v1/auth/login/totp",
		map[string]any{"mfa_token": answer["mfa_token"], "code": "000000"})
	ann.ok("GET", "/api/v1/me", nil)
	if n := sessionsOf(ann); n != 1 {
		t.Fatalf("ann has %d sessions before the second factor was right", n)
	}

	ann.ok("POST", "/api/v1/auth/login/totp", map[string]any{"mfa_token": answer["mfa_token"], "code": totpCode(t, secret, 1)})
	if n := sessionsOf(ann); n != 0 {
		t.Fatalf("ann has %d sessions after bob signed in with both factors", n)
	}
}

func TestSigningInThroughTheProviderEndsTheSessionTheBrowserHeld(t *testing.T) {
	p := newIDP(t)
	e := newEnvWithOIDC(t, p)
	c := noRedirect()
	for _, name := range []string{"ann", "bob"} {
		claims := map[string]any{"sub": name, "email": name + "@example.com", "name": name, "email_verified": true}
		if to := e.oidcLogin(p, c, claims); to != "/" {
			t.Fatalf("the login of %s ended at %q", name, to)
		}
	}
	if n := e.count("SELECT count(*) FROM sessions"); n != 1 {
		t.Fatalf("%d sessions are open, want only the last one", n)
	}
	e.do(c, "GET", "/api/v1/auth/oidc/callback?state=forged&code=x", "")
	if resp, _ := e.do(c, "GET", "/api/v1/me", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("a refused return of the provider ended the session: %d", resp.StatusCode)
	}
}

// withPerson adds to the answer of a passkey whose it is, as a device does when no email was typed.
func withPerson(t *testing.T, answer json.RawMessage, personID string) json.RawMessage {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(answer, &out); err != nil {
		t.Fatal(err)
	}
	id := uuid.MustParse(personID)
	out["response"].(map[string]any)["userHandle"] = base64.RawURLEncoding.EncodeToString(id[:])
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSigningInWithAPasskeyEndsTheSessionTheBrowserHeld(t *testing.T) {
	const alone, second = "/api/v1/auth/passkey", "/api/v1/auth/login/passkey"
	for name, route := range map[string]string{"instead of a password": alone, "after the password": second} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			ann := e.user("ann@example.com", identity.PermUseProduct)
			bob := e.user("bob@example.com", identity.PermUseProduct)
			key := e.addSoftPasskey(bob)
			answer := map[string]any{}
			if route == second {
				_, step := passwordLogin(t, e, ann.c, bob.email)
				answer["mfa_token"] = step.MFAToken
			}
			begun := ann.ok("POST", route+"/begin", answer)
			answer["token"], answer["response"] = begun["token"], json.RawMessage("{}")
			ann.want(http.StatusUnauthorized, "POST", route+"/finish", answer)
			if n := sessionsOf(ann); n != 1 {
				t.Fatalf("ann has %d sessions after a passkey that was refused, want 1", n)
			}

			delete(answer, "token")
			delete(answer, "response")
			begun = ann.ok("POST", route+"/begin", answer)
			answer["token"] = begun["token"]
			answer["response"] = withPerson(t, key.assert(t, begun["options"].(map[string]any), true), bob.id)
			ann.ok("POST", route+"/finish", answer)
			if sessions, logouts := sessionsOf(ann), logoutsOf(ann); sessions != 0 || logouts != 1 {
				t.Fatalf("ann has %d sessions and %d logouts, want 0 and 1", sessions, logouts)
			}
			if me := ann.ok("GET", "/api/v1/me", nil)["user"].(map[string]any); me["id"] != bob.id {
				t.Fatalf("the browser is signed in as %v, want bob", me["id"])
			}
		})
	}
}
