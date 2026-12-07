// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// useProviderRule wires "sign in only through the identity provider" (spec 117): turning it on or
// off does what identity rules in the transaction that stores it, the check of the last
// administrator of roles keeps a local system administrator while it holds, and a new password
// may not hold the names of the instance (SEC-106).
func (a *App) useProviderRule() {
	a.settings.WhenLoginChanges(func(ctx context.Context, tx pgx.Tx, c identity.Caller, before, after settings.Login) error {
		if before.ProviderOnly == after.ProviderOnly {
			return nil
		}
		return a.identity.ProviderRuleChanged(ctx, tx, c, after.ProviderOnly)
	})
	a.perms.GuardAdministratorsWith(a.identity.KeepsABreakGlassAccount)
	a.identity.SetContextWords(a.instanceWords)
}

// instanceWords are the names of the instance and of the organisation it is for.
func (a *App) instanceWords(ctx context.Context) ([]string, error) {
	name, err := a.settings.InstanceName(ctx)
	if err != nil {
		return nil, err
	}
	look := settings.Look{}
	if err := a.settings.ReadSection(ctx, settings.SectionLook, &look); err != nil {
		return nil, err
	}
	return []string{name, look.OrganisationName}, nil
}
