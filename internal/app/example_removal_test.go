// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// Spec 104, D10: a signed record stays until its retention ends (DOC-770), so removing the example
// space is refused while one of its pages holds a signed version.

// signedVersionStatements add a signed record to the first version of the first page of the
// example space, in each of the two tables that keep one. The signing itself is tested with
// document control; what matters here is that the record exists.
var signedVersionStatements = map[string]string{
	"signatures": `INSERT INTO signatures (id, page_id, space_id, version_number, workflow_id, workflow_version, transition_id,
			signer_id, printed_name, meaning, meaning_name, meaning_description, method, content_hash, content_form, audit_event_id)
		SELECT gen_random_uuid(), v.page_id, p.space_id, v.number, gen_random_uuid(), 1, 'approve',
			(SELECT id FROM users WHERE email = 'admin@example.com'), 'Test admin', 'approved', 'Approved', '', 'passkey', '\x00', 1, gen_random_uuid()
		FROM page_versions v JOIN pages p ON p.id = v.page_id WHERE p.space_id = $1 ORDER BY v.number, v.page_id LIMIT 1`,
	"imported_signatures": `INSERT INTO imported_signatures (id, page_id, version_number, source_instance, source_id, printed_name, meaning,
			meaning_name, method, content_hash, content_form, signed_at, imported_by)
		SELECT gen_random_uuid(), v.page_id, v.number, gen_random_uuid(), gen_random_uuid(), 'Somebody', 'approved', 'Approved', 'passkey', '\x00', 1, now(),
			(SELECT id FROM users WHERE email = 'admin@example.com')
		FROM page_versions v JOIN pages p ON p.id = v.page_id WHERE p.space_id = $1 ORDER BY v.number, v.page_id LIMIT 1`,
}

// signAVersionOfTheExample keeps a signed record in the example space.
func (e *env) signAVersionOfTheExample(table string) {
	e.t.Helper()
	tag, err := e.app.Pool().Exec(context.Background(), signedVersionStatements[table], e.exampleSpaceID())
	if err != nil || tag.RowsAffected() != 1 {
		e.t.Fatalf("a signed record in %s: %v", table, err)
	}
}

func (e *env) exampleSpaceID() string {
	e.t.Helper()
	var id string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT id::text FROM spaces WHERE key = $1", exampleKey).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// removalRefusedAndNothingChanged checks a refused removal: the answer, and that the space, its
// people and the state are as they were.
func removalRefusedAndNothingChanged(t *testing.T, e *env, admin *user) {
	t.Helper()
	out := admin.want(http.StatusConflict, "DELETE", "/api/v1/admin/example-space", nil)
	if !strings.Contains(out, "signed_records") {
		t.Fatalf("the answer names the reason: %s", out)
	}
	if e.spaceCount() != 1 || len(e.examplePeople()) != 4 {
		t.Fatal("a refused removal removes nothing")
	}
	if state := admin.ok("GET", "/api/v1/admin/example-space", nil); state["removed_at"] != nil || state["space"] == nil {
		t.Fatalf("a refused removal is no removal: %v", state)
	}
	if e.auditActions("example_space.removed") != 0 {
		t.Fatal("a refused removal is not audited as a removal")
	}
}

func TestRemovingTheExampleIsRefusedWhileASignedVersionIsKept(t *testing.T) {
	for table := range signedVersionStatements {
		t.Run(table, func(t *testing.T) {
			e, admin := exampleSpace(t)
			e.signAVersionOfTheExample(table)
			removalRefusedAndNothingChanged(t, e, admin)
		})
	}
}

// A version that is signed during the removal is kept too, and the answer says why.
func TestRemovingTheExampleWaitsForASignatureThatIsUnderWay(t *testing.T) {
	e, admin := exampleSpace(t)
	// Whoever signs holds the page first.
	tx, pid := e.holding("SELECT 1 FROM pages WHERE space_id = $1 FOR NO KEY UPDATE", e.exampleSpaceID())
	if _, err := tx.Exec(t.Context(), signedVersionStatements["signatures"], e.exampleSpaceID()); err != nil {
		t.Fatal(err)
	}
	removed := inBackground(func() int { return e.statusOf(admin, "DELETE", "/api/v1/admin/example-space", "") })
	e.blockedBy(pid)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, removed, "the removal", http.StatusConflict)
	removalRefusedAndNothingChanged(t, e, admin)
}

func TestRemovingTheExampleFromTheTrashIsRefusedWhileASignedVersionIsKept(t *testing.T) {
	e, admin := exampleSpace(t)
	e.signAVersionOfTheExample("signatures")
	admin.ok("DELETE", "/api/v1/spaces/"+e.exampleSpaceID(), nil)
	removalRefusedAndNothingChanged(t, e, admin)
}

func TestTheExampleCanBeRemovedWhenNothingInItIsSigned(t *testing.T) {
	e, admin := exampleSpace(t)
	admin.ok("DELETE", "/api/v1/spaces/"+e.exampleSpaceID(), nil)
	admin.ok("DELETE", "/api/v1/admin/example-space", nil)
	if e.spaceCount() != 0 || len(e.examplePeople()) != 0 {
		t.Fatal("a space in the trash without a signed version is removed with its people")
	}
}
