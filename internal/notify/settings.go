// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"
	_ "time/tzdata" // due dates and digests work in a person's own time zone

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
)

// The types of notification.
const (
	TypeMention       = "mention"
	TypeTaskAssigned  = "task_assigned"
	TypeTaskDue       = "task_due"
	TypeShare         = "share"
	TypeComment       = "comment"
	TypeReply         = "reply"
	TypeReaction      = "reaction"
	TypePageChanged   = "page_changed"
	TypeAccessRequest = "access_request"
	TypeAccessAnswer  = "access_answer"
	TypeRule          = "rule"
	// TypeInvitationAnswer tells someone what an administrator said to their invitation.
	TypeInvitationAnswer = "invitation_answer"
	// TypeAccessRecovered tells an owner that an administrator took access to a page.
	TypeAccessRecovered = "access_recovered"
	// TypeDraftExpiring warns before a draft nobody touched is removed.
	TypeDraftExpiring = "draft_expiring"
	// TypeExportReady is the answer to something a person asked for, so it has no choice.
	TypeExportReady = "export_ready"
	// TypeScheduleFailed tells a person that their scheduled publish did not go out, and why. It
	// answers something they asked for, so like TypeExportReady it has no choice (spec 106, D10).
	TypeScheduleFailed = "schedule_failed"
	// TypeProposalsDropped tells the author of shared proposals that someone published over them
	// (spec 105, section 2.12). It says that words of theirs are gone, so it has no choice either.
	TypeProposalsDropped = "proposals_dropped"
	// TypeProposalsMade tells the owner and the watchers of a page that someone proposed changes, and
	// TypeProposalsDecided tells their author what became of them (spec 105, section 2.10).
	TypeProposalsMade    = "proposals_made"
	TypeProposalsDecided = "proposals_decided"
	// TypeReviewAsked asks a reviewer of document control for their answer (DOC-600).
	TypeReviewAsked = "review_asked"
	// TypeReviewAnswered tells the authors of a change what a reviewer said (DOC-602).
	TypeReviewAnswered = "review_answered"
	// TypeReviewEnded tells the authors how a review ended (DOC-602).
	TypeReviewEnded = "review_ended"
	// TypeReviewerRemoved tells a reviewer and the authors that a reviewer was taken off (DOC-608).
	TypeReviewerRemoved = "reviewer_removed"
	// TypePagesReleased tells a watcher once per run of a release which watched pages changed or
	// left (spec 073, PUB-813, PUB-818).
	TypePagesReleased = "pages_released"
	// TypeReleaseFinished tells the releaser that a run in the background ended (PUB-822).
	TypeReleaseFinished = "release_finished"
	// TypeVersionApproved tells watchers, and those who asked for every approval in a space,
	// that a new version of a controlled page is the one readers see (DOC-603, DOC-607).
	TypeVersionApproved = "version_approved"
	// TypeApprovalRelease tells the approver and the authors that an approved page was released,
	// or why not (spec 073, PUB-820).
	TypeApprovalRelease = "approval_release"
	// TypeReviewReminder reminds a reviewer before the due date and when it passes (DOC-601).
	TypeReviewReminder = "review_reminder"
	// TypeReadRequested asks someone to confirm they read an approved version (DOC-820).
	TypeReadRequested = "read_requested"
	// TypePeriodicReview tells the page owner, or the space owners when the owner left, that
	// a controlled page comes up for its periodic review (DOC-802, DOC-805).
	TypePeriodicReview = "periodic_review"
	// TypeTemplateProposed asks those who may approve a template for a decision (spec 074,
	// TPL-722).
	TypeTemplateProposed = "template_proposed"
	// TypeTemplateDecided tells the author what became of a proposed template, and the author
	// and the managers that an approved one was withdrawn (TPL-722).
	TypeTemplateDecided = "template_decided"
	// TypeTemplateSet tells the watchers once that a template made a set of published pages,
	// and the creator that a set made in the background is ready (TPL-720, TPL-1433).
	TypeTemplateSet = "template_set"
	// TypePairEnded tells the people who run a space that deleting the other space of its pair
	// ended the pair (spec 073, PUB-1046, PUB-1047).
	TypePairEnded = "pair_ended"
	// TypeRestrictionOrphaned tells the people who run a space that someone left and a
	// restricted page of the space has nobody left who can open it (spec 114, ACC-073).
	TypeRestrictionOrphaned = "restriction_orphaned"
)

// Where a type of notification goes.
const (
	ChannelOff    = "off"
	ChannelApp    = "app"
	ChannelMail   = "app_mail"
	ChannelDigest = "app_digest"
)

// Digest frequencies.
const (
	DigestDaily  = "daily"
	DigestWeekly = "weekly"
)

const defaultDigestHour = 8

// Types lists every type a person can choose a channel for.
var Types = []string{TypeMention, TypeTaskAssigned, TypeTaskDue, TypeShare, TypeComment, TypeReply, TypeReaction,
	TypePageChanged, TypeAccessRequest, TypeAccessAnswer, TypeRule, TypeAccessRecovered, TypeDraftExpiring, TypeInvitationAnswer,
	TypeReviewAsked, TypeReviewAnswered, TypeReviewEnded, TypeReviewerRemoved, TypePagesReleased, TypeReleaseFinished, TypeVersionApproved,
	TypeApprovalRelease, TypeReviewReminder, TypeReadRequested, TypePeriodicReview,
	TypeTemplateProposed, TypeTemplateDecided, TypeTemplateSet, TypePairEnded, TypeRestrictionOrphaned,
	TypeProposalsMade, TypeProposalsDecided}

var channels = []string{ChannelOff, ChannelApp, ChannelMail, ChannelDigest}

// Settings are what a person chooses (spec 010, C13).
type Settings struct {
	Channels         map[string]string `json:"channels"`
	DigestFrequency  string            `json:"digest_frequency"`
	DigestDay        int               `json:"digest_day"`
	DigestHour       int               `json:"digest_hour"`
	TimeZone         string            `json:"time_zone"`
	QuietStart       string            `json:"quiet_start"`
	QuietEnd         string            `json:"quiet_end"`
	PausedUntil      string            `json:"paused_until"`
	AutoWatchCreate  bool              `json:"auto_watch_create"`
	AutoWatchEdit    bool              `json:"auto_watch_edit"`
	AutoWatchComment bool              `json:"auto_watch_comment"`
	NotifyOwn        bool              `json:"notify_own"`
	CommentOrder     string            `json:"comment_order"`
}

// defaultChannels: what is addressed to a person arrives at once, and the rest in the
// digest (spec 010, D25).
func defaultChannels() map[string]string {
	return map[string]string{
		TypeMention: ChannelMail, TypeTaskAssigned: ChannelMail, TypeTaskDue: ChannelMail, TypeShare: ChannelMail,
		TypeAccessRequest: ChannelMail, TypeAccessAnswer: ChannelMail, TypeRule: ChannelApp,
		TypeAccessRecovered: ChannelMail, TypeDraftExpiring: ChannelMail, TypeInvitationAnswer: ChannelMail,
		TypeReviewAsked: ChannelMail, TypeReviewAnswered: ChannelMail, TypeReviewEnded: ChannelMail, TypeReviewerRemoved: ChannelMail,
		TypeComment: ChannelDigest, TypeReply: ChannelDigest, TypeReaction: ChannelDigest, TypePageChanged: ChannelDigest,
		TypePagesReleased: ChannelDigest, TypeReleaseFinished: ChannelApp,
		TypeVersionApproved: ChannelDigest, TypeApprovalRelease: ChannelApp,
		TypeReviewReminder: ChannelMail, TypeReadRequested: ChannelMail, TypePeriodicReview: ChannelMail,
		TypeTemplateProposed: ChannelMail, TypeTemplateDecided: ChannelMail, TypeTemplateSet: ChannelDigest,
		TypePairEnded: ChannelMail, TypeRestrictionOrphaned: ChannelMail,
		TypeProposalsMade: ChannelDigest, TypeProposalsDecided: ChannelDigest,
	}
}

func defaultSettings() Settings {
	return Settings{Channels: defaultChannels(), DigestFrequency: DigestDaily, DigestHour: defaultDigestHour, TimeZone: "UTC",
		AutoWatchCreate: true, AutoWatchEdit: true, AutoWatchComment: true, CommentOrder: "oldest"}
}

func validClock(s string) bool {
	if s == "" {
		return true
	}
	_, err := time.Parse("15:04", s)
	return err == nil
}

func (v Settings) validate() error {
	for name, channel := range v.Channels {
		if !slices.Contains(Types, name) || !slices.Contains(channels, channel) {
			return apperr.Invalid("That is not a choice for a notification.")
		}
	}
	if !slices.Contains([]string{DigestDaily, DigestWeekly}, v.DigestFrequency) {
		return apperr.Invalid("A digest comes daily or weekly.")
	}
	if v.DigestDay < 0 || v.DigestDay > 6 || v.DigestHour < 0 || v.DigestHour > 23 {
		return apperr.Invalid("That is not a day or an hour for a digest.")
	}
	if _, err := time.LoadLocation(v.TimeZone); err != nil {
		return apperr.Invalid("That is not a time zone.")
	}
	if !validClock(v.QuietStart) || !validClock(v.QuietEnd) {
		return apperr.Invalid("Quiet hours look like 22:00.")
	}
	if v.PausedUntil != "" {
		if _, err := time.Parse(time.DateOnly, v.PausedUntil); err != nil {
			return apperr.Invalid("A pause ends on a date.")
		}
	}
	if !slices.Contains([]string{"oldest", "newest"}, v.CommentOrder) {
		return apperr.Invalid("Comments are sorted oldest or newest first.")
	}
	return nil
}

func (v Settings) channel(kind string) string {
	if kind == TypeExportReady || kind == TypeScheduleFailed || kind == TypeProposalsDropped {
		return ChannelApp
	}
	if c, ok := v.Channels[kind]; ok {
		return c
	}
	return defaultChannels()[kind]
}

// load reads a person's choices. What they never set has its default.
func load(ctx context.Context, q db.Querier, user uuid.UUID) (Settings, error) {
	all, err := loadAll(ctx, q, []uuid.UUID{user})
	if err != nil {
		return defaultSettings(), err
	}
	return all[user], nil
}

// loadAll reads the choices of many people in one statement. A person who never chose has the
// defaults, as with load.
func loadAll(ctx context.Context, q db.Querier, users []uuid.UUID) (map[uuid.UUID]Settings, error) {
	rows, err := q.Query(ctx, "SELECT user_id, notifications FROM user_preferences WHERE user_id = ANY ($1)", users)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stored := map[uuid.UUID][]byte{}
	for rows.Next() {
		var user uuid.UUID
		var raw []byte
		if err := rows.Scan(&user, &raw); err != nil {
			return nil, err
		}
		stored[user] = raw
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]Settings, len(users))
	for _, user := range users {
		raw, ok := stored[user]
		if !ok {
			out[user] = defaultSettings()
			continue
		}
		if out[user], err = storedSettings(raw); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// storedSettings reads what a person saved on top of the defaults.
func storedSettings(raw []byte) (Settings, error) {
	out := defaultSettings()
	stored := Settings{}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return out, fmt.Errorf("notify: read settings: %v", err)
	}
	if stored.Channels != nil {
		maps.Copy(out.Channels, stored.Channels)
	}
	stored.Channels = out.Channels
	// An empty stored value means nothing was ever saved.
	if stored.DigestFrequency == "" {
		return out, nil
	}
	return stored, nil
}

func save(ctx context.Context, q db.Querier, user uuid.UUID, v Settings) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO user_preferences (user_id, notifications) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET notifications = EXCLUDED.notifications, updated_at = now()`, user, raw)
	return err
}

// Settings reads a person's choices.
func (s *Service) Settings(ctx context.Context, user uuid.UUID) (Settings, error) {
	return load(ctx, s.pool, user)
}

// SetSettings stores a person's choices. They are personal, so they are not audited.
func (s *Service) SetSettings(ctx context.Context, user uuid.UUID, v Settings) error {
	if err := v.validate(); err != nil {
		return err
	}
	return save(ctx, s.pool, user, v)
}

func (v Settings) location() *time.Location {
	if loc, err := time.LoadLocation(v.TimeZone); err == nil {
		return loc
	}
	return time.UTC
}

func (v Settings) paused(now time.Time) bool {
	return v.PausedUntil != "" && now.In(v.location()).Format(time.DateOnly) <= v.PausedUntil
}

func atClock(day time.Time, clock string) time.Time {
	t, err := time.Parse("15:04", clock)
	if err != nil {
		return day
	}
	return time.Date(day.Year(), day.Month(), day.Day(), t.Hour(), t.Minute(), 0, 0, day.Location())
}

// quietUntil says when quiet hours end, or nothing when mail may go now. A period can
// run over midnight, such as 22:00 to 07:00.
func (v Settings) quietUntil(now time.Time) time.Time {
	if v.QuietStart == "" || v.QuietEnd == "" || v.QuietStart == v.QuietEnd {
		return time.Time{}
	}
	local := now.In(v.location())
	start, end := atClock(local, v.QuietStart), atClock(local, v.QuietEnd)
	if !end.After(start) {
		if local.Before(end) {
			return end
		}
		if !local.Before(start) {
			return end.AddDate(0, 0, 1)
		}
		return time.Time{}
	}
	if !local.Before(start) && local.Before(end) {
		return end
	}
	return time.Time{}
}

// digestDue reports whether this hour is the person's digest hour.
func (v Settings) digestDue(now time.Time) bool {
	local := now.In(v.location())
	if local.Hour() != v.DigestHour {
		return false
	}
	return v.DigestFrequency == DigestDaily || int(local.Weekday()) == v.DigestDay
}
