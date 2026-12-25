// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
)

// Title returns the title of a page through q, so another module never names the table
// of pages for it (ARC-027). It decides nothing: the caller has already checked that the
// person it shows the title to may view the page.
func Title(ctx context.Context, q db.Querier, id uuid.UUID) (string, error) {
	var title string
	err := q.QueryRow(ctx, "SELECT title FROM pages WHERE id = $1", id).Scan(&title)
	return title, err
}

// OwnerIn gives the owner of a page, or nil when it has none or is gone.
func OwnerIn(ctx context.Context, q db.Querier, id uuid.UUID) (*uuid.UUID, error) {
	var owner *uuid.UUID
	err := q.QueryRow(ctx, "SELECT owner_id FROM pages WHERE id = $1", id).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return owner, err
}
