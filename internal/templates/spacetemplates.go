// SPDX-License-Identifier: Apache-2.0

package templates

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/spaces"
)

// maxBundlePages keeps a space template small enough to apply at once.
const maxBundlePages = 200

func starterBundle(st starterSpace) []BundlePage {
	empty, _ := document.Marshal(document.Empty())
	out := make([]BundlePage, len(st.pages))
	for i, title := range st.pages {
		out[i] = BundlePage{Title: title, Parent: -1, Labels: []string{}, Document: empty}
	}
	return out
}

func (s *Service) seedSpaces(ctx context.Context) error {
	for _, st := range starterSpaces {
		bundle, err := json.Marshal(starterBundle(st))
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `INSERT INTO space_templates (id, name, description, bundle, starter_key, created_by)
			VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`, ids.New(), st.name, st.description, bundle, st.key, uuid.Nil); err != nil {
			return err
		}
	}
	return nil
}

// SpaceTemplates lists what a new space can start from.
func (s *Service) SpaceTemplates(ctx context.Context) ([]SpaceTemplate, error) {
	if err := s.seedSpaces(ctx); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT id, name, description, starter_key IS NOT NULL FROM space_templates ORDER BY lower(name), id")
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[SpaceTemplate])
	if out == nil {
		out = []SpaceTemplate{}
	}
	return out, err
}

// SaveSpace keeps the pages of a space as a template. It holds text only: files
// would make a bundle large for little gain (spec 011, D32). The route requires
// administrator, and only pages this person can see are in it.
func (s *Service) SaveSpace(ctx context.Context, c identity.Caller, spaceID uuid.UUID, name, description string) (SpaceTemplate, error) {
	name = cleanName(name)
	if name == "" {
		return SpaceTemplate{}, apperr.Invalid("A template needs a name of at most 100 characters.")
	}
	list, err := s.pages.ForExport(ctx, c, spaceID, nil)
	if err != nil {
		return SpaceTemplate{}, err
	}
	if len(list) > maxBundlePages {
		return SpaceTemplate{}, apperr.Invalid("A space template can hold at most 200 pages.")
	}
	places := map[uuid.UUID]int{}
	bundle := make([]BundlePage, 0, len(list))
	for _, p := range list {
		doc, err := document.Parse(p.Document)
		if err != nil {
			return SpaceTemplate{}, err
		}
		raw, err := document.Marshal(document.WithoutFiles(doc))
		if err != nil {
			return SpaceTemplate{}, err
		}
		parent := -1
		if p.ParentID != nil {
			if at, ok := places[*p.ParentID]; ok {
				parent = at
			}
		}
		places[p.ID] = len(bundle)
		bundle = append(bundle, BundlePage{Title: p.Title, Parent: parent, Labels: []string{}, Document: raw})
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		return SpaceTemplate{}, err
	}
	out := SpaceTemplate{ID: ids.New(), Name: name, Description: description}
	_, err = s.pool.Exec(ctx, "INSERT INTO space_templates (id, name, description, bundle, created_by) VALUES ($1, $2, $3, $4, $5)",
		out.ID, name, description, raw, c.UserID)
	return out, err
}

// StartSpace makes a space from a template and runs then in the same transaction. The space, its
// pages and what then does are made together or not at all.
func (s *Service) StartSpace(ctx context.Context, c identity.Caller, in spaces.Input, templateID uuid.UUID, then func(pgx.Tx, spaces.Space) error) (spaces.Space, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, "SELECT bundle FROM space_templates WHERE id = $1", templateID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return spaces.Space{}, apperr.NotFound()
	}
	if err != nil {
		return spaces.Space{}, err
	}
	var bundle []BundlePage
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return spaces.Space{}, err
	}
	return s.spaces.CreateThen(ctx, c, in, func(tx pgx.Tx, sp spaces.Space) error {
		if err := s.addBundle(ctx, tx, c, sp, bundle); err != nil {
			return err
		}
		return then(tx, sp)
	})
}

// addBundle makes the pages of a template under the home page of the new space.
func (s *Service) addBundle(ctx context.Context, tx pgx.Tx, c identity.Caller, sp spaces.Space, bundle []BundlePage) error {
	made := make([]uuid.UUID, len(bundle))
	for i, entry := range bundle {
		parent := sp.HomePageID
		if entry.Parent >= 0 && entry.Parent < i {
			parent = &made[entry.Parent]
		}
		id, err := s.pages.CreateWithTextIn(ctx, tx, c, pages.TextPage{SpaceID: sp.ID, ParentID: parent, Title: entry.Title, Document: entry.Document})
		if err != nil {
			return err
		}
		made[i] = id
	}
	return nil
}
