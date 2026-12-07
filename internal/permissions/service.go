// SPDX-License-Identifier: Apache-2.0

package permissions

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Service loads facts and answers permission questions.
type Service struct {
	pool  *pgxpool.Pool
	cache *factCache
	// administratorGuard runs where the last administrator is kept, in the same transaction.
	administratorGuard func(context.Context, pgx.Tx, identity.Caller) error
}

// NewService creates the service.
func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool, cache: newFactCache()} }

// GuardAdministratorsWith adds a check to every change that could leave the instance without
// an administrator, such as identity's check of a local system administrator (spec 117).
func (s *Service) GuardAdministratorsWith(guard func(context.Context, pgx.Tx, identity.Caller) error) {
	s.administratorGuard = guard
}

// LoadUser reads what evaluation needs to know about a user. A read keeps the facts in
// the memo of its request, and in the memory of the node while the permission generation
// stays the same (ARC-197, ARC-231). A write reads them fresh every time.
func (s *Service) LoadUser(ctx context.Context, q db.Querier, id uuid.UUID) (UserFacts, error) {
	// The limit of the request's credential is applied after the facts are kept, so a memo or
	// the cache never hands one request's limit to another (spec 096).
	u, err := s.loadUserFacts(ctx, q, id)
	return limitedTo(ctx, u), err
}

func (s *Service) loadUserFacts(ctx context.Context, q db.Querier, id uuid.UUID) (UserFacts, error) {
	// Facts decide access, so they are always read current (ARC-228).
	ctx = db.MustBeCurrent(ctx)
	m := memoOf(ctx)
	if m == nil {
		u, _, _, err := s.loadUser(ctx, q, id)
		return u, err
	}
	if u, ok := m.user(id); ok {
		return u, nil
	}
	gen, err := s.generation(ctx, q, m)
	if err != nil {
		return UserFacts{ID: id}, err
	}
	if u, ok := s.cache.user(gen, id); ok {
		m.keepUser(u)
		return u, nil
	}
	u, status, expires, err := s.loadUser(ctx, q, id)
	if err != nil {
		return u, err
	}
	m.keepUser(u)
	s.cache.keepUser(gen, u, status, expires)
	return u, nil
}

func (s *Service) loadUser(ctx context.Context, q db.Querier, id uuid.UUID) (UserFacts, string, *time.Time, error) {
	u := UserFacts{ID: id}
	var status string
	var expires *time.Time
	err := q.QueryRow(ctx, "SELECT type, status, expires_at FROM users WHERE id = $1", id).Scan(&u.Type, &status, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, "", nil, nil // an unknown user is simply inactive
	}
	if err != nil {
		return u, "", nil, err
	}
	// An account past its end date is not active, from that moment on.
	u.Active = activeAt(status, expires, time.Now())
	u, err = loadMemberships(ctx, q, u)
	return u, status, expires, err
}

// loadMemberships reads the groups of a person and what they hold across the instance.
func loadMemberships(ctx context.Context, q db.Querier, u UserFacts) (UserFacts, error) {
	id := u.ID
	rows, err := q.Query(ctx, "SELECT group_id FROM group_members WHERE user_id = $1", id)
	if err != nil {
		return u, err
	}
	if u.Groups, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
		return u, err
	}
	rows, err = q.Query(ctx, `SELECT DISTINCT permission FROM global_grants
		WHERE (subject_type = 'user' AND subject_id = $1)
		   OR (subject_type = 'group' AND subject_id = ANY($2))`, id, u.Groups)
	if err != nil {
		return u, err
	}
	u.Global, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return u, err
}

// LoadSpace reads a space and its grants, kept like the facts of a person.
func (s *Service) LoadSpace(ctx context.Context, q db.Querier, id uuid.UUID) (SpaceFacts, error) {
	// Facts decide access, so they are always read current (ARC-228).
	ctx = db.MustBeCurrent(ctx)
	m := memoOf(ctx)
	if m == nil {
		return s.loadSpace(ctx, q, id)
	}
	if f, ok := m.space(id); ok {
		return f, nil
	}
	gen, err := s.generation(ctx, q, m)
	if err != nil {
		return SpaceFacts{ID: id}, err
	}
	if f, ok := s.cache.space(gen, id); ok {
		m.keepSpace(f)
		return f, nil
	}
	f, err := s.loadSpace(ctx, q, id)
	if err != nil {
		return f, err
	}
	m.keepSpace(f)
	s.cache.keepSpace(gen, f)
	return f, nil
}

func (s *Service) loadSpace(ctx context.Context, q db.Querier, id uuid.UUID) (SpaceFacts, error) {
	f := SpaceFacts{ID: id}
	err := q.QueryRow(ctx, "SELECT status, COALESCE(pair_role, '') FROM spaces WHERE id = $1", id).Scan(&f.Status, &f.PairRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, apperr.NotFound()
	}
	if err != nil {
		return f, err
	}
	rows, err := q.Query(ctx, "SELECT subject_type, subject_id, permission FROM space_grants WHERE space_id = $1", id)
	if err != nil {
		return f, err
	}
	f.Grants, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Grant, error) {
		var g Grant
		err := r.Scan(&g.Subject.Type, &g.Subject.ID, &g.Permission)
		return g, err
	})
	return f, err
}

// LoadPage reads a page, its space and the restrictions that apply to it.
func (s *Service) LoadPage(ctx context.Context, q db.Querier, id uuid.UUID) (SpaceFacts, PageFacts, error) {
	// Facts decide access, so they are always read current (ARC-228).
	ctx = db.MustBeCurrent(ctx)
	p := PageFacts{ID: id}
	var spaceID uuid.UUID
	// The control fact rides in the same query, so document control adds no round trip
	// (DOC-1300).
	err := q.QueryRow(ctx, `
		SELECT p.space_id, p.status, p.created_by, p.kind, p.archived_at IS NOT NULL,
		       EXISTS (SELECT 1 FROM page_control pc WHERE pc.page_id = p.id
		                 AND (pc.approved_version IS NULL OR pc.state_kind = 'obsolete'))
		FROM pages p WHERE p.id = $1`, id).
		Scan(&spaceID, &p.Status, &p.CreatedBy, &p.Kind, &p.Archived, &p.ControlHidden)
	if errors.Is(err, pgx.ErrNoRows) {
		return SpaceFacts{}, p, apperr.NotFound()
	}
	if err != nil {
		return SpaceFacts{}, p, err
	}
	space, err := s.LoadSpace(ctx, q, spaceID)
	if err != nil {
		return space, p, err
	}
	rows, err := q.Query(ctx, `SELECT r.page_id, r.kind, r.subject_type, r.subject_id
		FROM page_tree t JOIN page_restrictions r ON r.page_id = t.ancestor_id
		WHERE t.descendant_id = $1 AND (r.kind = 'view' OR t.depth = 0)
		ORDER BY t.depth DESC, r.page_id`, id)
	if err != nil {
		return space, p, err
	}
	defer rows.Close()
	for rows.Next() {
		var pageID uuid.UUID
		var kind string
		var sub Subject
		if err := rows.Scan(&pageID, &kind, &sub.Type, &sub.ID); err != nil {
			return space, p, err
		}
		if kind == "edit" {
			p.EditSubjects = append(p.EditSubjects, sub)
			continue
		}
		if n := len(p.ViewChain); n > 0 && p.ViewChain[n-1].PageID == pageID {
			p.ViewChain[n-1].Subjects = append(p.ViewChain[n-1].Subjects, sub)
		} else {
			p.ViewChain = append(p.ViewChain, RestrictionLevel{PageID: pageID, Subjects: []Subject{sub}})
		}
	}
	return space, p, rows.Err()
}

// CheckSpace evaluates a space-level action.
func (s *Service) CheckSpace(ctx context.Context, q db.Querier, userID, spaceID uuid.UUID, action string) (Decision, error) {
	u, err := s.LoadUser(ctx, q, userID)
	if err != nil {
		return Decision{}, err
	}
	sp, err := s.LoadSpace(ctx, q, spaceID)
	if err != nil {
		return Decision{}, err
	}
	return Evaluate(Input{User: u, Space: sp, Action: action}), nil
}

// CheckPage evaluates an action on a page. owner matters only for "delete own"
// on objects other than the page; pass uuid.Nil to use the page's creator.
func (s *Service) CheckPage(ctx context.Context, q db.Querier, userID, pageID uuid.UUID, action string, owner uuid.UUID) (Decision, error) {
	u, err := s.LoadUser(ctx, q, userID)
	if err != nil {
		return Decision{}, err
	}
	sp, p, err := s.LoadPage(ctx, q, pageID)
	if err != nil {
		return Decision{}, err
	}
	if owner == uuid.Nil {
		owner = p.CreatedBy
	}
	if action == ActionApprovalRead {
		// Only reading what one was asked about pays for the reviewer fact.
		if p.Reviewer, err = reviewsPage(ctx, q, userID, pageID); err != nil {
			return Decision{}, err
		}
	}
	return Evaluate(Input{User: u, Space: sp, Page: &p, Action: action, Owner: owner}), nil
}

// Reviews says whether a person is asked to review a page now. It is a fact, not a
// decision: approval.read decides what being asked opens.
func (s *Service) Reviews(ctx context.Context, q db.Querier, userID, pageID uuid.UUID) (bool, error) {
	return reviewsPage(ctx, q, userID, pageID)
}

// ReadsWorking answers the one question of document control for a person and a page: may
// they see its working version (spec 064, DOC-300)? Authors may, that is whoever may edit the
// page, and so may the reviewers of its open round in the stage the page is in. Everyone
// else reads the version on the pages row, the approved one. Every door around a page asks
// this, so comments, files, search, exports, notifications and the API cannot disagree.
func (s *Service) ReadsWorking(ctx context.Context, q db.Querier, userID, pageID uuid.UUID) (bool, error) {
	d, err := s.CheckPage(ctx, q, userID, pageID, PageEdit, uuid.Nil)
	if err != nil || d.Allowed {
		return d.Allowed, err
	}
	return reviewsPage(ctx, q, userID, pageID)
}

// reviewsPage reads whether a person is an active reviewer of the open round of a page, in
// the stage the page is in now (spec 064, DOC-203).
func reviewsPage(ctx context.Context, q db.Querier, userID, pageID uuid.UUID) (bool, error) {
	var asked bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM workflow_reviewers wr
		JOIN workflow_rounds r ON r.id = wr.round_id AND r.status = 'open' AND r.review_stage = wr.stage
		JOIN page_control pc ON pc.page_id = r.page_id AND pc.state_id = wr.state_id
		WHERE r.page_id = $2 AND wr.user_id = $1 AND wr.removed_at IS NULL)`, userID, pageID).Scan(&asked)
	return asked, err
}

func refusal(d Decision, denied apperr.Denied) error {
	e := apperr.Forbidden()
	if !d.Visible {
		e = apperr.NotFound()
	} else if refusedOnlyAsManaged(d) {
		// Someone who could otherwise write learns why they cannot (PUB-220). It names no
		// draft space: who may see which space differs per person.
		e = ManagedSpace()
	}
	e.Denied = &denied
	return e
}

// RefusedOnlyAsManaged says that the managed rule of a published space is the one check that
// refused: the person could otherwise write (spec 073, PUB-220, PUB-1231).
func RefusedOnlyAsManaged(d Decision) bool { return refusedOnlyAsManaged(d) }

// refusedOnlyAsManaged says that the managed rule is the one check that failed.
func refusedOnlyAsManaged(d Decision) bool {
	managed := false
	for _, c := range d.Checks {
		if c.Passed {
			continue
		}
		if c.Rule != RuleManaged {
			return false
		}
		managed = true
	}
	return managed
}

// ManagedSpace is the answer to a write into a published space (PUB-220).
func ManagedSpace() *apperr.Error {
	return apperr.Conflict("managed_space", "This space is changed only by releases.")
}

// RequireSpace returns nil when allowed, otherwise a not-found or forbidden
// error that the HTTP layer audits as denied.
func (s *Service) RequireSpace(ctx context.Context, q db.Querier, userID, spaceID uuid.UUID, action string) error {
	d, err := s.CheckSpace(ctx, q, userID, spaceID, action)
	if err != nil {
		return err
	}
	if !d.Allowed {
		return refusal(d, apperr.Denied{Action: action, ObjectType: "space", ObjectID: spaceID.String(), SpaceID: spaceID.String()})
	}
	return nil
}

// RequirePage is RequireSpace for an action on a page.
func (s *Service) RequirePage(ctx context.Context, q db.Querier, userID, pageID uuid.UUID, action string, owner uuid.UUID) error {
	d, err := s.CheckPage(ctx, q, userID, pageID, action, owner)
	if err != nil {
		return err
	}
	if !d.Allowed {
		return refusal(d, apperr.Denied{Action: action, ObjectType: "page", ObjectID: pageID.String()})
	}
	return nil
}

// CheckPerson decides whether a viewer may see a person. An unknown id is simply
// someone they may not see.
func (s *Service) CheckPerson(ctx context.Context, q db.Querier, viewerID, targetID uuid.UUID) (bool, error) {
	viewer, err := s.LoadUser(ctx, q, viewerID)
	if err != nil {
		return false, err
	}
	target := PersonFacts{ID: targetID}
	err = q.QueryRow(ctx, `SELECT t.type, EXISTS (
			SELECT 1 FROM space_grants a
			JOIN spaces sp ON sp.id = a.space_id AND sp.status <> 'trashed'
			JOIN space_grants b ON b.space_id = a.space_id AND b.permission = 'space.view'
			WHERE a.permission = 'space.view'
			  AND ((a.subject_type = 'user' AND a.subject_id = $1)
			    OR (a.subject_type = 'group' AND a.subject_id IN (SELECT group_id FROM group_members WHERE user_id = $1)))
			  AND ((b.subject_type = 'user' AND b.subject_id = t.id)
			    OR (b.subject_type = 'group' AND b.subject_id IN (SELECT group_id FROM group_members WHERE user_id = t.id))))
		FROM users t WHERE t.id = $2`, viewerID, targetID).Scan(&target.Type, &target.SharedSpace)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return EvaluatePerson(viewer, target), nil
}

// HoldersOf names the subjects that hold any of perms in a space, each once, by name. It
// decides nothing; the caller checks who may know (spec 073, PUB-210, PUB-240).
func (s *Service) HoldersOf(ctx context.Context, q db.Querier, spaceID uuid.UUID, perms []string) ([]NamedSubject, error) {
	rows, err := q.Query(ctx, `SELECT DISTINCT g.subject_type, g.subject_id, COALESCE(u.display_name, gr.name, '')
		FROM space_grants g
		LEFT JOIN users u ON g.subject_type = 'user' AND u.id = g.subject_id
		LEFT JOIN groups gr ON g.subject_type = 'group' AND gr.id = g.subject_id
		WHERE g.space_id = $1 AND g.permission = ANY($2)
		ORDER BY 3, 1, 2`, spaceID, perms)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (NamedSubject, error) {
		var h NamedSubject
		err := r.Scan(&h.Type, &h.ID, &h.Name) // a NamedSubject: its Subject, then the name
		return h, err
	})
}

// WritesContent says whether an action writes the content of a space, which a published
// space refuses to everyone (PUB-220).
func WritesContent(action string) bool { return writesContent(action) }

// Administrators names who holds administer in each space, directly or through a
// group. Everyone who can see a space may know who to ask (SPC-013).
func (s *Service) Administrators(ctx context.Context, q db.Querier, spaceIDs []uuid.UUID) (map[uuid.UUID][]string, error) {
	rows, err := q.Query(ctx, `SELECT g.space_id, COALESCE(u.display_name, gr.name)
		FROM space_grants g
		LEFT JOIN users u ON g.subject_type = 'user' AND u.id = g.subject_id
		LEFT JOIN groups gr ON g.subject_type = 'group' AND gr.id = g.subject_id
		WHERE g.permission = $1 AND g.space_id = ANY($2) AND (u.id IS NOT NULL OR gr.id IS NOT NULL)
		ORDER BY 2`, SpaceAdminister, spaceIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]string{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = append(out[id], name)
	}
	return out, rows.Err()
}
