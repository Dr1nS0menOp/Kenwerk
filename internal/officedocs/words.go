// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"errors"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/officefile"
	"github.com/kenwerk/kenwerk/internal/pages"
)

const (
	// readingsPerRun bounds how much one run of the task reads; a run comes each minute.
	readingsPerRun = 20
	// waitForScanner is how long a file in quarantine waits before it is looked at again.
	waitForScanner = time.Minute
)

// ReadWords gives search the words of the files that changed since they were read (D57). One file
// that fails does not keep the others waiting.
func (s *Service) ReadWords(ctx context.Context) error {
	due, err := s.pages.OfficeItemsToRead(ctx, readingsPerRun)
	if err != nil {
		return err
	}
	var failed []error
	for _, r := range due {
		if err := s.readWordsOf(ctx, r); err != nil {
			failed = append(failed, err, s.pages.PostponeOfficeReading(ctx, r, waitForScanner))
		}
	}
	return errors.Join(failed...)
}

func (s *Service) readWordsOf(ctx context.Context, r pages.OfficeReading) error {
	newest, err := s.files.Newest(ctx, s.pool, r.AttachmentID)
	if apperr.IsNotFound(err) {
		return s.pages.KeepOfficeWords(ctx, r)
	}
	if err != nil {
		return err
	}
	switch stateOf(newest) {
	case stateWaiting:
		return s.pages.PostponeOfficeReading(ctx, r, waitForScanner)
	case stateRejected:
		return s.pages.KeepOfficeWords(ctx, r)
	}
	words, err := s.wordsIn(ctx, newest)
	if apperr.IsNotFound(err) {
		// A save replaced the file just now, and then its own reading is due; or the bytes are gone.
		return s.pages.KeepOfficeWords(ctx, r)
	}
	if err != nil {
		return err
	}
	return s.pages.SetOfficeWords(ctx, r, words)
}

// wordsIn reads the words of a file. One that is damaged or unpacks to too much has none, because
// reading it again would end the same.
func (s *Service) wordsIn(ctx context.Context, v attachments.StoredVersion) (string, error) {
	f, err := s.files.OpenStored(ctx, v)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }() // only read from
	words, err := officefile.Words(v.Filename, attachments.ReaderAtOf(f), v.Size)
	if errors.Is(err, officefile.ErrNotTheFormat) || errors.Is(err, officefile.ErrTooMuch) {
		s.log.Warn("an office document has no words for search", "attachment_id", v.ID, "version", v.Version, "error", err)
		return "", nil
	}
	return words, err
}
