// SPDX-License-Identifier: Apache-2.0

// Package notify tells people what happened (spec 010, C10 to C13). The worker fans
// events out into rows. A row holds ids, never a title or a sentence, and access is
// checked three times: at fan-out, when shown, and when mailed (spec 010, D11).
package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/mail"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/watches"
)

// keepFor is how long a notification stays (COL-069).
const keepFor = 90 * 24 * time.Hour

// maxGroupMembers is the largest group a mention can reach (spec 010, D20).
const maxGroupMembers = 50

// Why someone got a notification.
const (
	ReasonMentioned = "mentioned"
	ReasonAssigned  = "assigned"
	ReasonWatching  = "watching"
	ReasonShared    = "shared"
	ReasonExport    = "export"
	ReasonAuthor    = "author"
	ReasonThread    = "thread"
	ReasonAsked     = "asked"
	// ReasonApprovals is the approvals digest of a space (DOC-607).
	ReasonApprovals = "approvals"
)

// Options are what the module needs to write mail.
type Options struct {
	PublicOrigin string
	Keyring      *keys.Keyring
}

// Service fans out, lists and mails notifications.
type Service struct {
	pool     db.Pool
	perms    *permissions.Service
	settings *settings.Service
	watches  *watches.Service
	options  Options
	now      func() time.Time
	// releasedPages reads a run of a release for its notifications (spec 073).
	releasedPages func(context.Context, uuid.UUID) (ReleasedRun, error)
	// endedPair reads the pair that deleting a space ended (spec 073, PUB-1046, PUB-1047).
	endedPair func(context.Context, uuid.UUID) (*EndedPair, error)
}

// NewService creates the service.
func NewService(pool db.Pool, perms *permissions.Service, st *settings.Service, w *watches.Service, o Options) *Service {
	return &Service{pool: pool, perms: perms, settings: st, watches: w, options: o, now: time.Now}
}

// WithClock returns a copy that reads the time from now, for tests of what the hour decides.
func (s *Service) WithClock(now func() time.Time) *Service {
	c := *s
	c.now = now
	return &c
}

// Row is one notification on its way to a person.
type Row struct {
	UserID    uuid.UUID
	Type      string
	Reason    string
	ActorID   uuid.UUID
	PageID    uuid.UUID
	SpaceID   uuid.UUID
	CommentID *uuid.UUID
	Event     uuid.UUID // the same event never reaches a person twice
	Data      map[string]any
	NeedsEdit bool // a thread for editors only reaches editors
	// NeedsReview reaches a reviewer through the reading being asked gives them (DOC-203).
	NeedsReview bool
	NoCheck     bool // the answer to someone who asked for access
	// AboutTemplate reaches a person while they own the template whose hidden page the row
	// hangs on, or look after it (spec 074, TPL-722).
	AboutTemplate bool
	ForceMail     bool // a rule sends an e-mail: mail unless the person turned this type off
	// AboutTrashed reaches a person who may see its page in the trash (spec 127, wave AT2).
	AboutTrashed bool
}

// groupKey puts rows on one line. Each answer to an invitation has its own address and
// reason, and so has each row about no page, so those stay apart.
func groupKey(r Row) string {
	if r.Type == TypeInvitationAnswer || r.PageID == uuid.Nil {
		return fmt.Sprintf("%s:%s", r.Type, r.Event)
	}
	if aboutProposals(r.Type) {
		return fmt.Sprintf("%s:%s:%s", r.Type, r.PageID, r.ActorID)
	}
	return fmt.Sprintf("%s:%s", r.Type, r.PageID)
}

func (s *Service) mayHear(ctx context.Context, q db.Querier, r Row) (bool, error) {
	if r.NoCheck {
		return true, nil
	}
	if r.AboutTemplate {
		var may bool
		err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM perm_template_notice_pages($1, $3) t WHERE t.page_id = $2)`,
			r.UserID, r.PageID, permissions.CredentialSpaces(ctx)).Scan(&may)
		return may, err
	}
	if r.AboutTrashed {
		var may bool
		err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM perm_trash_notice_pages($1, $3) t WHERE t.page_id = $2)`,
			r.UserID, r.PageID, permissions.CredentialSpaces(ctx)).Scan(&may)
		return may, err
	}
	action := permissions.ActionPageView
	switch {
	case r.NeedsEdit:
		action = permissions.PageEdit
	case r.NeedsReview:
		action = permissions.ActionApprovalRead
	}
	d, err := s.perms.CheckPage(ctx, q, r.UserID, r.PageID, action, uuid.Nil)
	return d.Allowed, err
}

// orNull gives the id to store, or nothing for the zero id, which stands for a row about no page.
func orNull(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// Deliver stores one notification and queues its mail. It can run twice for the same
// event without harm, and skips anyone who may not hear about the page.
func (s *Service) Deliver(ctx context.Context, q db.Querier, r Row) error {
	choices, err := load(ctx, q, r.UserID)
	if err != nil {
		return err
	}
	channel := choices.channel(r.Type)
	if channel == ChannelOff || (r.UserID == r.ActorID && !choices.NotifyOwn) {
		return nil
	}
	if r.ForceMail {
		channel = ChannelMail
	}
	// A row about no page, such as a notice of a rule of the instance, has no page to open from a mail
	// or a digest, so it stays in the app. A rule that sends e-mail is mailed all the same.
	if r.PageID == uuid.Nil && !r.ForceMail {
		channel = ChannelApp
	}
	allowed, err := s.mayHear(ctx, q, r)
	if err != nil || !allowed {
		return err
	}
	data, err := json.Marshal(r.Data)
	if err != nil {
		return err
	}
	if r.Data == nil {
		data = []byte("{}")
	}
	actor := &r.ActorID
	if r.ActorID == uuid.Nil {
		actor = nil
	}
	id := ids.New()
	// Anything but the digest channel is marked as already counted for the digest.
	// A row for editors stays one: it is shown and mailed only while its person may edit.
	tag, err := q.Exec(ctx, `INSERT INTO notifications (id, user_id, type, reason, actor_id, page_id, space_id, comment_id, group_key, source_event, data,
			digested_at, needs_edit)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, CASE WHEN $12 THEN NULL ELSE now() END, $13)
		ON CONFLICT (user_id, source_event) DO NOTHING`,
		id, r.UserID, r.Type, r.Reason, actor, orNull(r.PageID), orNull(r.SpaceID), r.CommentID, groupKey(r), r.Event, data, channel == ChannelDigest, r.NeedsEdit)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if channel != ChannelMail {
		return nil
	}
	values, err := s.settings.GetIn(ctx, q)
	if err != nil || !values.MailEnabled {
		return err
	}
	return mail.EnqueueInstant(ctx, q, r.UserID, id)
}

// Purge removes what is older than the period people can see.
func (s *Service) Purge(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM notifications WHERE created_at < now() - make_interval(secs => $1)", keepFor.Seconds())
	return err
}
