// SPDX-License-Identifier: Apache-2.0

package sites

import (
	"context"
	"encoding/hex"
	"path/filepath"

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

// UnknownFolders names the sites, and counts the links, in the folder for sites that this
// installation did not make as far as it knows. The name of a link is its secret address, so it is
// never given.
func (s *Service) UnknownFolders(ctx context.Context) (sites []string, links int, err error) {
	if s.options.PublishDir == "" {
		return nil, 0, nil
	}
	folders, err := s.siteFolders()
	if err != nil {
		return nil, 0, err
	}
	addresses, err := foldersIn(filepath.Join(s.options.PublishDir, linksFolder))
	if err != nil {
		return nil, 0, err
	}
	if err := s.markFolders(ctx); err != nil {
		return nil, 0, err
	}
	marks := make([]string, 0, len(addresses))
	for _, address := range addresses {
		marks = append(marks, markOfLink(address))
	}
	err = s.pool.QueryRow(ctx, `SELECT
		ARRAY(SELECT folder.name FROM unnest($1::text[]) AS folder (name) WHERE NOT EXISTS (SELECT 1 FROM public_folders f WHERE f.mark = right(folder.name, $3)) ORDER BY 1),
		(SELECT count(*) FROM unnest($2::text[]) AS link (mark) WHERE NOT EXISTS (SELECT 1 FROM public_folders f WHERE f.mark = link.mark))`,
		folders, marks, siteMark).Scan(&sites, &links)
	return sites, links, err
}

// ReportUnknownFolders says in the log what UnknownFolders finds: nobody else would notice that it
// stays public.
func (s *Service) ReportUnknownFolders(ctx context.Context) error {
	sites, links, err := s.UnknownFolders(ctx)
	if err == nil && len(sites)+links > 0 {
		s.options.Log.Warn("the folder for public sites holds sites or links that this installation did not make, and leaves them alone",
			"sites", sites, "links", links)
	}
	return err
}
