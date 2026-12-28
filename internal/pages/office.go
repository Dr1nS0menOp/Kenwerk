// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/search"
)

// KindOffice is an office document: a page whose text is the tile of one file, which people change
// in an office engine (spec 126, D46).
const KindOffice = "office"

// uncontrolledKinds have a surface of their own that no approval holds back, so they stay out of
// document control and out of the spaces under it.
var uncontrolledKinds = []string{KindWhiteboard, KindOffice}

// OfficeSessions ends what people have open in the office engine. Pages asks for it when items go to
// the trash; the module of the engine builds on pages, so it is wired in later.
type OfficeSessions interface {
	EndSessionsOf(ctx context.Context, tx pgx.Tx, c identity.Caller, attachmentIDs []uuid.UUID) error
}

// SetOfficeSessions gives what ends the sessions of office items. Call it before the service is used.
func (s *Service) SetOfficeSessions(o OfficeSessions) { s.officeSessions = o }

// errFixedText refuses the routes that write a page's text on a kind whose content has an editor of
// its own; nil means the kind has a text to write.
func errFixedText(kind string) error {
	switch kind {
	case KindWhiteboard:
		return errWhiteboardText()
	case KindOffice:
		return apperr.Conflict("office_item", "An office document is changed in the office editor.")
	}
	return nil
}

// checkOfficeKind keeps the text of an office item what it is: the tile of its file.
func checkOfficeKind(kind string, doc document.Node) error {
	if kind == KindOffice && !document.IsFileDocument(doc) {
		return apperr.Invalid("An office document holds one file and nothing else.")
	}
	return nil
}

// RequireOfficePart refuses with a 404 while office documents are off.
func (s *Service) RequireOfficePart(ctx context.Context) error {
	return s.features.RequireExperimental(ctx, s.pool, features.ExperimentalOfficeDocuments)
}

// requireOfficeIn refuses an office item that would be new in a space: the part must be on, and a
// space under document control holds none (D47).
func (s *Service) requireOfficeIn(ctx context.Context, q db.Querier, spaceID uuid.UUID) error {
	if err := s.features.RequireExperimental(ctx, q, features.ExperimentalOfficeDocuments); err != nil {
		return err
	}
	return refuseControlledSpace(ctx, q, spaceID)
}

// NewOfficeItem is the input for CreateOfficeItem.
type NewOfficeItem struct {
	SpaceID  uuid.UUID
	ParentID *uuid.UUID
	Title    string
	Format   string
	// File is the first version of the file, stored already.
	File attachments.ReceivedFile
}

// MayMakeOfficeItem answers whether the caller can make an office item there, before a file is taken
// in. CreateOfficeItem asks again under its locks.
func (s *Service) MayMakeOfficeItem(ctx context.Context, c identity.Caller, in NewOfficeItem) error {
	if _, err := cleanTitle(in.Title); err != nil {
		return err
	}
	return s.officeItemFits(ctx, s.pool, c, in)
}

func (s *Service) officeItemFits(ctx context.Context, q db.Querier, c identity.Caller, in NewOfficeItem) error {
	if err := s.perms.RequireSpace(ctx, q, c.UserID, in.SpaceID, permissions.CreatePermission(KindOffice)); err != nil {
		return err
	}
	if err := s.requireOfficeIn(ctx, q, in.SpaceID); err != nil {
		return err
	}
	if in.ParentID == nil {
		return nil
	}
	return s.checkParent(ctx, q, c, placement{spaceID: in.SpaceID, parent: *in.ParentID, kind: KindOffice})
}

// CreateOfficeItem makes an office item from a received file and publishes it at once. The file
// stays the caller's to discard when this fails.
func (s *Service) CreateOfficeItem(ctx context.Context, c identity.Caller, in NewOfficeItem) (Page, error) {
	title, err := cleanTitle(in.Title)
	if err != nil {
		return Page{}, err
	}
	var p Page
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequireSpace(ctx, tx, c.UserID, in.SpaceID, permissions.CreatePermission(KindOffice)); err != nil {
			return err
		}
		if err := lockTree(ctx, tx, in.SpaceID); err != nil {
			return err
		}
		if err := s.officeItemFits(ctx, tx, c, in); err != nil {
			return err
		}
		if p, err = s.insert(ctx, tx, c, newPage{spaceID: in.SpaceID, parent: in.ParentID, title: title, author: c.UserID, kind: KindOffice}); err != nil {
			return err
		}
		file, err := s.attachments.AddReceived(ctx, tx, c, p.ID, in.File)
		if err != nil {
			return err
		}
		if err := addOfficeRow(ctx, tx, p.ID, file, in.Format); err != nil {
			return err
		}
		p, err = s.appendVersion(ctx, tx, c, p, newVersion{Title: title, Doc: document.NewFileDocument(file, in.File.Name()), Author: c.UserID})
		return err
	})
	return p, err
}

// addOfficeRow says which file a page of the kind is. Comments are closed on it from the start and
// stay so: people comment inside the document (D59).
func addOfficeRow(ctx context.Context, tx pgx.Tx, pageID, attachmentID uuid.UUID, format string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO office_items (page_id, format, attachment_id, read_due_at) VALUES ($1, $2, $3, now())`,
		pageID, format, attachmentID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE pages SET comments_closed = true WHERE id = $1", pageID)
	return err
}

// copyOfficeRow makes a copied page the item of its copied file. The words are read anew, because the
// copy starts from the newest version, which can still wait for the virus scanner (D56).
func copyOfficeRow(ctx context.Context, tx pgx.Tx, from, to Page, files map[uuid.UUID]uuid.UUID) error {
	if from.Kind != KindOffice {
		return nil
	}
	var format string
	var file uuid.UUID
	if err := tx.QueryRow(ctx, "SELECT format, attachment_id FROM office_items WHERE page_id = $1", from.ID).Scan(&format, &file); err != nil {
		return err
	}
	copied, ok := files[file]
	if !ok {
		return fmt.Errorf("pages: the file of office item %s was not copied", from.ID)
	}
	return addOfficeRow(ctx, tx, to.ID, copied, format)
}

// OfficeItem is an office document as the module of the office engine works with it.
type OfficeItem struct {
	ID           uuid.UUID
	SpaceID      uuid.UUID
	ParentID     *uuid.UUID
	Title        string
	Format       string
	AttachmentID uuid.UUID
	UpdatedAt    time.Time
	UpdatedBy    uuid.UUID
}

// OfficeItem finds an office item the person may view. The right is asked before the kind, so a page
// of another kind, an item they may not see and an id nobody has get one answer.
func (s *Service) OfficeItem(ctx context.Context, c identity.Caller, id uuid.UUID) (OfficeItem, error) {
	if err := s.RequireOfficePart(ctx); err != nil {
		return OfficeItem{}, err
	}
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {
		return OfficeItem{}, err
	}
	var out OfficeItem
	err := s.pool.QueryRow(ctx, `SELECT p.id, p.space_id, p.parent_id, p.title, o.format, o.attachment_id, p.updated_at, p.updated_by
		FROM pages p JOIN office_items o ON o.page_id = p.id WHERE p.id = $1 AND p.kind = 'office'`, id).Scan(&out.ID, &out.SpaceID,
		&out.ParentID, &out.Title, &out.Format, &out.AttachmentID, &out.UpdatedAt, &out.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return OfficeItem{}, apperr.NotFound()
	}
	return out, err
}

// OfficeTitle gives the title of a page that is an office item; false means it is another kind. The
// caller has decided that the person may view the page.
func (s *Service) OfficeTitle(ctx context.Context, id uuid.UUID) (string, bool, error) {
	var title string
	err := s.pool.QueryRow(ctx, "SELECT title FROM pages WHERE id = $1 AND kind = 'office'", id).Scan(&title)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return title, err == nil, err
}

// OfficeWords gives the words of an office item as search has them. The caller has found the item.
func (s *Service) OfficeWords(ctx context.Context, id uuid.UUID) (string, error) {
	var words string
	err := s.pool.QueryRow(ctx, "SELECT words FROM office_items WHERE page_id = $1", id).Scan(&words)
	return words, err
}

// HoldPageOfFile keeps a page as it is while a new version of its file is written, so the write and a
// move or a removal of the page take turns, in one order (D52).
func HoldPageOfFile(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) error {
	_, err := lockPage(ctx, tx, pageID)
	return err
}

// OfficeFileChanged dates the item of a changed file and has its words read again. A file on a page
// of another kind changes nothing here.
func OfficeFileChanged(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID) error {
	if _, err := tx.Exec(ctx, "UPDATE office_items SET read_due_at = now() WHERE page_id = $1", pageID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE pages SET updated_at = now(), updated_by = $2 WHERE id = $1 AND kind = 'office'", pageID, c.UserID)
	return err
}

// FilesLetOut has the words of office items read again when the virus scanner let their files out: the
// reading that met the file in quarantine may have ended without them. It implements
// attachments.ContentChanges.
func (s *Service) FilesLetOut(ctx context.Context, tx pgx.Tx, attachmentIDs []uuid.UUID) error {
	_, err := tx.Exec(ctx, "UPDATE office_items SET read_due_at = now() WHERE attachment_id = ANY($1)", attachmentIDs)
	return err
}

// OfficeReading is an item whose file waits to be read for search.
type OfficeReading struct {
	PageID       uuid.UUID
	AttachmentID uuid.UUID
	// dueAt tells whether the file changed while it was read.
	dueAt time.Time
}

// OfficeItemsToRead lists items whose words are due, the longest waiting first.
func (s *Service) OfficeItemsToRead(ctx context.Context, limit int) ([]OfficeReading, error) {
	rows, err := s.pool.Query(ctx, `SELECT page_id, attachment_id, read_due_at FROM office_items
		WHERE read_due_at <= now() ORDER BY read_due_at, page_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (OfficeReading, error) {
		var v OfficeReading
		err := r.Scan(&v.PageID, &v.AttachmentID, &v.dueAt)
		return v, err
	})
}

// PostponeOfficeReading lets others go first while a file cannot be read yet.
func (s *Service) PostponeOfficeReading(ctx context.Context, r OfficeReading, wait time.Duration) error {
	_, err := s.pool.Exec(ctx, `UPDATE office_items SET read_due_at = now() + make_interval(secs => $3)
		WHERE page_id = $1 AND read_due_at = $2`, r.PageID, r.dueAt, wait.Seconds())
	return err
}

// KeepOfficeWords ends a reading and leaves the words as they are.
func (s *Service) KeepOfficeWords(ctx context.Context, r OfficeReading) error {
	_, err := s.pool.Exec(ctx, "UPDATE office_items SET read_due_at = NULL WHERE page_id = $1 AND read_due_at = $2", r.PageID, r.dueAt)
	return err
}

// SetOfficeWords ends a reading with the words of the file, which search finds from now on. When the
// file changed meanwhile it does nothing: the reading that is due then has the newer words. It holds
// the page first, because a rename indexes the words as it finds them and would put the old ones back.
func (s *Service) SetOfficeWords(ctx context.Context, r OfficeReading, words string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM pages WHERE id = $1 FOR NO KEY UPDATE", r.PageID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "UPDATE office_items SET words = $3, read_due_at = NULL WHERE page_id = $1 AND read_due_at = $2",
			r.PageID, r.dueAt, words)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = search.Refresh(ctx, tx, []search.Body{{PageID: r.PageID, Text: words}})
		return err
	})
}

// searchText is what search finds a page by: its text, and of an office item the words of its file.
func searchText(ctx context.Context, q db.Querier, p Page, doc document.Node) (string, error) {
	if p.Kind != KindOffice {
		return document.Text(doc), nil
	}
	var words string
	err := q.QueryRow(ctx, "SELECT words FROM office_items WHERE page_id = $1", p.ID).Scan(&words)
	return words, err
}

// endOfficeSessions cuts everyone off from the office items among pages that go to the trash. What
// the engine still holds of them can no longer be saved (D56).
func (s *Service) endOfficeSessions(ctx context.Context, tx pgx.Tx, c identity.Caller, pageIDs []uuid.UUID) error {
	rows, err := tx.Query(ctx, "SELECT attachment_id FROM office_items WHERE page_id = ANY($1) ORDER BY attachment_id", pageIDs)
	if err != nil {
		return err
	}
	files, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(files) == 0 || s.officeSessions == nil {
		return err
	}
	return s.officeSessions.EndSessionsOf(ctx, tx, c, files)
}
