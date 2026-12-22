// SPDX-License-Identifier: Apache-2.0

package comments

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// RuleView is what a rule may put into a text about a comment (spec 121, PLT-076).
type RuleView struct {
	PageID uuid.UUID
	// Text is the words of the comment.
	Text string
	// AuthorID is the person who wrote it. The rule names them by the rule of the directory of
	// people, which this module does not apply.
	AuthorID uuid.UUID
	// EditorsOnly says the comment is kept for those who may edit the page, so a rule may tell it to
	// no one else.
	EditorsOnly bool
	// Words is the text of the page that the comment is on, and empty for a comment on the page itself.
	Words string
}

// KeptForEditors says whether a comment is for those who may edit its page only. It asks no
// right: it narrows who hears of a run, and tells nothing of the comment.
func (s *Service) KeptForEditors(ctx context.Context, id uuid.UUID) (bool, error) {
	v, err := load(ctx, s.pool, id)
	if err != nil {
		return false, err
	}
	return v.EditorsOnly, nil
}

// ForRule reads a comment for the values of a rule, as the caller may see it: someone who may not
// read the page, or may not read a thread kept for editors, is told it is not found, as they are
// in the page's own list. A comment that was removed is not found either.
func (s *Service) ForRule(ctx context.Context, c identity.Caller, id uuid.UUID) (RuleView, error) {
	v, err := load(ctx, s.pool, id)
	if err != nil {
		return RuleView{}, err
	}
	if v.trashed || v.purged {
		return RuleView{}, apperr.NotFound()
	}
	if err := s.visible(ctx, s.pool, c, v); err != nil {
		return RuleView{}, err
	}
	body, err := document.Parse(v.Body)
	if err != nil {
		return RuleView{}, err
	}
	out := RuleView{PageID: v.PageID, Text: strings.TrimSpace(document.Text(body)), AuthorID: v.AuthorID, EditorsOnly: v.EditorsOnly}
	if v.Anchor != nil && v.Anchor.Kind == AnchorText {
		out.Words = v.Anchor.Exact
	}
	return out, nil
}
