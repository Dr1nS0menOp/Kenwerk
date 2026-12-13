// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"fmt"
)

// installUnfinishedNote is the comment on schema_migrations from the start of the first
// migration run of a database until that run ends well. A first run that fails partway leaves
// a database with some tables and a few migrations recorded; without the note the next start
// would take it for an installation to upgrade, ask for a backup of nothing, and use up the one
// upgrade that goes on without one (ADR-042). It is a comment on a table that exists in every
// release, so it needs no migration, and an installation made before it carries none.
const installUnfinishedNote = "kenwerk: the first migration run has not finished"

// noteInstallUnfinished tells whether the install this run belongs to is unfinished, and starts
// the note when this run is the first on the database (nothing applied yet). Run it under the
// migration lock.
func noteInstallUnfinished(ctx context.Context, q Querier, nothingApplied bool) (bool, error) {
	if nothingApplied {
		// The text is a constant of this file, never input: COMMENT takes no parameters.
		if _, err := q.Exec(ctx, fmt.Sprintf("COMMENT ON TABLE schema_migrations IS '%s'", installUnfinishedNote)); err != nil {
			return false, fmt.Errorf("db: note the unfinished install: %w", err)
		}
		return true, nil
	}
	return installUnfinished(ctx, q)
}

// noteInstallFinished takes the note away once a run has applied everything it was to apply.
func noteInstallFinished(ctx context.Context, q Querier) error {
	if _, err := q.Exec(ctx, "COMMENT ON TABLE schema_migrations IS NULL"); err != nil {
		return fmt.Errorf("db: note the finished install: %w", err)
	}
	return nil
}

// installUnfinished reads whether the first migration run of the database did not finish. The
// table schema_migrations must exist.
func installUnfinished(ctx context.Context, q Querier) (bool, error) {
	var unfinished bool
	err := q.QueryRow(ctx, "SELECT coalesce(obj_description('schema_migrations'::regclass, 'pg_class'), '') = $1",
		installUnfinishedNote).Scan(&unfinished)
	return unfinished, err
}
