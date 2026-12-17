// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
)

// Recipient is an administrator of the instance that mail for the administrators goes to.
type Recipient struct {
	ID    uuid.UUID
	Email string
}

// activeAdministrator is who mail for the administrators reaches: a person, not a service account or
// an example person, not anonymised, holding administrator directly or through a group. The
// permission holds only for an account that is active and has not ended, so that is checked there.
const activeAdministrator = `u.type NOT IN ('service', 'example') AND u.anonymised_at IS NULL
	AND u.email <> '' AND perm_has_global(u.id, 'administrator')`

// AdministratorRecipients lists the administrators of the instance that mail for the
// administrators goes to (spec 107, D4), in the order of their addresses.
func (s *Service) AdministratorRecipients(ctx context.Context, q db.Querier) ([]Recipient, error) {
	rows, err := q.Query(ctx, `SELECT u.id, u.email FROM users u WHERE `+activeAdministrator+` ORDER BY u.email, u.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Recipient, error) {
		var rc Recipient
		err := r.Scan(&rc.ID, &rc.Email)
		return rc, err
	})
}

// SystemAdministratorRecipients lists the system administrators that mail for the administrators
// goes to, in the order of their addresses: those who may confirm what removes history or a way
// back (spec 118, CSL-454).
func (s *Service) SystemAdministratorRecipients(ctx context.Context, q db.Querier) ([]Recipient, error) {
	rows, err := q.Query(ctx, `SELECT u.id, u.email FROM users u WHERE `+activeAdministrator+`
		AND perm_has_global(u.id, $1) ORDER BY u.email, u.id`, PermSystemAdministrator)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Recipient, error) {
		var rc Recipient
		err := r.Scan(&rc.ID, &rc.Email)
		return rc, err
	})
}

// DisplayNames gives the display names of the people with these ids; one that is unknown or
// anonymised has none.
func (s *Service) DisplayNames(ctx context.Context, q db.Querier, people []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := q.Query(ctx, `SELECT id, display_name FROM users WHERE id = ANY($1) AND anonymised_at IS NULL`, people)
	if err != nil {
		return nil, fmt.Errorf("identity: read display names: %w", err)
	}
	out := make(map[uuid.UUID]string, len(people))
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// AdministratorIDs lists every account that holds administrator now, service accounts included,
// in the order of their ids. The candidates are the accounts with a grant of administrator,
// directly or through a group; perm_has_global then decides, so the one rule says who holds it
// (spec 113, D7).
func (s *Service) AdministratorIDs(ctx context.Context, q db.Querier) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT DISTINCT u.id FROM global_grants g
		JOIN users u ON (g.subject_type = 'user' AND u.id = g.subject_id)
			OR (g.subject_type = 'group' AND u.id IN (SELECT gm.user_id FROM group_members gm WHERE gm.group_id = g.subject_id))
		WHERE g.permission = $1 AND perm_has_global(u.id, $1)
		ORDER BY u.id`, PermAdministrator)
	if err != nil {
		return nil, fmt.Errorf("identity: list the administrators: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// AdministratorAddress gives the address of id while it is still an administrator that mail for
// the administrators reaches, and false once it no longer is: a mail written earlier is then not
// sent to them (spec 107, D4).
func (s *Service) AdministratorAddress(ctx context.Context, q db.Querier, id uuid.UUID) (string, bool, error) {
	var address string
	err := q.QueryRow(ctx, `SELECT u.email FROM users u WHERE u.id = $1 AND `+activeAdministrator, id).Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return address, true, nil
}
