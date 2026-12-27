// SPDX-License-Identifier: Apache-2.0

// Package testutil gives every integration test its own fresh database.
package testutil

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
)

// EnvDatabaseURL must point to a PostgreSQL role that may create databases.
const EnvDatabaseURL = "KENWERK_TEST_DATABASE_URL"

// TestDB is a throw-away database.
type TestDB struct {
	Pool *pgxpool.Pool
	URL  string
}

// AllExperimentalOn is the stored value that turns every experimental part on (spec 069), but
// the one in ExperimentalOffInTests. It is written out here because the features package, which
// owns the names, sits above this one; a test in features keeps the two equal.
const AllExperimentalOn = `{"on": ["ai", "automation", "bundles", "console_restore", "databases", "guided_templates", "header_footer", "nextcloud", "publishing", "rule_cards", "security_overview", "suggest_mode", "whiteboards"]}`

// ExperimentalOffInTests is the one part the test database leaves off: the virus scanner holds
// every new file until a scanner passes it, which would change every other suite that uploads.
// Its own tests turn it on, with a scanner (spec 111).
const ExperimentalOffInTests = "virus_scanner"

// Database creates a migrated database with every experimental part on, and drops it
// after the test. The suites test each part itself, so they start with it on; the
// switch itself is tested on InstalledDatabase. The test is skipped when
// KENWERK_TEST_DATABASE_URL is not set.
func Database(t testing.TB) TestDB {
	t.Helper()
	tdb := InstalledDatabase(t)
	if _, err := tdb.Pool.Exec(context.Background(), `INSERT INTO settings (key, value) VALUES ('experimental', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, AllExperimentalOn); err != nil {
		t.Fatal(err)
	}
	return tdb
}

// InstalledDatabase creates an empty, migrated database exactly as a new installation
// starts, and drops it after the test. In a package whose TestMain runs MainWithTemplate it
// is a copy of a database this test binary migrated once.
func InstalledDatabase(t testing.TB) TestDB {
	t.Helper()
	if migrated.wanted {
		return cloneMigrated(t)
	}
	tdb := EmptyDatabase(t)
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(context.Background(), tdb.Pool, migs, db.Options{}); err != nil {
		t.Fatal(err)
	}
	return tdb
}

// EmptyDatabase is Database without migrations.
func EmptyDatabase(t testing.TB) TestDB {
	t.Helper()
	return createDatabase(t, "")
}

// createDatabase creates a database for the test, as a copy of template when one is named,
// and drops it after the test.
func createDatabase(t testing.TB, template string) TestDB {
	t.Helper()
	base := os.Getenv(EnvDatabaseURL)
	if base == "" {
		t.Skipf("%s not set; skipping integration test", EnvDatabaseURL)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect to test server: %v", err)
	}
	name := randomName("dfl_test_")
	ident := pgx.Identifier{name}.Sanitize()
	create := "CREATE DATABASE " + ident
	if template != "" {
		create += " TEMPLATE " + pgx.Identifier{template}.Sanitize()
	}
	if _, err := admin.Exec(ctx, create); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+ident+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	if template != "" {
		if err := copyDatabaseSettings(ctx, admin, template, name); err != nil {
			t.Fatal(err)
		}
	}

	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("%s must be a URL: %v", EnvDatabaseURL, err)
	}
	u.Path = "/" + name
	pool, err := db.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	// Cleanups run last first, so the pool closes before its database is dropped.
	t.Cleanup(pool.Close)
	return TestDB{Pool: pool, URL: u.String()}
}
