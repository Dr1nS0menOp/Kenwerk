// SPDX-License-Identifier: Apache-2.0

package spaces

import (
	"context"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// RuleView is what a rule may put into a text about a space (spec 121, PLT-076).
type RuleView struct {
	Name string
	Key  string
}

// ForRule reads a space for the values of a rule. Someone who may not see the space is told it
// is not found, and a space in the trash is not found either.
func (s *Service) ForRule(ctx context.Context, c identity.Caller, id uuid.UUID) (RuleView, error) {
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, id, permissions.SpaceView); err != nil {
		return RuleView{}, err
	}
	sp, err := load(ctx, s.pool, id)
	if err != nil {
		return RuleView{}, err
	}
	if sp.Status == StatusTrashed {
		return RuleView{}, apperr.NotFound()
	}
	return RuleView{Name: sp.Name, Key: sp.Key}, nil
}
