// SPDX-License-Identifier: Apache-2.0

package attachments

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// ImportedFile is a file from a bundle, which keeps the id its documents point to.
type ImportedFile struct {
	ID       uuid.UUID
	Origin   uuid.UUID
	SpaceID  uuid.UUID
	PageID   uuid.UUID
	Filename string
	Author   uuid.UUID
}

// StoredFile is the content of one version of an imported file, in the storage and not yet
// recorded.
type StoredFile struct {
	Key         string
	SHA256      []byte
	Size        int64
	ContentType string
	// Author made this version; nil means the author of the file.
	Author uuid.UUID
}

// NewImportKey makes the key an imported file is stored under. An import that stores files before
// their page records the key first, so that no object is ever unknown.
func NewImportKey() string { return "attachments/" + ids.New().String() }

// ScansNewFiles reports whether what comes in now waits for the virus scanner, for an import that
// brings content no scan sees.
func ScansNewFiles(ctx context.Context, q db.Querier) (bool, error) { return scanningOn(ctx, q) }

// ErrImportBlocked says that an imported file is of a type the settings do not allow.
var ErrImportBlocked = errors.New("attachments: a file of a type that is not allowed")

// ImportRefuses reports whether the blocked file types keep an imported file out, by its name and by
// the first bytes of its content, as they do for an upload.
func ImportRefuses(blocked []string, name string, head []byte) bool {
	head = head[:min(len(head), sniffBytes)]
	return isBlocked(blocked, tidyName(name), detectedType(head), head)
}

// sniffBytes is how much of a file says what it is.
const sniffBytes = 512

func detectedType(head []byte) string {
	contentType, _, _ := strings.Cut(http.DetectContentType(head), ";")
	return contentType
}

// AddImported stores a file within the transaction that imports its page. The caller
// has decided who may do this, and removes the returned object if the import fails.
func (s *Service) AddImported(ctx context.Context, tx pgx.Tx, f ImportedFile, body io.Reader) (string, error) {
	// A name that is refused costs no upload.
	name, err := importedName(f.Filename)
	if err != nil {
		return "", err
	}
	stored, err := s.StoreImported(ctx, tx, name, NewImportKey(), body)
	if err != nil {
		return "", err
	}
	return stored.Key, s.RecordImported(ctx, tx, f, []StoredFile{stored})
}

// StoreImported puts the content of one version of a file in the storage under key, up to the
// upload limit. A file of a blocked type, by name or by content, is not stored (ErrImportBlocked). The caller has decided who may do this, and removes the object if it is not
// recorded. q reads the settings, and is not held while the content comes.
func (s *Service) StoreImported(ctx context.Context, q db.Querier, name, key string, body io.Reader) (StoredFile, error) {
	values, err := s.settings.GetIn(ctx, q)
	if err != nil {
		return StoredFile{}, err
	}
	reader := bufio.NewReaderSize(body, sniffBytes)
	head, err := reader.Peek(sniffBytes)
	if err != nil && !errors.Is(err, io.EOF) {
		return StoredFile{}, err
	}
	contentType := detectedType(head)
	if ImportRefuses(values.BlockedFileTypes, name, head) {
		return StoredFile{}, ErrImportBlocked
	}
	obj, err := s.store.Put(ctx, key, reader, values.MaxUploadBytes())
	if errors.Is(err, storage.ErrTooLarge) {
		return StoredFile{}, apperr.TooLarge("A file in the bundle is larger than the upload limit.")
	}
	if err != nil {
		return StoredFile{}, err
	}
	return StoredFile{Key: key, SHA256: obj.SHA256, Size: obj.Size, ContentType: contentType}, nil
}

// RecordImported writes an imported file with its stored versions, the oldest first and numbered
// from 1, within the transaction that imports its page. The last of them is the current one.
func (s *Service) RecordImported(ctx context.Context, tx pgx.Tx, f ImportedFile, versions []StoredFile) error {
	name, err := importedName(f.Filename)
	if err != nil {
		return err
	}
	if len(versions) == 0 {
		return errors.New("an imported file needs a version")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO attachments (id, origin_instance_id, space_id, page_id, filename, status, created_by, current_version)
		VALUES ($1, $2, $3, $4, $5, 'active', $6, $7)`, f.ID, f.Origin, f.SpaceID, f.PageID, name, f.Author, len(versions)); err != nil {
		return err
	}
	for i, v := range versions {
		author := f.Author
		if v.Author != uuid.Nil {
			author = v.Author
		}
		if _, err := tx.Exec(ctx, `INSERT INTO attachment_versions (id, attachment_id, number, object_key, sha256, size, content_type, uploaded_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, ids.New(), f.ID, i+1, v.Key, v.SHA256, v.Size, v.ContentType, author); err != nil {
			return err
		}
		// A file from another instance is an upload like any other (spec 111).
		if err := quarantineNew(ctx, tx, f.ID, v.Key); err != nil {
			return err
		}
	}
	return nil
}
