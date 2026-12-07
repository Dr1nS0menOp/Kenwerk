// SPDX-License-Identifier: Apache-2.0

package settings

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// SectionLogin holds the rule that accounts of the identity provider sign in only through it
// (ACC-100), and which ways in the login page shows (ADM-140). Spec 117.
const SectionLogin = "login"

// Login is the section of the rule and the ways in.
type Login struct {
	// ProviderOnly closes every way into an account of the identity provider but the provider.
	ProviderOnly bool `json:"provider_only"`
	// The ways the login page shows. Hiding one only takes it off the page (D10).
	ShowPassword bool `json:"show_password"`
	ShowPasskeys bool `json:"show_passkeys"`
	ShowProvider bool `json:"show_provider"`
}

// DefaultLogin shows every way and closes none.
var DefaultLogin = Login{ShowPassword: true, ShowPasskeys: true, ShowProvider: true}

func (l Login) validate() error {
	if !l.ShowPassword && !l.ShowPasskeys && !l.ShowProvider {
		return apperr.Invalid("The login page shows at least one way in.")
	}
	return nil
}

// guard asks for a confirmed change to let accounts of the provider in another way again: it is
// a weaker rule for logging in (spec 076). Turning the rule on, or showing and hiding a way,
// is an ordinary change, which its route asks a fresh proof of who you are for.
func (l Login) guard(c Change, stored section) (section, error) {
	if stored.(*Login).ProviderOnly && !l.ProviderOnly && !c.Confirmed {
		return nil, ConfirmationRequired("Letting people of the identity provider sign in another way needs a system " +
			"administrator, a fresh login and a second factor.")
	}
	return &l, nil
}

// LoginChange is what changing the login section does beyond storing it, in its transaction.
type LoginChange func(ctx context.Context, tx pgx.Tx, c identity.Caller, before, after Login) error

// WhenLoginChanges runs change inside the transaction of every change of the login section,
// before it is audited, so a refusal undoes the change.
func (s *Service) WhenLoginChanges(change LoginChange) { s.loginChanged = change }

// afterLoginChange runs the hook of WhenLoginChanges when the section stored is the login section.
func (s *Service) afterLoginChange(ctx context.Context, tx pgx.Tx, c identity.Caller, stored, v section) error {
	before, ok := stored.(*Login)
	if !ok || s.loginChanged == nil {
		return nil
	}
	return s.loginChanged(ctx, tx, c, *before, *v.(*Login))
}

// ReadLogin reads the login section through q, defaults where nothing was stored.
func (s *Service) ReadLogin(ctx context.Context, q db.Querier) (Login, error) {
	v := DefaultLogin
	err := s.ReadSectionIn(ctx, q, SectionLogin, &v)
	return v, err
}
