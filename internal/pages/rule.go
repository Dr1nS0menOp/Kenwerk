// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/address"
	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// RuleView is what a rule may put into a text about a page (spec 121, PLT-076). The people are ids:
// the rule names them by the rule of the directory of people, which this module does not apply.
type RuleView struct {
	Title    string
	Address  string
	Status   string
	Labels   []string
	AuthorID uuid.UUID
	OwnerID  uuid.UUID
}

// requireReadable is the one permission a rule needs to read anything of a page: to view it.
// Someone who may not is told the page is not found. It reads no more, and keeps no list of recent pages.
func (s *Service) requireReadable(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil)
}

// ForRule reads a page for the values of a rule, as the caller may see it. Unlike Get it does not
// load what a screen shows, and it does not put the page in the recent list of the caller: a rule
// reads pages on nobody's behalf.
func (s *Service) ForRule(ctx context.Context, c identity.Caller, id uuid.UUID) (RuleView, error) {
	if err := s.requireReadable(ctx, c, id); err != nil {
		return RuleView{}, err
	}
	p, err := scanPage(s.pool.QueryRow(ctx, "SELECT "+pageColumns+" FROM pages WHERE id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return RuleView{}, apperr.NotFound()
	}
	if err != nil {
		return RuleView{}, err
	}
	var spaceKey string
	var home bool
	err = s.pool.QueryRow(ctx, "SELECT key, home_page_id IS NOT DISTINCT FROM $1 FROM spaces WHERE id = $2", id, p.SpaceID).Scan(&spaceKey, &home)
	if err != nil {
		return RuleView{}, err
	}
	labels, err := labelsOf(ctx, s.pool, id)
	if err != nil {
		return RuleView{}, err
	}
	return RuleView{Title: p.Title, Address: address.Page(spaceKey, id, home), Status: p.StageText, Labels: labels,
		AuthorID: p.CreatedBy, OwnerID: p.OwnerID}, nil
}

// InTrash says whether a page is in the trash; a page that is not there is not found. It checks no
// access and tells nothing else of the page.
func (s *Service) InTrash(ctx context.Context, id uuid.UUID) (bool, error) {
	var trashed bool
	err := s.pool.QueryRow(ctx, "SELECT status = 'trashed' FROM pages WHERE id = $1", id).Scan(&trashed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, apperr.NotFound()
	}
	return trashed, err
}

// TitleOfTrashed reads the title and the people of a page in the trash, for a rule that was told
// it went there. It checks no access: the caller asked perm_trash_notice_pages first.
func (s *Service) TitleOfTrashed(ctx context.Context, id uuid.UUID) (RuleView, error) {
	var v RuleView
	err := s.pool.QueryRow(ctx, `SELECT title, created_by, COALESCE(owner_id, created_by) FROM pages
		WHERE id = $1 AND status = 'trashed'`, id).Scan(&v.Title, &v.AuthorID, &v.OwnerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, apperr.NotFound()
	}
	return v, err
}

// DocumentForRule reads the document of the current version of a page, for the one value that is its
// text, as the caller may see it. A page that was never published has an empty document.
func (s *Service) DocumentForRule(ctx context.Context, c identity.Caller, id uuid.UUID) (json.RawMessage, error) {
	if err := s.requireReadable(ctx, c, id); err != nil {
		return nil, err
	}
	var raw json.RawMessage
	var schema int
	err := s.pool.QueryRow(ctx, `SELECT v.document, v.schema_version FROM pages p
		JOIN page_versions v ON v.page_id = p.id AND v.number = p.current_version WHERE p.id = $1`, id).Scan(&raw, &schema)
	if errors.Is(err, pgx.ErrNoRows) {
		return document.Marshal(document.Empty())
	}
	if err != nil {
		return nil, err
	}
	return document.Upgrade(raw, schema)
}
