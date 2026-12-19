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

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/worker"
)

// Spec 118: the console shows every worker that reported, a worker of an earlier release, and
// a breach of the event log a worker found.

// beat writes the row of a worker as a worker does.
func beat(t *testing.T, e *env, platform string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := worker.Beat(context.Background(), e.app.Pool(), worker.Report{ID: id, Platform: platform, Version: "v1.0.0",
		MaxMigration: 97, LogLevel: "info", KeyFingerprint: "0123456789abcdef",
		Capabilities: worker.CapabilitiesOf(worker.Holdings{Owner: true, Key: true}),
		Targets:      []worker.Target{{Name: "local", Kind: "folder", FreeBytes: 10, TotalBytes: 100}}}); err != nil {
		t.Fatal(err)
	}
	return id
}

func readWorkersArea(t *testing.T, u *user) app.WorkersArea {
	t.Helper()
	var area app.WorkersArea
	if err := json.Unmarshal([]byte(u.want(http.StatusOK, "GET", "/api/v1/admin/workers", nil)), &area); err != nil {
		t.Fatal(err)
	}
	return area
}

// The Worker section is an administrator's: a member is refused, also with a token that holds
// admin:system, and a token without that scope is refused for its scope (spec 118, D23).
func TestTheWorkersAreReadByAdministratorsOnly(t *testing.T) {
	e := newEnv(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	member.want(http.StatusForbidden, "GET", "/api/v1/admin/workers", nil)
	root := admin(e)
	token := root.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script"})["secret"].(string)
	if status, out := e.bearer("GET", "/api/v1/admin/workers", token, ""); status != http.StatusForbidden || !strings.Contains(out, "token_scope") {
		t.Fatalf("with a token without admin:system: %d %s", status, out)
	}
	memberToken := member.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"admin:system"}})["secret"].(string)
	if status, out := e.bearer("GET", "/api/v1/admin/workers", memberToken, ""); status != http.StatusForbidden || strings.Contains(out, "workers") {
		t.Fatalf("a member's token with admin:system: %d %s", status, out)
	}
	if out := root.want(http.StatusOK, "GET", "/api/v1/admin/workers", nil); !strings.Contains(out, `"workers":[]`) ||
		!strings.Contains(out, `"platform":"unknown"`) || !strings.Contains(out, `"earlier":null`) {
		t.Fatalf("no worker reported: %s", out)
	}
}

// A worker of the release before reports no row of its own, but asks what to do: it shows as a
// worker of an earlier release while it was seen lately and no worker of this release is live
// (spec 118, D17).
func TestAWorkerOfAnEarlierReleaseShowsFromItsOldRow(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	checkedIn(t, e, workerDefaults)
	area := readWorkersArea(t, root)
	if area.Earlier == nil || !area.Earlier.KeyPresent || area.Live != 0 {
		t.Fatalf("a worker of an earlier release: %+v", area)
	}
	e.sql("UPDATE backup_worker SET seen_at = now() - interval '16 minutes'")
	if area := readWorkersArea(t, root); area.Earlier != nil {
		t.Fatalf("a worker gone for 16 minutes still shows: %+v", area.Earlier)
	}
	checkedIn(t, e, workerDefaults)
	beat(t, e, worker.PlatformCompose)
	area = readWorkersArea(t, root)
	if area.Earlier != nil || area.Live != 1 || len(area.Workers) != 1 || !area.Workers[0].Can(worker.CapabilityRestore) {
		t.Fatalf("a worker of this release: %+v", area)
	}
}

// The upgrade page lists the workers beside the nodes, and the newest live worker's platform
// decides how to upgrade; a worker gone for more than two minutes is not live (spec 118, D15
// and D19).
func TestTheUpgradePageListsTheWorkers(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	beat(t, e, worker.PlatformSystemd)
	e.sql("UPDATE ops.workers SET started_at = now() - interval '1 hour'")
	beat(t, e, worker.PlatformKubernetes)
	var page struct {
		Workers app.WorkersArea `json:"workers"`
	}
	if err := json.Unmarshal([]byte(root.want(http.StatusOK, "GET", "/api/v1/admin/upgrades", nil)), &page); err != nil {
		t.Fatal(err)
	}
	if page.Workers.Live != 2 || page.Workers.Platform != worker.PlatformKubernetes || len(page.Workers.Workers) != 2 {
		t.Fatalf("two live workers: %+v", page.Workers)
	}
	e.sql("UPDATE ops.workers SET seen_at = now() - interval '3 minutes' WHERE platform = 'kubernetes'")
	area := readWorkersArea(t, root)
	if area.Live != 1 || area.Platform != worker.PlatformSystemd {
		t.Fatalf("one worker gone: %+v", area)
	}
	if level := root.ok("GET", "/api/v1/admin/log-level", nil); len(level["workers"].([]any)) != 2 {
		t.Fatalf("the log level dialog lists the workers: %v", level["workers"])
	}
}

// A rule of the event log that a worker found broken shows on System health; the next check
// that finds the log whole clears it (spec 118, D12).
func TestABreachOfTheEventLogShowsOnSystemHealth(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := beat(t, e, worker.PlatformCompose)
	read := func() string {
		t.Helper()
		facts, err := app.ReadHealthFacts(ctx, app.HealthSource{Pool: e.app.Pool(), Store: e.app.StoreGuard()}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return facts.EventsBreach
	}
	if got := read(); got != "" {
		t.Fatalf("before any check: %q", got)
	}
	if err := worker.RecordEventsCheck(ctx, e.app.Pool(), id, "L1: a gap after seq 41"); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "L1: a gap after seq 41" {
		t.Fatalf("after a breach: %q", got)
	}
	if err := worker.RecordEventsCheck(ctx, e.app.Pool(), id, ""); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "" {
		t.Fatalf("after a whole log: %q", got)
	}
}
