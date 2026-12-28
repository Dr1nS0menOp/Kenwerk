// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
)

// The ways to read the working text of a page (spec 105, section 5.1).
const (
	// TextMarked holds the proposals as they are.
	TextMarked = "marked"
	// TextProposed is the text with every proposal accepted.
	TextProposed = "proposed"
	// TextCurrent is the text without any proposal.
	TextCurrent = "current"
)

// WorkingText is the text of a page that a decision on its proposals changes.
type WorkingText struct {
	As          string          `json:"as"`
	Title       string          `json:"title"`
	BaseVersion int             `json:"base_version"`
	Document    json.RawMessage `json:"document"`
	// StoredAt is when this text was stored. Someone may have typed since.
	StoredAt time.Time `json:"stored_at"`
}

// WorkingText reads the working text of a page as it was last stored, for someone who may edit the
// page. It does not ask the editing service, so it works while that is away (D111). A page without
// a working text gives its newest version.
func (s *Service) WorkingText(ctx context.Context, c identity.Caller, id uuid.UUID, as string, level int) (WorkingText, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
		return WorkingText{}, err
	}
	outcome, known := map[string]document.Outcome{TextMarked: document.Open, TextProposed: document.Accept, TextCurrent: document.Reject}[as]
	if !known {
		return WorkingText{}, apperr.Invalid("as must be one of marked, proposed, current.")
	}
	if as == TextMarked && level < document.FormatLevelProposals {
		return WorkingText{}, document.ReloadNeeded()
	}
	stored, err := s.storedWorkingText(ctx, id)
	if err != nil {
		return WorkingText{}, err
	}
	out := WorkingText{As: as, Title: stored.Title, BaseVersion: stored.BaseVersion, StoredAt: stored.StoredAt}
	text, err := stored.Text()
	if err != nil {
		return WorkingText{}, err
	}
	if out.Document, err = document.Marshal(document.Decide(text, func(string) document.Outcome { return outcome })); err != nil {
		return WorkingText{}, err
	}
	out.Document, err = s.withNames(ctx, out.Document)
	return out, err
}

// WordsOfProposals is the fingerprint of the words of the named proposals, for a request that waits for a
// person (spec 105, D122). A caller who may not edit the page gets that of a page without proposals: a
// refusal would tell them what the request itself tells nobody before it runs.
func (s *Service) WordsOfProposals(ctx context.Context, c identity.Caller, id uuid.UUID, ids []uuid.UUID) ([]byte, error) {
	err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.PageEdit, uuid.Nil)
	if refusal, ok := apperr.As(err); ok && (refusal.Kind == apperr.KindNotFound || refusal.Kind == apperr.KindForbidden) {
		return proposals.Fingerprint(document.Empty(), ids)
	}
	if err != nil {
		return nil, err
	}
	stored, err := s.storedWorkingText(ctx, id)
	if err != nil {
		return nil, err
	}
	text, err := stored.Text()
	if err != nil {
		return nil, err
	}
	return proposals.Fingerprint(text, ids)
}

// storedWorkingText is the text a decision would change, or the newest version when there is none.
func (s *Service) storedWorkingText(ctx context.Context, id uuid.UUID) (proposals.SharedText, error) {
	var text proposals.SharedText
	var err error
	if s.together() {
		text, err = s.sharedDrafts.TextNow(ctx, id)
	} else if text, err = proposals.ReadShared(ctx, s.pool, id); err == nil {
		var now currentShared
		now, err = s.currentShared(ctx, s.pool, id, text)
		text = now.SharedText
	}
	if err != nil || text.Document != nil {
		return text, err
	}
	return s.newestVersion(ctx, id)
}

func (s *Service) newestVersion(ctx context.Context, id uuid.UUID) (proposals.SharedText, error) {
	var t proposals.SharedText
	var schema int
	err := s.pool.QueryRow(ctx, `SELECT number, title, document, schema_version, created_at FROM page_versions
		WHERE page_id = $1 ORDER BY number DESC LIMIT 1`, id).Scan(&t.BaseVersion, &t.Title, &t.Document, &schema, &t.StoredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.unpublishedText(ctx, id)
	}
	if err != nil {
		return t, err
	}
	t.Document, err = document.Upgrade(t.Document, schema)
	return t, err
}

// unpublishedText is the empty text of a page that has no version yet.
func (s *Service) unpublishedText(ctx context.Context, id uuid.UUID) (proposals.SharedText, error) {
	p, err := load(ctx, s.pool, id)
	if err != nil {
		return proposals.SharedText{}, err
	}
	raw, err := document.Marshal(document.Empty())
	return proposals.SharedText{Title: p.Title, Document: raw, StoredAt: p.CreatedAt}, err
}
