// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/spaces"
)

const (
	// maxLeftBehindSpaces bounds the spaces one person's leaving is looked at in.
	maxLeftBehindSpaces = 1000
	// maxToldAdministrators bounds the people told per space, as for an ended pair.
	maxToldAdministrators = 100
)

// onPersonLeft tells the people who run a space when someone who left was the last person on
// the view restriction of one of its pages, so nobody can open it now (spec 114, D1 to D3,
// ACC-073). It runs for every way of leaving: disabled, ended or anonymised. Back before the
// worker runs, the person left nothing behind and nobody is told.
func (s *Service) onPersonLeft(ctx context.Context, event uuid.UUID, p payload) error {
	person, err := uuid.Parse(p.ObjectID)
	if err != nil {
		return fmt.Errorf("notify: read the person who left: %w", err)
	}
	left, err := permissions.LeftBehindBy(ctx, s.pool, person, maxLeftBehindSpaces)
	if err != nil {
		return err
	}
	var rows []Row
	for _, one := range left {
		more, err := s.spaceAdministratorRows(ctx, event, one)
		if err != nil {
			return err
		}
		rows = append(rows, more...)
	}
	return s.deliverEvent(ctx, rows)
}

// spaceAdministratorRows are the rows for the people who run one space, on its home page, so the
// row goes when they lose the space (D2). A space without a home page, or in the trash, tells
// nobody; the console still lists its pages. The row's event is derived from the leave event and
// the space, so one leave reaches a person once per space, however often it runs (D3). The row has
// no actor: it names nobody, and whoever disabled the account is told as well when they run the
// space.
func (s *Service) spaceAdministratorRows(ctx context.Context, event uuid.UUID, left permissions.LeftBehind) ([]Row, error) {
	space, err := spaces.LoadIn(ctx, s.pool, left.SpaceID)
	if apperr.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if space.HomePageID == nil || space.Status == spaces.StatusTrashed {
		return nil, nil
	}
	admins, err := permissions.AdministratorUsers(ctx, s.pool, left.SpaceID, maxToldAdministrators)
	if err != nil {
		return nil, err
	}
	base := Row{PageID: *space.HomePageID, SpaceID: left.SpaceID, Event: uuid.NewSHA1(event, left.SpaceID[:]), Data: map[string]any{"pages": left.Pages}}
	return rowsFor(admins, base, TypeRestrictionOrphaned, ReasonAuthor), nil
}
