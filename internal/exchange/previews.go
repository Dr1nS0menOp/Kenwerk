// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/storage"
)

// previewPrefix holds derived files (ARC-195). They can always be made again, so a backup may
// leave them out, and dropping them only costs a conversion.
const previewPrefix = "previews/"

// PreviewForm ends the key of a kept PDF, and the tag a browser keeps it by. A new form has every PDF
// made again, each when someone next opens its file; the one before it then becomes earlierPreviewForm.
const PreviewForm = "-pdf2"

// How the PDFs of the earlier form go. The age leaves alone what a node of the previous release has just
// written and is about to read, during a rolling upgrade.
const (
	earlierPreviewForm   = "-pdf"
	earlierPreviewMinAge = 24 * time.Hour
	earlierPreviewBatch  = 100
)

// maxPreviewBytes bounds what a helper may hand back.
const maxPreviewBytes = 512 << 20

// previewKey names the PDF of a file by the hash of its content, so a conversion is done once per
// version, and copies of the same file share it (ARC-093, ARC-196). Whoever asks has already been
// allowed to read the source file, and the PDF holds nothing that file does not.
func previewKey(sha256Hex string) (string, error) {
	raw, err := hex.DecodeString(sha256Hex)
	if err != nil || len(raw) != sha256.Size {
		return "", fmt.Errorf("exchange: preview of a file without a valid hash")
	}
	return previewPrefix + hex.EncodeToString(raw) + PreviewForm, nil
}

// OfficePreview hands the PDF of an office file to write. The first request converts it and keeps
// the result; later requests read what was kept.
func (s *Service) OfficePreview(ctx context.Context, sha256Hex, filename string, file io.Reader, write func(pdf io.Reader) error) error {
	key, err := previewKey(sha256Hex)
	if err != nil {
		return err
	}
	if kept, err := s.store.Open(ctx, key); err == nil {
		defer func() { _ = kept.Close() }()
		return write(kept)
	} else if !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	err = s.OfficeToPDF(ctx, filename, file, func(pdf io.Reader) error {
		_, err := s.store.Put(ctx, key, pdf, maxPreviewBytes)
		return err
	})
	if err != nil {
		return err
	}
	kept, err := s.store.Open(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = kept.Close() }()
	return write(kept)
}

// previewHash is the hash of the source that key names, when key is a kept PDF of this form.
func previewHash(key, form string) ([]byte, bool) {
	name, isPreview := strings.CutPrefix(key, previewPrefix)
	name, isForm := strings.CutSuffix(name, form)
	raw, err := hex.DecodeString(name)
	return raw, isPreview && isForm && err == nil && len(raw) == sha256.Size
}

// PurgePreviews removes kept PDFs whose source no version of any file has any more, and those of the
// earlier form. A name that is neither is left for a person to look at.
func (s *Service) PurgePreviews(ctx context.Context) error {
	listed, err := s.store.List(ctx)
	if err != nil {
		return err
	}
	if err := s.purgeUnusedPreviews(ctx, listed); err != nil {
		return err
	}
	return earlierPreviews{store: s.store, before: time.Now().Add(-earlierPreviewMinAge), pause: pauseBetweenBatches}.purge(ctx, listed)
}

func (s *Service) purgeUnusedPreviews(ctx context.Context, listed []storage.Listed) error {
	kept := map[string]string{} // hash in hex to key
	hashes := [][]byte{}
	for _, obj := range listed {
		if raw, ok := previewHash(obj.Key, PreviewForm); ok {
			kept[hex.EncodeToString(raw)] = obj.Key
			hashes = append(hashes, raw)
		}
	}
	if len(hashes) == 0 {
		return nil
	}
	// One pass over the versions for all kept PDFs, instead of one per PDF.
	rows, err := s.pool.Query(ctx, "SELECT DISTINCT sha256 FROM attachment_versions WHERE sha256 = ANY($1)", hashes)
	if err != nil {
		return fmt.Errorf("exchange: previews in use: %v", err)
	}
	used, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return fmt.Errorf("exchange: previews in use: %v", err)
	}
	for _, raw := range used {
		delete(kept, hex.EncodeToString(raw))
	}
	for _, key := range kept {
		if err := s.store.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

// earlierPreviews are the kept PDFs of the earlier form that were written before a time.
type earlierPreviews struct {
	store  storage.Store
	before time.Time
	// pause is the rest between two batches.
	pause func(context.Context) error
}

// purge removes them, a batch at a time, so the disk stays free for people. No node of this release
// reads them. It looks again at every run, because a node of the previous release writes them during a
// rolling upgrade; that node makes a PDF again when it misses one.
func (p earlierPreviews) purge(ctx context.Context, listed []storage.Listed) error {
	removed := 0
	for _, obj := range listed {
		if _, ok := previewHash(obj.Key, earlierPreviewForm); !ok || !obj.Modified.Before(p.before) {
			continue
		}
		if removed > 0 && removed%earlierPreviewBatch == 0 {
			if err := p.pause(ctx); err != nil {
				return err
			}
		}
		if err := p.store.Delete(ctx, obj.Key); err != nil {
			return err
		}
		removed++
	}
	return nil
}

// pauseBetweenBatches waits a second, or until ctx ends.
func pauseBetweenBatches(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
		return nil
	}
}
