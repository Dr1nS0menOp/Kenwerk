// SPDX-License-Identifier: Apache-2.0

package identity_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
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
	w := tokenWorld{svc: svc, mails: mails, admin: person("root@example.com", identity.PermUseProduct, identity.PermAdministrator),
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
