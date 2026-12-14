// SPDX-License-Identifier: Apache-2.0

package feed

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// The window of "recent" (spec 122, M3, D4). Stress test 3 showed PostgreSQL leave the
// newest-first walk for a read of every visible version: 2.8 s for a member and 4.7 s for a
// watcher, on 191,709 versions. So the feed reads the newest firstWindow versions only, and
// when they cannot settle the first items of the feed it reads widenFactor times as many, and
// then every version, which is the query of before.
const (
	firstWindow = 2000
	widenFactor = 10
	// boundedSteps are the steps that read a window. The step after them reads every version.
	boundedSteps = 2
)

// windowFloorSQL is the creation time of the oldest version in a window of $2 versions, no
// newer than the cursor. It has no row when fewer than $2 versions exist, so the window holds
// them all.
const windowFloorSQL = `SELECT created_at FROM page_versions
	WHERE created_at <= COALESCE($1::timestamptz, 'infinity') ORDER BY created_at DESC OFFSET $2::bigint - 1 LIMIT 1`

// readOnce is what a step reads with: a connection of the pool, or the transaction of a step.
type readOnce interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// walkRecent gives the items of "recent" and the step that gave them: 1 for the first
// window, boundedSteps+1 for the read without a window (lastStepSQL). The rows are those of one
// statement, never a mix of two, and are the rows changesSQL gives (see settled). Asked for no
// items, it reads nothing.
func (s *Service) walkRecent(ctx context.Context, a changesArgs) ([]Item, int, error) {
	if a.Limit < 1 {
		return nil, 0, nil
	}
	if a.Space != nil {
		fits, err := s.fitsWindow(ctx, a)
		if err != nil {
			return nil, 0, err
		}
		if fits {
			return s.readLastStep(ctx, a)
		}
	}
	window := s.window
	for step := 1; step <= boundedSteps; step++ {
		items, done, err := s.boundedStep(ctx, a, window)
		if err != nil {
			return nil, step, err
		}
		if done {
			return items, step, nil
		}
		if len(items)*widenFactor < a.Limit {
			// A window widenFactor times as wide holds about that many times these items, too
			// few for a page: the reader would pay for it, and then for the last step as well.
			break
		}
		window *= widenFactor
	}
	return s.readLastStep(ctx, a)
}

// readLastStep reads the feed without a window: the answer in one statement, however the
// windows would have settled.
func (s *Service) readLastStep(ctx context.Context, a changesArgs) ([]Item, int, error) {
	query, err := s.lastStepSQL(ctx, a)
	if err != nil {
		return nil, boundedSteps + 1, err
	}
	items, err := s.collect(ctx, query, a.list()...)
	return items, boundedSteps + 1, err
}

// lastStepSQL is the query of the step that reads without a window. A feed of one space reads
// the pages of that space, and so does a feed of every space for a reader who sees no more
// pages than a window has versions: both cost what a window does, and do not depend on how many
// versions other readers' pages wrote. Any other feed reads every version: the reader may see
// pages anywhere, and which of them wrote the newest versions only the versions say.
func (s *Service) lastStepSQL(ctx context.Context, a changesArgs) (string, error) {
	if a.Space != nil {
		return pagesChangesSQL, nil
	}
	fits, err := s.fitsWindow(ctx, a)
	if err != nil {
		return "", err
	}
	if fits {
		return pagesChangesSQL, nil
	}
	return changesSQL, nil
}

// fitsWindow says whether the spaces a feed asks about hold no more pages than a window has
// versions. The read of such a feed by its pages costs no more than a window, and answers
// whole, where the window of the newest versions may hold nothing of what the reader sees
// (spec 122, D14).
func (s *Service) fitsWindow(ctx context.Context, a changesArgs) (bool, error) {
	var pages int
	if err := s.pool.QueryRow(ctx, pagesOfReaderSQL, a.UserID, a.Space, a.Spaces, s.window+1).Scan(&pages); err != nil {
		return false, err
	}
	return pages <= s.window, nil
}

// boundedStep reads the items of one window and says whether they are the first items of the
// whole feed. Both reads of the step see one snapshot: a purge between them would lower the end
// of the window, and settle a step on items that were not the first (spec 122, D13). A purge
// shows in the next step instead, which reads anew.
func (s *Service) boundedStep(ctx context.Context, a changesArgs, window int) ([]Item, bool, error) {
	var items []Item
	var done bool
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		if items, err = collectFrom(ctx, tx, boundedChangesSQL, append(a.list(), window)...); err != nil {
			return err
		}
		if s.betweenReads != nil {
			s.betweenReads(ctx)
		}
		done, err = settled(ctx, tx, a, items, window)
		return err
	})
	return items, done, err
}

// settled says whether the items of a window are the first items of the whole feed, for a
// page of at least one item (walkRecent gives none for less).
//
// Every version newer than the oldest of the window is in it, and the items of a release
// run are not read from the window at all, so every item newer than the oldest version is
// there. The window cuts versions of one moment apart arbitrarily, so an item at that moment
// settles nothing. The items are the whole feed when the window holds every version, or when
// they fill the page and the last one is newer than the oldest version: whatever the whole
// feed would put before that last item is then in the window.
func settled(ctx context.Context, q readOnce, a changesArgs, items []Item, window int) (bool, error) {
	var floor time.Time
	err := q.QueryRow(ctx, windowFloorSQL, a.Before, window).Scan(&floor)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return len(items) == a.Limit && items[len(items)-1].At.After(floor), nil
}
