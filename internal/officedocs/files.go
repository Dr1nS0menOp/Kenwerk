// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"io"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/officefile"
)

// stampLayout keeps the microseconds the database keeps, so two versions never share a stamp.
const stampLayout = "2006-01-02T15:04:05.000000Z"

// Stamp is the time of a version as the engine is told it, and as it sends it back with a save. Both
// ways use this one form, and they are compared as text.
func Stamp(t time.Time) string { return t.UTC().Format(stampLayout) }

// Info is what the engine learns about a file and the person who opened it.
type Info struct {
	Filename string
	OwnerID  uuid.UUID
	Size     int64
	Version  int
	StoredAt time.Time
	UserID   uuid.UUID
	UserName string
	// MayEdit is asked again at every call, so it can turn false while the token still edits.
	MayEdit bool
}

// Info describes the file of a call, and notes that its person took part.
func (s *Service) Info(ctx context.Context, call *Call) (Info, error) {
	mayEdit := false
	if call.token.mode == ModeEdit {
		var err error
		if mayEdit, err = s.mayEdit(ctx, s.pool, call.token.userID, call.file.PageID); err != nil {
			return Info{}, err
		}
	}
	if _, err := s.pool.Exec(ctx, "UPDATE office_tokens SET joined_at = now() WHERE id = $1 AND joined_at IS NULL", call.token.id); err != nil {
		return Info{}, err
	}
	f := call.file
	title, isItem, err := s.pages.OfficeTitle(ctx, f.PageID)
	if err != nil {
		return Info{}, err
	}
	if isItem {
		f.Filename = fileNameOf(title, officefile.ExtensionOf(f.Filename))
	}
	return Info{Filename: f.Filename, OwnerID: f.CreatedBy, Size: f.Size, Version: f.Version, StoredAt: f.StoredAt,
		UserID: call.person.ID, UserName: call.person.DisplayName, MayEdit: mayEdit}, nil
}

// Contents is the file of a call for the engine to read.
type Contents struct {
	io.ReadCloser
	Size    int64
	Version int
}

// Contents opens the file of a call. A file in quarantine is refused by the store behind it, and one
// past the upload limit is not handed out, since it could not be saved again.
func (s *Service) Contents(ctx context.Context, call *Call) (Contents, error) {
	limit, err := s.settings.MaxUploadBytes(ctx)
	if err != nil {
		return Contents{}, err
	}
	if call.file.Size > limit {
		return Contents{}, apperr.TooLarge("The file is larger than the upload limit.")
	}
	f, err := s.files.OpenStored(ctx, call.file)
	if err != nil {
		return Contents{}, err
	}
	return Contents{ReadCloser: f, Size: call.file.Size, Version: call.file.Version}, nil
}
