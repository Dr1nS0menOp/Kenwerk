// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/db"
)

// onLiveDigest tells the watchers of a live document, at most once an hour, what changed in
// it and who changed it (spec 127, OTH-055).
func (s *Service) onLiveDigest(ctx context.Context, event uuid.UUID, p payload) error {
	return s.inEvent(ctx, func(q db.Querier) error {
		for _, editor := range p.Editors {
			if err := s.autoWatch(ctx, q, editor, p.PageID, func(v Settings) bool { return v.AutoWatchEdit }); err != nil {
				return err
			}
		}
		base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event,
			Data: map[string]any{"editors": p.Editors, "live": true}}
		rows, err := watcherRows(ctx, q, base, p, TypePageChanged)
		if err != nil {
			return err
		}
		// Who wrote all of it alone needs no news of it.
		if len(p.Editors) == 1 {
			rows = slices.DeleteFunc(rows, func(r Row) bool { return r.UserID == p.Editors[0] })
		}
		return s.DeliverAll(ctx, q, rows)
	})
}

// onLiveMentions tells the people an automatic version newly mentions or gives a task, at
// once: a message to one person is not the digest of a document.
func (s *Service) onLiveMentions(ctx context.Context, event uuid.UUID, p payload) error {
	return s.inEvent(ctx, func(q db.Querier) error {
		base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event}
		mentioned, err := s.mentionRows(ctx, q, base, p)
		if err != nil {
			return err
		}
		return s.DeliverAll(ctx, q, append(rowsFor(p.Assigned, base, TypeTaskAssigned, ReasonAssigned), mentioned...))
	})
}
