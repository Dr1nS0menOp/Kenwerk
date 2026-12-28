// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
)

// TendOptions are what the backup service migrates with (spec 070).
type TendOptions struct {
	// AppRole is the application role, which gets its rights after each migration.
	AppRole string
	// BackupMaxAge is how old the last noted backup may be before an upgrade; zero switches
	// the check off, as KENWERK_UPGRADE_BACKUP_MAX_AGE=off does.
	BackupMaxAge  time.Duration
	ContractGrace time.Duration
	// LockWait is how long a round waits for the migration lock; zero waits for as long as the
	// context lasts (db.Options.LockWait).
	LockWait time.Duration
	// SetupAtMost is how long the reads before the lock may take, each of them: the state of the
	// database, and what a migration run does before it waits for the lock (db.Options.SetupAtMost).
	// Zero lasts as long as the context.
	SetupAtMost time.Duration
	Log         *slog.Logger
}

// TendReport says how many migrations a round applied.
type TendReport struct {
	Expand   int
	Contract int
}

// TendSchema is what the backup service does every round as the owner of the tables, in
// place of the server (spec 070). With expand migrations pending it runs the backup part of
// the checks before an upgrade, leaves the upgrade marker and migrates; it runs the contract
// migrations once every live node knows them and ran for the grace period, as a server's
// worker did. A refused upgrade is an *UpgradeRefused, and nothing changed.
func TendSchema(ctx context.Context, owner *pgxpool.Pool, migs []db.Migration, o TendOptions) (TendReport, error) {
	var rep TendReport
	st, err := statusWithin(ctx, owner, migs, o.SetupAtMost)
	if err != nil {
		return rep, fmt.Errorf("app: read the state of the database: %w", err)
	}
	if st.PendingExpand > 0 {
		// The check runs under the migration lock: before it, a worker that starts while a node
		// migrates a fresh database sees a half-made schema and takes it for an upgrade.
		check := func(ctx context.Context, conn db.Conn) error {
			return CheckBackupBeforeMigrating(ctx, conn, migs, o.BackupMaxAge, BackupRequired, o.Log)
		}
		if rep.Expand, err = migrateAsOwner(ctx, owner, migs, o.expandOptions(check), o.AppRole); err != nil {
			return rep, err
		}
	} else if err := giveMissedRights(ctx, owner, o); err != nil {
		return rep, err
	}
	pending, due, err := contractDueWithin(ctx, owner, migs, o)
	if err != nil || !due {
		return rep, err
	}
	if rep.Contract, err = migrateAsOwner(ctx, owner, migs, o.contractOptions(), o.AppRole); err != nil {
		return rep, err
	}
	return rep, recordContracts(ctx, owner, "backup", pending)
}

// giveMissedRights gives the application role the rights that an earlier run left out when it
// stopped between its last migration and the grants. With nothing left to migrate, no later
// round would give them, and the server would wait for them for ever.
func giveMissedRights(ctx context.Context, owner *pgxpool.Pool, o TendOptions) error {
	if o.AppRole == "" {
		return nil
	}
	ctx, cancel := limited(ctx, o.SetupAtMost)
	defer cancel()
	lacks, err := db.LacksRights(ctx, owner, o.AppRole)
	if err != nil || !lacks {
		return err
	}
	return db.GrantApp(ctx, owner, o.AppRole)
}

// expandOptions are what the expand migrations run with: the check before the upgrade, and the
// limits on the wait for the lock and on the steps before it.
func (o TendOptions) expandOptions(check func(ctx context.Context, conn db.Conn) error) db.Options {
	return db.Options{Log: o.Log, Check: check, LockWait: o.LockWait, SetupAtMost: o.SetupAtMost}
}

// contractOptions are what the contract migrations run with: no check, because they are not an
// upgrade of the schema nodes still use, but the same limits.
func (o TendOptions) contractOptions() db.Options {
	return db.Options{IncludeContract: true, Log: o.Log, LockWait: o.LockWait, SetupAtMost: o.SetupAtMost}
}

// limited is ctx ended by limit; without a limit it is ctx itself.
func limited(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	if limit <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, limit)
}

// statusWithin reads the state of the database in at most limit.
func statusWithin(ctx context.Context, owner *pgxpool.Pool, migs []db.Migration, limit time.Duration) (db.SchemaStatus, error) {
	ctx, cancel := limited(ctx, limit)
	defer cancel()
	return db.Status(ctx, owner, migs)
}

// contractDueWithin asks what contract migrations are due in at most o.SetupAtMost.
func contractDueWithin(ctx context.Context, owner *pgxpool.Pool, migs []db.Migration, o TendOptions) ([]db.Migration, bool, error) {
	ctx, cancel := limited(ctx, o.SetupAtMost)
	defer cancel()
	return contractDue(ctx, owner, migs, o.ContractGrace)
}

// migrateAsOwner applies migrations, sets the session defaults again, and gives the
// application role its rights, as a node that migrates does. It returns how many it applied.
func migrateAsOwner(ctx context.Context, owner *pgxpool.Pool, migs []db.Migration, opts db.Options, appRole string) (int, error) {
	ran, err := db.Migrate(ctx, owner, migs, opts)
	if err != nil {
		return 0, err
	}
	// A database restored into a fresh one lost what 0050 set, though it is recorded.
	if err := db.ApplySessionSettings(ctx, owner); err != nil {
		return 0, err
	}
	if appRole == "" {
		return len(ran.Applied), nil
	}
	return len(ran.Applied), db.GrantApp(ctx, owner, appRole)
}
