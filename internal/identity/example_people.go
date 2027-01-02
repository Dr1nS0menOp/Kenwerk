// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/ids"
)

// Example people are invented people who write in the Welcome space (spec 104). They are users
// of TypeExample: they never sign in, hold no credential, get no mail and hold nothing across
// the instance but PermUseProduct. Migration 0083 refuses all of that in the database; the
// code here refuses it earlier, with a message an administrator can act on.

// exampleMark ends the name of every example person, so every place that shows a name shows
// that the person is invented: bylines, history, comments, mentions and the audit log.
const exampleMark = " (example person)"

// exampleDomain can never receive mail (RFC 6761, section 6.4).
const exampleDomain = "@example.invalid"

// exampleHandle is the first part of an example person's address: a short lower-case word.
var exampleHandle = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ExamplePerson is an invented person to make: a handle for the address and a name.
type ExamplePerson struct {
	Handle string
	Name   string
}

// ExampleName is the name an example person is shown with.
func ExampleName(name string) string { return name + exampleMark }

// refuseExamplePerson refuses any change to an example person and any way in for one.
func refuseExamplePerson(ctx context.Context, q db.Querier, id uuid.UUID) error {
	var example bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND type = $2)", id, TypeExample).Scan(&example)
	if err != nil {
		return err
	}
	if example {
		return apperr.Conflict("example_person", "This is an example person of the Welcome space. Nobody signs in as one or changes one; remove the example space to remove them.")
	}
	return nil
}

// EnsureExamplePeopleIn makes the example people that do not exist yet inside tx, and gives the id
// of each by handle, so the people exist only when the rest of the caller's step does. An
// example person that exists is used again, so the example space can be made a second time with
// the same people.
func (s *Service) EnsureExamplePeopleIn(ctx context.Context, tx pgx.Tx, c Caller, people []ExamplePerson) (map[string]uuid.UUID, error) {
	out := map[string]uuid.UUID{}
	for _, p := range people {
		id, err := s.ensureExamplePerson(ctx, tx, c, p)
		if err != nil {
			return nil, err
		}
		out[p.Handle] = id
	}
	return out, nil
}

func (s *Service) ensureExamplePerson(ctx context.Context, tx pgx.Tx, c Caller, p ExamplePerson) (uuid.UUID, error) {
	if !exampleHandle.MatchString(p.Handle) || p.Name == "" || len(p.Name) > 100 {
		return uuid.Nil, fmt.Errorf("identity: example person %q is not a handle and a name", p.Handle)
	}
	email := p.Handle + exampleDomain
	var id uuid.UUID
	var userType string
	err := tx.QueryRow(ctx, "SELECT id, type FROM users WHERE lower(email) = $1", email).Scan(&id, &userType)
	switch {
	case err == nil && userType == TypeExample:
		return id, nil
	case err == nil:
		return uuid.Nil, fmt.Errorf("identity: the address of example person %q belongs to a real account", p.Handle)
	case !errors.Is(err, pgx.ErrNoRows):
		return uuid.Nil, err
	}
	id = ids.New()
	if _, err := tx.Exec(ctx, `INSERT INTO users (id, origin_instance_id, type, status, email, display_name)
		VALUES ($1, $2, $3, $4, $5, $6)`, id, s.instanceID, TypeExample, StatusActive, email, ExampleName(p.Name)); err != nil {
		return uuid.Nil, err
	}
	// Use the product, so the services let them write in the one space they are given.
	if _, err := tx.Exec(ctx, "SELECT rbac_add_permissions(NULL, 'user', $1, ARRAY[$2::text])", id, PermUseProduct); err != nil {
		return uuid.Nil, err
	}
	return id, s.record(ctx, tx, c, "user.created", "user", id.String(), map[string]any{"type": TypeExample})
}

// ExamplePeopleCount is how many example people exist.
func (s *Service) ExamplePeopleCount(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE type = $1", TypeExample).Scan(&n)
	return n, err
}

// RemoveExamplePeopleIn deletes every example person inside tx, with what hangs on them, and
// says how many there were. The caller has removed their space and checked who may do this.
func (s *Service) RemoveExamplePeopleIn(ctx context.Context, tx pgx.Tx, c Caller) (int, error) {
	rows, err := tx.Query(ctx, "SELECT id FROM users WHERE type = $1 FOR UPDATE", TypeExample)
	if err != nil {
		return 0, err
	}
	people, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, err
	}
	if len(people) == 0 {
		return 0, nil
	}
	// Roles name their subject without a foreign key, so the instance roles go first, through the
	// function that sets them; the grants that add up from them follow (migration 0036). The roles
	// in the Welcome space went with it. Everything else hangs on users and cascades.
	for _, id := range people {
		if _, err := tx.Exec(ctx, "SELECT rbac_set_exact(NULL, 'user', $1, ARRAY[]::text[])", id); err != nil {
			return 0, err
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM users WHERE id = ANY($1)", people); err != nil {
		return 0, err
	}
	for _, id := range people {
		if err := s.record(ctx, tx, c, "user.deleted", "user", id.String(), map[string]any{"type": TypeExample}); err != nil {
			return 0, err
		}
	}
	return len(people), nil
}

// RefuseExamplePermissionsIn refuses, through q, to give perms across the instance to any of
// users who is an example person, who holds PermUseProduct and nothing more (spec 104). The
// database refuses it too; this says why before it does.
func RefuseExamplePermissionsIn(ctx context.Context, q db.Querier, users []uuid.UUID, perms []string) error {
	if !slices.ContainsFunc(perms, func(p string) bool { return p != PermUseProduct }) {
		return nil
	}
	var example bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE id = ANY($1) AND type = $2)", users, TypeExample).Scan(&example)
	if err != nil {
		return err
	}
	if example {
		return apperr.Conflict("example_person",
			"An example person of the Welcome space can only use Kenwerk. Give this permission to a real person, or remove the example space.")
	}
	return nil
}
