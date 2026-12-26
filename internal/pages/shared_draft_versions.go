// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/collab"
)

// The version a shared draft builds on is noted in the shared draft by the browser that published,
// and that browser can go before it does. So the server remembers which version it last made from
// the shared draft, and what the shared draft held then (spec 106, D15).

// agreedVersion is the version a shared draft builds on: the one it noted, or a later one that was
// made from it, when it still holds everything that version was made of. A draft that lacks any of
// that, such as one of a browser whose words never reached the others, stays on the version it
// noted, and so does one that does not say what it holds.
func agreedVersion(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, noted int, snapshot []byte) (int, error) {
	if len(snapshot) == 0 {
		return noted, nil
	}
	var number int
	var madeOf []byte
	err := tx.QueryRow(ctx, "SELECT number, snapshot FROM shared_draft_versions WHERE page_id = $1 AND number > $2", pageID, noted).
		Scan(&number, &madeOf)
	if errors.Is(err, pgx.ErrNoRows) {
		return noted, nil
	}
	if err != nil {
		return noted, err
	}
	holds, err := collab.SnapshotHolds(snapshot, madeOf)
	if err != nil || !holds {
		return noted, err
	}
	return number, nil
}

// rememberDraftVersion records that a version was just made from the shared draft. Only the last one
// counts: every publish that is not refused builds on it.
func rememberDraftVersion(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, number int, snapshot []byte) error {
	if len(snapshot) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO shared_draft_versions (page_id, number, snapshot) VALUES ($1, $2, $3)
		ON CONFLICT (page_id) DO UPDATE SET number = EXCLUDED.number, snapshot = EXCLUDED.snapshot`, pageID, number, snapshot)
	return err
}

// rememberLiveVersion does so for a version made without its editor. One that kept a newer name of
// the page than the shared draft has is not remembered: a publish of the draft would undo that name.
func rememberLiveVersion(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, number int, title string, draft collab.SharedDraft) error {
	if title != strings.TrimSpace(draft.Title) {
		return nil
	}
	return rememberDraftVersion(ctx, tx, pageID, number, draft.Snapshot)
}
