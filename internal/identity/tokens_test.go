// SPDX-License-Identifier: Apache-2.0

package identity_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// tokenWorld is a service with mail, an administrator and a member who holds one token.
type tokenWorld struct {
	svc    *identity.Service
	mails  *sentMail
	admin  identity.Caller
	member identity.Caller
	token  uuid.UUID
	pool   db.Pool
}

func newTokenWorld(t *testing.T) tokenWorld {
	t.Helper()
	tdb := testutil.Database(t)
	ctx := context.Background()
	svc := identity.NewService(tdb.Pool, ids.New(), identity.Options{Params: fast, SessionIdleTimeout: time.Hour, SessionMaxAge: 8 * time.Hour})
	mails := &sentMail{}
	svc.SetMailer(mails, "http://example.test")
	person := func(email string, perms ...string) identity.Caller {
		u, err := svc.CreateLocalUser(ctx, identity.NewUser{Email: email, DisplayName: email, Password: "a long enough password",
			GlobalPermissions: perms}, identity.SystemActor("test"), identity.RequestMeta{})
		if err != nil {
			t.Fatal(err)
		}
		return identity.Caller{UserID: u.ID}
	}
	w := tokenWorld{pool: tdb.Pool, svc: svc, mails: mails, admin: person("root@example.com", identity.PermUseProduct, identity.PermAdministrator),
		member: person("ann@example.com", identity.PermUseProduct)}
	made, _, err := svc.CreateToken(ctx, w.member, identity.NewToken{Name: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	w.token = made.ID
	return w
}

// The owner of a token an administrator revoked is told by mail, with the way to their tokens.
func TestTheOwnerOfARevokedTokenIsMailed(t *testing.T) {
	w := newTokenWorld(t)
	if err := w.svc.RevokeTokenOf(context.Background(), w.admin, w.token, "left the project"); err != nil {
		t.Fatal(err)
	}
	if len(w.mails.mails) != 1 || w.mails.mails[0].Kind != identity.MailTokenRevoked || w.mails.mails[0].To != "ann@example.com" ||
		w.mails.mails[0].Link != "http://example.test/me/tokens" {
		t.Fatalf("mails: %+v", w.mails.mails)
	}
}

// A service account has no mailbox: revoking its token sends nothing.
func TestRevokingAServiceAccountsTokenMailsNobody(t *testing.T) {
	w := newTokenWorld(t)
	ctx := context.Background()
	account, err := w.svc.CreateServiceAccount(ctx, w.admin, "Robot")
	if err != nil {
		t.Fatal(err)
	}
	made, _, err := w.svc.CreateServiceToken(ctx, w.admin, account.ID, identity.NewToken{Name: "nightly"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.svc.RevokeTokenOf(ctx, w.admin, made.ID, "rotated"); err != nil {
		t.Fatal(err)
	}
	if len(w.mails.mails) != 0 {
		t.Fatalf("mails: %+v", w.mails.mails)
	}
}

// Only an administrator revokes someone's token, even when the module is called directly, and a
// refused revoke mails nobody.
func TestOnlyAnAdministratorRevokesSomeonesToken(t *testing.T) {
	w := newTokenWorld(t)
	err := w.svc.RevokeTokenOf(context.Background(), w.member, w.token, "mine")
	var refused *apperr.Error
	if !errors.As(err, &refused) || refused.Kind != apperr.KindForbidden {
		t.Fatalf("a member revoked through the module: %v", err)
	}
	if len(w.mails.mails) != 0 {
		t.Fatalf("a refused revoke mailed: %+v", w.mails.mails)
	}
}

// Revoking every token of a person who holds none revokes nothing.
func TestRevokingAllTokensWithNoneRevokesNothing(t *testing.T) {
	w := newTokenWorld(t)
	ctx := context.Background()
	n, err := w.svc.RevokeAllTokens(ctx, w.admin)
	if err != nil || n != 0 {
		t.Fatalf("revoked %d: %v", n, err)
	}
	if left, err := w.svc.Tokens(ctx, w.member.UserID); err != nil || len(left) != 1 {
		t.Fatalf("another person's token: %v %v", left, err)
	}
}

// refusals counts the refusals in the audit log.
func (w tokenWorld) refusals(t *testing.T) int {
	t.Helper()
	found, err := audit.List(context.Background(), w.pool, audit.Filter{Action: "token.refused", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return len(found)
}

// Several nodes share one count: however many refuse a token at the same moment, one row tells of it.
func TestSeveralNodesRecordOneRefusalOfATokenAMinute(t *testing.T) {
	w := newTokenWorld(t)
	ctx := context.Background()
	const nodes, calls = 4, 5
	failed := make(chan error, nodes*calls)
	for range nodes {
		node := identity.NewService(w.pool, ids.New(), identity.Options{Params: fast, SessionIdleTimeout: time.Hour, SessionMaxAge: 8 * time.Hour})
		for range calls {
			go func() { failed <- node.RecordTokenRefused(ctx, w.member, w.token, []string{"page:write"}) }()
		}
	}
	for range nodes * calls {
		if err := <-failed; err != nil {
			t.Fatal(err)
		}
	}
	if n := w.refusals(t); n != 1 {
		t.Fatalf("%d refusals in the log, want 1", n)
	}
	if err := w.svc.RecordTokenRefused(ctx, w.member, ids.New(), []string{"page:write"}); err != nil {
		t.Fatal(err)
	}
	if n := w.refusals(t); n != 2 {
		t.Fatalf("%d refusals in the log after one of another token, want 2", n)
	}
}

// A refusal waits for one of the same token that another node is writing, and then finds its row.
func TestARefusalWaitsForTheOneBeingRecorded(t *testing.T) {
	w := newTokenWorld(t)
	ctx := context.Background()
	other, err := w.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback(ctx) }() // after the commit there is nothing left to undo
	if _, err := other.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('token.refused:' || $1::text, 0))", w.token); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.Record(ctx, other, w.member.Event("token.refused", "user", w.member.UserID.String(), "",
		map[string]any{"token_id": w.token})); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- w.svc.RecordTokenRefused(ctx, w.member, w.token, []string{"page:write"}) }()
	select {
	case err := <-done:
		t.Fatalf("the refusal did not wait (%v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := other.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := w.refusals(t); n != 1 {
		t.Fatalf("%d refusals in the log, want 1", n)
	}
}

// A refusal is recorded again once the last one is a minute old, and not before.
func TestARefusalIsRecordedAgainAfterAMinute(t *testing.T) {
	for _, c := range []struct {
		age  time.Duration
		want int
	}{{50 * time.Second, 1}, {70 * time.Second, 2}} {
		w := newTokenWorld(t)
		ctx := context.Background()
		earlier := w.member.Event("token.refused", "user", w.member.UserID.String(), "", map[string]any{"token_id": w.token})
		earlier.OccurredAt = time.Now().Add(-c.age)
		if err := audit.RecordStandalone(ctx, w.pool, earlier); err != nil {
			t.Fatal(err)
		}
		if err := w.svc.RecordTokenRefused(ctx, w.member, w.token, []string{"page:write"}); err != nil {
			t.Fatal(err)
		}
		if n := w.refusals(t); n != c.want {
			t.Errorf("%d refusals when the last one is %s old, want %d", n, c.age, c.want)
		}
	}
}
