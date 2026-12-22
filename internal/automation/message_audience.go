// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/notify"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// What a run about a comment kept for editors, or about a file readers do not have, may pass on
// (spec 127, D59). A message can be held to the people who may hear it; any other step writes
// where whoever reads that place reads it, so it gets nothing of either.

// The keys of a stored message that say what its reader must still be allowed for it to be listed.
// The notifications module reads them.
const (
	dataEditPage = "edit_page"
	dataFile     = "file"
)

// keepForEditors marks all that a run about a comment kept for editors tells as theirs, whether or
// not the step writes a value of the comment.
func (r *run) keepForEditors(aud *valueAudience) {
	if !r.context.forEditors() {
		return
	}
	aud.editorsOnly = true
	if aud.editorsPage == nil {
		aud.editorsPage = r.context.PageID
	}
}

// fromComment says whether a value of a run about a comment comes from that comment: its words,
// who wrote it (who also started the run) and whom it names.
func fromComment(name string) bool {
	return strings.HasPrefix(name, "comment.") || strings.HasPrefix(name, "starter.") || strings.HasPrefix(name, "person.")
}

func fromFile(name string) bool { return strings.HasPrefix(name, "attachment.") }

// keptFromStep says whether a step that is no message is left undone, because it would write what
// only some may read where others can read it.
func (s *Service) keptFromStep(ctx context.Context, r *run, a Action, aud valueAudience) (bool, error) {
	if isMessage(a.Type) {
		return false, nil
	}
	if aud.editorsOnly && slices.ContainsFunc(a.usedValues(), fromComment) {
		return true, nil
	}
	if r.dry || r.context.AttachmentID == nil || !slices.ContainsFunc(a.usedValues(), fromFile) {
		return false, nil
	}
	theirs, err := s.Attachments.ReadersHaveNewest(ctx, *r.context.AttachmentID)
	return !theirs, err
}

// mayEdit says whether a person may edit a page; no page is no right.
func (s *Service) mayEdit(ctx context.Context, person uuid.UUID, page *uuid.UUID) (bool, error) {
	if page == nil {
		return false, nil
	}
	d, err := s.Perms.CheckPage(ctx, s.Pool, person, *page, permissions.PageEdit, uuid.Nil)
	return d.Allowed, err
}

// keepRowFor makes a stored message last no longer than the rights it was sent by: it is listed and
// mailed only while its reader may edit the page of a comment kept for editors, and still sees the
// file it is about.
func (r *run) keepRowFor(row *notify.Row, aud valueAudience) {
	switch {
	case !aud.editorsOnly || aud.editorsPage == nil:
	case *aud.editorsPage == row.PageID:
		row.NeedsEdit = true
	default:
		row.Data[dataEditPage] = aud.editorsPage.String()
	}
	if r.context.AttachmentID != nil {
		row.Data[dataFile] = r.context.AttachmentID.String()
	}
}
