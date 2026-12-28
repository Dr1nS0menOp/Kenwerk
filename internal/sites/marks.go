// SPDX-License-Identifier: Apache-2.0

package sites

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
)

// The folder for sites may hold what another installation made, or an administrator. So a clean-up
// only takes a folder that public_folders says was made here. That table is tied to no site, space
// or page: what it says outlives them. A site is known there by the end of its folder's name,
// which is the end of its id, and a link by the hash of its address.

// siteMark is how long the mark of a site is. The mark of a link is longer.
const siteMark = 8

func markSite(ctx context.Context, tx pgx.Tx, target string) error {
	_, err := tx.Exec(ctx, `INSERT INTO public_folders (mark) VALUES (right($1, $2)) ON CONFLICT DO NOTHING`, target, siteMark)
	return err
}

func markOfLink(token string) string { return hex.EncodeToString(hashOfToken(token)) }

// markLink says that the folder of a link is being made here. It comes before the folder, so one
// that is left when the process stops is known.
func markLink(ctx context.Context, q db.Querier, token string) error {
	_, err := q.Exec(ctx, `INSERT INTO public_folders (mark, building_since) VALUES ($1, now())`, markOfLink(token))
	return err
}

// endLinkBuild says that the link is stored, so that from now on its row decides.
func endLinkBuild(ctx context.Context, tx pgx.Tx, token string) error {
	_, err := tx.Exec(ctx, `UPDATE public_folders SET building_since = NULL WHERE mark = $1`, markOfLink(token))
	return err
}

// markFolders adds the marks of sites and links that a node of the previous release made.
func (s *Service) markFolders(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO public_folders (mark)
		(SELECT right(target, $1) FROM public_sites UNION SELECT encode(`+linkHash+`, 'hex') FROM public_links)
		EXCEPT SELECT mark FROM public_folders ON CONFLICT DO NOTHING`, siteMark)
	return err
}

// UnknownFolders is what the folder for sites holds that this installation did not make as far as
// it knows.
type UnknownFolders struct {
	Sites []string
	Links []UnknownLink
}

// UnknownLink tells an operator which folder of a link is meant. Its name is the secret address of
// the link, so it is never given: the start of its hash is, which nobody can turn back.
type UnknownLink struct {
	Hash    string
	Changed time.Time
}

// shownHash is how much of a hash tells one link from another.
const shownHash = 12

// FindUnknown looks for what is left alone in the folder for sites.
func (s *Service) FindUnknown(ctx context.Context) (UnknownFolders, error) {
	if s.options.PublishDir == "" {
		return UnknownFolders{}, nil
	}
	if err := s.markFolders(ctx); err != nil {
		return UnknownFolders{}, err
	}
	sites, failedSites := s.unknownSites(ctx)
	links, failedLinks := s.unknownLinks(ctx)
	return UnknownFolders{Sites: sites, Links: links}, errors.Join(failedSites, failedLinks)
}

// unknownSites also names a folder that cannot be opened: it may well be a site.
func (s *Service) unknownSites(ctx context.Context) ([]string, error) {
	folders, err := foldersIn(s.options.PublishDir)
	if err != nil {
		return nil, err
	}
	unknown, err := s.withoutMark(ctx, folders, func(name string) string { return name[max(0, len(name)-siteMark):] })
	return slices.DeleteFunc(unknown, func(name string) bool {
		site, err := s.isSite(name)
		return err == nil && !site
	}), err
}

func (s *Service) unknownLinks(ctx context.Context) ([]UnknownLink, error) {
	dir := filepath.Join(s.options.PublishDir, linksFolder)
	addresses, err := foldersIn(dir)
	if err != nil {
		return nil, err
	}
	unknown, err := s.withoutMark(ctx, addresses, markOfLink)
	var links []UnknownLink
	for _, address := range unknown {
		link := UnknownLink{Hash: markOfLink(address)[:shownHash]}
		// Without its date the hash still tells which one it is.
		if about, err := os.Stat(filepath.Join(dir, address)); err == nil {
			link.Changed = about.ModTime().UTC()
		}
		links = append(links, link)
	}
	return links, err
}

// withoutMark gives the folders whose mark is not on record.
func (s *Service) withoutMark(ctx context.Context, folders []string, markOf func(name string) string) ([]string, error) {
	marks := make([]string, 0, len(folders))
	for _, name := range folders {
		marks = append(marks, markOf(name))
	}
	rows, err := s.pool.Query(ctx, `SELECT mark FROM public_folders WHERE mark = ANY($1)`, marks)
	if err != nil {
		return nil, err
	}
	onRecord, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(onRecord))
	for _, mark := range onRecord {
		known[mark] = true
	}
	return slices.DeleteFunc(folders, func(name string) bool { return known[markOf(name)] }), nil
}

// ReportUnknownFolders says in the log what FindUnknown finds: nobody else would notice that it
// stays public.
func (s *Service) ReportUnknownFolders(ctx context.Context) error {
	unknown, err := s.FindUnknown(ctx)
	if len(unknown.Sites) > 0 {
		s.options.Log.Warn("the folder for public sites holds sites that this installation did not make, and leaves them alone", "sites", unknown.Sites)
	}
	for _, link := range unknown.Links {
		s.options.Log.Warn("the folder for public sites holds a link that this installation did not make, and leaves it alone",
			"hash", link.Hash, "changed", link.Changed)
	}
	return err
}
