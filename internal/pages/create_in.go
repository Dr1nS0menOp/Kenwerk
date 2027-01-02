// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// TextPage is an ordinary page that is made and published in one step.
type TextPage struct {
	SpaceID  uuid.UUID
	ParentID *uuid.UUID
	Title    string
	// Document is the page document as a client would send it to Publish.
	Document json.RawMessage
}

// CreateWithTextIn makes a page and publishes its first text inside tx, asking what Create and
// Publish ask, for a module that makes many pages as one step of its own, such as a space from a
// template.
func (s *Service) CreateWithTextIn(ctx context.Context, tx pgx.Tx, c identity.Caller, in TextPage) (uuid.UUID, error) {
	w, err := startPublishing(c, uuid.Nil, PublishInput{Title: in.Title, Document: in.Document})
	if err != nil {
		return uuid.Nil, err
	}
	if err := s.perms.RequireSpace(ctx, tx, c.UserID, in.SpaceID, permissions.CreatePermission("")); err != nil {
		return uuid.Nil, err
	}
	if err := lockTree(ctx, tx, in.SpaceID); err != nil {
		return uuid.Nil, err
	}
	if in.ParentID != nil {
		if err := s.checkParent(ctx, tx, c, placement{spaceID: in.SpaceID, parent: *in.ParentID}); err != nil {
			return uuid.Nil, err
		}
	}
	p, err := s.insert(ctx, tx, c, newPage{spaceID: in.SpaceID, parent: in.ParentID, title: w.title, author: c.UserID})
	if err != nil {
		return uuid.Nil, err
	}
	w.pageID = p.ID
	_, err = s.publishIn(ctx, tx, w)
	return p.ID, err
}
