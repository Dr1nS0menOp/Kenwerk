// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// ForRule reads a file for the values of a rule (spec 121, PLT-076): its name, type and size, as the
// caller may see it. Someone who may not read the page is told the file is not found, as they
// are when they ask to open it. The content is never read.
func (s *Service) ForRule(ctx context.Context, c identity.Caller, id uuid.UUID) (Attachment, error) {
	return s.viewable(ctx, c, id)
}

// ReadersHaveNewest says whether the readers of the page of a file get the file as it is now: a
// page that pins its files for readers gives them the version and the name it pinned, and nothing
// of a file added since. A file that is not there is not theirs.
func (s *Service) ReadersHaveNewest(ctx context.Context, id uuid.UUID) (bool, error) {
	a, err := get(ctx, s.pool, id)
	if e, ok := apperr.As(err); ok && e.Code == apperr.NotFound().Code {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	p, err := readerPins(ctx, s.pool, a.PageID)
	if err != nil || p == nil {
		return err == nil, err
	}
	at, ok := p.files[a.ID]
	return ok && at.version == a.Version && at.filename == a.Filename, nil
}

// ReadersHeld says whether the version of a page that its readers get now holds a file; earlier
// versions do not count. It answers for a file in the trash too. A page that pins nothing gives
// its readers every file.
func (s *Service) ReadersHeld(ctx context.Context, id uuid.UUID) (bool, error) {
	var page uuid.UUID
	err := s.pool.QueryRow(ctx, "SELECT page_id FROM attachments WHERE id = $1", id).Scan(&page)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("attachments: read the page of a file: %w", err)
	}
	p, err := readerPins(ctx, s.pool, page)
	if err != nil || p == nil {
		return err == nil, err
	}
	_, held := p.files[id]
	return held, nil
}

// SeesNewest says whether the caller sees a file as it is now: it may view the page, and it is
// not held to the version a release pinned. A file that is not there is not seen.
func (s *Service) SeesNewest(ctx context.Context, c identity.Caller, id uuid.UUID) (bool, error) {
	_, pinned, err := s.viewablePinned(ctx, c, id)
	if e, ok := apperr.As(err); ok && (e.Code == apperr.NotFound().Code || e.Code == apperr.Forbidden().Code) {
		return false, nil
	}
	return err == nil && !pinned, err
}
