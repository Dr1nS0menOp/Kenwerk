// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/permissions"
)

// A start gives the writers of the old space their rights in the draft space. It waits for a change of rights
// that is under way, so nobody gets there what they just lost.

func TestAStartWaitsForAChangeOfRightsThatIsUnderWay(t *testing.T) {
	viewer := permissions.Templates[permissions.TemplateViewer]
	// Each takes the right to write from the second editor.
	changes := map[string]func(s startWorld) (query string, args []any){
		"made a viewer": func(s startWorld) (string, []any) {
			return "SELECT rbac_set_exact($1, 'user', $2, $3::text[])", []any{s.space, s.editor2.id, viewer}
		},
		"removed": func(s startWorld) (string, []any) {
			return "DELETE FROM role_assignments WHERE space_id = $1 AND subject_id = $2", []any{s.space, s.editor2.id}
		},
		"the role changed": func(s startWorld) (string, []any) {
			s.admin.ok("PUT", "/api/v1/spaces/"+s.space+"/grants", map[string]any{
				"subject":     map[string]any{"type": "user", "id": s.editor2.id},
				"permissions": []string{permissions.SpaceView, permissions.PageEdit},
			})
			return `UPDATE roles SET permissions = $3::text[] WHERE id =
				(SELECT role_id FROM role_assignments WHERE space_id = $1 AND subject_id = $2)`, []any{s.space, s.editor2.id, viewer}
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			s := newStartWorld(newEnv(t), "SRGT")
			query, args := change(s)
			job := s.asksToStart()
			tx, _ := s.e.holding(query, args...)
			started := s.e.worksOffQueue()
			s.e.endsOrWaits(started, 1)
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			awaitStatus(t, started, "the start", http.StatusOK)
			s.wantStarted(job)
			held := `SELECT count(DISTINCT subject_id) FROM space_grants g JOIN space_pairs p ON p.draft_space_id = g.space_id
				WHERE p.published_space_id = $1 AND g.subject_id = $2`
			s.e.wantRows(1, held, s.space, s.editor.id)
			s.e.wantRows(0, held, s.space, s.editor2.id)
		})
	}
}

// Who asked for the start is an administrator of the draft space, so it does not go on when they are none of
// the old space by then.
func TestAStartByAnAdministratorWhoIsRemovedMeanwhileIsRefused(t *testing.T) {
	s := newStartWorld(newEnv(t), "SRGT")
	s.asksToStart()
	tx, _ := s.e.holding("DELETE FROM role_assignments WHERE space_id = $1 AND subject_id = $2", s.space, s.admin.id)
	started := s.e.worksOffQueue()
	s.e.endsOrWaits(started, 1)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, started, "the start", http.StatusOK)
	s.e.wantRows(0, "SELECT count(*) FROM space_pairs WHERE published_space_id = $1", s.space)
	s.e.wantRows(0, "SELECT count(*) FROM spaces WHERE lower(key) = lower($1)", s.key+"DRAFT")
}

// The change makes a role for a set of permissions that nobody has, and the start copies the rights of
// someone with two roles, whose sum no role holds. The start stops between the rows of the two people.
func TestAStartAndAChangeOfRightsThatMakesARoleBothEnd(t *testing.T) {
	s := newStartWorld(newEnv(t), "SRGT")
	second := uuid.NewString()
	s.e.sql("INSERT INTO roles (id, scope, name, description, permissions) VALUES ($1, 'space', 'Second', '', $2)", second, []string{permissions.SpaceAudit})
	s.e.sql("INSERT INTO role_assignments (role_id, space_id, subject_type, subject_id) VALUES ($1, $2, 'user', $3)", second, s.space, s.editor2.id)
	job := s.asksToStart()
	tx, pid := s.e.holding("SELECT 1 FROM role_assignments WHERE space_id = $1 AND subject_id = $2 FOR UPDATE", s.space, s.editor2.id)
	started := s.e.worksOffQueue()
	starter := s.e.blockedBy(pid)
	changed := s.team().posts("PUT", "/api/v1/spaces/"+s.space+"/grants", mustJSON(t, map[string]any{
		"subject":     map[string]any{"type": "user", "id": s.editor.id},
		"permissions": []string{permissions.SpaceView, permissions.PageEdit},
	}))
	s.e.waitsFor(starter, "")
	s.e.letGo(tx)
	awaitStatus(t, started, "the start", http.StatusOK)
	awaitStatus(t, changed, "the change", wentWell...)
	s.wantStarted(job)
}
