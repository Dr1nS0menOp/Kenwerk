// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
)

// namedToken is an API token as an audit log names it.
type namedToken struct {
	id    string
	owner uuid.UUID
	name  string
}

// ViaNames names the apps and API tokens that a list of audit events came through (spec 096). An
// event holds the name of its app, and only the id of a token, so a token goes by the name it has
// now; a token that is gone has none.
type ViaNames struct{ tokens map[string]namedToken }

// ViaNamesOf looks up the names for events.
func ViaNamesOf(ctx context.Context, q db.Querier, events []audit.Stored) (ViaNames, error) {
	names := ViaNames{tokens: map[string]namedToken{}}
	var ids []string
	for _, e := range events {
		if e.Via != nil && e.Via.TokenID != "" {
			ids = append(ids, e.Via.TokenID)
		}
	}
	if len(ids) == 0 {
		return names, nil
	}
	rows, err := q.Query(ctx, `SELECT id::text, user_id, name FROM api_tokens WHERE id = ANY($1::text[]::uuid[])`, ids)
	if err != nil {
		return ViaNames{}, fmt.Errorf("identity: read the names of tokens: %w", err)
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (namedToken, error) {
		var t namedToken
		err := r.Scan(&t.id, &t.owner, &t.name)
		return t, err
	})
	if err != nil {
		return ViaNames{}, fmt.Errorf("identity: read the names of tokens: %w", err)
	}
	for _, t := range found {
		names.tokens[t.id] = t
	}
	return names, nil
}

// ForAdministrator is the name of what an event came through, for someone who may read every
// token. It is empty for an event of the browser.
func (n ViaNames) ForAdministrator(via *audit.Via) string {
	if via == nil {
		return ""
	}
	if via.Kind == audit.ViaGrant {
		return via.ClientName
	}
	return n.tokens[via.TokenID].name
}

// For is that name for any other reader. A person types the name of a token for themselves, so
// nobody else reads it; the name of an app is the app's own.
func (n ViaNames) For(reader uuid.UUID, via *audit.Via) string {
	if via != nil && via.Kind != audit.ViaGrant && n.tokens[via.TokenID].owner != reader {
		return ""
	}
	return n.ForAdministrator(via)
}
