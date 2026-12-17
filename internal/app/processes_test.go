// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/worker"
)

// processesOf reads the processes the Configuration page shows.
func processesOf(t *testing.T, root *user) (list []map[string]any, area map[string]any) {
	t.Helper()
	page := root.ok("GET", "/api/v1/admin/configuration", nil)
	area, _ = page["processes"].(map[string]any)
	if area == nil {
		t.Fatalf("the page has no processes: %v", page)
	}
	for _, p := range area["list"].([]any) {
		list = append(list, p.(map[string]any))
	}
	return list, area
}

// settingOf is the row of the setting named name in a process, or nil.
func settingOf(process map[string]any, name string) map[string]any {
	for _, s := range process["settings"].([]any) {
		if row := s.(map[string]any); row["name"] == name {
			return row
		}
	}
	return nil
}

// A node tells which settings it started with, secrets as (set), and the page shows them as the tab
// of that node (CSL-602).
func TestANodeTellsTheSettingsItStartedWithWithoutSecrets(t *testing.T) {
	const planted = "hunter2-planted-secret"
	t.Setenv("KENWERK_SMTP_PASSWORD", planted)
	e := newEnv(t)
	registerNode(t, e)
	list, _ := processesOf(t, admin(e))
	if len(list) != 1 || list[0]["kind"] != "node" || list[0]["this"] != true || list[0]["reported"] != true {
		t.Fatalf("the processes: %v", list)
	}
	if settingOf(list[0], "PUBLIC_URL") == nil {
		t.Fatalf("the node did not tell its public address: %v", list[0]["settings"])
	}
	if got := settingOf(list[0], "SMTP_PASSWORD"); got == nil || got["value"] != "(set)" {
		t.Fatalf("a secret is shown as %v", got)
	}
	if strings.Contains(storedNodeSettings(t, e), planted) {
		t.Fatal("the registry holds a secret")
	}
}

// registerNode makes the node of the test write its row, as its first heartbeat does.
func registerNode(t *testing.T, e *env) {
	t.Helper()
	if err := e.app.RegisterNode(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// storedNodeSettings is the text of the settings the registry holds for the node.
func storedNodeSettings(t *testing.T, e *env) string {
	t.Helper()
	var stored string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT settings::text FROM nodes`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	return stored
}

// The settings of a node are written with its first heartbeat and not again with every one.
func TestANodeWritesItsSettingsOnceAndNotWithEveryHeartbeat(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.RegisterNode(ctx); err != nil {
		t.Fatal(err)
	}
	e.sql(`UPDATE nodes SET settings = '[{"name":"MARKER","value":"x","source":"default"}]'`)
	if err := e.app.RegisterNode(ctx); err != nil {
		t.Fatal(err)
	}
	var first string
	if err := e.app.Pool().QueryRow(ctx, `SELECT settings->0->>'name' FROM nodes`).Scan(&first); err != nil || first != "MARKER" {
		t.Fatalf("the second heartbeat wrote the settings again: %q %v", first, err)
	}
}

// A setting that must agree between the nodes and does not is marked on both nodes; one that need not
// agree is not, and a node of an earlier release, which tells nothing, is left out of the comparison
// (CSL-603, CSL-944).
func TestASettingThatDiffersBetweenNodesIsMarked(t *testing.T) {
	e := newEnv(t)
	registerNode(t, e)
	e.sql(`UPDATE nodes SET settings = '[{"name":"PUBLIC_URL","value":"https://a.example.com","source":"environment"},
		{"name":"INSTANCE_NAME","value":"Kenwerk","source":"default"},{"name":"LOG_LEVEL","value":"info","source":"default"}]'`)
	other := uuid.NewString()
	e.sql(`INSERT INTO nodes (id, role, version, max_migration, settings) VALUES ('` + other + `', 'api', 'test', 1,
		'[{"name":"PUBLIC_URL","value":"https://b.example.com","source":"environment"},
		{"name":"INSTANCE_NAME","value":"Kenwerk","source":"default"},{"name":"LOG_LEVEL","value":"debug","source":"environment"}]')`)
	earlier := uuid.NewString()
	e.sql(`INSERT INTO nodes (id, role, version, max_migration) VALUES ('` + earlier + `', 'api', 'earlier', 1)`)

	list, area := processesOf(t, admin(e))
	if len(list) != 3 {
		t.Fatalf("%d processes: %v", len(list), list)
	}
	if list[0]["this"] != true {
		t.Fatalf("the node that answers is not first: %v", list[0])
	}
	for _, p := range list {
		if p["id"] == earlier {
			if p["reported"] != false || len(p["settings"].([]any)) != 0 {
				t.Fatalf("a node of an earlier release: %v", p)
			}
			continue
		}
		wantOnlyTheSettingThatMustAgreeMarked(t, p)
	}
	if len(area["must_agree"].([]any)) == 0 {
		t.Fatal("the page does not say which settings must agree")
	}
}

// wantOnlyTheSettingThatMustAgreeMarked checks a node that told its settings in the test above:
// PUBLIC_URL must agree and does not, INSTANCE_NAME agrees, and LOG_LEVEL differs but need not agree.
func wantOnlyTheSettingThatMustAgreeMarked(t *testing.T, process map[string]any) {
	t.Helper()
	if settingOf(process, "PUBLIC_URL")["differs"] != true {
		t.Errorf("PUBLIC_URL is not marked on %v", process["id"])
	}
	if settingOf(process, "INSTANCE_NAME")["differs"] != false || settingOf(process, "LOG_LEVEL")["differs"] != false {
		t.Errorf("a setting that agrees or need not agree is marked on %v", process["id"])
	}
}

// A worker shows as a tab with the settings it reported, including its own that the server never
// reads, and the platform of the worker says which file the page names (CSL-605, CSL-606).
func TestAWorkerShowsItsOwnSettingsAndTheDeploymentPlatform(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.RegisterNode(ctx); err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	if _, err := worker.Beat(ctx, e.app.Pool(), worker.Report{ID: id, Platform: "kubernetes", Version: "test", Settings: []worker.Setting{
		{Name: "BACKUP_INTERVAL", Value: "4h", Source: "default"}, {Name: "PUBLIC_URL", Value: "https://elsewhere.example.com", Source: "environment"}}}); err != nil {
		t.Fatal(err)
	}
	list, area := processesOf(t, admin(e))
	var found map[string]any
	for _, p := range list {
		if p["id"] == id.String() {
			found = p
		}
	}
	if found == nil || found["kind"] != "worker" || settingOf(found, "BACKUP_INTERVAL")["value"] != "4h" {
		t.Fatalf("the worker's tab: %v", found)
	}
	if area["platform"] != "kubernetes" {
		t.Fatalf("the platform: %v", area["platform"])
	}
	if settingOf(found, "PUBLIC_URL")["differs"] != false {
		t.Fatal("a worker was compared with the nodes")
	}
}
