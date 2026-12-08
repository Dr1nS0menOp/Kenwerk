// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// pageStep does one of the page steps of PLT-176 (rename, unarchive, set the next review, ask
// for approval, close or open the comments). Each goes through the method a person uses, as
// the rule's account, so none adds a rule of its own. A refusal that only says there is
// nothing to do, such as bringing back a page that is not archived, skips the step.
func (s *Service) pageStep(ctx context.Context, r *run, a Action, page uuid.UUID, values map[string]string) (string, error) {
	c := r.caller
	switch a.Type {
	case ActRename:
		_, err := s.Pages.Rename(ctx, c, page, expand(a.Title, values))
		return "", err
	case ActUnarchive:
		// The page above stays as it is: bringing it back too is a choice for a person.
		return skipWhen(s.Pages.Unarchive(ctx, c, page, false), "not_archived", "parent_archived")
	case ActSetReview:
		return "", s.Pages.SetReview(ctx, c, page, s.reviewDate(a))
	case ActAskApproval:
		_, _, err := s.Pages.AskSpaceApprovers(ctx, c, page, expand(a.Text, values))
		return skipWhen(err, "controlled", "no_approvers", "nothing_to_approve")
	case ActCommentsClosed:
		return "", s.Pages.SetCommentsClosed(ctx, c, page, a.Mode == ModeClose)
	}
	return "unknown_action", nil
}

// reviewDate is the day the next review falls for a set_review step: the given number of
// days after the day the rule runs, in UTC. Clearing gives the empty date that removes it.
func (s *Service) reviewDate(a Action) string {
	if a.Mode != ModeSet {
		return ""
	}
	return s.now().UTC().AddDate(0, 0, a.Days).Format(time.DateOnly)
}

// skipWhen turns a conflict with one of these codes into a skipped step, for an answer that
// says the step has nothing to do. Any other error stays an error.
func skipWhen(err error, codes ...string) (string, error) {
	if e, ok := apperr.As(err); ok && e.Kind == apperr.KindConflict && slices.Contains(codes, e.Code) {
		return e.Code, nil
	}
	return "", err
}
