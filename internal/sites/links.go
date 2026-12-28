// SPDX-License-Identifier: Apache-2.0

package sites

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

const (
	linksFolder = "links"
	tokenBytes  = 16 // 128 random bits (PRM-099)
	// recheckTimeout bounds the check of a link after it is stored.
	recheckTimeout = 10 * time.Second
)

// Link is a single public page.
type Link struct {
	ID        uuid.UUID `json:"id"`
	PageID    uuid.UUID `json:"page_id"`
	PageTitle string    `json:"page_title"`
	Version   int       `json:"version"`
	// Path is the address on the public host. Only the answer that makes the link holds it:
	// this release knows a link by a hash of it, as of a session or a token.
	Path      string    `json:"path,omitempty"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Service) requireLinks(ctx context.Context) error {
	limits, err := s.exchange.Limits(ctx)
	if err != nil {
		return err
	}
	if !limits.PublicLinks || s.options.PublishDir == "" {
		return apperr.Conflict("links_off", "Public links are off on this instance. An administrator can turn them on.")
	}
	return nil
}

func (s *Service) requirePublisher(ctx context.Context, q db.Querier, c identity.Caller, pageID uuid.UUID) (uuid.UUID, error) {
	if err := s.perms.RequirePage(ctx, q, c.UserID, pageID, permissions.ActionPageView, uuid.Nil); err != nil {
		return uuid.Nil, err
	}
	// The space comes through q: a second connection from the pool could wait on this one.
	space, _, err := s.perms.LoadPage(ctx, q, pageID)
	if err != nil {
		return uuid.Nil, err
	}
	return space.ID, s.perms.RequireSpace(ctx, q, c.UserID, space.ID, permissions.SitePublish)
}

const linkSelect = `SELECT l.id, l.page_id, p.title, l.version, COALESCE(u.display_name, ''), l.created_at
	FROM public_links l JOIN pages p ON p.id = l.page_id LEFT JOIN users u ON u.id = l.created_by WHERE l.withdrawn_at IS NULL`

// linkHash is the hash a row of public_links is known by. A row the previous release wrote
// has its address and no hash yet (migration 0089), so its hash is made from the address.
const linkHash = `COALESCE(token_hash, sha256(convert_to(token, 'UTF8')))`

func scanLink(row pgx.Row) (Link, error) {
	var l Link
	err := row.Scan(&l.ID, &l.PageID, &l.PageTitle, &l.Version, &l.CreatedBy, &l.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, apperr.NotFound()
	}
	return l, err
}

// hashOfToken is how the address of a link is kept.
func hashOfToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// linkPath is the address of a link on the public host.
func linkPath(token string) string { return "/" + linksFolder + "/" + token + "/" }

// LinkOf gives the public link of a page.
func (s *Service) LinkOf(ctx context.Context, c identity.Caller, pageID uuid.UUID) (Link, error) {
	if _, err := s.requirePublisher(ctx, s.pool, c, pageID); err != nil {
		return Link{}, err
	}
	return scanLink(s.pool.QueryRow(ctx, linkSelect+` AND l.page_id = $1`, pageID))
}

// Links lists all of them, for the administrator (G16).
func (s *Service) Links(ctx context.Context) ([]Link, error) {
	rows, err := s.pool.Query(ctx, linkSelect+` ORDER BY l.created_at DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Link, error) { return scanLink(r) })
}

func newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Service) linkFolder(token string) string {
	return filepath.Join(s.options.PublishDir, linksFolder, token)
}

// requireLinkable gives the space of a page that this person may make a public link of.
func (s *Service) requireLinkable(ctx context.Context, c identity.Caller, pageID uuid.UUID) (uuid.UUID, error) {
	spaceID, err := s.requirePublisher(ctx, s.pool, c, pageID)
	if err != nil {
		return uuid.Nil, err
	}
	if err := s.requireLinks(ctx); err != nil {
		return uuid.Nil, err
	}
	allowed, err := s.mayBePublic(ctx, s.pool, spaceID, []uuid.UUID{pageID})
	if err != nil {
		return uuid.Nil, err
	}
	if !allowed[pageID] {
		return uuid.Nil, errPageNotPublic()
	}
	return spaceID, nil
}

// MakeLink builds one page as a static page under an unguessable address. It shows
// this version: a later publish does not reach it until the person says so (G16).
func (s *Service) MakeLink(ctx context.Context, c identity.Caller, pageID uuid.UUID) (Link, error) {
	spaceID, err := s.requireLinkable(ctx, c, pageID)
	if err != nil {
		return Link{}, err
	}
	token, err := newToken()
	if err != nil {
		return Link{}, err
	}
	if err := markLink(ctx, s.pool, token); err != nil {
		return Link{}, err
	}
	shown, err := s.buildLink(ctx, pageID, token)
	if err != nil {
		_ = os.RemoveAll(s.linkFolder(token))
		return Link{}, err
	}
	stored := liveLinkRow{page: pageID, version: shown.versions[pageID], space: spaceID, files: shown.files}
	if err := s.storeLink(ctx, c, stored, token); err != nil {
		_ = os.RemoveAll(s.linkFolder(token))
		return Link{}, err
	}
	// The page may have closed while the link was built, and the event of that found no link yet.
	// Now that the link is stored, either this sees it, or the event of a later change does.
	withdrawn, err := s.recheckLink(ctx, stored)
	if err != nil {
		return Link{}, err
	}
	if withdrawn {
		return Link{}, errPageNotPublic()
	}
	link, err := scanLink(s.pool.QueryRow(ctx, linkSelect+` AND l.page_id = $1`, pageID))
	link.Path = linkPath(token)
	return link, err
}

// storeLink records a link whose page was built, in place of the one the page had.
func (s *Service) storeLink(ctx context.Context, c identity.Caller, l liveLinkRow, token string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// One after the other: a page has one live link, and the last one asked for stays.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('public_link:' || $1::text, 0))", l.page); err != nil {
			return err
		}
		if err := s.closeLinks(ctx, tx, l.page); err != nil {
			return err
		}
		// The address goes into token as well, only for the previous release, which reads it while
		// both run and after a rollback. This release never reads it; the next one stops writing
		// it, and a contract migration after that empties the column (migration 0089).
		if _, err := tx.Exec(ctx, `INSERT INTO public_links (id, page_id, version, token, token_hash, created_by, files) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			ids.New(), l.page, l.version, token, hashOfToken(token), c.UserID, l.files); err != nil {
			return err
		}
		if err := endLinkBuild(ctx, tx, token); err != nil {
			return err
		}
		return recordLink(ctx, tx, c, "public_link.created", l.page, l.space, l.version)
	})
}

func errPageNotPublic() error {
	return apperr.Conflict("page_not_public", "This page has a restriction, or is not published.")
}

func recordLink(ctx context.Context, tx pgx.Tx, c identity.Caller, action string, pageID, spaceID uuid.UUID, version int) error {
	if _, err := audit.Record(ctx, tx, c.Event(action, "page", pageID.String(), spaceID.String(), map[string]any{"version": version})); err != nil {
		return err
	}
	_, err := outbox.Enqueue(ctx, tx, action, map[string]any{"page_id": pageID, "space_id": spaceID})
	return err
}

// closeLinks ends the links of a page, and removes their folders.
func (s *Service) closeLinks(ctx context.Context, q db.Querier, pageID uuid.UUID) error {
	rows, err := q.Query(ctx, `UPDATE public_links SET withdrawn_at = now() WHERE page_id = $1 AND withdrawn_at IS NULL
		RETURNING `+linkHash, pageID)
	if err != nil {
		return err
	}
	hashes, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return err
	}
	if len(hashes) == 0 {
		return nil
	}
	closed := hashSet(hashes)
	return s.removeLinkFolders(func(hash string) bool { return closed[hash] })
}

// hashSet holds hashes as text, to look them up.
func hashSet(hashes [][]byte) map[string]bool {
	set := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		set[string(h)] = true
	}
	return set
}

// removeLinkFolders removes every folder of a link whose address hashes to a hash that goes.
// The folders are named by the address, which the database no longer holds, so each name is
// hashed and compared.
func (s *Service) removeLinkFolders(goes func(hash string) bool) error {
	if s.options.PublishDir == "" {
		return nil
	}
	folders, err := os.ReadDir(filepath.Join(s.options.PublishDir, linksFolder))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var failed []error
	for _, f := range folders {
		if goes(string(hashOfToken(f.Name()))) {
			failed = append(failed, os.RemoveAll(s.linkFolder(f.Name())))
		}
	}
	return errors.Join(failed...)
}

// WithdrawLink takes a public page down.
func (s *Service) WithdrawLink(ctx context.Context, c identity.Caller, pageID uuid.UUID) error {
	spaceID, err := s.requirePublisher(ctx, s.pool, c, pageID)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.closeLinks(ctx, tx, pageID); err != nil {
			return err
		}
		return recordLink(ctx, tx, c, "public_link.withdrawn", pageID, spaceID, 0)
	})
}

// liveLinkRow is a link that is open now: its page, the version it shows, and the space the
// page has to be public in.
type liveLinkRow struct {
	page    uuid.UUID
	version int
	space   uuid.UUID
	made    time.Time
	files   map[uuid.UUID]int // nil for a link of the previous release, which kept no list
}

// recheckLink holds a link that was just stored to the rule. It goes on when the person who
// asked is gone: the link is there by now.
func (s *Service) recheckLink(ctx context.Context, l liveLinkRow) (withdrawn bool, err error) {
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), recheckTimeout)
	defer cancel()
	return s.enforceLink(finish, l)
}

// enforceLink withdraws a link whose page or version may no longer be public. When that
// fails the link stays on record, so the next Enforce finds it.
func (s *Service) enforceLink(ctx context.Context, l liveLinkRow) (withdrawn bool, err error) {
	open, err := s.mayStayPublic(ctx, s.pool, l.space, contents{versions: map[uuid.UUID]int{l.page: l.version}, files: l.files, began: l.made})
	if err != nil || open {
		return false, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.closeLinks(ctx, tx, l.page); err != nil {
			return err
		}
		return recordLink(ctx, tx, system(), "public_link.withdrawn", l.page, l.space, l.version)
	})
	return err == nil, err
}

// enforceLinks withdraws every link whose page or version may no longer be public. A link that
// fails does not keep the others open.
func (s *Service) enforceLinks(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT l.page_id, l.version, p.space_id, l.created_at, l.files FROM public_links l JOIN pages p ON p.id = l.page_id WHERE l.withdrawn_at IS NULL ORDER BY l.id`)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (liveLinkRow, error) {
		var l liveLinkRow
		err := r.Scan(&l.page, &l.version, &l.space, &l.made, &l.files)
		return l, err
	})
	if err != nil {
		return err
	}
	var failed []error
	for _, l := range list {
		_, err := s.enforceLink(ctx, l)
		failed = append(failed, err)
	}
	// A purged page takes its rows along, so its folder has to go by what is left.
	return errors.Join(append(failed, s.removeOrphanLinks(ctx))...)
}

// removeOrphanLinks removes the folders of links made here that no row speaks for: the row of a
// purged page is gone. A link that is being made has no row yet, so it is left alone until its
// making can only have been cut off.
func (s *Service) removeOrphanLinks(ctx context.Context) error {
	if s.options.PublishDir == "" {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT mark FROM public_folders
		WHERE length(mark) > $1 AND (building_since IS NULL OR building_since < now() - $2::interval)
		EXCEPT SELECT encode(`+linkHash+`, 'hex') FROM public_links WHERE withdrawn_at IS NULL`, siteMark, buildAbandoned.String())
	if err != nil {
		return err
	}
	marks, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(marks) == 0 {
		return err
	}
	gone := make(map[string]bool, len(marks))
	for _, mark := range marks {
		gone[mark] = true
	}
	return s.removeLinkFolders(func(hash string) bool { return gone[hex.EncodeToString([]byte(hash))] })
}

// buildLink writes the page into its folder, by the rules of a site that shows no names.
func (s *Service) buildLink(ctx context.Context, pageID uuid.UUID, token string) (contents, error) {
	list, err := s.pages.ForPublic(ctx, []uuid.UUID{pageID}, false)
	if err != nil {
		return contents{}, err
	}
	report := newReport()
	prepared, err := s.prepare(ctx, list, report)
	if err != nil {
		return contents{}, err
	}
	if len(prepared) != 1 {
		return contents{}, apperr.Invalid("This page cannot be read.")
	}
	dir := s.linkFolder(token)
	if err := os.MkdirAll(dir, folderMode); err != nil {
		return contents{}, err
	}
	p := prepared[0]
	p.file = "index.html"
	v := Site{Name: p.page.Title, Language: "en", Accent: "blue"}
	b := &builder{s: s, v: v, dir: dir, list: []sitePage{p}, report: report, links: map[uuid.UUID]string{}, single: true}
	if err := b.linkFiles(ctx, p); err != nil {
		return contents{}, err
	}
	if err := s.scrub(ctx, dir); err != nil {
		return contents{}, err
	}
	return report.contents(), nil
}

func (b *builder) linkFiles(ctx context.Context, p sitePage) error {
	for name, body := range map[string]string{"style.css": document.ExportStyle, "theme.css": b.theme(),
		"robots.txt": "User-agent: *\nDisallow: /\n"} {
		if err := b.write(name, body); err != nil {
			return err
		}
	}
	return b.page(ctx, p)
}
