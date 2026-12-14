// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
)

// kenwerk migrate, run in the server's container of compose.yaml, has no owner of the tables and
// says which command works there. The words are those of the upgrade guide.
func TestMigrateWithoutTheOwnerNamesTheCommandThatWorks(t *testing.T) {
	commandEnv(t)
	t.Setenv("KENWERK_MIGRATE_ON_START", "false")
	const works = "docker compose run --rm --entrypoint kenwerk backup migrate"
	for _, args := range [][]string{{"migrate"}, {"migrate", "--without-backup"}} {
		var out, errOut bytes.Buffer
		if code := run(args, strings.NewReader(""), &out, &errOut); code == 0 {
			t.Fatalf("%v succeeded in a process without the owner", args)
		}
		if !strings.Contains(errOut.String(), works) {
			t.Errorf("%v: the hint does not name %q: %q", args, works, errOut.String())
		}
	}
}

// The server of compose.yaml holds only the application role (spec 070). A command that needs
// the owner refuses there in one sentence that names where to run it, instead of trying as
// the application role.
func TestAContainerWithoutTheOwnerSaysWhereToMigrate(t *testing.T) {
	app := "postgres://app@db/kenwerk"
	owner := "postgres://owner@db/kenwerk"
	_, err := ownerURL(config.Config{DatabaseURL: app, MigrateOnStart: false})
	if !errors.Is(err, errNoOwner) || !strings.Contains(err.Error(), "backup migrate") {
		t.Fatalf("a server without the owner: %v", err)
	}
	for name, c := range map[string]config.Config{
		"the old layout":     {DatabaseURL: app, MigrateDatabaseURL: owner, MigrateOnStart: true},
		"the backup service": {DatabaseURL: app, MigrateDatabaseURL: owner, MigrateOnStart: false},
	} {
		if got, err := ownerURL(c); err != nil || got != owner {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	// One role for everything, as in development: it migrates with that role.
	if got, err := ownerURL(config.Config{DatabaseURL: app, MigrateOnStart: true}); err != nil || got != app {
		t.Errorf("a single role: %q %v", got, err)
	}
}
