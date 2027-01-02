// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Spec 103: example people write in the Welcome space and never get in.

// exampleSpace makes the Welcome space with its example people, owned by a new administrator.
func exampleSpace(t *testing.T) (*env, *user) {
	t.Helper()
	e := newEnvWith(t, withExample)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	e.tick()
	if e.spaceCount() != 1 {
		t.Fatalf("spaces: %d", e.spaceCount())
	}
	return e, admin
}

// examplePeople are the ids and addresses of the example people.
func (e *env) examplePeople() map[string]string {
	e.t.Helper()
	rows, err := e.app.Pool().Query(context.Background(), "SELECT id::text, email FROM users WHERE type = 'example'")
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, email string
		if err := rows.Scan(&id, &email); err != nil {
			e.t.Fatal(err)
		}
		out[id] = email
	}
	return out
}

func TestTheExampleIsWrittenByExamplePeople(t *testing.T) {
	e, _ := exampleSpace(t)
	people := e.examplePeople()
	if len(people) != 4 {
		t.Fatalf("example people: %d", len(people))
	}
	for _, email := range people {
		if !strings.HasSuffix(email, "@example.invalid") {
			t.Fatalf("an example person must have an address that cannot receive mail: %s", email)
		}
	}
	if e.count("SELECT count(*) FROM users WHERE type = 'example' AND display_name NOT LIKE '% (example person)'") != 0 {
		t.Fatal("every example person carries the mark in their name")
	}
	if e.count("SELECT count(DISTINCT author_id) FROM page_versions WHERE author_id IN (SELECT id FROM users WHERE type = 'example')") != 4 {
		t.Fatal("each example person wrote a version")
	}
	if e.count("SELECT count(*) FROM comments WHERE parent_id IS NOT NULL") < 3 {
		t.Fatal("the example shows replies")
	}
	if e.auditActions("user.created") != 5 || e.count(`SELECT count(*) FROM audit_events WHERE actor_id IN (SELECT id::text FROM users WHERE type = 'example')`) != 0 {
		t.Fatal("the system acts on behalf of example people, so none is an actor in the audit log")
	}
}

func TestTheExampleShowsAViewRestrictionAndATaskForItsOwner(t *testing.T) {
	e, admin := exampleSpace(t)
	space := admin.ok("GET", "/api/v1/space-keys/"+exampleKey, nil)["id"].(string)
	var plans string
	for _, node := range admin.ok("GET", "/api/v1/spaces/"+space+"/tree", nil)["pages"].([]any) {
		if row := node.(map[string]any); row["title"] == "Plans for next year" {
			plans = row["id"].(string)
		}
	}
	if plans == "" {
		t.Fatal("the owner sees the page with a view restriction")
	}
	member := e.user("member@example.com", identity.PermUseProduct)
	// The space answers as a new space does: no access, and an offer to ask (spec 094).
	member.want(403, "GET", "/api/v1/pages/"+plans, nil)
	if got := len(admin.ok("GET", "/api/v1/me/tasks?tab=assigned&status=open", nil)["tasks"].([]any)); got != 1 {
		t.Fatalf("the owner has one task: %d", got)
	}
}

func TestNoExamplePersonCanEverSignIn(t *testing.T) {
	e, _ := exampleSpace(t)
	for id, email := range e.examplePeople() {
		for _, password := range []string{"", adminPassword, "x"} {
			if got := e.login(e.client(), email, password); got == 200 {
				t.Fatalf("%s signed in", email)
			}
		}
		if status, _ := e.post(e.client(), "/api/v1/auth/forgot", map[string]any{"email": email}); status >= 500 {
			t.Fatalf("forgot: %d", status)
		}
		uid := uuid.MustParse(id)
		if _, _, err := e.app.Identity().CreateToken(context.Background(), identity.Caller{UserID: uid}, identity.NewToken{
			Name: "x", ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("an example person got a token")
		}
	}
	if e.count("SELECT count(*) FROM auth_challenges WHERE user_id IN (SELECT id FROM users WHERE type = 'example')") != 0 ||
		e.count("SELECT count(*) FROM sessions WHERE user_id IN (SELECT id FROM users WHERE type = 'example')") != 0 {
		t.Fatal("nothing that leads in may exist for an example person")
	}
}

// The floor under every way in: whatever code tries, the database refuses.
func TestTheDatabaseRefusesEveryCredentialOfAnExamplePerson(t *testing.T) {
	e, _ := exampleSpace(t)
	var id uuid.UUID
	for raw := range e.examplePeople() {
		id = uuid.MustParse(raw)
		break
	}
	refused := []struct{ what, statement string }{
		{"session", `INSERT INTO sessions (id, token_hash, user_id, expires_at) VALUES (gen_random_uuid(), sha256(gen_random_uuid()::text::bytea), $1, now() + interval '1 hour')`},
		{"token", `INSERT INTO api_tokens (id, user_id, name, token_hash, expires_at) VALUES (gen_random_uuid(), $1, 't', sha256(gen_random_uuid()::text::bytea), now() + interval '1 hour')`},
		{"password", `INSERT INTO local_credentials (user_id, password_hash) VALUES ($1, 'x')`},
		{"passkey", `INSERT INTO webauthn_credentials (id, user_id, credential_id, credential, name) VALUES (gen_random_uuid(), $1, sha256(gen_random_uuid()::text::bytea), '{}', 'k')`},
		{"authenticator", `INSERT INTO totp_credentials (user_id, secret_sealed) VALUES ($1, 'x')`},
		{"recovery code", `INSERT INTO recovery_codes (user_id, code_hash) VALUES ($1, 'x')`},
		{"provider", `INSERT INTO user_identities (provider, subject, user_id) VALUES ('p', 's', $1)`},
		{"challenge", `INSERT INTO auth_challenges (token_hash, kind, user_id, expires_at) VALUES (sha256(gen_random_uuid()::text::bytea), 'reset', $1, now() + interval '1 hour')`},
		{"device", `INSERT INTO known_devices (user_id, device_hash) VALUES ($1, 'x')`},
		{"group", `INSERT INTO group_members (group_id, user_id) SELECT id, $1 FROM groups LIMIT 1`},
		{"connected app", `INSERT INTO assistant_grants (id, user_id, client_id, client_name, scopes, resource, ends_at) VALUES (gen_random_uuid(), $1, 'c', 'c', ARRAY['content:read'], 'r', now() + interval '1 hour')`},
		{"pending action", `INSERT INTO pending_actions (id, user_id, credential_kind, credential_id, via, asker_name, method, path, route, digest, needs_second_factor, secret_answer, ends_at) VALUES (gen_random_uuid(), $1, 'token', gen_random_uuid(), '{}', 't', 'PUT', '/api/v1/admin/features', 'PUT /api/v1/admin/features', '\x00'::bytea, true, false, now() + interval '10 minutes')`},
		{"signing step", `INSERT INTO signing_confirmations (token_hash, user_id, session_id, purpose, expires_at) VALUES (sha256(gen_random_uuid()::text::bytea), $1, (SELECT id FROM sessions LIMIT 1), 'sign', now() + interval '1 hour')`},
		{"administrator", `INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, 'administrator')`},
		{"another type", `UPDATE users SET type = 'member' WHERE id = $1`},
		{"another instance", `SELECT rbac_add_permissions(NULL, 'user', $1, ARRAY['administrator'])`},
	}
	e.admin().ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Anyone"})
	for _, try := range refused {
		_, err := e.app.Pool().Exec(context.Background(), try.statement, id)
		if err == nil || !strings.Contains(err.Error(), "example person") && !strings.Contains(err.Error(), "type example") {
			t.Errorf("the database let an example person have a %s: %v", try.what, err)
		}
	}
	if _, err := e.app.Pool().Exec(context.Background(), `UPDATE users SET type = 'example' WHERE email = 'admin@example.com'`); err == nil {
		t.Error("nobody becomes an example person")
	}
}

func (e *env) admin() *user {
	e.t.Helper()
	c := e.client()
	if got := e.login(c, "admin@example.com", adminPassword); got != 200 {
		e.t.Fatalf("login: %d", got)
	}
	var id string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT id::text FROM users WHERE email = 'admin@example.com'").Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return &user{e: e, c: c, email: "admin@example.com", id: id}
}

func TestNoMailIsQueuedForAnExamplePerson(t *testing.T) {
	e, admin := exampleSpace(t)
	space := admin.ok("GET", "/api/v1/space-keys/"+exampleKey, nil)["id"].(string)
	for _, node := range admin.ok("GET", "/api/v1/spaces/"+space+"/tree", nil)["pages"].([]any) {
		row := node.(map[string]any)
		if row["title"] != "Write together" {
			continue
		}
		// Mira and Lena watch this page; a comment of a real person tells its watchers.
		admin.ok("POST", "/api/v1/pages/"+row["id"].(string)+"/comments", map[string]any{"body": para("A real comment")})
	}
	e.tick()
	for id := range e.examplePeople() {
		var queued int
		err := e.app.Pool().QueryRow(context.Background(),
			`WITH tried AS (INSERT INTO mail_queue (id, user_id, kind) VALUES (gen_random_uuid(), $1, 'instant') RETURNING 1)
			SELECT count(*) FROM tried`, id).Scan(&queued)
		if err != nil {
			t.Fatal(err)
		}
		if queued != 0 {
			t.Fatal("mail for an example person must never be queued")
		}
	}
	if e.count("SELECT count(*) FROM mail_queue WHERE user_id IN (SELECT id FROM users WHERE type = 'example')") != 0 {
		t.Fatal("no mail for an example person")
	}
}

func TestAnAdministratorCannotChangeAnExamplePerson(t *testing.T) {
	e, admin := exampleSpace(t)
	group := admin.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Team"})["id"].(string)
	for id := range e.examplePeople() {
		for _, call := range []struct {
			method, path string
			body         any
		}{
			{"PATCH", "/api/v1/admin/users/" + id, map[string]any{"display_name": "Real now", "type": "member"}},
			{"POST", "/api/v1/admin/users/" + id + "/disable", nil},
			{"POST", "/api/v1/admin/users/" + id + "/enable", nil},
			{"PUT", "/api/v1/admin/users/" + id + "/permissions", map[string]any{"permissions": []string{"use_product", "administrator"}}},
			{"POST", "/api/v1/admin/users/" + id + "/reset-password", nil},
			{"PUT", "/api/v1/admin/groups/" + group + "/members/" + id, nil},
		} {
			if out := admin.want(409, call.method, call.path, call.body); !strings.Contains(out, "example_person") {
				t.Fatalf("%s %s: %s", call.method, call.path, out)
			}
		}
	}
	if e.count("SELECT count(*) FROM global_grants WHERE permission <> 'use_product' AND subject_id IN (SELECT id FROM users WHERE type = 'example')") != 0 {
		t.Fatal("an example person holds nothing more")
	}
}

func TestExamplePeopleAreLeftOutOfListsAndCounts(t *testing.T) {
	e, admin := exampleSpace(t)
	// The directory before anything is typed reads another query than after a name.
	for _, list := range []string{"/api/v1/directory", "/api/v1/directory?q=Mira", "/api/v1/people?q=Holt"} {
		if body := admin.want(200, "GET", list, nil); strings.Contains(body, "example person") {
			t.Fatalf("%s: %s", list, body)
		}
	}
	if users := admin.ok("GET", "/api/v1/admin/summary", nil)["users"].(float64); users != 1 {
		t.Fatalf("the console counts only real people: %v", users)
	}
	for id := range e.examplePeople() {
		admin.want(404, "GET", "/api/v1/people/"+id, nil)
	}
	space := admin.ok("GET", "/api/v1/space-keys/"+exampleKey, nil)
	if body := admin.want(200, "GET", "/api/v1/pages/"+space["home_page_id"].(string)+"/mention-candidates?q=Lena", nil); strings.Contains(body, "example person") {
		t.Fatalf("suggestions: %s", body)
	}
	found, _, err := e.app.Identity().ListUsers(context.Background(), identity.UserFilter{LeaveOutExamples: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range found {
		if u.Type == identity.TypeExample {
			t.Fatal("an identity provider must not see example people")
		}
	}
	if all, _, _ := e.app.Identity().ListUsers(context.Background(), identity.UserFilter{}); len(all) != 5 {
		t.Fatalf("Administration lists them, marked by their type: %d", len(all))
	}
}

func TestRemovingTheExampleLeavesNothingBehind(t *testing.T) {
	e, admin := exampleSpace(t)
	member := e.user("member@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	member.want(403, "DELETE", "/api/v1/admin/example-space", nil)
	before := e.examplePeople()

	state := admin.ok("DELETE", "/api/v1/admin/example-space", nil)
	if state["space"] != nil || state["people"].(float64) != 0 || state["removed_at"] == nil {
		t.Fatalf("state: %v", state)
	}
	if e.spaceCount() != 0 || len(e.examplePeople()) != 0 {
		t.Fatal("the space and the people must be gone")
	}
	for id := range before {
		if table := e.keeps(id); table != "" {
			t.Fatalf("%s keeps an example person", table)
		}
	}
	if e.count("SELECT count(*) FROM pages") != e.count("SELECT count(*) FROM pages WHERE kind = 'template'") {
		t.Fatal("no page of the example may stay")
	}
	if e.auditActions("example_space.removed") != 1 {
		t.Fatal("the removal is audited")
	}
}

func TestARemovedExampleComesBackOnlyByTheButton(t *testing.T) {
	e, admin := exampleSpace(t)
	admin.ok("DELETE", "/api/v1/admin/example-space", nil)
	admin.want(404, "DELETE", "/api/v1/admin/example-space", nil)
	e.tickAgain()
	if e.spaceCount() != 0 {
		t.Fatal("a removed example must not come back by itself")
	}
	admin.ok("POST", "/api/v1/admin/example-space", nil)
	if e.spaceCount() != 1 || len(e.examplePeople()) != 4 {
		t.Fatal("the button makes it again, with its people")
	}
}

func TestAnUpgradedInstallationGetsNoExample(t *testing.T) {
	e := newEnvWith(t, withExample)
	e.user("admin@example.com", identity.AllGlobalPermissions...)
	// An installation in use runs migration 0083 with people in it. Every migration may run twice.
	migrations, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.Version == 83 {
			if _, err := e.app.Pool().Exec(context.Background(), m.SQL); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.tick()
	if e.spaceCount() != 0 {
		t.Fatal("an upgrade never makes the example space")
	}
}

func TestANewInstallationGetsTheWelcomeSpaceThroughFirstSetup(t *testing.T) {
	e := newEnvWith(t, withExample)
	if status, out := e.post(e.client(), "/api/v1/setup", firstSetup(e.issueCode(), "first@example.com")); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, out)
	}
	e.tick()
	if e.spaceCount() != 1 || len(e.examplePeople()) != 4 {
		t.Fatal("first setup leads to the Welcome space")
	}
}

func TestFirstSetupCanLeaveTheWelcomeSpaceOut(t *testing.T) {
	e := newEnvWith(t, withExample)
	body := firstSetup(e.issueCode(), "first@example.com")
	body["welcome_space"] = false
	if status, out := e.post(e.client(), "/api/v1/setup", body); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, out)
	}
	e.tick()
	if e.spaceCount() != 0 {
		t.Fatal("an unticked box starts empty")
	}
	if e.auditActions("settings.updated") == 0 {
		t.Fatal("the choice is audited")
	}
}

func TestTheSettingOfTheAdministrationTurnsTheExampleOn(t *testing.T) {
	e := newEnv(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	member.want(403, "PUT", "/api/v1/admin/example-space/settings", map[string]any{"automatic": true})
	// The administrator turns it on before the worker decides, as the API allows.
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	state := admin.ok("PUT", "/api/v1/admin/example-space/settings", map[string]any{"automatic": true})
	if state["automatic"] != true || state["locked"] != nil {
		t.Fatalf("state: %v", state)
	}
	e.tick()
	if e.spaceCount() != 1 {
		t.Fatal("the setting turns it on")
	}
	if got := admin.ok("GET", "/api/v1/admin/example-space", nil); got["decided"] != true || got["by_itself"] != true {
		t.Fatalf("state: %v", got)
	}
}

func TestTheEnvironmentLocksTheWelcomeSpaceSetting(t *testing.T) {
	t.Setenv("KENWERK_EXAMPLE_SPACE", "false")
	e := newEnv(t)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	if out := admin.want(409, "PUT", "/api/v1/admin/example-space/settings", map[string]any{"automatic": true}); !strings.Contains(out, "example_space_locked") {
		t.Fatalf("answer: %s", out)
	}
	var state map[string]any
	if err := json.Unmarshal([]byte(admin.want(200, "GET", "/api/v1/admin/example-space", nil)), &state); err != nil {
		t.Fatal(err)
	}
	locked, _ := state["locked"].(map[string]any)
	if locked["setting"] != "KENWERK_EXAMPLE_SPACE" || state["automatic"] != false {
		t.Fatalf("state: %v", state)
	}
}

func TestTheWelcomeSpaceIsMadeInAFewSeconds(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin@example.com", identity.AllGlobalPermissions...)
	started := time.Now()
	admin.ok("POST", "/api/v1/admin/example-space", nil)
	took := time.Since(started)
	t.Logf("the Welcome space took %v", took)
	if took > 10*time.Second {
		t.Fatalf("making the Welcome space took %v", took)
	}
}

// keeps names a table that still holds a row of the person, or nothing.
func (e *env) keeps(person string) string {
	e.t.Helper()
	for _, table := range []string{"role_assignments", "global_grants", "space_grants"} {
		if e.count("SELECT count(*) FROM "+table+" WHERE subject_id = $1", person) != 0 {
			return table
		}
	}
	for _, table := range []string{"watches", "notifications", "reactions"} {
		if e.count("SELECT count(*) FROM "+table+" WHERE user_id = $1", person) != 0 {
			return table
		}
	}
	return ""
}

// givesNothingMore checks that a request which would give an example person a permission is
// answered with why, not with a failure of the server.
func givesNothingMore(admin *user, method, path string, body any) {
	admin.e.t.Helper()
	if out := admin.want(409, method, path, body); !strings.Contains(out, "example_person") {
		admin.e.t.Fatalf("%s %s: %s", method, path, out)
	}
}

func TestAnExamplePersonIsNotGivenARoleAcrossTheInstance(t *testing.T) {
	e, admin := exampleSpace(t)
	role := admin.ok("POST", "/api/v1/admin/roles", map[string]any{"scope": "instance", "name": "Makes spaces", "permissions": []string{"use_product", "create_space"}})["id"]
	for id := range e.examplePeople() {
		givesNothingMore(admin, "PUT", "/api/v1/admin/role-assignments",
			map[string]any{"subject": map[string]any{"type": "user", "id": id}, "roles": []any{role}})
		return
	}
}

func TestARoleAnExamplePersonHoldsGainsNothingMore(t *testing.T) {
	e, admin := exampleSpace(t)
	role := admin.ok("POST", "/api/v1/admin/roles", map[string]any{"scope": "instance", "name": "Only uses", "permissions": []string{"use_product"}})["id"].(string)
	for id := range e.examplePeople() {
		admin.ok("PUT", "/api/v1/admin/role-assignments",
			map[string]any{"subject": map[string]any{"type": "user", "id": id}, "roles": []any{role}})
		break
	}
	givesNothingMore(admin, "PUT", "/api/v1/admin/roles/"+role,
		map[string]any{"name": "Only uses", "permissions": []string{"use_product", "create_space"}, "confirm": true})
}
