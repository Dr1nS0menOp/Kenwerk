// SPDX-License-Identifier: Apache-2.0

package sites

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// What a site leaves on disk goes by what is on record, so that nothing of a page that was
// deleted for good stays there, also outside the build that is live.

// siteFolder is what targetFor makes.
var siteFolder = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*-[0-9a-f]{8}$`)

// siteFolders names the folders that are named like one of a site. No other name may go to the
// database: it can be bytes that are no text, and then the database refuses all of them.
func (s *Service) siteFolders() ([]string, error) {
	folders, err := foldersIn(s.options.PublishDir)
	return slices.DeleteFunc(folders, func(name string) bool { return !siteFolder.MatchString(name) }), err
}

// isSite says whether a folder that is named like one of a site is one that a build made. Anything
// else is left alone, such as backup-20260101.
func (s *Service) isSite(name string) (bool, error) {
	_, err := os.Stat(filepath.Join(s.options.PublishDir, name, buildsFolder))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// removeOrphanSites removes the folders of sites made here that are not on record any more: the row
// of a site goes along with its space. It opens no other folder, because one that is not ours may
// refuse that. FindUnknown reports what is left alone.
func (s *Service) removeOrphanSites(ctx context.Context) error {
	if s.options.PublishDir == "" {
		return nil
	}
	folders, err := s.siteFolders()
	if err != nil || len(folders) == 0 {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT folder.name FROM unnest($1::text[]) AS folder (name)
		WHERE EXISTS (SELECT 1 FROM public_folders f WHERE f.mark = right(folder.name, $2))
		AND NOT EXISTS (SELECT 1 FROM public_sites v WHERE v.target = folder.name)`, folders, siteMark)
	if err != nil {
		return err
	}
	gone, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var failed []error
	for _, name := range gone {
		site, err := s.isSite(name)
		if err != nil || !site {
			failed = append(failed, err)
			continue
		}
		s.options.Log.Info("removed the folder of a site that is gone", "folder", name)
		failed = append(failed, os.RemoveAll(filepath.Join(s.options.PublishDir, name)))
	}
	return errors.Join(failed...)
}

// foldersIn names the folders in dir. A dir that is not there has none.
func foldersIn(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// strayBuilds names the folders of builds that are not on record, or that can never go live any
// more. The caller holds the lock on the site and has put its files right. A build is on record
// before its folder is made, so one that is still being written is not among them.
func (s *Service) strayBuilds(ctx context.Context, tx pgx.Tx, v Site) ([]string, error) {
	if s.options.PublishDir == "" {
		return nil, nil
	}
	folders, err := foldersIn(filepath.Join(s.folder(v), buildsFolder))
	if err != nil || len(folders) == 0 {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT number::text FROM public_site_builds WHERE site_id = $1 AND (state IN ('live', 'old')
		OR state = 'building' AND number > $2 AND started_at > now() - $3::interval)`, v.ID, v.LiveBuild, buildAbandoned.String())
	if err != nil {
		return nil, err
	}
	kept, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(folders, func(name string) bool { return slices.Contains(kept, name) }), nil
}

// removeStrayBuilds removes the files that strayBuilds finds. It looks again under a lock of its
// own, after the record was stored: a number that was forgotten may be in use again by then.
func (s *Service) removeStrayBuilds(ctx context.Context, id uuid.UUID) error {
	err := s.withSite(ctx, id, func(tx pgx.Tx, v Site) error {
		strays, err := s.strayBuilds(ctx, tx, v)
		failed := []error{err}
		for _, name := range strays {
			failed = append(failed, os.RemoveAll(filepath.Join(s.folder(v), buildsFolder, name)))
		}
		return errors.Join(failed...)
	})
	if apperr.IsNotFound(err) {
		return nil
	}
	return err
}

// forgetBuilds takes builds off the record that nobody can go back to: all but the last few, and
// each that holds a page or a version that was deleted for good. Their files are strays then.
func forgetBuilds(ctx context.Context, tx pgx.Tx, v Site) error {
	purged, err := purgedBuilds(ctx, tx, v)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM public_site_builds b WHERE b.site_id = $1
		AND (b.state = 'old' OR b.state = 'live' AND $2 > 0 AND b.number <> $2)
		AND (b.number IN (SELECT number FROM public_site_builds WHERE site_id = $1 AND state = 'old' ORDER BY number DESC OFFSET $3)
			OR b.number = ANY($4))`, v.ID, v.LiveBuild, keptBuilds-1, purged)
	return err
}

// purgedBuilds names the builds of a site, apart from the live one, that hold a page or a version
// that was deleted for good.
func purgedBuilds(ctx context.Context, tx pgx.Tx, v Site) ([]int, error) {
	rows, err := tx.Query(ctx, `SELECT number, report -> 'versions' FROM public_site_builds
		WHERE site_id = $1 AND state IN ('live', 'old') AND number <> $2`, v.ID, v.LiveBuild)
	if err != nil {
		return nil, err
	}
	type earlierBuild struct {
		Number   int
		Versions map[uuid.UUID]int
	}
	builds, err := pgx.CollectRows(rows, pgx.RowToStructByPos[earlierBuild])
	if err != nil {
		return nil, err
	}
	purged := []int{}
	for _, b := range builds {
		gone, err := versionsGone(ctx, tx, b.Versions)
		if err != nil {
			return nil, err
		}
		if gone {
			purged = append(purged, b.Number)
		}
	}
	return purged, nil
}
