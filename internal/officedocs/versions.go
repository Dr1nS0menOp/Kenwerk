// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// SaveCause is why the engine sends a changed file.
type SaveCause string

// The causes of a save. A save that names none counts as asked for: that gives a version too many
// and never loses one (D50).
const (
	SaveAsked     SaveCause = ""
	SaveAutomatic SaveCause = "automatic"
	SaveAtExit    SaveCause = "exit"
)

// finishesVersion says whether the version of a save stays as it is from then on.
func (c SaveCause) finishesVersion() bool { return c != SaveAutomatic }

// sittingLasts is how long the saves of one session belong to one sitting, which is announced once.
const sittingLasts = 30 * time.Minute

const (
	// sittingGoesOnSQL is about the row of a version in office_versions: the next save of the same
	// session belongs to the same sitting.
	sittingGoesOnSQL = `attachment_id = $1 AND file_id = $3 AND NOT finished AND opened_at > now() - make_interval(secs => $4)`
	unfinishedSQL    = `SELECT EXISTS (SELECT 1 FROM office_versions WHERE number = $2 AND ` + sittingGoesOnSQL + `)`
	// noteVersionSQL keeps everyone who had the file open to edit while the version was made, because the
	// author of a version is only the person of its last save. Tokens outlive their end, so it leaves
	// out who had left before the version before this one, or before those who edit now came. A version
	// that goes on with the sitting of the one before opened when that sitting did, or a sitting with the
	// virus scanner on would never end.
	noteVersionSQL = `INSERT INTO office_versions (attachment_id, number, file_id, opened_at, finished, contributors)
		VALUES ($1, $2, $3, COALESCE((SELECT opened_at FROM office_versions WHERE number = $2 - 1 AND ` + sittingGoesOnSQL + `), now()),
			$5, ARRAY(SELECT DISTINCT user_id FROM office_tokens
			WHERE attachment_id = $1 AND file_id = $3 AND mode = 'edit' AND joined_at IS NOT NULL
			AND expires_at > GREATEST((SELECT created_at FROM attachment_versions WHERE attachment_id = $1 AND number = $2 - 1),
				(SELECT min(created_at) FROM office_tokens WHERE attachment_id = $1 AND file_id = $3 AND mode = 'edit'
					AND expires_at > now()))))
		ON CONFLICT (attachment_id, number) DO UPDATE SET finished = EXCLUDED.finished,
			contributors = ARRAY(SELECT DISTINCT unnest(office_versions.contributors || EXCLUDED.contributors))`
	// finishLeftSQL finishes the version of a sitting that is over: nobody who could edit is left.
	finishLeftSQL = `UPDATE office_versions SET finished = true WHERE attachment_id = $1 AND NOT finished AND NOT EXISTS (
		SELECT 1 FROM office_tokens t JOIN sessions s ON s.id = t.session_id
		WHERE t.attachment_id = $1 AND t.file_id = $2 AND t.mode = 'edit' AND t.expires_at > now())`
)

// placeOf says where a save goes. It opens a version, unless the same session made the newest one less
// than a sitting ago and nobody asked for it to stay. Then it takes the place of that version, or
// comes after it without being announced when the virus scanner has given its verdict on it.
func (s *Service) placeOf(ctx context.Context, tx pgx.Tx, call *Call, newest attachments.StoredVersion) (attachments.Place, error) {
	var unfinished bool
	err := tx.QueryRow(ctx, unfinishedSQL, newest.ID, newest.Version, call.token.fileID, sittingLasts.Seconds()).Scan(&unfinished)
	if err != nil || !unfinished {
		return attachments.PlaceNew, err
	}
	mayReplace, err := s.files.MayReplace(ctx, tx, newest)
	if err != nil || !mayReplace {
		return attachments.PlaceSameWork, err
	}
	return attachments.PlaceOfNewest, nil
}

func noteVersion(ctx context.Context, tx pgx.Tx, call *Call, saved attachments.StoredVersion, cause SaveCause) error {
	_, err := tx.Exec(ctx, noteVersionSQL, saved.ID, saved.Version, call.token.fileID, sittingLasts.Seconds(), cause.finishesVersion())
	return err
}

// Contributor is someone who had a version open to edit.
type Contributor struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// ItemVersion is a version of an office item.
type ItemVersion struct {
	attachments.Version
	State string `json:"state"`
	// Contributors is empty for a version that did not come from the engine.
	Contributors []Contributor `json:"contributors"`
}

// Versions lists the versions of an item, newest first.
func (s *Service) Versions(ctx context.Context, c identity.Caller, pageID uuid.UUID) ([]ItemVersion, error) {
	item, err := s.pages.OfficeItem(ctx, c, pageID)
	if err != nil {
		return nil, err
	}
	list, err := s.files.Versions(ctx, c, item.AttachmentID)
	if err != nil {
		return nil, err
	}
	states, err := s.files.QuarantineStates(ctx, s.pool, item.AttachmentID)
	if err != nil {
		return nil, err
	}
	people, err := s.contributors(ctx, item.AttachmentID)
	if err != nil {
		return nil, err
	}
	out := make([]ItemVersion, 0, len(list))
	for _, v := range list {
		stored := attachments.StoredVersion{Attachment: attachments.Attachment{Quarantine: states[v.Number]}}
		out = append(out, ItemVersion{Version: v, State: stateOf(stored), Contributors: append([]Contributor{}, people[v.Number]...)})
	}
	return out, nil
}

// contributors gives, per version, who had it open to edit.
func (s *Service) contributors(ctx context.Context, attachmentID uuid.UUID) (map[int][]Contributor, error) {
	rows, err := s.pool.Query(ctx, "SELECT number, contributors FROM office_versions WHERE attachment_id = $1", attachmentID)
	if err != nil {
		return nil, err
	}
	perVersion := map[int][]uuid.UUID{}
	var everyone []uuid.UUID
	var number int
	var people []uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&number, &people}, func() error {
		perVersion[number] = append([]uuid.UUID(nil), people...)
		everyone = append(everyone, people...)
		return nil
	}); err != nil || len(everyone) == 0 {
		return nil, err
	}
	names, err := s.identity.DisplayNames(ctx, s.pool, everyone)
	if err != nil {
		return nil, err
	}
	out := map[int][]Contributor{}
	for number, people := range perVersion {
		for _, id := range people {
			out[number] = append(out[number], Contributor{ID: id, Name: names[id]})
		}
	}
	return out, nil
}

// EndSessionsOf implements pages.OfficeSessions: items that go to the trash let go of everyone who has
// them open, in the transaction that trashes them (D56).
func (s *Service) EndSessionsOf(ctx context.Context, tx pgx.Tx, c identity.Caller, attachmentIDs []uuid.UUID) error {
	for _, id := range attachmentIDs {
		file, err := s.files.Newest(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := endSessionOf(ctx, tx, c, file); err != nil {
			return err
		}
	}
	return nil
}
