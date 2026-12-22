// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// A node of an earlier release queues runs that lack what decides who may hear of them (spec 127,
// D59). Whoever loads such a run reads it again from the comment or from the event of the run.
// What cannot be read again counts as the narrower answer.

var (
	commentTriggers = []string{"page.commented", "blog.commented"}
	removalTriggers = []string{"attachment.removed", "attachment.removed_page", "attachment.removed_post"}
)

// restore fills in what the context of a run lacks. event is the event that started it, nil for a
// run that no event started.
func (s *Service) restore(ctx context.Context, rc *runContext, event *uuid.UUID) error {
	switch {
	case rc.EditorsOnly == nil && slices.Contains(commentTriggers, rc.Trigger):
		return s.restoreFromComment(ctx, rc, rc.CommentID)
	case rc.EditorsOnly == nil && rc.Trigger == "person.mentioned":
		return s.restoreMention(ctx, rc, event)
	case rc.RemovedID == nil && slices.Contains(removalTriggers, rc.Trigger):
		return s.restoreRemoved(ctx, rc, event)
	}
	return nil
}

// restoreFromComment reads who a comment is for now; a comment that is gone counts as kept.
func (s *Service) restoreFromComment(ctx context.Context, rc *runContext, comment *uuid.UUID) error {
	kept := true
	if comment != nil {
		var err error
		kept, err = s.Comments.KeptForEditors(ctx, *comment)
		if err != nil && !apperr.IsNotFound(err) {
			return err
		}
		kept = kept || err != nil
	}
	rc.EditorsOnly = &kept
	return nil
}

func (s *Service) restoreMention(ctx context.Context, rc *runContext, event *uuid.UUID) error {
	payload, err := s.eventPayload(ctx, event)
	if err != nil {
		return err
	}
	if payload == nil {
		return s.restoreFromComment(ctx, rc, nil)
	}
	if comment := uuidField(payload, "comment_id"); comment != nil {
		return s.restoreFromComment(ctx, rc, comment)
	}
	rc.EditorsOnly = new(bool)
	return nil
}

// restoreRemoved names the file of a removal. Without its event the file is unknown, and the nil
// id stands for a file that readers never had.
func (s *Service) restoreRemoved(ctx context.Context, rc *runContext, event *uuid.UUID) error {
	payload, err := s.eventPayload(ctx, event)
	if err != nil {
		return err
	}
	if rc.RemovedID = uuidField(payload, "attachment_id"); rc.RemovedID == nil {
		rc.RemovedID = &uuid.Nil
	}
	return nil
}

// eventPayload reads the event of a run, nil once it has been purged or where there is none.
func (s *Service) eventPayload(ctx context.Context, event *uuid.UUID) (map[string]any, error) {
	if event == nil {
		return nil, nil
	}
	return outbox.Payload(ctx, s.Pool, *event)
}

// mayHearRemoval holds the news of a removed file that the readers of its page never had to those
// who see the working version of that page.
func (s *Service) mayHearRemoval(ctx context.Context, r *run, person uuid.UUID) (bool, error) {
	if r.context.RemovedID == nil {
		return true, nil
	}
	held, err := s.Attachments.ReadersHeld(ctx, *r.context.RemovedID)
	if err != nil || held {
		return held, err
	}
	if r.context.PageID == nil {
		return false, nil
	}
	return s.Perms.ReadsWorking(ctx, s.Pool, person, *r.context.PageID)
}
