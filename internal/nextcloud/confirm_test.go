// SPDX-License-Identifier: Apache-2.0

package nextcloud

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// On a shared computer, another person who signed in after the link started cannot take the account
// it brought: the return stores nothing, the confirmation of the other person is refused and audited,
// and the waiting account is gone.
func TestAnotherPersonOnTheSameBrowserCannotTakeTheLink(t *testing.T) {
	w := newWorld(t)
	offer := w.returned(w.ann, "ann")
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Fatalf("the return itself stored %d accounts", n)
	}
	if err := w.svc.Confirm(w.ctx, w.caller(w.admin), offer); !errors.Is(err, errLinkNotFinished) {
		t.Fatalf("another person's confirmation answered %v", err)
	}
	if got := strings.Join(w.audited(ActionLinkRefused), " "); !strings.Contains(got, "other_person") {
		t.Errorf("the refusal was audited as %s", got)
	}
	if err := w.svc.Confirm(w.ctx, w.caller(w.ann), offer); !errors.Is(err, errLinkNotFinished) {
		t.Errorf("the waiting account outlived a refused confirmation: %v", err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Errorf("%d accounts were stored", n)
	}
}

// A flow cookie set from a neighbouring site carries the attacker's own link into the victim's
// browser: the return parks the attacker's account for the attacker, the victim's session cannot
// confirm it, and the attacker cannot confirm with the value they planted.
func TestATossedFlowCookieLinksNothingToTheVictim(t *testing.T) {
	w := newWorld(t)
	mallory := w.person("mallory@example.com", identity.TypeMember)
	st, state := w.started(mallory)
	landed, err := w.svc.Callback(w.ctx, Return{State: state, Code: w.stub.issueCodeFor("mallory", w.challengeOf(st.Redirect)),
		Binding: st.Binding})
	if err != nil || landed.Kind != LandingLinkConfirm {
		t.Fatalf("the return ended at %v: %v", landed, err)
	}
	if err := w.svc.Confirm(w.ctx, w.caller(w.ann), landed.Offer); !errors.Is(err, errLinkNotFinished) {
		t.Fatalf("the victim's session confirmed the attacker's link: %v", err)
	}
	if err := w.svc.Confirm(w.ctx, w.caller(mallory), st.Binding); !errors.Is(err, errLinkNotFinished) {
		t.Errorf("the planted value confirmed a link: %v", err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Errorf("%d accounts were stored", n)
	}
}

// Logging out ends the round trips a person has open: a started link no longer comes back, and an
// account waiting to be confirmed is gone.
func TestEndingTheRoundTripsDropsStartedAndWaitingLinks(t *testing.T) {
	w := newWorld(t)
	offer := w.returned(w.ann, "ann")
	st, state := w.started(w.ann)
	w.started(w.admin)
	if err := w.svc.EndRoundTrips(w.ctx, w.ann); err != nil {
		t.Fatal(err)
	}
	if landed, _ := w.svc.Callback(w.ctx, Return{State: state, Code: w.stub.issueCode("ann"), Binding: st.Binding}); landed.Kind != LandingLinkFailed {
		t.Errorf("a started link came back after the round trips ended: %v", landed)
	}
	if err := w.svc.Confirm(w.ctx, w.caller(w.ann), offer); !errors.Is(err, errLinkNotFinished) {
		t.Errorf("a waiting link was confirmed after the round trips ended: %v", err)
	}
	if n := w.count("SELECT count(*) FROM auth_challenges WHERE kind = $1 AND user_id = $2", challengeKind, w.admin); n != 1 {
		t.Errorf("ending Ann's round trips touched another person's: %d left", n)
	}
}

// A waiting account is confirmed only for the connection it came from: not after the connection was
// removed and added again with the same address and client, nor after its address changed.
func TestAWaitingLinkIsConfirmedOnlyForItsOwnConnection(t *testing.T) {
	t.Run("the connection was added again", func(t *testing.T) {
		w := newWorld(t)
		offer := w.returned(w.ann, "ann")
		if err := w.svc.Remove(w.ctx, w.caller(w.admin), w.conn.ID); err != nil {
			t.Fatal(err)
		}
		w.conn = w.add(w.change())
		w.mustRefuse(offer, "other_connection")
	})
	t.Run("the address changed", func(t *testing.T) {
		w := newWorld(t)
		offer := w.returned(w.ann, "ann")
		ch := w.change()
		ch.Address, ch.ClientSecret.Action, ch.ClientSecret.Value = w.stub.srv.URL+"/cloud", "keep", ""
		if _, err := w.svc.Change(w.ctx, w.caller(w.admin), w.conn.ID, ch); err != nil {
			t.Fatal(err)
		}
		w.mustRefuse(offer, "other_connection")
	})
}

// A return for a link that started before the address changed is refused before Nextcloud is asked.
func TestAReturnAfterTheAddressChangedIsRefused(t *testing.T) {
	w := newWorld(t)
	st, state := w.started(w.ann)
	ch := w.change()
	ch.Address, ch.ClientSecret.Action, ch.ClientSecret.Value = w.stub.srv.URL+"/cloud", "keep", ""
	if _, err := w.svc.Change(w.ctx, w.caller(w.admin), w.conn.ID, ch); err != nil {
		t.Fatal(err)
	}
	if landed, _ := w.svc.Callback(w.ctx, Return{State: state, Code: w.stub.issueCode("ann"), Binding: st.Binding}); landed.Kind != LandingLinkFailed {
		t.Fatalf("the return ended at %v", landed)
	}
	if w.stub.exchanged() != 0 {
		t.Error("the return reached Nextcloud")
	}
}

// A code Nextcloud gave to a sign-in with another PKCE challenge is refused: whoever holds a code
// alone cannot finish the link (RFC 7636).
func TestACodeOfAnotherSignInIsRefused(t *testing.T) {
	w := newWorld(t)
	st, state := w.started(w.ann)
	landed, _ := w.svc.Callback(w.ctx, Return{State: state, Code: w.stub.issueCodeFor("ann", random("challenge")), Binding: st.Binding})
	if landed.Kind != LandingLinkFailed || landed.Offer != "" {
		t.Fatalf("a code of another sign-in ended at %v", landed)
	}
}

// A change that commits while the account is being stored either comes first and refuses the link,
// or comes after and finds the account: the rows of the connection and the person are held.
func TestAChangeCommittingWhileTheLinkIsStoredRefusesIt(t *testing.T) {
	changes := map[string]string{
		"the connection has another client": "UPDATE tool_connections SET client_id = 'another' WHERE $1::uuid IS NOT NULL",
		"the person was disabled":           "UPDATE users SET status = 'disabled' WHERE id = $1",
	}
	for what, change := range changes {
		t.Run(what, func(t *testing.T) {
			w := newWorld(t)
			offer := w.returned(w.ann, "ann")
			tx, err := w.pool.Pool.Begin(w.ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(w.ctx) }()
			if _, err := tx.Exec(w.ctx, change, w.ann); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- w.svc.Confirm(w.ctx, w.caller(w.ann), offer) }()
			time.Sleep(300 * time.Millisecond)
			if err := tx.Commit(w.ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, errLinkNotFinished) {
				t.Errorf("a link stored while %s: %v", what, err)
			}
			if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
				t.Errorf("%d accounts were stored", n)
			}
		})
	}
}

// mustRefuse confirms Ann's waiting link and expects it refused for reason, with nothing stored.
func (w *world) mustRefuse(offer, reason string) {
	w.t.Helper()
	if err := w.svc.Confirm(w.ctx, w.caller(w.ann), offer); !errors.Is(err, errLinkNotFinished) {
		w.t.Fatalf("the confirmation answered %v", err)
	}
	if got := strings.Join(w.audited(ActionLinkRefused), " "); !strings.Contains(got, reason) {
		w.t.Errorf("the refusal was audited as %s", got)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		w.t.Errorf("%d accounts were stored", n)
	}
}
