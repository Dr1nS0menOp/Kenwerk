// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// A refused or failed creation of a space leaves no space, so the key stays free.

func spacesWithKey(e *env, key string) int {
	e.t.Helper()
	return e.count("SELECT count(*) FROM spaces WHERE key = $1", key)
}

// spaceTemplate stores a space template of the given pages, as a bundle.
func spaceTemplate(e *env, bundle string) uuid.UUID {
	e.t.Helper()
	id := uuid.New()
	_, err := e.app.Pool().Exec(context.Background(),
		"INSERT INTO space_templates (id, name, bundle, created_by) VALUES ($1, 'Made by a test', $2::jsonb, $3)", id, bundle, uuid.Nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func TestAnUnknownPresetMakesNoSpace(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	template := spaceTemplate(e, `[]`)
	for _, body := range []map[string]any{
		{"key": "REFUSED", "name": "Refused", "preset": "nonsense"},
		{"key": "REFUSED", "name": "Refused", "preset": "nonsense", "template_id": template},
	} {
		admin.want(400, "POST", "/api/v1/spaces", body)
		if n := spacesWithKey(e, "REFUSED"); n != 0 {
			t.Fatalf("a refused space was made: %d", n)
		}
	}
	admin.want(201, "POST", "/api/v1/spaces", map[string]any{"key": "REFUSED", "name": "Refused"})
}

func TestASpaceTemplateThatFailsHalfwayMakesNoSpace(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	template := spaceTemplate(e, `[
		{"title": "First", "parent": -1, "labels": [], "document": {"type": "doc", "content": [{"type": "paragraph"}]}},
		{"title": "Second", "parent": 0, "labels": [], "document": {"type": "doc", "content": [{"type": "nonsense"}]}}]`)
	pages := e.count("SELECT count(*) FROM pages")
	admin.want(400, "POST", "/api/v1/spaces", map[string]any{"key": "HALF", "name": "Half", "template_id": template})
	if n := spacesWithKey(e, "HALF"); n != 0 {
		t.Fatalf("a half-made space stayed: %d", n)
	}
	if n := e.count("SELECT count(*) FROM pages"); n != pages {
		t.Fatalf("pages of the half-made space stayed: %d, before %d", n, pages)
	}
}
