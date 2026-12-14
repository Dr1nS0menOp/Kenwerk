// SPDX-License-Identifier: Apache-2.0

package publishing

import (
	"context"
	"math"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/pages"
)

// The twin step of a run (PUB-514): before its pages are written, the twins of the pages it
// releases for the first time are made, with no version, so a link from an early batch resolves.
// A run in batches makes them in batches too, each its own transaction, so no transaction makes
// every twin of a large run (spec 122, M5).

// twinStep is how far the twin step of a run has come in this job.
type twinStep struct {
	// made are the twins the run made, also those of an earlier job or attempt it resumes.
	made map[uuid.UUID]uuid.UUID
	// after is the last page the step looked at, nil before the first: by its place in the run
	// and then its id, as a run of one page keeps place 0 and two pages may share a place.
	after *twinCursor
	done  bool
}

// twinCursor is a page of a run by its place and then its draft page. A job that hands the run
// over passes it on, so a page that gets no twin is looked at once, not by every job again.
type twinCursor struct {
	Ord   int       `json:"ord"`
	Draft uuid.UUID `json:"draft"`
}

// start is where the next batch of the step begins: before every page when none was looked at.
func (t *twinStep) start() twinCursor {
	if t.after == nil {
		return twinCursor{Ord: math.MinInt32}
	}
	return *t.after
}

// makeTwins makes the next twins of a run, up to limit pages (0 for all), parents first: nobody
// but the releaser sees them until their batch lands (PUB-514).
func (s *Service) makeTwins(ctx context.Context, tx pgx.Tx, c identity.Caller, st batchState, r runRow, step *twinStep, limit int) error {
	if err := step.loadMade(ctx, tx, r.id); err != nil {
		return err
	}
	if limit <= 0 {
		limit = s.limits.MaxPages + 1
	}
	type waiting struct {
		draft uuid.UUID
		ord   int
	}
	from := step.start()
	rows, err := tx.Query(ctx, `SELECT draft_page_id, ord FROM release_run_pages
		WHERE run_id = $1 AND action = $2 AND twin_page_id IS NULL
			AND (ord, draft_page_id) > ($3, $4) ORDER BY ord, draft_page_id LIMIT $5`,
		r.id, actionMake, from.Ord, from.Draft, limit)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (waiting, error) {
		var w waiting
		err := row.Scan(&w.draft, &w.ord)
		return w, err
	})
	if err != nil {
		return err
	}
	step.done = len(list) < limit
	if len(list) > 0 {
		last := list[len(list)-1]
		step.after = &twinCursor{Ord: last.ord, Draft: last.draft}
	}
	drafts := make([]uuid.UUID, 0, len(list))
	for _, w := range list {
		drafts = append(drafts, w.draft)
	}
	if s.limits.PageByPage {
		err = s.makeTwinsOneByOne(ctx, tx, c, st, r, drafts, step.made)
	} else {
		err = s.makeTwinSet(ctx, tx, c, st, r, drafts, step.made)
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE release_runs SET heartbeat_at = now() WHERE id = $1", r.id)
	return err
}

// loadMade reads the twins the run made already, once per job.
func (t *twinStep) loadMade(ctx context.Context, tx pgx.Tx, runID uuid.UUID) error {
	if t.made != nil {
		return nil
	}
	made, err := madeTwins(ctx, tx, runID)
	t.made = made
	return err
}

// madeTwins reads the twins a run made already.
func madeTwins(ctx context.Context, tx pgx.Tx, runID uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT draft_page_id, twin_page_id FROM release_run_pages
		WHERE run_id = $1 AND action = $2 AND twin_page_id IS NOT NULL`, runID, actionMake)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]uuid.UUID{}
	for rows.Next() {
		var draft, twin uuid.UUID
		if err := rows.Scan(&draft, &twin); err != nil {
			return nil, err
		}
		out[draft] = twin
	}
	return out, rows.Err()
}

// makeTwinsOneByOne makes twins one after another, as runs did before spec 122.
func (s *Service) makeTwinsOneByOne(ctx context.Context, tx pgx.Tx, c identity.Caller, st batchState, r runRow, drafts []uuid.UUID,
	made map[uuid.UUID]uuid.UUID) error {
	for _, draft := range drafts {
		src, err := pages.SourceForRelease(ctx, tx, draft)
		if apperr.IsNotFound(err) {
			continue // gone since the preview: skipped when its batch comes
		}
		if err != nil {
			return err
		}
		known, err := twinsOf(ctx, tx, st.pair.ID, append(slices.Clone(src.Ancestors), src.ID))
		if err != nil {
			return err
		}
		place, ok := twinPlace(src, st, known, made)
		if !ok {
			continue
		}
		twin, err := s.makeTwin(ctx, tx, c, st.pair, st.published.ID, place.Parent, src.Page)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE release_run_pages SET twin_page_id = $3 WHERE run_id = $1 AND draft_page_id = $2", r.id, src.ID, twin.ID); err != nil {
			return err
		}
		made[src.ID] = twin.ID
	}
	return nil
}

// twinPlace is where the twin of a page goes, or false when it gets none now: gone or moved away
// since the preview, or the home page, paired since the link.
func twinPlace(src pages.ReleaseSource, st batchState, known, made map[uuid.UUID]uuid.UUID) (placement, bool) {
	if src.SpaceID != st.pair.Draft || src.Status != pages.StatusPublished {
		return placement{}, false
	}
	if _, ok := known[src.ID]; ok {
		return placement{}, false
	}
	// A twin the run made goes before a pair: placeTwin looks up the ancestors only, so only
	// they are taken, not every twin of a large run.
	above := map[uuid.UUID]uuid.UUID{}
	for _, a := range src.Ancestors {
		if twin, ok := made[a]; ok {
			above[a] = twin
		} else if twin, ok := known[a]; ok {
			above[a] = twin
		}
	}
	return placeTwin(src.Ancestors, above), true
}

// makeTwinSet makes the twins of a set of pages together, in the order of the run, as
// makeTwinsOneByOne makes them one after another.
func (s *Service) makeTwinSet(ctx context.Context, tx pgx.Tx, c identity.Caller, st batchState, r runRow, drafts []uuid.UUID,
	made map[uuid.UUID]uuid.UUID) error {
	sources, err := pages.SourcesForRelease(ctx, tx, drafts)
	if err != nil {
		return err
	}
	var named []uuid.UUID
	for _, draft := range drafts {
		if src, ok := sources[draft]; ok {
			named = append(append(named, src.Ancestors...), src.ID)
		}
	}
	// The twin step writes no page pair, so one read serves every page of the set.
	paired, err := twinsOf(ctx, tx, st.pair.ID, named)
	if err != nil {
		return err
	}
	var list []pages.NewTwin
	var withTwin []uuid.UUID
	for _, draft := range drafts {
		src, ok := sources[draft]
		if !ok {
			continue // gone since the preview: skipped when its batch comes
		}
		known := map[uuid.UUID]uuid.UUID{}
		for _, id := range append(slices.Clone(src.Ancestors), src.ID) {
			if twin, ok := paired[id]; ok {
				known[id] = twin
			}
		}
		place, ok := twinPlace(src, st, known, made)
		if !ok {
			continue
		}
		t := pages.NewTwin{ID: ids.New(), Parent: place.Parent, Src: src.Page}
		list, withTwin = append(list, t), append(withTwin, draft)
		made[draft] = t.ID
	}
	if len(list) == 0 {
		return nil
	}
	if err := s.pages.MakeTwins(ctx, tx, c, st.published.ID, list); err != nil {
		return err
	}
	twinIDs := make([]uuid.UUID, 0, len(list))
	for _, t := range list {
		twinIDs = append(twinIDs, t.ID)
	}
	// A twin a run of the system makes is answered for by the person who made the pair (D41).
	if c.System != "" {
		if err := pages.SetTwinOwners(ctx, tx, twinIDs, st.pair.CreatedBy); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE release_run_pages rp SET twin_page_id = k.twin FROM unnest($2::uuid[], $3::uuid[]) AS k(draft, twin)
		WHERE rp.run_id = $1 AND rp.draft_page_id = k.draft`, r.id, withTwin, twinIDs)
	return err
}
