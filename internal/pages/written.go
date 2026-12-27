// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// What a page that an AI writes needs of pages (spec 127, wave CR4): the text of a page a person
// chose as its material, and the unpublished page its answer becomes.

// SendableText is a published page as it leaves the installation.
type SendableText struct {
	Title    string
	Markdown string
}

// TextToSend reads the published version of a page or blog post for a person who sends it to the
// AI, as they may see it at this moment. Any page they may not read, and one that is not published,
// in the trash or of another kind, is not found, never with its title. The text holds the titles of
// linked pages only where this person may see those, no names of people and no files.
func (s *Service) TextToSend(ctx context.Context, c identity.Caller, id uuid.UUID) (SendableText, error) {
	if err := s.requireReadable(ctx, c, id); err != nil {
		if _, refused := apperr.As(err); refused {
			return SendableText{}, apperr.NotFound()
		}
		return SendableText{}, err
	}
	var out SendableText
	var raw []byte
	var schema int
	err := s.pool.QueryRow(ctx, `SELECT v.title, v.document, v.schema_version FROM pages p
		JOIN page_versions v ON v.page_id = p.id AND v.number = p.current_version
		WHERE p.id = $1 AND p.status = 'published' AND p.kind IN ('page', 'post')`, id).Scan(&out.Title, &raw, &schema)
	if errors.Is(err, pgx.ErrNoRows) {
		return SendableText{}, apperr.NotFound()
	}
	if err != nil {
		return SendableText{}, err
	}
	upgraded, err := document.Upgrade(raw, schema)
	if err != nil {
		return SendableText{}, err
	}
	doc, err := document.Parse(upgraded)
	if err != nil {
		return SendableText{}, err
	}
	titles, err := s.LinkTitles(ctx, c, doc)
	if err != nil {
		return SendableText{}, err
	}
	// A file is not sent, so its place in the text names no address.
	out.Markdown = document.ToMarkdown(document.ResolveLinks(doc, titles), func(uuid.UUID) string { return "" })
	return out, nil
}

// MayWriteHere refuses a person who may not make a page in a space, or below parent, before anything
// is asked of an AI for it.
func (s *Service) MayWriteHere(ctx context.Context, c identity.Caller, spaceID uuid.UUID, parent *uuid.UUID) error {
	return s.mayWriteHere(ctx, s.pool, c, spaceID, parent)
}

func (s *Service) mayWriteHere(ctx context.Context, q db.Querier, c identity.Caller, spaceID uuid.UUID, parent *uuid.UUID) error {
	if err := s.perms.RequireSpace(ctx, q, c.UserID, spaceID, permissions.PageCreate); err != nil || parent == nil {
		return err
	}
	return s.CheckParentForSet(ctx, q, c, spaceID, *parent)
}

// Written is a page as an AI wrote it.
type Written struct {
	SpaceID  uuid.UUID
	ParentID *uuid.UUID
	Title    string
	Document document.Node
	// With is the name of the AI, for the note until the first publish.
	With string
}

// AddWritten makes an unpublished page with the text as the private draft of its person, as a page
// from a template is made: the place is checked again under the lock of the tree, and all of it is
// stored or nothing is. also runs in the same transaction.
func (s *Service) AddWritten(ctx context.Context, c identity.Caller, in Written, also func(pgx.Tx, Page) error) (Page, error) {
	var out Page
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.LockTree(ctx, tx, in.SpaceID); err != nil {
			return err
		}
		if err := s.mayWriteHere(ctx, tx, c, in.SpaceID, in.ParentID); err != nil {
			return err
		}
		p, _, err := s.AddSetPage(ctx, tx, c, SetPage{SpaceID: in.SpaceID, ParentID: in.ParentID, Title: in.Title, Document: in.Document})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE pages SET written_with = $2 WHERE id = $1", p.ID, in.With); err != nil {
			return err
		}
		out = p
		return also(tx, p)
	})
	return out, err
}
