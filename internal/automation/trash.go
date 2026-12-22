// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/notify"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// A rule may read the page it was told went to the trash, to say so and nothing else (spec 127,
// wave AT2). Who may see such a page is one SQL rule, perm_trash_notice_pages, which the account
// of the rule, each recipient and the list of notifications all ask.

// onlyTells says whether a rule does nothing but notify: the one kind that can read a page in the
// trash. A step that changes a page, mails it or calls out has no page there.
func (d Definition) onlyTells() bool {
	return d.Trigger.Kind == triggerTrashed && d.Conditions == nil &&
		!slices.ContainsFunc(d.Actions, func(a Action) bool { return a.Type != ActNotify })
}

// readTrashed marks the run of a page that is in the trash, when its rule may read it there. It
// answers not_visible when the account of the rule may not see that page.
func (s *Service) readTrashed(ctx context.Context, r *run) (string, error) {
	if r.context.Trigger != triggerTrashed || !r.rule.Definition.onlyTells() {
		return "", nil
	}
	trashed, err := s.Pages.InTrash(ctx, *r.context.PageID)
	if apperr.IsNotFound(err) {
		return "gone", nil
	}
	if err != nil || !trashed {
		return "", err
	}
	seen, err := s.seesInTrash(ctx, r.caller.UserID, *r.context.PageID)
	if err != nil {
		return "", err
	}
	if !seen {
		return "not_visible", nil
	}
	r.trashed = true
	return "", nil
}

func (s *Service) seesInTrash(ctx context.Context, person, page uuid.UUID) (bool, error) {
	var seen bool
	err := s.Pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM perm_trash_notice_pages($1, $3) t WHERE t.page_id = $2)",
		person, page, permissions.CredentialSpaces(ctx)).Scan(&seen)
	return seen, err
}

// isTrashedPage says whether a page is the one of the trigger, in the trash.
func (r *run) isTrashedPage(page uuid.UUID) bool {
	return r.trashed && r.context.PageID != nil && *r.context.PageID == page
}

// seesPage says whether a person may see a page of the run, where it now is.
func (s *Service) seesPage(ctx context.Context, r *run, person, page uuid.UUID) (bool, error) {
	if r.isTrashedPage(page) {
		return s.seesInTrash(ctx, person, page)
	}
	d, err := s.Perms.CheckPage(ctx, s.Pool, person, page, permissions.ActionPageView, uuid.Nil)
	return d.Allowed, err
}

// markTrashed lets the notice about a page in the trash be listed while its reader may see it
// there.
func (r *run) markTrashed(row *notify.Row, page uuid.UUID) {
	if !r.isTrashedPage(page) {
		return
	}
	row.AboutTrashed = true
	row.Data["trashed"] = true
}

// loadTrashedPage gives the title and the people of a page in the trash. Its address, status,
// labels and text are not given: there is nothing to open.
func (l *valueLoader) loadTrashedPage(ctx context.Context) error {
	for _, name := range []string{"page.url", "page.status", "page.labels", "page.text", "found.url"} {
		if l.wants(name) {
			return errNoValue
		}
	}
	v, err := l.s.Pages.TitleOfTrashed(ctx, *l.page)
	if err != nil {
		return asNoValue(err)
	}
	l.out["page.title"], l.out["found.title"] = v.Title, v.Title
	for _, name := range []string{"page", "found"} {
		if err := l.namePageFolk(ctx, name, v); err != nil {
			return err
		}
	}
	return nil
}
