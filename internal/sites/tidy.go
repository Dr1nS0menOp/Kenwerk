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
	"strconv"

	"github.com/jackc/pgx/v5"
)

// What a site leaves on disk goes by what is on record, so that nothing of a page that was
// deleted for good stays there, also outside the build that is live.

// siteFolder is what targetFor makes.
var siteFolder = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*-[0-9a-f]{8}$`)

// isSite says whether a folder in the folder for sites is one that a build made. Anything else is
// left alone, also a folder that only has a name of the same shape, such as backup-20260101.
func (s *Service) isSite(name string) (bool, error) {
	if !siteFolder.MatchString(name) {
		return false, nil
	}
	_, err := os.Stat(filepath.Join(s.options.PublishDir, name, buildsFolder))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// siteFolders names the folders of sites, on record or not.
func (s *Service) siteFolders() ([]string, error) {
	folders, err := foldersIn(s.options.PublishDir)
	if err != nil {
		return nil, err
	}
	var sites []string
	for _, name := range folders {
		site, err := s.isSite(name)
		if err != nil {
			return nil, err
		}
		if site {
			sites = append(sites, name)
		}
	}
	return sites, nil
}

// removeOrphanSites removes the folders of sites that are not on record any more: the row of a
// site goes along with its space. The folders are listed before the rows are read. A folder is
// only made for a site whose row is stored, so a site that is being made or built is always seen.
func (s *Service) removeOrphanSites(ctx context.Context) error {
	if s.options.PublishDir == "" {
		return nil
	}
	sites, err := s.siteFolders()
	if err != nil || len(sites) == 0 {
		return err
	}
	if own, err := s.ownsFolder(); err != nil || !own {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT target FROM public_sites WHERE target = ANY($1)`, sites)
	if err != nil {
		return err
	}
	known, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var failed []error
	for _, name := range sites {
		if slices.Contains(known, name) {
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

// removeStrayBuilds removes the files of builds that are not on record, or that can never go
// live any more. The caller holds the lock on the site and has put its files right. A build is
// on record before its folder is made, so one that is still being written stays.
func (s *Service) removeStrayBuilds(ctx context.Context, tx pgx.Tx, v Site) error {
	if s.options.PublishDir == "" {
		return nil
	}
	root := s.folder(v)
	folders, err := foldersIn(filepath.Join(root, buildsFolder))
	if err != nil || len(folders) == 0 {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT number FROM public_site_builds WHERE site_id = $1 AND (state IN ('live', 'old')
		OR state = 'building' AND number > $2 AND started_at > now() - $3::interval)`, v.ID, v.LiveBuild, buildAbandoned.String())
	if err != nil {
		return err
	}
	kept, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return err
	}
	for _, name := range folders {
		if number, err := strconv.Atoi(name); err == nil && slices.Contains(kept, number) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, buildsFolder, name)); err != nil {
			return err
		}
	}
	return nil
}

// forgetBuilds takes builds off the record that nobody can go back to: all but the last few, and
// each that holds a page or a version that was deleted for good. The caller removes their files
// once that is stored; when it cannot, removeStrayBuilds does the next time.
func forgetBuilds(ctx context.Context, tx pgx.Tx, v Site) ([]int, error) {
	rows, err := tx.Query(ctx, `DELETE FROM public_site_builds b WHERE b.site_id = $1
		AND (b.state = 'old' OR b.state = 'live' AND $2 > 0 AND b.number <> $2)
		AND (b.number IN (SELECT number FROM public_site_builds WHERE site_id = $1 AND state = 'old' ORDER BY number DESC OFFSET $3)
			OR EXISTS (SELECT 1 FROM jsonb_each_text(b.report -> 'versions') AS shown (page_id, number)
				WHERE NOT EXISTS (SELECT 1 FROM page_versions p WHERE p.page_id = shown.page_id::uuid AND p.number = shown.number::int)))
		RETURNING b.number`, v.ID, v.LiveBuild, keptBuilds-1)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

func removeBuilds(root string, numbers []int) error {
	for _, number := range numbers {
		if err := os.RemoveAll(buildFolder(root, number)); err != nil {
			return err
		}
	}
	return nil
}
