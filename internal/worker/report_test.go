// SPDX-License-Identifier: Apache-2.0

package worker_test

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/testutil"
	"github.com/kenwerk/kenwerk/internal/worker"
)

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// mustBeat writes the row of r, and fails the test when it cannot.
func mustBeat(t *testing.T, pool *pgxpool.Pool, r worker.Report) {
	t.Helper()
	if _, err := worker.Beat(context.Background(), pool, r); err != nil {
		t.Fatal(err)
	}
}

// mustRecord notes an events check for the worker id, and fails the test when it cannot.
func mustRecord(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, breach string) {
	t.Helper()
	if err := worker.RecordEventsCheck(context.Background(), pool, id, breach); err != nil {
		t.Fatal(err)
	}
}

// appPool makes an application role with the rights GrantApp gives it, and connects as it.
func appPool(t *testing.T, tdb testutil.TestDB) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	role := "dfl_app_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	exec(t, tdb.Pool, "CREATE ROLE "+role+" LOGIN PASSWORD 'app'")
	t.Cleanup(func() {
		_, _ = tdb.Pool.Exec(context.Background(), "DROP OWNED BY "+role)
		_, _ = tdb.Pool.Exec(context.Background(), "DROP ROLE "+role)
	})
	if err := db.GrantApp(ctx, tdb.Pool, role); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(tdb.URL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, "app")
	pool, err := db.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func report() worker.Report {
	return worker.Report{ID: uuid.New(), Platform: worker.PlatformCompose, Version: "test", MaxMigration: 97,
		LogLevel: "info", KeyFingerprint: "0123456789abcdef",
		Capabilities: worker.CapabilitiesOf(worker.Holdings{Owner: true, Key: true}),
		Targets:      []worker.Target{{Name: "local", Kind: "folder", FreeBytes: 10, TotalBytes: 100}}}
}

// A compromised app process must not make the console offer what no worker can do, nor hide a
// worker: the application role may read the rows, never write one (spec 118, D3).
func TestTheApplicationRoleCannotWriteAWorkerRow(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	app := appPool(t, tdb)
	ctx := context.Background()
	if _, err := worker.Beat(ctx, app, report()); err == nil {
		t.Fatal("the application role wrote a worker row")
	}
	r := report()
	if _, err := worker.Beat(ctx, tdb.Pool, r); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"UPDATE ops.workers SET capabilities = '{restore}'",
		"DELETE FROM ops.workers",
		"TRUNCATE ops.workers",
	} {
		if _, err := app.Exec(ctx, sql); err == nil {
			t.Errorf("the application role may: %s", sql)
		}
	}
	list, err := worker.List(ctx, app)
	if err != nil || len(list) != 1 || list[0].ID != r.ID.String() {
		t.Fatalf("the application role reads the workers: %+v %v", list, err)
	}
}

// Every time that matters comes from the database, never the worker's clock (CSL-905): the row
// says when it was seen by the database, and a worker is live by that clock.
func TestTheBeatUsesTheDatabaseClock(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	ctx := context.Background()
	r := report()
	now, err := worker.Beat(ctx, tdb.Pool, r)
	if err != nil {
		t.Fatal(err)
	}
	var dbNow time.Time
	if err := tdb.Pool.QueryRow(ctx, "SELECT now()").Scan(&dbNow); err != nil {
		t.Fatal(err)
	}
	if d := dbNow.Sub(now); d < 0 || d > time.Minute {
		t.Fatalf("the beat gave %s, the database says %s", now, dbNow)
	}
	exec(t, tdb.Pool, "UPDATE ops.workers SET seen_at = now() - interval '121 seconds'")
	list, err := worker.List(ctx, tdb.Pool)
	if err != nil || len(list) != 1 || list[0].Live {
		t.Fatalf("a worker silent for over two minutes counts as live: %+v %v", list, err)
	}
	if _, err := worker.Beat(ctx, tdb.Pool, r); err != nil {
		t.Fatal(err)
	}
	if list, _ = worker.List(ctx, tdb.Pool); !list[0].Live {
		t.Fatal("a worker that just beat is not live")
	}
}

// A worker that went away is forgotten after a week by the beat of another; its own beat keeps
// it. The settings are written once and kept by later beats.
func TestARowOfAWeekIsRemovedAndSettingsAreKept(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	ctx := context.Background()
	gone, stays := report(), report()
	gone.Settings = []worker.Setting{{Name: "BACKUP_KEEP", Value: "42", Source: "default"}}
	mustBeat(t, tdb.Pool, gone)
	mustBeat(t, tdb.Pool, stays)
	exec(t, tdb.Pool, "UPDATE ops.workers SET seen_at = now() - interval '6 days 23 hours' WHERE id = $1", gone.ID)
	mustBeat(t, tdb.Pool, stays)
	if list, _ := worker.List(ctx, tdb.Pool); len(list) != 2 {
		t.Fatalf("a row younger than a week was removed: %d", len(list))
	}
	gone.Settings = nil
	exec(t, tdb.Pool, "UPDATE ops.workers SET seen_at = now() - interval '7 days 1 minute' WHERE id = $1", gone.ID)
	mustBeat(t, tdb.Pool, stays)
	list, err := worker.List(ctx, tdb.Pool)
	if err != nil || len(list) != 1 || list[0].ID != stays.ID.String() {
		t.Fatalf("the row of a week was kept: %+v %v", list, err)
	}
	stays.Settings = []worker.Setting{{Name: "BACKUP_KEEP", Value: "7", Source: "environment"}}
	mustBeat(t, tdb.Pool, stays)
	stays.Settings = nil
	mustBeat(t, tdb.Pool, stays)
	var kept string
	if err := tdb.Pool.QueryRow(ctx, "SELECT settings::text FROM ops.workers WHERE id = $1", stays.ID).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(kept, `"7"`) {
		t.Fatalf("a later beat lost the settings: %s", kept)
	}
	if err := worker.Leave(ctx, tdb.Pool, stays.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := worker.List(ctx, tdb.Pool); len(list) != 0 {
		t.Fatal("a worker that left kept its row")
	}
}

// What a worker says is bounded by the table: a platform it does not know, a fingerprint that is
// no fingerprint, or a level that is no level is refused; a long problem is cut to one line.
func TestTheRowRefusesWhatIsNoReport(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	ctx := context.Background()
	for name, change := range map[string]func(*worker.Report){
		"platform":    func(r *worker.Report) { r.Platform = "windows" },
		"fingerprint": func(r *worker.Report) { r.KeyFingerprint = "not hex at all!!" },
		"level":       func(r *worker.Report) { r.LogLevel = "loud" },
	} {
		r := report()
		change(&r)
		if _, err := worker.Beat(ctx, tdb.Pool, r); err == nil {
			t.Errorf("a report with a wrong %s was written", name)
		}
	}
	r := report()
	r.Problem = "first line\nsecond\tline " + strings.Repeat("x", 400)
	if _, err := worker.Beat(ctx, tdb.Pool, r); err != nil {
		t.Fatal(err)
	}
	list, err := worker.List(ctx, tdb.Pool)
	if err != nil {
		t.Fatal(err)
	}
	if p := list[0].Problem; strings.ContainsAny(p, "\n\t") || len([]rune(p)) != 300 {
		t.Fatalf("the problem was not cut to one line of 300: %q", p)
	}
}

// The events check is noted with the rule it found broken, and the newest check wins.
func TestTheNewestEventsCheckIsRead(t *testing.T) {
	tdb := testutil.InstalledDatabase(t)
	ctx := context.Background()
	at, breach, err := worker.LatestEventsCheck(ctx, tdb.Pool)
	if err != nil || !at.IsZero() || breach != "" {
		t.Fatalf("before any check: %s %q %v", at, breach, err)
	}
	a, b := report(), report()
	mustBeat(t, tdb.Pool, a)
	mustBeat(t, tdb.Pool, b)
	mustRecord(t, tdb.Pool, a.ID, "L1: a gap at 12")
	exec(t, tdb.Pool, "UPDATE ops.workers SET events_checked_at = now() - interval '1 hour' WHERE id = $1", a.ID)
	mustRecord(t, tdb.Pool, b.ID, "")
	if _, breach, _ = worker.LatestEventsCheck(ctx, tdb.Pool); breach != "" {
		t.Fatalf("an older breach outweighs a newer check that held: %q", breach)
	}
	mustRecord(t, tdb.Pool, a.ID, "L1: a gap at 12")
	if _, breach, _ = worker.LatestEventsCheck(ctx, tdb.Pool); breach != "L1: a gap at 12" {
		t.Fatalf("the newest breach: %q", breach)
	}
}

// A newer worker on a database whose migrations of this release wait has no table for its row
// yet; it goes on without one (spec 118, rolling upgrades).
func TestANewerWorkerOnAnOlderDatabaseGoesOn(t *testing.T) {
	tdb := testutil.EmptyDatabase(t)
	_, err := worker.Beat(context.Background(), tdb.Pool, report())
	if !worker.IsMissingTable(err) {
		t.Fatalf("a beat without the table: %v", err)
	}
}

// The platform: named outright, or found in the environment; a wrong name stops the start.
func TestThePlatformIsNamedOrFound(t *testing.T) {
	env := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	none := func(string) bool { return false }
	docker := func(p string) bool { return p == "/.dockerenv" }
	cases := []struct {
		env    map[string]string
		exists func(string) bool
		want   string
	}{
		{map[string]string{worker.EnvPlatform: "systemd", "KUBERNETES_SERVICE_HOST": "10.0.0.1"}, docker, worker.PlatformSystemd},
		{map[string]string{"KUBERNETES_SERVICE_HOST": "10.0.0.1", "INVOCATION_ID": "x"}, docker, worker.PlatformKubernetes},
		{map[string]string{"INVOCATION_ID": "abc"}, docker, worker.PlatformSystemd},
		{map[string]string{}, docker, worker.PlatformCompose},
		{map[string]string{worker.EnvPlatform: ""}, none, worker.PlatformUnknown},
	}
	for _, c := range cases {
		got, err := worker.DetectPlatform(env(c.env), c.exists)
		if err != nil || got != c.want {
			t.Errorf("%v: %q %v, want %q", c.env, got, err, c.want)
		}
	}
	if _, err := worker.DetectPlatform(env(map[string]string{worker.EnvPlatform: "windows"}), none); err == nil {
		t.Fatal("a platform that is none was taken")
	}
}

// Capabilities follow what the worker holds: without the backup key no backup, restore or
// checkpoint (CSL-433, CSL-904); without the owner nothing that needs it.
func TestCapabilitiesFollowWhatTheWorkerHolds(t *testing.T) {
	cases := []struct {
		h    worker.Holdings
		want string
	}{
		{worker.Holdings{}, "events_check"},
		{worker.Holdings{Key: true}, "events_check"},
		{worker.Holdings{Owner: true}, "events_check migrate"},
		{worker.Holdings{Owner: true, Key: true}, "backup checkpoint events_check migrate restore"},
	}
	for _, c := range cases {
		if got := strings.Join(worker.CapabilitiesOf(c.h), " "); got != c.want {
			t.Errorf("%+v: %q, want %q", c.h, got, c.want)
		}
	}
}

// A restore puts the backup's master.key back into the data folder. Where the key comes from
// elsewhere, such as a Kubernetes Secret, the worker cannot restore, so it does not offer to; it
// still backs up and signs (spec 120, D11).
func TestNoRestoreWhereTheKeyIsNotInTheDataFolder(t *testing.T) {
	h := worker.Holdings{Owner: true, Key: true, MasterKeyElsewhere: true}
	if got := strings.Join(worker.CapabilitiesOf(h), " "); got != "backup checkpoint events_check migrate" {
		t.Fatalf("a worker whose key lives in a Secret can: %q", got)
	}
}

// The sentence about a missing key says what to do on the worker's own platform: the script of
// Compose exists only beside compose.yaml (spec 120, D14).
func TestTheMissingKeySentenceNamesThePlatform(t *testing.T) {
	f := worker.Folders{Target: t.TempDir(), Key: filepath.Join(t.TempDir(), "backup.key")}
	for platform, want := range map[string]string{
		worker.PlatformCompose:    "scripts/setup-secrets.sh",
		worker.PlatformUnknown:    "scripts/setup-secrets.sh",
		worker.PlatformKubernetes: "backup-key",
		worker.PlatformSystemd:    "/etc/kenwerk/worker.env",
	} {
		got := worker.SetupProblem(f, platform)
		if !strings.HasPrefix(got, "no backup key") || !strings.Contains(got, want) {
			t.Errorf("%s: %q does not name %q", platform, got, want)
		}
		if platform != worker.PlatformCompose && platform != worker.PlatformUnknown && strings.Contains(got, "setup-secrets") {
			t.Errorf("%s is told to run the script of Compose: %q", platform, got)
		}
	}
}
