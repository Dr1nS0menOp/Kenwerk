// SPDX-License-Identifier: Apache-2.0

package feed

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// The window of "recent" (spec 122, M3, D4). Stress test 3 showed PostgreSQL leave the
// newest-first walk for a read of every visible version: 2.8 s for a member and 4.7 s for
// a watcher, on 191,709 versions. So the feed reads the newest firstWindow versions only,
// and when they cannot settle the first items of the feed it reads widenFactor times as
// many, and then every version, which is the query of before.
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

// walkRecent gives the items of "recent" and the step that gave them: 1 for the first
// window, boundedSteps+1 for a read of every version. The rows are those of one statement,
// never a mix of two, and are the rows changesSQL gives (see settled).
func (s *Service) walkRecent(ctx context.Context, a changesArgs) ([]Item, int, error) {
	window := s.window
	for step := 1; step <= boundedSteps; step++ {
		items, err := s.collect(ctx, boundedChangesSQL, append(a.list(), window)...)
		if err != nil {
			return nil, step, err
		}
		done, err := s.settled(ctx, a, items, window)
		if err != nil {
			return nil, step, err
		}
		if done {
			return items, step, nil
		}
		window *= widenFactor
	}
	items, err := s.collect(ctx, changesSQL, a.list()...)
	return items, boundedSteps + 1, err
}

// settled says whether the items of a window are the first items of the whole feed.
//
// Every version newer than the oldest of the window is in it, and the items of a release
// run are not read from the window at all, so every item newer than the oldest version is
// there. The window cuts versions of one moment apart arbitrarily, so an item at that moment
// settles nothing. The items are the whole feed when the window holds every version, or when
// they fill the page and the last one is newer than the oldest version: whatever the whole
// feed would put before that last item is then in the window.
func (s *Service) settled(ctx context.Context, a changesArgs, items []Item, window int) (bool, error) {
	var floor time.Time
	err := s.pool.QueryRow(ctx, windowFloorSQL, a.Before, window).Scan(&floor)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return len(items) == a.Limit && items[len(items)-1].At.After(floor), nil
}
