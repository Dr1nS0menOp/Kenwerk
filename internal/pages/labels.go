// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/labels"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

const (
	maxLabelsPerPage = 50
	maxListedLabels  = 200
	maxLabelPages    = 200
)

func labelsOf(ctx context.Context, q db.Querier, pageID uuid.UUID) ([]string, error) {
	rows, err := q.Query(ctx, "SELECT label FROM page_labels WHERE page_id = $1 ORDER BY label", pageID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if out == nil {
		out = []string{}
	}
	return out, err
}

// NewestLabel gives the label put on a page last, to an account that may read the page. The rules of
// automation use it for {label.name}: an event holds ids and never words, so the label is read when a
// step needs it. Ties of one moment go to the later name in the alphabet, so the answer is stable.
func (s *Service) NewestLabel(ctx context.Context, c identity.Caller, pageID uuid.UUID) (string, error) {
	if err := s.requireReadable(ctx, c, pageID); err != nil {
		return "", err
	}
	var label string
	err := s.pool.QueryRow(ctx, "SELECT label FROM page_labels WHERE page_id = $1 ORDER BY created_at DESC, label DESC LIMIT 1", pageID).Scan(&label)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", apperr.NotFound()
	}
	return label, err
}

// addLabel puts a label on a page inside tx. The caller has checked the rights to edit; an
// exempt label of the space workflow asks for space.workflows here (DOC-402).
func (s *Service) addLabel(ctx context.Context, tx pgx.Tx, c identity.Caller, p Page, label string) error {
	exempt, err := s.requireExemptRight(ctx, tx, c, p.SpaceID, label)
	if err != nil {
		return err
	}
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM page_labels WHERE page_id = $1", p.ID).Scan(&count); err != nil {
		return err
	}
	if count >= maxLabelsPerPage {
		return apperr.Invalid("A page can have at most 50 labels.")
	}
	tag, err := tx.Exec(ctx, "INSERT INTO page_labels (page_id, label, created_by) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING", p.ID, label, c.UserID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if err := record(ctx, tx, c, "page.labelled", p, map[string]any{"label": label}); err != nil {
		return err
	}
	if !exempt {
		return nil
	}
	return s.followExemption(ctx, tx, c, p, label, true)
}

// AddLabel adds a label. It makes no version.
func (s *Service) AddLabel(ctx context.Context, c identity.Caller, id uuid.UUID, raw string) ([]string, error) {
	label, err := labels.Clean(raw)
	if err != nil {
		return nil, err
	}
	var out []string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequirePage(ctx, tx, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
			return err
		}
		p, err := lockPage(ctx, tx, id)
		if err != nil {
			return err
		}
		refused, err := labels.Refused(ctx, tx, p.SpaceID, label)
		if err != nil {
			return err
		}
		if refused {
			return apperr.Invalid("This space has a fixed list of labels.")
		}
		if err := s.addLabel(ctx, tx, c, p, label); err != nil {
			return err
		}
		out, err = labelsOf(ctx, tx, id)
		return err
	})
	return out, err
}

// RemoveLabel takes a label off. A label nobody uses any more is simply gone.
func (s *Service) RemoveLabel(ctx context.Context, c identity.Caller, id uuid.UUID, label string) ([]string, error) {
	var out []string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequirePage(ctx, tx, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
			return err
		}
		p, err := lockPage(ctx, tx, id)
		if err != nil {
			return err
		}
		exempt, err := s.requireExemptRight(ctx, tx, c, p.SpaceID, label)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM page_labels WHERE page_id = $1 AND label = $2", id, label)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err := record(ctx, tx, c, "page.unlabelled", p, map[string]any{"label": label}); err != nil {
				return err
			}
			if exempt {
				if err := s.followExemption(ctx, tx, c, p, label, false); err != nil {
					return err
				}
			}
		}
		out, err = labelsOf(ctx, tx, id)
		return err
	})
	return out, err
}

// PageLabels lists the labels of a page.
func (s *Service) PageLabels(ctx context.Context, c identity.Caller, id uuid.UUID) ([]string, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {
		return nil, err
	}
	return labelsOf(ctx, s.pool, id)
}

// LabelCount is a label with the number of pages the person can see.
type LabelCount struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// LabelQuery narrows a list of labels.
type LabelQuery struct {
	Text    string
	SpaceID *uuid.UUID
	ByName  bool
}

// Labels lists labels from pages the person may see. A label that only exists on
// hidden pages does not show up, and a count never includes them.
func (s *Service) Labels(ctx context.Context, c identity.Caller, q LabelQuery) ([]LabelCount, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.label, count(*) FROM page_labels l
		JOIN perm_listed_pages($1, $6) v ON v.page_id = l.page_id
		JOIN pages p ON p.id = l.page_id
		WHERE p.status = 'published' AND ($2 = '' OR position(lower($2) IN l.label) > 0)
		  AND ($3::uuid IS NULL OR p.space_id = $3)
		GROUP BY l.label
		ORDER BY CASE WHEN $4 THEN 0 ELSE count(*) END DESC, l.label LIMIT $5`, c.UserID, q.Text, q.SpaceID, q.ByName, maxListedLabels, permissions.CredentialSpaces(ctx))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[LabelCount])
	if out == nil {
		out = []LabelCount{}
	}
	return out, err
}

// LabelPages lists pages that carry all these labels, as far as the person may see.
func (s *Service) LabelPages(ctx context.Context, c identity.Caller, labels []string, spaceID *uuid.UUID) ([]ListItem, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.title, p.emoji, p.space_id, sp.key, sp.name, p.updated_at, false
		FROM pages p
		JOIN perm_listed_pages($1, $6) v ON v.page_id = p.id
		JOIN spaces sp ON sp.id = p.space_id
		WHERE p.status = 'published' AND ($3::uuid IS NULL OR p.space_id = $3)
		  AND (SELECT count(*) FROM page_labels l WHERE l.page_id = p.id AND l.label = ANY($2)) = $4
		ORDER BY p.updated_at DESC, p.id LIMIT $5`, c.UserID, labels, spaceID, len(labels), maxLabelPages, permissions.CredentialSpaces(ctx))
	return collectList(rows, err)
}

// SpaceLabels is the label list of a space, for its screen and its settings.
type SpaceLabels struct {
	Labels      []LabelCount `json:"labels"`
	Fixed       bool         `json:"fixed"`
	FixedLabels []string     `json:"fixed_labels"`
}

// SpaceLabelList shows the labels of a space.
func (s *Service) SpaceLabelList(ctx context.Context, c identity.Caller, spaceID uuid.UUID, byName bool) (SpaceLabels, error) {
	var out SpaceLabels
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.SpaceView); err != nil {
		return out, err
	}
	var err error
	if out.Labels, err = s.Labels(ctx, c, LabelQuery{SpaceID: &spaceID, ByName: byName}); err != nil {
		return out, err
	}
	if err := s.pool.QueryRow(ctx, "SELECT fixed_labels FROM spaces WHERE id = $1", spaceID).Scan(&out.Fixed); err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, "SELECT label FROM space_fixed_labels WHERE space_id = $1 ORDER BY label", spaceID)
	if err != nil {
		return out, err
	}
	out.FixedLabels, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if out.FixedLabels == nil {
		out.FixedLabels = []string{}
	}
	return out, err
}

// SetFixedLabels turns the fixed list of a space on or off. Labels already on
// pages stay.
func (s *Service) SetFixedLabels(ctx context.Context, c identity.Caller, spaceID uuid.UUID, fixed bool, chosen []string) error {
	clean := make([]string, 0, len(chosen))
	for _, raw := range chosen {
		label, err := labels.Clean(raw)
		if err != nil {
			return err
		}
		clean = append(clean, label)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequireSpace(ctx, tx, c.UserID, spaceID, permissions.SpaceLabels); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE spaces SET fixed_labels = $2 WHERE id = $1", spaceID, fixed); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM space_fixed_labels WHERE space_id = $1", spaceID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO space_fixed_labels (space_id, label)
			SELECT $1, label FROM unnest($2::text[]) AS label ON CONFLICT DO NOTHING`, spaceID, clean); err != nil {
			return err
		}
		_, err := audit.Record(ctx, tx, c.Event("space.labels_fixed", "space", spaceID.String(), spaceID.String(), map[string]any{"fixed": fixed, "count": len(clean)}))
		return err
	})
}

// RenameLabel renames a label in a space. Renaming onto an existing label merges them.
func (s *Service) RenameLabel(ctx context.Context, c identity.Caller, spaceID uuid.UUID, from, to string) error {
	target, err := labels.Clean(to)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequireSpace(ctx, tx, c.UserID, spaceID, permissions.SpaceLabels); err != nil {
			return err
		}
		// Renaming onto or away from an exempt label changes which pages are controlled.
		if _, err := s.requireExemptRights(ctx, tx, c, spaceID, []string{from, target}); err != nil {
			return err
		}
		// A condition names a label by its word, so a rename would quietly change what the step
		// asks: a label that must be absent would be absent at once (DOC-120). The versions that
		// count are the newest of each workflow and those pages still follow.
		var named bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM workflows w JOIN workflow_versions v ON v.workflow_id = w.id
			WHERE w.space_id = $1 AND w.archived_at IS NULL
			  AND (v.version = w.current_version
			       OR EXISTS (SELECT 1 FROM page_control pc WHERE pc.workflow_id = w.id AND pc.workflow_version = v.version))
			  AND jsonb_path_exists(v.definition::jsonb, '$.transitions[*].conditions.tests[*] ? (@.label == $l)', jsonb_build_object('l', $2::text)))`,
			spaceID, from).Scan(&named); err != nil {
			return err
		}
		if named {
			return apperr.Conflict("label_in_condition", "A step of a workflow of this space asks for this label. Change the workflow first.")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO page_labels (page_id, label, created_by)
			SELECT l.page_id, $3, l.created_by FROM page_labels l JOIN pages p ON p.id = l.page_id
			WHERE p.space_id = $1 AND l.label = $2 ON CONFLICT DO NOTHING`, spaceID, from, target); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM page_labels l USING pages p
			WHERE p.id = l.page_id AND p.space_id = $1 AND l.label = $2 AND l.label <> $3`, spaceID, from, target); err != nil {
			return err
		}
		_, err := audit.Record(ctx, tx, c.Event("space.label_renamed", "space", spaceID.String(), spaceID.String(), map[string]any{"from": from, "to": target}))
		return err
	})
}
