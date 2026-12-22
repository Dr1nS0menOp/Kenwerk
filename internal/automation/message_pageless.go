// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/notify"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// A message of a trigger without a page (spec 127, wave AT2), such as a new group member or an
// archived space. It hangs on no page, so who may get it is decided here, and the notice carries
// the space when the run has one.

// messageWithoutPage tells each recipient who may hear it. In a run with a space, the account of
// the rule and each recipient must see that space: the words are about it.
func (s *Service) messageWithoutPage(ctx context.Context, r *run, a Action, m sending) (string, error) {
	if !a.tellsWithoutPage() {
		return "no_page", nil
	}
	space := r.rule.SpaceID
	if space == nil {
		space = r.context.SpaceID
	}
	if may, err := s.seesSpace(ctx, r.caller.UserID, space); err != nil || !may {
		return "not_visible", err
	}
	people, err := s.recipients(ctx, r, a, nil)
	if err != nil {
		return "", err
	}
	sent, err := s.tellWithoutPage(ctx, r, a, m, space, people)
	if err != nil {
		return "", err
	}
	if sent == 0 {
		return "nobody_may_hear", nil
	}
	return "", nil
}

// tellWithoutPage stores a row for each of the people who may hear the message, and says how many.
func (s *Service) tellWithoutPage(ctx context.Context, r *run, a Action, m sending, space *uuid.UUID, people []uuid.UUID) (int, error) {
	sent := 0
	for _, person := range people {
		// The account of the rule tells itself nothing, as on a page.
		if person == r.rule.AccountID {
			continue
		}
		allowed, err := s.mayReceiveWithoutPage(ctx, person, space, m)
		if err != nil {
			return sent, err
		}
		if !allowed {
			continue
		}
		// The row names no actor: its readers need not share anything with the account of the
		// rule, so its name stays out of their list and their mail.
		row := notify.Row{UserID: person, Type: notify.TypeRule, Reason: "rule", NoCheck: true,
			Event: uuid.NewSHA1(r.id, []byte(fmt.Sprintf("%s::%s", a.Type, person))), ForceMail: a.Type == ActMail,
			Data: map[string]any{"rule": r.rule.Name, "text": expand(a.Text, m.values)}}
		if space != nil {
			row.SpaceID = *space
		}
		if err := s.Notify.Deliver(ctx, s.Pool, row); err != nil {
			return sent, err
		}
		sent++
	}
	return sent, nil
}

// seesSpace says whether a person may view the space; a run without a space asks nothing.
func (s *Service) seesSpace(ctx context.Context, person uuid.UUID, space *uuid.UUID) (bool, error) {
	if space == nil {
		return true, nil
	}
	d, err := s.Perms.CheckSpace(ctx, s.Pool, person, *space, permissions.SpaceView)
	return d.Allowed, err
}

func (s *Service) mayReceiveWithoutPage(ctx context.Context, person uuid.UUID, space *uuid.UUID, m sending) (bool, error) {
	// An account that is gone or not active is told nothing.
	_, err := s.Identity.ActiveUser(ctx, person)
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, identity.ErrInvalidCredentials) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if may, err := s.seesSpace(ctx, person, space); err != nil || !may {
		return false, err
	}
	return s.mayHearWords(ctx, person, m)
}

// dayOf is the day of a moment in the time zone of the instance, as 2026-12-22.
func (s *Service) dayOf(ctx context.Context, moment time.Time) (string, error) {
	general := settings.DefaultGeneral
	if err := s.Settings.ReadSectionIn(ctx, s.Pool, settings.SectionGeneral, &general); err != nil {
		return "", err
	}
	zone, err := time.LoadLocation(general.Zone())
	if err != nil {
		return "", fmt.Errorf("automation: read the time zone of the instance: %w", err)
	}
	return moment.In(zone).Format(time.DateOnly), nil
}

// seesNewest says whether a person sees a file as it is now. A reader of a controlled page sees
// the released version, so a file as it was just uploaded is not theirs to hear of.
func (s *Service) seesNewest(ctx context.Context, person uuid.UUID, file *uuid.UUID) (bool, error) {
	if file == nil {
		return false, nil
	}
	return s.Attachments.SeesNewest(ctx, identity.Caller{UserID: person}, *file)
}

// mayUseTriggerFile stops a run about a file whose account does not see that file as it is now.
func (s *Service) mayUseTriggerFile(ctx context.Context, r *run) (string, error) {
	if may, err := s.mayHearRemoval(ctx, r, r.caller.UserID); err != nil || !may {
		return "not_visible", err
	}
	if r.context.AttachmentID == nil {
		return "", nil
	}
	seen, err := s.seesNewest(ctx, r.caller.UserID, r.context.AttachmentID)
	if err != nil || seen {
		return "", err
	}
	return "not_visible", nil
}
