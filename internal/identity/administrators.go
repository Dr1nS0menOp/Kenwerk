// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"errors"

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
