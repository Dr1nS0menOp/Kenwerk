// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
)

// kenwerk migrate asks for a backup before it migrates a database that holds data, as a node
// does, and says how to go on without one (spec 054). The check runs under the migration lock
// since wave FX17, so this keeps it from being lost on the way.
func TestMigrateRefusesAnUpgradeWithoutABackupAndGoesOnWhenToldTo(t *testing.T) {
	url := commandEnv(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	// An installation that was upgraded once without a backup, so the next upgrade needs one,
	// and that meets its newest migration again.
	if err := audit.RecordSealed(ctx, pool, audit.Event{ActorType: audit.ActorSystem, ActorID: "cli",
		Action: app.ActionUpgradeWithoutBackup, ObjectType: "backup", Result: audit.ResultSuccess}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM schema_migrations WHERE version = $1", migs[len(migs)-1].Version); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"migrate"}, strings.NewReader(""), &out, &errOut); code == 0 {
		t.Fatal("migrate went on without a backup")
	}
	if !strings.Contains(errOut.String(), "backup") {
		t.Fatalf("the refusal does not name the backup: %q", errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"migrate", "--without-backup"}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("migrate --without-backup: %d %s", code, errOut.String())
	}
}
