// SPDX-License-Identifier: Apache-2.0

package sites

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/pages"
)

// publicKinds are what a site can show. A template is no page of the space, and a
// folder or a link has nothing to read.
var publicKinds = []string{pages.KindPage, pages.KindPost}

// eventsThatCanHide are all that can take a page's right to be public away (GAP-015).
var eventsThatCanHide = []string{"restriction.added", "permission.restriction.added", "page.moved", "page.archived", "page.trashed",
	"page.purged", "page.taken_off", "page.version_removed", "space.archived", "space.trashed", "space.purged", "page.withdrawn", "page.review_ended", "page.controlled",
	"space.paired", "page.kind_changed"}

// eventsThatTakeAFile are all after which a file that a build or a link holds may not be shown.
var eventsThatTakeAFile = []string{"attachment.trashed", "attachment.moved", "attachment.version_removed", "attachment.scan_rejected"}

const (
	// checkTimeout bounds the look at one site, so that one whose lock is held does not take the
	// time of the others.
	checkTimeout = 5 * time.Second
	// rebuildTimeout bounds a rebuild when the caller has no end of its own.
	rebuildTimeout = time.Minute
	// regularCheckTimeout ends a regular check before the next one is due.
	regularCheckTimeout = 5 * time.Minute
	// rebuildReserve is what a rebuild leaves of the time of its caller.
	rebuildReserve = 5 * time.Second
	// clockSlack covers a change that began before a link was stored and ended after it.
	clockSlack = 5 * time.Second
)

// mayBePublic is the one rule for what the world may see (PRM-096, PRM-098): chosen
// pages of this space that are published, not archived, in a space that is in use,
// with no view restriction on them or above them, and not a controlled page that was
// never approved or was withdrawn (spec 064, DOC-301, DOC-322), and never a page of a draft space,
// whose content reaches readers only through its published space (spec 073, PUB-610, PUB-626).
// It answers with those
// that pass. No person's rights come into it.
func (s *Service) mayBePublic(ctx context.Context, q db.Querier, spaceID uuid.UUID, list []uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := q.Query(ctx, `SELECT p.id FROM pages p JOIN spaces sp ON sp.id = p.space_id
		WHERE p.id = ANY($1) AND p.space_id = $2 AND p.status = 'published' AND p.archived_at IS NULL AND sp.status = 'active' AND p.kind = ANY($3)
		  -- A live document publishes itself, so it never reaches readers without a sign-in (spec 127, D79).
		  AND NOT p.live
		AND sp.pair_role IS DISTINCT FROM 'draft'
		AND NOT EXISTS (SELECT 1 FROM page_tree t JOIN page_restrictions r ON r.page_id = t.ancestor_id AND r.kind = 'view'
			WHERE t.descendant_id = p.id)
		AND NOT EXISTS (SELECT 1 FROM page_control pc WHERE pc.page_id = p.id
			AND (pc.approved_version IS NULL OR pc.state_kind = 'obsolete'))`, list, spaceID, publicKinds)
	if err != nil {
		return nil, err
	}
	allowed, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	return uniqueIDs(allowed), nil
}

// LiveInSpace counts the live sites and the public links of a space, which linking it as a
// draft space withdraws (spec 073, PUB-210, PUB-610).
func LiveInSpace(ctx context.Context, q db.Querier, spaceID uuid.UUID) (sites, links int, err error) {
	err = q.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM public_sites WHERE space_id = $1 AND live_build > 0 AND withdrawn_at IS NULL),
		(SELECT count(*) FROM public_links l JOIN pages p ON p.id = l.page_id WHERE p.space_id = $1 AND l.withdrawn_at IS NULL)`,
		spaceID).Scan(&sites, &links)
	return sites, links, err
}

// LiveEverywhere counts the live sites and the public links of the whole installation, for the
// security overview (spec 088). Both lists stay short: each is what people chose to make public.
func LiveEverywhere(ctx context.Context, q db.Querier) (sites, links int, err error) {
	err = q.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM public_sites WHERE live_build > 0 AND withdrawn_at IS NULL),
		(SELECT count(*) FROM public_links WHERE withdrawn_at IS NULL)`).Scan(&sites, &links)
	return sites, links, err
}

// versionsGone says whether a version that a build shows was removed since.
func versionsGone(ctx context.Context, q db.Querier, shown map[uuid.UUID]int) (bool, error) {
	if len(shown) == 0 {
		return false, nil
	}
	list := make([]uuid.UUID, 0, len(shown))
	numbers := make([]int, 0, len(shown))
	for page, number := range shown {
		list = append(list, page)
		numbers = append(numbers, number)
	}
	var gone bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unnest($1::uuid[], $2::int[]) AS s (page_id, number)
		WHERE NOT EXISTS (SELECT 1 FROM page_versions v WHERE v.page_id = s.page_id AND v.number = s.number))`, list, numbers).Scan(&gone)
	return gone, err
}

// mayStayPublic says whether everything that a build or a link shows may still be public.
func (s *Service) mayStayPublic(ctx context.Context, q db.Querier, space uuid.UUID, shown contents) (bool, error) {
	list := make([]uuid.UUID, 0, len(shown.versions))
	for page := range shown.versions {
		list = append(list, page)
	}
	allowed, err := s.mayBePublic(ctx, q, space, list)
	if err != nil || len(allowed) != len(list) {
		return false, err
	}
	gone, err := versionsGone(ctx, q, shown.versions)
	if err != nil || gone {
		return false, err
	}
	if shown.files == nil {
		gone, err = filesTaken(ctx, q, shown)
	} else {
		gone, err = filesGone(ctx, q, shown.files, list)
	}
	return !gone, err
}

// filesGone says whether a file was deleted, also for good, moved to a page that is not shown, or
// rejected by the virus scanner, or whether the version that was copied was removed.
func filesGone(ctx context.Context, q db.Querier, files map[uuid.UUID]int, shownPages []uuid.UUID) (bool, error) {
	if len(files) == 0 {
		return false, nil
	}
	list := make([]uuid.UUID, 0, len(files))
	numbers := make([]int, 0, len(files))
	for file, number := range files {
		list = append(list, file)
		numbers = append(numbers, number)
	}
	var gone bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unnest($1::uuid[], $2::int[]) AS s (id, number)
		WHERE NOT EXISTS (SELECT 1 FROM attachments a JOIN attachment_versions v ON v.attachment_id = a.id AND v.number = s.number
			WHERE a.id = s.id AND a.status = 'active' AND a.page_id = ANY($3)
			AND NOT EXISTS (SELECT 1 FROM file_quarantine q WHERE q.object_key = v.object_key AND q.state = 'rejected')))`,
		list, numbers, shownPages).Scan(&gone)
	return gone, err
}

// filesTaken is filesGone for a public link and a build made before the list of files was kept. It
// looks for a file that a page shows and that went since then. A version went when the one before
// the first newer version is missing. A file that was deleted for good has no moment any more, so
// one that the page still names counts as gone since then.
func filesTaken(ctx context.Context, q db.Querier, shown contents) (bool, error) {
	pages := make([]uuid.UUID, 0, len(shown.versions))
	numbers := make([]int, 0, len(shown.versions))
	for page, number := range shown.versions {
		pages = append(pages, page)
		numbers = append(numbers, number)
	}
	var taken bool
	err := q.QueryRow(ctx, `WITH went AS (
			SELECT page_id, attachment_id FROM attachment_events
				WHERE page_id = ANY($1) AND created_at > $3 AND action IN ('removed', 'moved_away')
			UNION SELECT a.page_id, a.id FROM attachments a JOIN file_quarantine f ON f.attachment_id = a.id AND f.state = 'rejected'
				JOIN attachment_versions v ON v.object_key = f.object_key AND v.created_at <= $4
				WHERE a.page_id = ANY($1) AND f.scanned_at > $3
			UNION SELECT a.page_id, a.id FROM attachments a
				JOIN LATERAL (SELECT min(v.number) AS number FROM attachment_versions v WHERE v.attachment_id = a.id AND v.created_at > $3) newer ON newer.number > 1
				WHERE a.page_id = ANY($1)
				AND NOT EXISTS (SELECT 1 FROM attachment_versions v WHERE v.attachment_id = a.id AND v.number = newer.number - 1)),
		shown AS (SELECT v.page_id, v.document FROM unnest($1::uuid[], $2::int[]) AS s (page_id, number)
			JOIN page_versions v ON v.page_id = s.page_id AND v.number = s.number)
		SELECT EXISTS (SELECT 1 FROM shown JOIN went ON went.page_id = shown.page_id
				WHERE position(went.attachment_id::text IN shown.document::text) > 0)
			OR EXISTS (SELECT 1 FROM shown, jsonb_path_query(shown.document, '$.**.attachment_id') AS named (id)
				WHERE named.id #>> '{}' ~* '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
				AND NOT EXISTS (SELECT 1 FROM attachments a WHERE a.id = (named.id #>> '{}')::uuid))`, pages, numbers, shown.began.Add(-clockSlack), shown.began).Scan(&taken)
	return taken, err
}

// Handle reacts to events. A page that may no longer be public leaves at once, and
// a published page goes out with the next build of a site that wants that.
func (s *Service) Handle(ctx context.Context, m outbox.Message) error {
	if slices.Contains(eventsThatCanHide, m.Type) {
		return s.Enforce(ctx)
	}
	if slices.Contains(eventsThatTakeAFile, m.Type) {
		return s.Enforce(ctx)
	}
	if m.Type == "page.released" {
		return s.enforceReleased(ctx, m)
	}
	// A new approval of a controlled page goes out like a publish; the first one of a page that was
	// never approved is not a publish at all (spec 064, DOC-540).
	if m.Type != "page.published" && m.Type != "page.version_approved" {
		return nil
	}
	var p struct {
		PageID uuid.UUID `json:"page_id"`
	}
	if err := json.Unmarshal(m.Payload, &p); err != nil {
		return fmt.Errorf("sites: read %s: %w", m.Type, err)
	}
	_, err := s.pool.Exec(ctx, `UPDATE public_sites SET build_requested = now() + $2::interval
		WHERE update_mode = $3 AND live_build > 0 AND withdrawn_at IS NULL
		AND id IN (SELECT site_id FROM public_site_pages WHERE page_id = $1)`, p.PageID, publishDebounce.String(), UpdateOnPublish)
	return err
}

// system is who acts when the rule itself takes something down.
func system() identity.Caller {
	return identity.Caller{Meta: identity.RequestMeta{RequestID: "task-public-rule"}}
}

// enforceReleased holds what is public to the rule after a release that put a page below a
// restriction. A release can close a page in no other way, and one release holds many pages.
func (s *Service) enforceReleased(ctx context.Context, m outbox.Message) error {
	var p struct {
		PageID uuid.UUID `json:"page_id"`
	}
	if err := json.Unmarshal(m.Payload, &p); err != nil {
		return fmt.Errorf("sites: read %s: %w", m.Type, err)
	}
	var restricted bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM page_tree t JOIN page_restrictions r ON r.page_id = t.ancestor_id AND r.kind = 'view'
		WHERE t.descendant_id = $1)`, p.PageID).Scan(&restricted); err != nil || !restricted {
		return err
	}
	return s.Enforce(ctx)
}

// Enforce holds every site and link to the rule. A page that may not be public must never wait
// for someone to fix a build: a site that cannot be built again in time is taken down whole. The
// links and the look at every site come first, because they are short.
func (s *Service) Enforce(ctx context.Context) error {
	failed := []error{s.markFolders(ctx), s.enforceLinks(ctx), s.removeOrphanSites(ctx)}
	list, err := s.sitesToCheck(ctx)
	if err != nil {
		return errors.Join(append(failed, err)...)
	}
	type unfitSite struct {
		id      uuid.UUID
		verdict fitness
	}
	var unfit []unfitSite
	for _, id := range list {
		verdict, err := s.check(ctx, id)
		failed = append(failed, err)
		if verdict == pagesClosed || verdict == noSite {
			unfit = append(unfit, unfitSite{id, verdict})
		}
	}
	for i, v := range unfit {
		failed = append(failed, s.closeUnfit(ctx, v.id, v.verdict, rebuildTime(ctx, len(unfit)-i)))
	}
	return errors.Join(failed...)
}

// CheckRegularly is Enforce without an event. It costs a few short reads for each site and link
// that is public, and nothing on an installation without a folder for them.
func (s *Service) CheckRegularly(ctx context.Context) error {
	if s.options.PublishDir == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, regularCheckTimeout)
	defer cancel()
	return s.Enforce(ctx)
}

// sitesToCheck lists the sites that show something or may do so soon: one with a live build, one
// that is being built, and one with files, which may not be what is on record.
func (s *Service) sitesToCheck(ctx context.Context) ([]uuid.UUID, error) {
	folders, err := foldersIn(s.options.PublishDir)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT v.id FROM public_sites v WHERE v.live_build > 0 OR v.target = ANY($1)
		OR EXISTS (SELECT 1 FROM public_site_builds b WHERE b.site_id = v.id AND b.state = 'building') ORDER BY v.id`, folders)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func (s *Service) check(ctx context.Context, id uuid.UUID) (fitness, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	return s.settle(ctx, id)
}

// rebuildTime is the share of the caller's time that the next of so many sites may use.
func rebuildTime(ctx context.Context, sites int) time.Duration {
	deadline, ok := ctx.Deadline()
	if !ok {
		return rebuildTimeout
	}
	return (time.Until(deadline) - rebuildReserve) / time.Duration(sites)
}

// closeUnfit builds a site again without what may no longer be public, and takes it down when
// that fails. A site that was only short of time is built once more by RunDue, which has more.
func (s *Service) closeUnfit(ctx context.Context, id uuid.UUID, verdict fitness, limit time.Duration) error {
	var failed error
	short := false
	if verdict == pagesClosed {
		building, cancel := context.WithTimeout(ctx, limit)
		_, err := s.build(building, ruleOrder(), id)
		short = building.Err() != nil
		cancel()
		if err == nil {
			return nil
		}
		// This process is stopping: the event comes again, and a site is not taken down for that.
		if errors.Is(ctx.Err(), context.Canceled) {
			return ctx.Err()
		}
		// A refusal says that the site changed meanwhile, which is looked at again below.
		if _, refused := apperr.As(err); !refused {
			failed = err
		}
	}
	withdrawn, err := s.withdrawUnfit(ctx, id, short)
	if !withdrawn {
		return errors.Join(failed, err)
	}
	s.options.Log.Error("a site could not be rebuilt and was taken down", "site", id, "again", short)
	return err
}

// RunDue builds sites whose time has come: on publish after the pause, daily, or because there was
// no time to build one again. That last one is withdrawn until then. A person who withdraws a site
// ends its request.
func (s *Service) RunDue(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `UPDATE public_sites SET build_requested = NULL
		WHERE build_requested <= now() RETURNING `+siteColumns)
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Site, error) { return scan(r) })
	if err != nil {
		return err
	}
	for _, v := range due {
		if _, err := s.build(ctx, ruleOrder(), v.ID); err != nil {
			s.options.Log.Error("a site build failed", "site", v.ID)
		}
	}
	return nil
}

// RunDaily asks for a build of the sites that update once a day.
func (s *Service) RunDaily(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `UPDATE public_sites SET build_requested = $1
		WHERE update_mode = $2 AND live_build > 0 AND withdrawn_at IS NULL`, time.Now(), UpdateDaily)
	if err != nil {
		return err
	}
	return s.RunDue(ctx)
}

// PublicState tells readers in the wiki that a page can be seen by the world (EXC-043).
type PublicState struct {
	Public bool `json:"public"`
}

// StateOf says whether a page is on a live site or has a live public link.
func (s *Service) StateOf(ctx context.Context, c identity.Caller, pageID uuid.UUID) (PublicState, error) {
	if _, err := s.pages.SpaceOf(ctx, c, pageID); err != nil {
		return PublicState{}, err
	}
	var out PublicState
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM public_site_pages k JOIN public_sites v ON v.id = k.site_id
			WHERE k.page_id = $1 AND v.withdrawn_at IS NULL)
		OR EXISTS (SELECT 1 FROM public_links WHERE page_id = $1 AND withdrawn_at IS NULL)`, pageID).Scan(&out.Public)
	return out, err
}
