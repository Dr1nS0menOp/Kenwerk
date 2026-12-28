// SPDX-License-Identifier: Apache-2.0

package permissions

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
)

// WriterPermissions are the permissions that make a grant one of a writer: creating and editing
// pages, the permissions split off those two, and running the space. A draft space started from
// a space with content takes over only the grants that hold one of them, never a grant that only
// views, so readers of the old space never see the drafts (spec 073, PUB-1302).
func WriterPermissions() []string {
	out := []string{PageCreate, PageEdit, SpaceAdminister}
	for finer, broad := range SplitFrom {
		if broad == PageCreate || broad == PageEdit {
			out = append(out, finer)
		}
	}
	slices.Sort(out)
	return out
}

// holdRights keeps who holds which role in a space, and what those roles hold, as they are until tx ends. It
// waits for a change of them that is under way, so what tx reads next is what that change left. The rows come
// in the order in which they lie in the table, as a statement that takes all the roles of one subject finds
// them.
func holdRights(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM role_assignments a JOIN roles r ON r.id = a.role_id
		WHERE a.space_id = $1 ORDER BY a.ctid FOR SHARE`, spaceID)
	return err
}

// heldRoles are the roles of one subject in a space and the permissions they add up to.
type heldRoles struct {
	roles []uuid.UUID
	perms []string
}

func rolesIn(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID) (map[Subject]heldRoles, error) {
	rows, err := tx.Query(ctx, `SELECT a.subject_type, a.subject_id, a.role_id, r.permissions
		FROM role_assignments a JOIN roles r ON r.id = a.role_id WHERE a.space_id = $1`, spaceID)
	if err != nil {
		return nil, err
	}
	out := map[Subject]heldRoles{}
	var sub Subject
	var role uuid.UUID
	var perms []string
	_, err = pgx.ForEachRow(rows, []any{&sub.Type, &sub.ID, &role, &perms}, func() error {
		h := out[sub]
		out[sub] = heldRoles{roles: append(h.roles, role), perms: append(h.perms, perms...)}
		return nil
	})
	return out, err
}

// CopyWriterGrants gives a new draft space the grants of a space whose subjects hold one of the
// writer permissions, each subject with exactly the roles it holds there, inside tx and
// with no check: the caller has checked the rights to start the draft space (PUB-1302). It
// returns how many subjects it gave grants. A change of rights that is under way comes first, so someone who
// stops being a writer meanwhile gets nothing in the draft space.
//
// It makes no role. That takes a lock which someone who changes rights in this space can hold while waiting
// for the rows held here, and which would keep every other new role waiting until a long start ends.
func CopyWriterGrants(ctx context.Context, tx pgx.Tx, from, to uuid.UUID) (int, error) {
	if err := holdRights(ctx, tx, from); err != nil {
		return 0, err
	}
	held, err := rolesIn(ctx, tx, from)
	if err != nil {
		return 0, err
	}
	writing := WriterPermissions()
	copied := 0
	for sub, h := range held {
		if !slices.ContainsFunc(h.perms, func(p string) bool { return slices.Contains(writing, p) }) {
			continue
		}
		if err := replaceAssignments(ctx, tx, &to, sub, h.roles); err != nil {
			return copied, err
		}
		copied++
	}
	return copied, nil
}

// ViewRestrictedAmong counts the pages among list that carry a view restriction of their own, for
// the preview of a start (PUB-1309).
func ViewRestrictedAmong(ctx context.Context, q db.Querier, list []uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(DISTINCT page_id) FROM page_restrictions WHERE kind = 'view' AND page_id = ANY($1)`, list).Scan(&n)
	return n, err
}

// AdministratorUsers lists the people who run a space, directly or through a group, at most
// limit, so they can be told what happened to it (spec 073, PUB-1046, PUB-1047).
func AdministratorUsers(ctx context.Context, q db.Querier, spaceID uuid.UUID, limit int) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT DISTINCT u FROM (
			SELECT g.subject_id AS u FROM space_grants g WHERE g.space_id = $1 AND g.permission = $2 AND g.subject_type = 'user'
			UNION SELECT gm.user_id FROM space_grants g JOIN group_members gm ON gm.group_id = g.subject_id
			WHERE g.space_id = $1 AND g.permission = $2 AND g.subject_type = 'group') a
		ORDER BY u LIMIT $3`, spaceID, SpaceAdminister, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}
