// SPDX-License-Identifier: Apache-2.0

package identity_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// A session opened under a longer absolute limit, such as the 7 days before spec 117, ends at
// the limit in force now, counted from its start, however busy it is (D16).
func TestASessionEndsAtTheAbsoluteLimitInForceCountedFromItsStart(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	clk := &clock{t: time.Now()}
	svc := identity.NewService(tdb.Pool, ids.New(), identity.Options{Params: fast,
		SessionIdleTimeout: time.Hour, SessionMaxAge: 8 * time.Hour, Now: clk.now})
	if _, err := svc.CreateLocalUser(ctx, identity.NewUser{Email: "ann@example.com", DisplayName: "Ann",
		Password: "a long enough password"}, identity.SystemActor("test"), identity.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	token, p, err := svc.Login(ctx, "ann@example.com", "a long enough password", identity.RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tdb.Pool.Exec(ctx, "UPDATE sessions SET expires_at = created_at + interval '7 days' WHERE id = $1", p.SessionID); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		clk.t = clk.t.Add(55 * time.Minute)
		if _, err := svc.AuthenticateSession(ctx, token); err != nil {
			t.Fatalf("a busy session ended before the limit: %v", err)
		}
	}
	clk.t = clk.t.Add(45 * time.Minute)
	if _, err := svc.AuthenticateSession(ctx, token); !errors.Is(err, identity.ErrNoSession) {
		t.Fatalf("a session outlived the absolute limit in force: %v", err)
	}
}
