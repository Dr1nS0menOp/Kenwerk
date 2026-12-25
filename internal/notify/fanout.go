// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/tasks"
	"github.com/kenwerk/kenwerk/internal/watches"
)

// payload is what the events of pages, comments and requests carry. Ids only.
type payload struct {
	PageID          uuid.UUID   `json:"page_id"`
	SpaceID         uuid.UUID   `json:"space_id"`
	ActorID         uuid.UUID   `json:"actor_id"`
	CommentID       uuid.UUID   `json:"comment_id"`
	ParentID        *uuid.UUID  `json:"parent_id"`
	Silent          bool        `json:"silent"`
	First           bool        `json:"first"`
	EditorsOnly     bool        `json:"editors_only"`
	Mentions        []uuid.UUID `json:"mentions"`
	MentionedGroups []uuid.UUID `json:"mentioned_groups"`
	Assigned        []uuid.UUID `json:"assigned"`
	OwnerID         uuid.UUID   `json:"owner_id"`
	TargetType      string      `json:"target_type"`
	TargetID        uuid.UUID   `json:"target_id"`
	RequestID       uuid.UUID   `json:"request_id"`
	AskedID         uuid.UUID   `json:"asked_id"`
	RequesterID     uuid.UUID   `json:"requester_id"`
	Version         int         `json:"version"`
	UserID          uuid.UUID   `json:"user_id"`
	ExportID        uuid.UUID   `json:"export_id"`
	Filename        string      `json:"filename"`
	ObjectID        string      `json:"object_id"`
	// UserIDs are the people a review event is for: the reviewers asked, or the authors.
	UserIDs []uuid.UUID `json:"user_ids"`
	Answer  string      `json:"answer"`
	Outcome string      `json:"outcome"`
	Rule    string      `json:"rule"`
	Needed  int         `json:"needed"`
	// ReleaseRunID marks a version written by a run of a release of many pages, and names the
	// run of release.finished (spec 073).
	ReleaseRunID *uuid.UUID `json:"release_run_id"`
	RunID        uuid.UUID  `json:"run_id"`
	DraftSpaceID uuid.UUID  `json:"draft_space_id"`
	// Approval says page.published made a version current because a workflow approved it;
	// page.version_approved tells watchers and held mentions instead (spec 064).
	Approval bool `json:"approval"`
	// Previous is the version approved before a new approval, or 0 for the first.
	Previous int `json:"previous"`
	// CausedBy is the approver of an approval release, and DraftPageID its page in the draft
	// space; PageOutcome and PageReason say what became of it (spec 073, PUB-820).
	CausedBy    *uuid.UUID `json:"caused_by"`
	DraftPageID uuid.UUID  `json:"draft_page_id"`
	PageOutcome string     `json:"page_outcome"`
	PageReason  string     `json:"page_reason"`
	StopReason  string     `json:"stop_reason"`
	// SetID names the template set that made a page, or the set of template.set_created, whose
	// pages are PageIDs (spec 074, TPL-720, TPL-721).
	SetID      *uuid.UUID  `json:"set_id"`
	PageIDs    []uuid.UUID `json:"page_ids"`
	Published  bool        `json:"published"`
	Background bool        `json:"background"`
	TemplateID uuid.UUID   `json:"template_id"`
	// Decision is what a template event decided: proposed, approved, sent_back or withdrawn.
	Decision string `json:"decision"`
	// Failure says why a scheduled publish did not go out (spec 106, D10).
	Failure string `json:"failure"`
	// Editors are who wrote in a live document since its last digest (spec 127).
	Editors []uuid.UUID `json:"editors"`
	// ProposalBy is who made the proposal a new comment is about, and Proposals and the numbers are
	// what the events about proposals tell (spec 105, section 2.10).
	ProposalBy *uuid.UUID  `json:"proposal_by"`
	Proposals  []uuid.UUID `json:"proposals"`
	Count      int         `json:"count"`
	Accepted   int         `json:"accepted"`
	Rejected   int         `json:"rejected"`
	Closed     int         `json:"closed"`
}

// Handle turns one event into notifications. It runs in the worker, and may run more
// than once for the same event: a row is unique per person and event.
func (s *Service) Handle(ctx context.Context, m outbox.Message) error {
	handle, ok := s.eventHandlers()[m.Type]
	if !ok {
		return nil
	}
	var p payload
	if err := json.Unmarshal(m.Payload, &p); err != nil {
		return fmt.Errorf("notify: read %s: %w", m.Type, err)
	}
	return handle(ctx, m.ID, p)
}

// eventHandlers maps each event type that can notify someone to its handler; any other type
// notifies nobody.
func (s *Service) eventHandlers() map[string]func(context.Context, uuid.UUID, payload) error {
	return map[string]func(context.Context, uuid.UUID, payload) error{
		"page.published":        s.onPublished,
		"page.live_digest":      s.onLiveDigest,
		"page.live_mentions":    s.onLiveMentions,
		"comment.created":       s.onComment,
		"comment.edited":        s.onCommentEdited,
		"reaction.added":        s.onReaction,
		"access.requested":      s.onAccessRequested,
		"access.allowed":        s.onAccessAnswered,
		"access.refused":        s.onAccessAnswered,
		"export.finished":       s.onExportFinished,
		"access.recovered":      s.onAccessRecovered,
		"page.draft_expiring":   s.onDraftExpiring,
		"page.schedule_failed":  s.onScheduleFailed,
		"proposal.dropped":      s.onProposalsDropped,
		"proposal.announced":    s.onProposalsMade,
		"proposal.told":         s.onProposalsDecided,
		"page.review_asked":     s.onReviewAsked,
		"page.review_answered":  s.onReviewAnswered,
		"page.review_ended":     s.onReviewEnded,
		"page.reviewer_removed": s.onReviewerRemoved,
		// A stand-in took an absent reviewer's place: that person and the authors hear of it as
		// of a removal (DOC-608).
		"page.review_stood_in":  s.onReviewerRemoved,
		"page.review_reminded":  s.onReviewReminded,
		"page.read_requested":   s.onReadRequested,
		"page.periodic_review":  s.onPeriodicReview,
		"release.finished":      s.onReleaseFinished,
		"page.working_changed":  s.onWorkingChanged,
		"page.version_approved": s.onVersionApproved,
		"template.proposed":     s.onTemplateDecision,
		"template.approved":     s.onTemplateDecision,
		"template.sent_back":    s.onTemplateDecision,
		"template.withdrawn":    s.onTemplateDecision,
		"template.set_created":  s.onSetCreated,
		"space.trashed":         s.onSpaceTrashed,
		"user.disabled":         s.onPersonLeft,
		"user.expired":          s.onPersonLeft,
		"user.anonymised":       s.onPersonLeft,
	}
}

// Publish lets the outbox relay hand events straight to the handler, which tests use
// instead of the queue.
func (s *Service) Publish(ctx context.Context, _ string, data []byte, _ string) error {
	var m outbox.Message
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	return s.Handle(ctx, m)
}

// inEvent runs the work of one event in one transaction, so what the event stores is stored
// whole or not at all, and commits once. The work reads through q, never through the pool: a
// second connection taken while this one is held can wait for ever once the pool is full.
func (s *Service) inEvent(ctx context.Context, work func(q db.Querier) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return work(tx) })
}

// deliverEvent stores the rows of an event in one transaction.
func (s *Service) deliverEvent(ctx context.Context, rows []Row) error {
	if len(rows) == 0 {
		return nil
	}
	return s.inEvent(ctx, func(q db.Querier) error { return s.DeliverAll(ctx, q, rows) })
}

// rowsFor makes a row of base of each person, of the type and for the reason given.
func rowsFor(people []uuid.UUID, base Row, kind, reason string) []Row {
	rows := make([]Row, 0, len(people))
	for _, person := range people {
		r := base
		r.UserID, r.Type, r.Reason = person, kind, reason
		rows = append(rows, r)
	}
	return rows
}

// onExportFinished tells the person who asked for a file that it is there. The row
// hangs on a page in the file: when they lose that page, the row goes with it.
func (s *Service) onExportFinished(ctx context.Context, event uuid.UUID, p payload) error {
	return s.deliverEvent(ctx, []Row{{UserID: p.UserID, Type: TypeExportReady, Reason: ReasonExport, PageID: p.PageID, SpaceID: p.SpaceID, Event: event,
		Data: map[string]any{"export_id": p.ExportID, "filename": p.Filename}}})
}

func (s *Service) autoWatch(ctx context.Context, q db.Querier, user, pageID uuid.UUID, want func(Settings) bool) error {
	if user == uuid.Nil {
		return nil
	}
	choices, err := load(ctx, q, user)
	if err != nil || !want(choices) {
		return err
	}
	return watches.AutoIn(ctx, q, user, pageID)
}

// groupMembers expands the groups of a mention, when mentioning groups is allowed. A group of
// more than maxGroupMembers people is not expanded at all.
func (s *Service) groupMembers(ctx context.Context, q db.Querier, groups []uuid.UUID) ([]uuid.UUID, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	values, err := s.settings.GetIn(ctx, q)
	if err != nil || !values.GroupMentions {
		return nil, err
	}
	// A group named twice is the same group: its members count once against the limit.
	groups = distinct(groups)
	rows, err := q.Query(ctx, `SELECT g.id, m.user_id FROM unnest($1::uuid[]) AS g (id)
		CROSS JOIN LATERAL (SELECT user_id FROM group_members WHERE group_id = g.id LIMIT $2) m`, groups, maxGroupMembers+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := map[uuid.UUID][]uuid.UUID{}
	for rows.Next() {
		var group, person uuid.UUID
		if err := rows.Scan(&group, &person); err != nil {
			return nil, err
		}
		members[group] = append(members[group], person)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []uuid.UUID{}
	for _, group := range groups {
		if len(members[group]) <= maxGroupMembers {
			out = append(out, members[group]...)
		}
	}
	return out, nil
}

// mentionRows are the rows of the people a payload mentions, by name and through groups.
func (s *Service) mentionRows(ctx context.Context, q db.Querier, base Row, p payload) ([]Row, error) {
	members, err := s.groupMembers(ctx, q, p.MentionedGroups)
	if err != nil {
		return nil, err
	}
	return rowsFor(slices.Concat(p.Mentions, members), base, TypeMention, ReasonMentioned), nil
}

// watcherRows are the rows of the people who watch the page of a payload, its branch or its space.
func watcherRows(ctx context.Context, q db.Querier, base Row, p payload, kind string) ([]Row, error) {
	watchers, err := watches.Who(ctx, q, p.PageID, p.SpaceID)
	if err != nil {
		return nil, err
	}
	return rowsFor(watchers, base, kind, ReasonWatching), nil
}

// onPublished tells assigned and mentioned people, then watchers. A row is unique per
// person and event, so whoever fits the first gets that, the most personal one. A
// silent update reaches no watcher, and a new mention still reaches its person.
func (s *Service) onPublished(ctx context.Context, event uuid.UUID, p payload) error {
	// A page of a run of many pages: its watchers hear of the run once (PUB-813), and a
	// silent run tells nobody (PUB-821). A new mention in the twin is told (PUB-812).
	if p.ReleaseRunID != nil && p.Silent {
		return nil
	}
	return s.inEvent(ctx, func(q db.Querier) error {
		if p.ReleaseRunID != nil {
			rows, err := s.mentionRows(ctx, q, Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event}, p)
			if err != nil {
				return err
			}
			return s.DeliverAll(ctx, q, rows)
		}
		want := func(v Settings) bool { return v.AutoWatchEdit }
		if p.First {
			want = func(v Settings) bool { return v.AutoWatchCreate }
		}
		if !p.Silent {
			if err := s.autoWatch(ctx, q, p.ActorID, p.PageID, want); err != nil {
				return err
			}
		}
		base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event}
		rows := rowsFor(p.Assigned, base, TypeTaskAssigned, ReasonAssigned)
		if p.Approval {
			return s.DeliverAll(ctx, q, rows) // the approval tells the mentioned and the watchers itself (DOC-603, DOC-606)
		}
		if p.SetID != nil {
			// A page of a template set: its watchers hear of the set once (TPL-720), and a person
			// it mentions gets one notification for the whole set (TPL-721).
			return s.tellSetMentions(ctx, q, base, p, rows)
		}
		more, err := s.mentionsThenWatchers(ctx, q, base, p, TypePageChanged, map[string]any{"version": p.Version})
		if err != nil {
			return err
		}
		return s.DeliverAll(ctx, q, append(rows, more...))
	})
}

// mentionsThenWatchers are the rows of the people a payload mentions, and then, unless the
// change is silent, of its watchers, whose rows carry data.
func (s *Service) mentionsThenWatchers(ctx context.Context, q db.Querier, base Row, p payload, kind string, data map[string]any) ([]Row, error) {
	rows, err := s.mentionRows(ctx, q, base, p)
	if err != nil || p.Silent {
		return rows, err
	}
	base.Data = data
	watchers, err := watcherRows(ctx, q, base, p, kind)
	return append(rows, watchers...), err
}

// onWorkingChanged follows a version of a controlled page that waits for review. Everything
// about it reaches only people who may edit the page, checked now and again when it is shown
// or mailed: the people it newly mentions, and the watchers. Readers hear of the approval
// instead (DOC-603, DOC-606).
func (s *Service) onWorkingChanged(ctx context.Context, event uuid.UUID, p payload) error {
	return s.inEvent(ctx, func(q db.Querier) error {
		if !p.Silent {
			if err := s.autoWatch(ctx, q, p.ActorID, p.PageID, func(v Settings) bool { return v.AutoWatchEdit }); err != nil {
				return err
			}
		}
		base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event, NeedsEdit: true}
		rows, err := s.mentionsThenWatchers(ctx, q, base, p, TypePageChanged, map[string]any{"version": p.Version, "working": true})
		if err != nil {
			return err
		}
		return s.DeliverAll(ctx, q, rows)
	})
}

// onVersionApproved tells of a new version that readers see: the people it mentions who
// could not hear of the working version, then the watchers, then those who asked for every
// approval in the space (DOC-603, DOC-606, DOC-607). A mail shows the change since the
// version approved before, never a version nobody approved (DOC-604).
func (s *Service) onVersionApproved(ctx context.Context, event uuid.UUID, p payload) error {
	return s.inEvent(ctx, func(q db.Querier) error {
		base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event}
		held, err := s.heldMentions(ctx, q, p)
		if err != nil {
			return err
		}
		rows := rowsFor(held, base, TypeMention, ReasonMentioned)
		base.Data = map[string]any{"version": p.Version, "previous": p.Previous}
		watchers, err := watcherRows(ctx, q, base, p, TypeVersionApproved)
		if err != nil {
			return err
		}
		subscribed, err := approvalSubscribers(ctx, q, p.SpaceID)
		if err != nil {
			return err
		}
		rows = append(rows, watchers...)
		rows = append(rows, rowsFor(subscribed, base, TypeVersionApproved, ReasonApprovals)...)
		return s.DeliverAll(ctx, q, rows)
	})
}

// heldMentions are the people an approved version newly mentions who may not edit the page:
// whoever may edit heard of the mention when the working version was published.
func (s *Service) heldMentions(ctx context.Context, q db.Querier, p payload) ([]uuid.UUID, error) {
	members, err := s.groupMembers(ctx, q, p.MentionedGroups)
	if err != nil {
		return nil, err
	}
	out := []uuid.UUID{}
	for _, person := range slices.Concat(p.Mentions, members) {
		d, err := s.perms.CheckPage(ctx, q, person, p.PageID, permissions.PageEdit, uuid.Nil)
		if apperr.IsNotFound(err) {
			continue // a person who is gone hears nothing
		}
		if err != nil {
			return nil, err
		}
		if !d.Allowed && !slices.Contains(out, person) {
			out = append(out, person)
		}
	}
	return out, nil
}

func (s *Service) onComment(ctx context.Context, event uuid.UUID, p payload) error {
	return s.inEvent(ctx, func(q db.Querier) error {
		if err := s.autoWatch(ctx, q, p.ActorID, p.PageID, func(v Settings) bool { return v.AutoWatchComment }); err != nil {
			return err
		}
		base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, CommentID: &p.CommentID, Event: event, NeedsEdit: p.EditorsOnly}
		rows, err := s.mentionRows(ctx, q, base, p)
		if err != nil {
			return err
		}
		if p.ParentID != nil {
			people, err := comments.ThreadPeople(ctx, q, *p.ParentID)
			if err != nil {
				return err
			}
			rows = append(rows, rowsFor(people, base, TypeReply, ReasonThread)...)
		}
		if p.ProposalBy != nil {
			// The talk about a proposal is between its author and who takes part in it (spec 105, D97).
			return s.DeliverAll(ctx, q, append(rows, rowsFor([]uuid.UUID{*p.ProposalBy}, base, TypeComment, ReasonAuthor)...))
		}
		watchers, err := watcherRows(ctx, q, base, p, TypeComment)
		if err != nil {
			return err
		}
		return s.DeliverAll(ctx, q, append(rows, watchers...))
	})
}

func (s *Service) onCommentEdited(ctx context.Context, event uuid.UUID, p payload) error {
	return s.inEvent(ctx, func(q db.Querier) error {
		base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, CommentID: &p.CommentID, Event: event, NeedsEdit: p.EditorsOnly}
		rows, err := s.mentionRows(ctx, q, base, p)
		if err != nil {
			return err
		}
		return s.DeliverAll(ctx, q, rows)
	})
}

func (s *Service) onReaction(ctx context.Context, event uuid.UUID, p payload) error {
	base := Row{UserID: p.OwnerID, Type: TypeReaction, Reason: ReasonAuthor, ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event,
		NeedsEdit: p.EditorsOnly}
	if p.TargetType == comments.TargetComment {
		base.CommentID = &p.TargetID
	}
	return s.deliverEvent(ctx, []Row{base})
}

func (s *Service) onAccessRequested(ctx context.Context, event uuid.UUID, p payload) error {
	return s.deliverEvent(ctx, []Row{{UserID: p.AskedID, Type: TypeAccessRequest, Reason: ReasonAsked, ActorID: p.ActorID,
		PageID: p.PageID, SpaceID: p.SpaceID, Event: event, Data: map[string]any{"request_id": p.RequestID}}})
}

func (s *Service) onAccessAnswered(ctx context.Context, event uuid.UUID, p payload) error {
	return s.deliverEvent(ctx, []Row{{UserID: p.RequesterID, Type: TypeAccessAnswer, Reason: ReasonAsked, ActorID: p.ActorID,
		PageID: p.PageID, SpaceID: p.SpaceID, Event: event}})
}

// onAccessRecovered tells the owner of a page that an administrator took access to
// it, because that is the one person a restriction was meant to answer to (ACC-071).
// The event also covers spaces, which have no such owner.
func (s *Service) onAccessRecovered(ctx context.Context, event uuid.UUID, p payload) error {
	pageID, err := uuid.Parse(p.ObjectID)
	if err != nil {
		return fmt.Errorf("notify: read access.recovered: %w", err)
	}
	var owner *uuid.UUID
	var spaceID uuid.UUID
	err = s.pool.QueryRow(ctx, "SELECT owner_id, space_id FROM pages WHERE id = $1", pageID).Scan(&owner, &spaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || owner == nil {
		return err
	}
	return s.deliverEvent(ctx, []Row{{UserID: *owner, Type: TypeAccessRecovered, Reason: ReasonAuthor, ActorID: p.ActorID,
		PageID: pageID, SpaceID: spaceID, Event: event}})
}

// onDraftExpiring warns the person whose draft is about to go (PAG-019).
func (s *Service) onDraftExpiring(ctx context.Context, event uuid.UUID, p payload) error {
	return s.tellAuthor(ctx, Row{UserID: p.UserID, Type: TypeDraftExpiring, Reason: ReasonAuthor, PageID: p.PageID, Event: event})
}

// onScheduleFailed tells the person whose scheduled publish did not go out, and why, so nobody
// believes a page went out that did not (spec 011 D16, spec 106 D10).
func (s *Service) onScheduleFailed(ctx context.Context, event uuid.UUID, p payload) error {
	return s.tellAuthor(ctx, Row{UserID: p.UserID, Type: TypeScheduleFailed, Reason: ReasonAuthor, ActorID: p.ActorID, PageID: p.PageID,
		Event: event, Data: map[string]any{"failure": p.Failure}})
}

// onProposalsDropped tells the authors of shared proposals that someone published over them. A
// proposal is working text, so only someone who may still edit the page hears of it.
func (s *Service) onProposalsDropped(ctx context.Context, event uuid.UUID, p payload) error {
	base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event, NeedsEdit: true}
	return s.deliverEvent(ctx, rowsFor(p.UserIDs, base, TypeProposalsDropped, ReasonAuthor))
}

// tellAuthor delivers a row about a person's own work on a page, in the page's space. A page
// that is gone has nobody to tell.
func (s *Service) tellAuthor(ctx context.Context, r Row) error {
	err := s.pool.QueryRow(ctx, "SELECT space_id FROM pages WHERE id = $1", r.PageID).Scan(&r.SpaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.deliverEvent(ctx, []Row{r})
}

// onReviewAsked asks each reviewer for their answer, through the reading being asked gives
// them, so a reviewer outside a restriction hears of it and nobody else does (DOC-600).
func (s *Service) onReviewAsked(ctx context.Context, event uuid.UUID, p payload) error {
	base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event, NeedsReview: true,
		Data: map[string]any{"rule": p.Rule, "needed": p.Needed}}
	return s.deliverEvent(ctx, rowsFor(p.UserIDs, base, TypeReviewAsked, ReasonAsked))
}

// onReviewAnswered tells the authors of the change each answer. It reaches only people who
// may still edit the page, because it is about the working version (DOC-602, DOC-604).
func (s *Service) onReviewAnswered(ctx context.Context, event uuid.UUID, p payload) error {
	base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event, NeedsEdit: true,
		Data: map[string]any{"answer": p.Answer}}
	return s.deliverEvent(ctx, rowsFor(p.UserIDs, base, TypeReviewAnswered, ReasonAuthor))
}

// onReviewEnded tells the authors how the review ended (DOC-602).
func (s *Service) onReviewEnded(ctx context.Context, event uuid.UUID, p payload) error {
	base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event, NeedsEdit: true,
		Data: map[string]any{"outcome": p.Outcome}}
	return s.deliverEvent(ctx, rowsFor(p.UserIDs, base, TypeReviewEnded, ReasonAuthor))
}

// onReviewerRemoved tells both sides (DOC-608): the person taken off, as far as they may
// still see the page, and the authors.
func (s *Service) onReviewerRemoved(ctx context.Context, event uuid.UUID, p payload) error {
	base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event}
	rows := rowsFor([]uuid.UUID{p.UserID}, base, TypeReviewerRemoved, ReasonAsked)
	base.NeedsEdit = true
	authors := slices.DeleteFunc(slices.Clone(p.UserIDs), func(id uuid.UUID) bool { return id == p.UserID })
	return s.deliverEvent(ctx, append(rows, rowsFor(authors, base, TypeReviewerRemoved, ReasonAuthor)...))
}

// onReviewReminded reminds the reviewers who have not answered, through the reading being
// asked gives them, like the first ask (DOC-601).
func (s *Service) onReviewReminded(ctx context.Context, event uuid.UUID, p payload) error {
	base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event, NeedsReview: true}
	return s.deliverEvent(ctx, rowsFor(p.UserIDs, base, TypeReviewReminder, ReasonAsked))
}

// onReadRequested asks people to confirm they read the approved version (DOC-820). It is about
// the version readers see, so it needs no more than the right to view the page.
func (s *Service) onReadRequested(ctx context.Context, event uuid.UUID, p payload) error {
	base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event, Data: map[string]any{"version": p.Version}}
	return s.deliverEvent(ctx, rowsFor(p.UserIDs, base, TypeReadRequested, ReasonAsked))
}

// onPeriodicReview tells the page owner, or the space owners, that the review date comes
// (DOC-802, DOC-805).
func (s *Service) onPeriodicReview(ctx context.Context, event uuid.UUID, p payload) error {
	base := Row{ActorID: p.ActorID, PageID: p.PageID, SpaceID: p.SpaceID, Event: event}
	return s.deliverEvent(ctx, rowsFor(p.UserIDs, base, TypePeriodicReview, ReasonAuthor))
}

// RemindDue tells people about tasks that reached their date, once.
func (s *Service) RemindDue(ctx context.Context) error {
	today := s.now().UTC().Format("2006-01-02")
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		due, err := tasks.TakeDue(ctx, tx, today)
		if err != nil {
			return err
		}
		rows := make([]Row, 0, len(due))
		for _, d := range due {
			rows = append(rows, Row{UserID: d.Assignee, Type: TypeTaskDue, Reason: ReasonAssigned, PageID: d.PageID, SpaceID: d.SpaceID, Event: d.ID})
		}
		return s.DeliverAll(ctx, tx, rows)
	})
}
