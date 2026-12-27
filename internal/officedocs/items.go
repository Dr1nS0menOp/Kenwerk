// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/officefile"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// newestCleanVersion asks for the newest version that is not in quarantine.
const newestCleanVersion = 0

// maxNameBytes leaves room for the extension in the 255 bytes a file name may have.
const maxNameBytes = 240

// NewItem is an office item to make. Filename is empty for a blank document of the format; otherwise
// Body is the file it starts with, and the format follows from the name.
type NewItem struct {
	SpaceID  uuid.UUID
	ParentID *uuid.UUID
	Title    string
	Format   officefile.Format
	Filename string
	Body     io.Reader
}

// Item is what the read routes tell about an office item.
type Item struct {
	ID       uuid.UUID  `json:"id"`
	Title    string     `json:"title"`
	SpaceID  uuid.UUID  `json:"space_id"`
	ParentID *uuid.UUID `json:"parent_id"`
	Format   string     `json:"format"`
	Filename string     `json:"filename"`
	// Version is the newest version, whatever its state.
	Version int       `json:"version"`
	Size    int64     `json:"size"`
	SavedAt time.Time `json:"saved_at"`
	SavedBy uuid.UUID `json:"saved_by"`
	// State is of the newest version: ready, waiting for the virus scanner, or rejected by it.
	State string `json:"state"`
	// CleanVersion is the newest version people can open, or 0 while there is none.
	CleanVersion int `json:"clean_version"`
}

// The states of the newest version of an item.
const (
	stateReady    = "ready"
	stateWaiting  = "waiting"
	stateRejected = "rejected"
)

func stateOf(v attachments.StoredVersion) string {
	switch v.Quarantine {
	case "":
		return stateReady
	case attachments.QuarantineRejected:
		return stateRejected
	}
	return stateWaiting
}

// Create makes an office item and gives what Get tells about it. Without an engine nobody could open
// it, so none is made then (D49).
func (s *Service) Create(ctx context.Context, c identity.Caller, in NewItem) (Item, error) {
	if err := s.pages.RequireOfficePart(ctx); err != nil {
		return Item{}, err
	}
	filename, body, err := in.firstFile()
	if err != nil {
		return Item{}, err
	}
	item := pages.NewOfficeItem{SpaceID: in.SpaceID, ParentID: in.ParentID, Title: in.Title, Format: string(in.Format)}
	if in.Filename != "" {
		format, _ := officefile.FormatOf(in.Filename) // firstFile refused a name without a format
		item.Format = string(format)
	}
	if err := s.pages.MayMakeOfficeItem(ctx, c, item); err != nil {
		return Item{}, err
	}
	if !s.HasEngine() {
		return Item{}, apperr.Conflict("no_office_editor", "Office documents need an office editor, which is not set up.")
	}
	if item.File, err = s.files.Receive(ctx, in.SpaceID, filename, body); err != nil {
		return Item{}, err
	}
	made, err := s.createFrom(ctx, c, item)
	if err != nil {
		return Item{}, errors.Join(err, s.files.Discard(ctx, item.File))
	}
	return s.Get(ctx, c, made)
}

func (s *Service) createFrom(ctx context.Context, c identity.Caller, item pages.NewOfficeItem) (uuid.UUID, error) {
	if err := s.files.CheckReceived(ctx, item.File, checkFile(item.File.Name())); err != nil {
		return uuid.Nil, err
	}
	p, err := s.pages.CreateOfficeItem(ctx, c, item)
	return p.ID, err
}

// firstFile is the name and the bytes of the first version of a new item.
func (in NewItem) firstFile() (string, io.Reader, error) {
	if in.Filename != "" {
		if _, ok := officefile.FormatOf(in.Filename); !ok {
			return "", nil, errNoOfficeFile()
		}
		return fileNameOf(in.Title, officefile.ExtensionOf(in.Filename)), in.Body, nil
	}
	if !officefile.IsFormat(in.Format) {
		return "", nil, apperr.Invalid("An office document is a presentation, a text or a spreadsheet.")
	}
	blank, err := officefile.Blank(in.Format)
	if err != nil {
		return "", nil, err
	}
	return fileNameOf(in.Title, officefile.NewExtension(in.Format)), bytes.NewReader(blank), nil
}

func errNoOfficeFile() error {
	return apperr.Invalid("An office document takes a .pptx, .docx, .xlsx, .odp, .odt or .ods file.")
}

// checkFile refuses a file whose content is not what its name says.
func checkFile(filename string) attachments.FileCheck {
	return func(file io.ReaderAt, size int64) error {
		err := officefile.Check(filename, file, size)
		if errors.Is(err, officefile.ErrNotTheFormat) || errors.Is(err, officefile.ErrTooMuch) {
			return apperr.Invalid("The content of the file is not what its name says, or it cannot be read.")
		}
		return err
	}
}

// fileNameOf names the file of an item after its title, without what no system takes in a name.
func fileNameOf(title, extension string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(title))
	if len(name) > maxNameBytes {
		name = strings.ToValidUTF8(name[:maxNameBytes], "")
	}
	if strings.Trim(name, ". ") == "" {
		name = "document"
	}
	return name + "." + extension
}

// Get tells what an item is, for someone who may view it.
func (s *Service) Get(ctx context.Context, c identity.Caller, pageID uuid.UUID) (Item, error) {
	item, newest, err := s.itemAndNewest(ctx, c, pageID)
	if err != nil {
		return Item{}, err
	}
	clean, err := s.files.NewestCleanVersion(ctx, s.pool, item.AttachmentID)
	if err != nil {
		return Item{}, err
	}
	return Item{ID: item.ID, Title: item.Title, SpaceID: item.SpaceID, ParentID: item.ParentID, Format: item.Format,
		Filename: fileNameOf(item.Title, officefile.ExtensionOf(newest.Filename)), Version: newest.Version, Size: newest.Size,
		SavedAt: newest.StoredAt, SavedBy: item.UpdatedBy, State: stateOf(newest), CleanVersion: clean}, nil
}

func (s *Service) itemAndNewest(ctx context.Context, c identity.Caller, pageID uuid.UUID) (pages.OfficeItem, attachments.StoredVersion, error) {
	item, err := s.pages.OfficeItem(ctx, c, pageID)
	if err != nil {
		return pages.OfficeItem{}, attachments.StoredVersion{}, err
	}
	newest, err := s.files.Newest(ctx, s.pool, item.AttachmentID)
	return item, newest, err
}

// OpenFile reads a version of the file of an item, named after the title the item has now. Number is
// newestCleanVersion for the newest one the virus scanner let through.
func (s *Service) OpenFile(ctx context.Context, c identity.Caller, pageID uuid.UUID, number int) (attachments.Attachment, io.ReadSeekCloser, error) {
	item, newest, err := s.itemAndNewest(ctx, c, pageID)
	if err != nil {
		return attachments.Attachment{}, nil, err
	}
	if number == newestCleanVersion {
		if number, err = s.files.NewestCleanVersion(ctx, s.pool, item.AttachmentID); err != nil {
			return attachments.Attachment{}, nil, err
		}
	}
	if number == newestCleanVersion {
		return attachments.Attachment{}, nil, attachments.RequireOutOfQuarantine(newest)
	}
	a, f, err := s.files.OpenVersion(ctx, c, item.AttachmentID, number)
	a.Filename = fileNameOf(item.Title, officefile.ExtensionOf(newest.Filename))
	return a, f, err
}

// Text gives the words of an item as search has them, which can be behind the newest version.
func (s *Service) Text(ctx context.Context, c identity.Caller, pageID uuid.UUID) (title, words string, err error) {
	item, err := s.pages.OfficeItem(ctx, c, pageID)
	if err != nil {
		return "", "", err
	}
	words, err = s.pages.OfficeWords(ctx, item.ID)
	return item.Title, words, err
}

// Upload stores a file as the next version of an item. It waits for nobody: while people edit the
// document it is refused (D55).
func (s *Service) Upload(ctx context.Context, c identity.Caller, pageID uuid.UUID, filename string, body io.Reader) (Item, error) {
	item, newest, err := s.changeableItem(ctx, c, pageID)
	if err != nil {
		return Item{}, err
	}
	if extension := officefile.ExtensionOf(newest.Filename); officefile.ExtensionOf(filename) != extension {
		return Item{}, apperr.Invalid("This document takes a ." + extension + " file.")
	}
	// Asked before the body as well, so nobody uploads a large file for nothing.
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return refuseInUse(ctx, tx, item.AttachmentID) }); err != nil {
		return Item{}, err
	}
	hooks := s.outsideChange(c, item)
	hooks.Check = checkFile(newest.Filename)
	if _, err := s.files.AddVersionWhen(ctx, c, item.AttachmentID, body, hooks); err != nil {
		return Item{}, err
	}
	return s.Get(ctx, c, pageID)
}

// Restore makes an older version the newest again. It takes a clean one only.
func (s *Service) Restore(ctx context.Context, c identity.Caller, pageID uuid.UUID, number int) (Item, error) {
	item, _, err := s.changeableItem(ctx, c, pageID)
	if err != nil {
		return Item{}, err
	}
	if number < 1 {
		return Item{}, apperr.NotFound()
	}
	if _, err := s.files.MakeCurrentWhen(ctx, c, item.AttachmentID, number, s.outsideChange(c, item)); err != nil {
		return Item{}, err
	}
	return s.Get(ctx, c, pageID)
}

// changeableItem finds an item the person may view, and refuses when they may not change its file.
func (s *Service) changeableItem(ctx context.Context, c identity.Caller, pageID uuid.UUID) (pages.OfficeItem, attachments.StoredVersion, error) {
	item, newest, err := s.itemAndNewest(ctx, c, pageID)
	if err != nil {
		return item, newest, err
	}
	return item, newest, s.requireChange(ctx, s.pool, c, pageID)
}

// requireChange asks for both rights a change of the file takes (D37).
func (s *Service) requireChange(ctx context.Context, q db.Querier, c identity.Caller, pageID uuid.UUID) error {
	for _, right := range []string{permissions.PageEdit, permissions.AttachmentAdd} {
		if err := s.perms.RequirePage(ctx, q, c.UserID, pageID, right, uuid.Nil); err != nil {
			return err
		}
	}
	return nil
}

// outsideChange is what goes with a new version of an item that did not come from the engine. The
// rights and the lock are asked in the transaction that writes, so nothing comes in between.
func (s *Service) outsideChange(c identity.Caller, item pages.OfficeItem) attachments.VersionHooks {
	return attachments.VersionHooks{
		Hold: func(ctx context.Context, tx pgx.Tx) error { return pages.HoldPageOfFile(ctx, tx, item.ID) },
		Allow: func(ctx context.Context, tx pgx.Tx, _ attachments.StoredVersion) error {
			if err := s.requireChange(ctx, tx, c, item.ID); err != nil {
				return err
			}
			return refuseInUse(ctx, tx, item.AttachmentID)
		},
		Added: func(ctx context.Context, tx pgx.Tx, _ attachments.StoredVersion) error {
			return pages.OfficeFileChanged(ctx, tx, c, item.ID)
		},
	}
}

// refuseInUse refuses while a lock holds the file, and keeps the session as it is until the
// transaction ends.
func refuseInUse(ctx context.Context, tx pgx.Tx, attachmentID uuid.UUID) error {
	var fileID uuid.UUID
	var held *string
	err := tx.QueryRow(ctx, holdSessionSQL, attachmentID).Scan(&fileID, &held)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if held != nil && *held != "" {
		return apperr.Conflict("office_file_in_use", "People are editing this document now. Try again when they have closed it.")
	}
	return nil
}
