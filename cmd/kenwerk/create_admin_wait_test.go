// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/db"
)

// create-admin right after an installation meets a database that the backup service is still
// migrating, where the application role has no rights yet. It says to wait (wave FX54).
func TestCreateAdminSaysToWaitWhileTheBackupServiceMigrates(t *testing.T) {
	ownerAddr := commandEnv(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, ownerAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	role := "dfl_app_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if _, err := pool.Exec(ctx, "CREATE ROLE "+role+" LOGIN PASSWORD 'app'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DROP ROLE "+role); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(ownerAddr)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, "app")
	t.Setenv("KENWERK_DATABASE_URL", u.String())
	t.Setenv("KENWERK_MIGRATE_ON_START", "false")

	var out, errOut bytes.Buffer
	if code := run([]string{"user", "create-admin", "--email", "first@example.com", "--name", "First"},
		strings.NewReader("correct horse battery staple\n"), &out, &errOut); code == 0 {
		t.Fatal("create-admin went on without rights on the tables")
	}
	if got := errOut.String(); !strings.Contains(got, "wait until the backup service") || strings.Contains(got, "permission denied") {
		t.Fatalf("the refusal does not say to wait: %q", got)
	}
}
