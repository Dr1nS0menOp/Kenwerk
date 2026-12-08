// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// RuleView is what a rule may put into a text about a task (spec 121, PLT-076).
type RuleView struct {
	PageID uuid.UUID
	Text   string
	// AssigneeID is the person the task is for, nil when it is for nobody. The name is not here: a
	// person is named by the rule of the directory of people, which the caller applies.
	AssigneeID *uuid.UUID
	// Due is the day it is due as 2031-05-17, empty when it has none.
	Due  string
	Done bool
}

// ForRule reads a task for the values of a rule. It goes through perm_visible_pages, as My tasks
// does, so a task on a page the caller may not see, or that is in the trash, is not found.
func (s *Service) ForRule(ctx context.Context, c identity.Caller, id uuid.UUID) (RuleView, error) {
	var v RuleView
	err := s.pool.QueryRow(ctx, `SELECT t.page_id, t.text, t.assignee_id, COALESCE(t.due_on::text, ''), t.done
		FROM page_tasks t
		JOIN perm_visible_pages($2, $3) vis ON vis.page_id = t.page_id
		WHERE t.id = $1`, id, c.UserID, permissions.CredentialSpaces(ctx)).Scan(&v.PageID, &v.Text, &v.AssigneeID, &v.Due, &v.Done)
	if errors.Is(err, pgx.ErrNoRows) {
		return RuleView{}, apperr.NotFound()
	}
	return v, err
}
