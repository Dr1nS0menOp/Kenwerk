// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/testutil"
	"github.com/kenwerk/kenwerk/internal/watches"
)

// world is an installation built as rows for the tests of this package: people of every kind,
// and spaces and pages of random shape. The dimensions are the ones of the matrix test of the
// permissions package (user type, end date, use_product, groups, space grants, view and edit
// restrictions, document control, page states), here drawn at random from a seed, and every kind
// of person is asked about every page.
type world struct {
	t    *testing.T
	pool *pgxpool.Pool
	svc  *Service
	rng  *rand.Rand

	inst                       uuid.UUID
	groupA, groupB, productGrp uuid.UUID
	// other is someone the restrictions and creators name; goneGroup is a group that no longer exists.
	other, goneGroup, workflow uuid.UUID

	people []worldPerson
	spaces []uuid.UUID
	pages  []uuid.UUID
	// wellRead are the pages many people may read, found when a test first needs them.
	wellRead []uuid.UUID
}

type worldPerson struct {
	id    uuid.UUID
	label string
}

// newBareWorld has the groups, one other person and the workflow every controlled page uses,
// and no people, spaces or pages.
func newBareWorld(t *testing.T, seed uint64) *world {
	t.Helper()
	tdb := testutil.Database(t)
	perms := permissions.NewService(tdb.Pool)
	// Repeatable shapes from a seed, so that a failure can be rebuilt; nothing here is secret.
	rng := rand.New(rand.NewPCG(seed, seed*7919+1)) //nolint:gosec // G404: a test world, not a secret
	w := &world{t: t, pool: tdb.Pool, rng: rng, inst: ids.New(),
		groupA: ids.New(), groupB: ids.New(), productGrp: ids.New(), other: ids.New(), goneGroup: ids.New(), workflow: ids.New(),
		svc: NewService(tdb.Pool, perms, settings.NewService(tdb.Pool, nil), watches.NewService(tdb.Pool, perms), Options{})}
	for i, g := range []uuid.UUID{w.groupA, w.groupB, w.productGrp} {
		w.exec("INSERT INTO groups (id, origin_instance_id, name, source) VALUES ($1, $2, $3, 'local')", g, w.inst, fmt.Sprintf("g%d", i))
	}
	w.exec("INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('group', $1, 'use_product')", w.productGrp)
	w.exec(`INSERT INTO users (id, origin_instance_id, type, status, email, display_name)
		VALUES ($1, $2, 'member', 'active', 'other@example.com', 'other')`, w.other, w.inst)
	workflowSpace := ids.New()
	w.exec(`INSERT INTO spaces (id, origin_instance_id, key, name, status, created_by) VALUES ($1, $2, $3, 'w', 'active', $4)`,
		workflowSpace, w.inst, workflowSpace.String(), w.other)
	w.exec(`INSERT INTO workflows (id, space_id, name, created_by) VALUES ($1, $2, 'w', $3)`, w.workflow, workflowSpace, w.other)
	return w
}

// newWorld is a bare world with a person for every combination of type, account state, way of
// holding use_product and groups, and spaces with three pages in a chain each, of random shape.
func newWorld(t *testing.T, seed uint64, spaceCount int) *world {
	t.Helper()
	w := newBareWorld(t, seed)
	for _, typ := range []string{"member", "guest", "service"} {
		for _, state := range []string{"active", "ended", "ends-tomorrow", "disabled"} {
			for _, product := range []string{"direct", "through-group", "none"} {
				for groups := range 4 {
					w.addPerson(typ, state, product, groups)
				}
			}
		}
	}
	for range spaceCount {
		w.addRandomSpace()
	}
	w.exec("ANALYZE")
	return w
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(context.Background(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

// addPerson writes one person. groups is a bit set: 1 is group A and 2 is group B.
func (w *world) addPerson(typ, state, product string, groups int) worldPerson {
	w.t.Helper()
	id := ids.New()
	label := fmt.Sprintf("%s-%s-%s-g%d-%d", typ, state, product, groups, len(w.people))
	status := "active"
	if state == "disabled" {
		status = "disabled"
	}
	w.exec(`INSERT INTO users (id, origin_instance_id, type, status, email, display_name) VALUES ($1, $2, $3, $4, $5, $5)`,
		id, w.inst, typ, status, label+"@example.com")
	switch state {
	case "ended":
		w.exec("UPDATE users SET expires_at = now() - interval '1 hour' WHERE id = $1", id)
	case "ends-tomorrow":
		w.exec("UPDATE users SET expires_at = now() + interval '1 day' WHERE id = $1", id)
	}
	switch product {
	case "direct":
		w.exec("INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, 'use_product')", id)
	case "through-group":
		w.exec("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", w.productGrp, id)
	}
	if groups&1 != 0 {
		w.exec("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", w.groupA, id)
	}
	if groups&2 != 0 {
		w.exec("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", w.groupB, id)
	}
	p := worldPerson{id: id, label: label}
	w.people = append(w.people, p)
	return p
}

// chance is true about once in n.
func (w *world) chance(n int) bool { return w.rng.IntN(n) == 0 }

func (w *world) anyPerson() worldPerson { return w.people[w.rng.IntN(len(w.people))] }

// addSpace writes a space in a state, with a grant of each permission to each subject.
func (w *world) addSpace(status string, grants map[holder][]string) uuid.UUID {
	w.t.Helper()
	id := ids.New()
	w.exec(`INSERT INTO spaces (id, origin_instance_id, key, name, status, created_by) VALUES ($1, $2, $3, 's', $4, $5)`,
		id, w.inst, id.String(), status, w.other)
	for who, perms := range grants {
		for _, perm := range perms {
			w.exec("INSERT INTO space_grants (space_id, subject_type, subject_id, permission) VALUES ($1, $2, $3, $4)",
				id, who.kind, who.id, perm)
		}
	}
	w.spaces = append(w.spaces, id)
	return id
}

// holder is who a grant or a restriction names.
type holder struct {
	kind string
	id   uuid.UUID
}

// randomSubject names someone or some group at random, as a grant or restriction would.
func (w *world) randomSubject(allowTypes bool) holder {
	options := []holder{{"group", w.groupA}, {"group", w.groupB}, {"group", w.productGrp}, {"user", w.other},
		{"user", w.anyPerson().id}, {"user", w.anyPerson().id}, {"group", w.goneGroup}}
	if allowTypes {
		options = append(options, holder{"all_members", uuid.Nil}, holder{"all_guests", uuid.Nil})
	}
	return options[w.rng.IntN(len(options))]
}

func (w *world) addRandomSpace() {
	status := []string{"active", "active", "active", "active", "archived", "archived", "trashed"}[w.rng.IntN(7)]
	grants := map[holder][]string{}
	for range 1 + w.rng.IntN(3) {
		who := w.randomSubject(true)
		var perms []string
		if !w.chance(6) {
			perms = append(perms, permissions.SpaceView)
		}
		if w.chance(2) {
			perms = append(perms, permissions.PageEdit)
		}
		if w.chance(3) {
			perms = append(perms, permissions.DatabaseEdit)
		}
		for _, perm := range perms {
			if !slices.Contains(grants[who], perm) {
				grants[who] = append(grants[who], perm)
			}
		}
	}
	// Most spaces are open to everybody who is a member, and some to guests: a world where almost
	// nothing is readable would compare answers that are all no.
	if w.chance(2) {
		grants[holder{"all_members", uuid.Nil}] = []string{permissions.SpaceView, permissions.PageEdit}
	}
	if w.chance(4) {
		grants[holder{"all_guests", uuid.Nil}] = []string{permissions.SpaceView}
	}
	space := w.addSpace(status, grants)
	var parent *uuid.UUID
	for range 3 {
		page := w.addRandomPage(space, parent)
		parent = &page
	}
}

// addRandomPage writes a page of random state, under document control or not, with view
// restrictions on it and an edit restriction at random.
func (w *world) addRandomPage(space uuid.UUID, parent *uuid.UUID) uuid.UUID {
	id := ids.New()
	status := []string{"published", "published", "published", "published", "published", "draft", "trashed"}[w.rng.IntN(7)]
	kind := []string{"page", "page", "page", "page", "page", "database", "template", "folder", "post"}[w.rng.IntN(9)]
	creator := w.other
	if w.chance(2) {
		creator = w.anyPerson().id
	}
	w.exec(`INSERT INTO pages (id, origin_instance_id, space_id, parent_id, title, status, created_by, updated_by, kind, archived_at)
		VALUES ($1, $2, $3, $4, 't', $5, $6, $6, $7, CASE WHEN $8::boolean THEN now() END)`,
		id, w.inst, space, parent, status, creator, kind, w.chance(5))
	w.exec("INSERT INTO page_tree (ancestor_id, descendant_id, depth) VALUES ($1, $1, 0)", id)
	if parent != nil {
		w.exec(`INSERT INTO page_tree (ancestor_id, descendant_id, depth)
			SELECT ancestor_id, $2, depth + 1 FROM page_tree WHERE descendant_id = $1`, *parent, id)
	}
	if w.chance(4) {
		control := []string{"draft", "approved", "obsolete"}[w.rng.IntN(3)]
		w.exec(`INSERT INTO page_control (page_id, workflow_id, workflow_version, state_id, state_kind, approved_version, governed_by)
			VALUES ($1, $2, 1, $3, $3, CASE WHEN $3 = 'draft' THEN NULL ELSE 1 END, 'page')`, id, w.workflow, control)
		w.addReviewers(id, control)
	}
	if kind == "template" {
		w.addTemplate(id, space)
	}
	for _, kind := range []string{"view", "view", "edit"} {
		if !w.chance(3) {
			continue
		}
		for range 1 + w.rng.IntN(2) {
			who := w.randomSubject(false)
			w.exec("INSERT INTO page_restrictions (page_id, kind, subject_type, subject_id) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING",
				id, kind, who.kind, who.id)
		}
	}
	w.pages = append(w.pages, id)
	return id
}

// addReviewers asks one or two people, at random, to review a controlled page in the state it is
// in. Some pages have no round.
func (w *world) addReviewers(page uuid.UUID, state string) {
	w.t.Helper()
	if len(w.people) == 0 || w.chance(2) {
		return
	}
	reviewers := []uuid.UUID{w.anyPerson().id}
	if w.chance(2) {
		reviewers = append(reviewers, w.anyPerson().id)
	}
	w.askToReview(page, state, reviewers...)
}

// askToReview opens a round of review on a controlled page, in the state it is in, and asks the
// people to review it.
func (w *world) askToReview(page uuid.UUID, state string, reviewers ...uuid.UUID) {
	w.t.Helper()
	round := ids.New()
	w.exec(`INSERT INTO workflow_rounds (id, page_id, workflow_id, workflow_version, version_number, status, review_stage)
		VALUES ($1, $2, $3, 1, 1, 'open', 1)`, round, page, w.workflow)
	for _, user := range reviewers {
		w.exec(`INSERT INTO workflow_reviewers (round_id, stage, state_id, user_id, source_type)
			VALUES ($1, 1, $2, $3, 'added') ON CONFLICT DO NOTHING`, round, state, user)
	}
}

// addTemplate makes the page the page of a template of its space, owned by somebody at random.
func (w *world) addTemplate(page, space uuid.UUID) {
	w.t.Helper()
	owner := w.other
	if len(w.people) > 0 && w.chance(2) {
		owner = w.anyPerson().id
	}
	w.makeTemplate(page, space, owner)
}

// makeTemplate makes the page the page of a template of the space, owned by the person.
func (w *world) makeTemplate(page, space, owner uuid.UUID) {
	w.t.Helper()
	id := ids.New()
	w.exec(`INSERT INTO templates (id, page_id, space_id, name, created_by, owner_id) VALUES ($1, $2, $3, $5, $4, $4)`,
		id, page, space, owner, id.String())
}

// spaceOf reads the space of a page.
func (w *world) spaceOf(page uuid.UUID) uuid.UUID {
	w.t.Helper()
	var space uuid.UUID
	if err := w.pool.QueryRow(context.Background(), "SELECT space_id FROM pages WHERE id = $1", page).Scan(&space); err != nil {
		w.t.Fatal(err)
	}
	return space
}
