// SPDX-License-Identifier: Apache-2.0

package permissions_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// TestEvaluateDeniesAnUnknownKind gives the caller every page grant: the kind alone decides.
func TestEvaluateDeniesAnUnknownKind(t *testing.T) {
	reader := ids.New()
	grant := func(permission string) permissions.Grant {
		return permissions.Grant{Subject: permissions.Subject{Type: permissions.SubjectUser, ID: reader}, Permission: permission}
	}
	space := permissions.SpaceFacts{ID: ids.New(), Status: "active",
		Grants: []permissions.Grant{grant(permissions.SpaceView), grant(permissions.PageEdit), grant(permissions.DatabaseEdit)}}
	who := permissions.UserFacts{ID: reader, Type: "member", Active: true, Global: []string{identity.PermUseProduct}}
	decide := func(kind, action string) permissions.Decision {
		page := permissions.PageFacts{ID: ids.New(), Status: "published", Kind: kind}
		return permissions.Evaluate(permissions.Input{User: who, Space: space, Page: &page, Action: action})
	}
	for _, action := range []string{permissions.ActionPageView, permissions.PageEdit} {
		for _, kind := range []string{"page", "post", "folder", "link", "whiteboard", "office"} {
			if d := decide(kind, action); !d.Allowed {
				t.Errorf("kind %q, action %s: denied, want allowed", kind, action)
			}
		}
		for _, kind := range []string{"", "bogus", "Whiteboard", "whiteboard ", "Office", "office "} {
			if d := decide(kind, action); d.Allowed || d.Visible {
				t.Errorf("kind %q, action %s: allowed %v visible %v, want neither", kind, action, d.Allowed, d.Visible)
			}
		}
	}
}

// TestSQLFunctionsDenyAnUnknownKind stores a kind the CHECK constraint refuses, as a later
// release could leave behind, and asks every function that names kinds.
func TestSQLFunctionsDenyAnUnknownKind(t *testing.T) {
	for _, known := range []string{"whiteboard", "office"} {
		t.Run(known, func(t *testing.T) { askEveryFunctionAbout(t, known) })
	}
}

// askEveryFunctionAbout compares an item of a known kind with one of an unknown kind.
func askEveryFunctionAbout(t *testing.T, known string) {
	w := newRoleWorld(t)
	w.exec(t, "ALTER TABLE pages DROP CONSTRAINT pages_kind_check")
	page := func(kind string) uuid.UUID {
		id := ids.New()
		w.exec(t, `INSERT INTO pages (id, origin_instance_id, space_id, kind, title, position, status, current_version, created_by, updated_by)
			SELECT $1, origin_instance_id, id, $3::text, $3::text, 0, 'published', 1, $4, $4 FROM spaces WHERE id = $2`,
			id, w.space, kind, w.owner.UserID)
		w.exec(t, "INSERT INTO page_tree (ancestor_id, descendant_id, depth) VALUES ($1, $1, 0)", id)
		return id
	}
	item, bogus := page(known), page("bogus")

	// A review asks for the owner on both, so that only the kind can tell them apart.
	workflow := ids.New()
	w.exec(t, "INSERT INTO workflows (id, space_id, name, created_by) VALUES ($1, $2, 'w', $3)", workflow, w.space, w.owner.UserID)
	for _, id := range []uuid.UUID{item, bogus} {
		round := ids.New()
		w.exec(t, `INSERT INTO page_control (page_id, workflow_id, workflow_version, state_id, state_kind, governed_by)
			VALUES ($1, $2, 1, 's', 'in_review', 'page')`, id, workflow)
		w.exec(t, `INSERT INTO workflow_rounds (id, page_id, workflow_id, workflow_version, version_number, status)
			VALUES ($1, $2, $3, 1, 1, 'open')`, round, id, workflow)
		w.exec(t, `INSERT INTO workflow_reviewers (round_id, stage, state_id, user_id, source_type)
			VALUES ($1, 0, 's', $2, 'user')`, round, w.owner.UserID)
	}

	ask := func(query string, id uuid.UUID) bool {
		t.Helper()
		var ok bool
		if err := w.pool.QueryRow(w.ctx, query, w.owner.UserID, id).Scan(&ok); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return ok
	}
	check := func(name, query string, wantItem, wantBogus bool) {
		t.Helper()
		if got := ask(query, item); got != wantItem {
			t.Errorf("%s for the kind %s: %v, want %v", name, known, got, wantItem)
		}
		if got := ask(query, bogus); got != wantBogus {
			t.Errorf("%s for an unknown kind: %v, want %v", name, got, wantBogus)
		}
	}
	const has = "SELECT EXISTS (SELECT 1 FROM "
	// Never approved: hidden from who may not edit it, which is everybody for an unknown kind.
	check("perm_control_hidden_pages", has+"perm_control_hidden_pages($1) WHERE page_id = $2)", false, true)
	check("perm_review_pages", has+"perm_review_pages($1) WHERE page_id = $2)", true, false)
	// Approved, so that the kind is all that can hide it from the lists.
	w.exec(t, "UPDATE page_control SET approved_version = 1")
	check("perm_visible_pages", has+"perm_visible_pages($1) WHERE page_id = $2)", true, false)
	check("perm_listed_pages", has+"perm_listed_pages($1) WHERE page_id = $2)", true, false)
	check("perm_editable_pages", has+"perm_editable_pages($1) WHERE page_id = $2)", true, false)
	check("perm_page_readers", has+"perm_page_readers($2, ARRAY[$1::uuid]))", true, false)

	// In the trash an item is told of as a page is, and an unknown kind to nobody.
	plain := page("page")
	w.exec(t, "DELETE FROM page_control")
	w.exec(t, "UPDATE pages SET status = 'trashed', pre_trash_status = 'published' WHERE id = ANY($1)", []uuid.UUID{plain, item, bogus})
	const told = has + "perm_trash_notice_pages($1, NULL) WHERE page_id = $2)"
	if !ask(told, plain) {
		t.Error("perm_trash_notice_pages tells nobody of a page")
	}
	check("perm_trash_notice_pages", told, true, false)
	w.exec(t, "UPDATE pages SET status = 'published' WHERE id = ANY($1)", []uuid.UUID{plain, item, bogus})

	// The editing list reads the visible one, which would hide what its own rule lets through.
	// Hand it every page, so that its own rule is asked.
	w.exec(t, `CREATE OR REPLACE FUNCTION perm_visible_pages(u uuid, allowed uuid[]) RETURNS TABLE (page_id uuid)
		LANGUAGE sql STABLE AS 'SELECT id FROM pages'`)
	check("perm_editable_pages over a list that holds everything", has+"perm_editable_pages($1) WHERE page_id = $2)", true, false)
}

// TestEveryFunctionThatNamesKindsIsCovered fails when a later migration adds a perm_
// function about kinds that the test above does not ask.
func TestEveryFunctionThatNamesKindsIsCovered(t *testing.T) {
	w := newRoleWorld(t)
	var names []string
	if err := w.pool.QueryRow(w.ctx, `SELECT array_agg(DISTINCT proname::text ORDER BY proname::text) FROM pg_proc
		WHERE proname LIKE 'perm\_%' AND prosrc ~ '\.kind (<>|=|IN) ''(template|database|page|whiteboard)'
		AND prosrc ~ 'p\.kind'`).Scan(&names); err != nil {
		t.Fatal(err)
	}
	want := []string{"perm_control_hidden_pages", "perm_editable_pages", "perm_listed_pages",
		"perm_page_readers", "perm_review_pages", "perm_trash_notice_pages", "perm_visible_pages"}
	if !slices.Equal(names, want) {
		t.Errorf("functions that name kinds: %v, want %v", names, want)
	}
}
