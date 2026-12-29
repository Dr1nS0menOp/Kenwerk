// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// ErrNotOpen means that a token does not open a document in the browser now, or that nobody has the
// document open. It says no more, because the one who asks is not known.
var ErrNotOpen = errors.New("officedocs: the document is not open")

// Upstream is where the relay reaches the engine for a browser.
type Upstream struct {
	// Address is the scheme and host of the engine.
	Address string
	// FilesAddress starts the address of every document, as the engine is told it.
	FilesAddress string
	// Transport reaches the engine and follows no redirect.
	Transport http.RoundTripper
}

// Upstream is the engine in force for the relay; false means there is none.
func (s *Service) Upstream() (Upstream, bool) {
	engine, ok := s.engine()
	if !ok {
		return Upstream{}, false
	}
	return engine.Upstream(), true
}

// CheckOpensWith returns nil when a token opens a document in the browser now: Kenwerk made it for
// that document, its person has not left, and their login still stands. The right to view is asked
// when the engine calls for the file.
func (s *Service) CheckOpensWith(ctx context.Context, raw, document string) error {
	t, found, err := s.findToken(ctx, raw)
	if err != nil {
		return err
	}
	if !found || t.expired || t.ended || t.closing || t.fileName() != document {
		return ErrNotOpen
	}
	_, err = s.personBehind(ctx, t)
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return ErrNotOpen
	}
	return err
}

// CheckOpen returns nil when somebody has a document open.
func (s *Service) CheckOpen(ctx context.Context, document string) error {
	id, version := document, 0
	if name, number, older := strings.Cut(document, "-v"); older {
		// The database counts versions in 32 bits, so there is none with a larger number.
		parsed, err := strconv.ParseInt(number, 10, 32)
		if err != nil {
			return ErrNotOpen
		}
		id, version = name, int(parsed)
	}
	fileID, err := uuid.Parse(id)
	if err != nil {
		return ErrNotOpen
	}
	var open bool
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM office_sessions s JOIN office_tokens t
			ON t.attachment_id = s.attachment_id AND t.file_id = s.file_id
		WHERE s.file_id = $1 AND COALESCE(t.viewed_version, 0) = $2 AND t.expires_at > now())`, fileID, version).Scan(&open)
	if err == nil && !open {
		return ErrNotOpen
	}
	return err
}
