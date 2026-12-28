// SPDX-License-Identifier: Apache-2.0

package sites

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/spaces"
)

// What is live is decided, switched and stored under one lock per site: its row, taken by
// lockSite. The files of a build are written before that, without the lock. While it is held
// nothing else is locked and pages and spaces are only read, so it cannot wait in a circle
// with their locks.

const (
	// maxBuildTries is how often a build starts again because its pages closed meanwhile.
	maxBuildTries = 3
	// repairTimeout bounds what has to end well after the time of its caller is over: putting
	// the files right after a change of what is live failed, and taking a site down.
	repairTimeout = 10 * time.Second
	// buildAbandoned is when a build that never ended is not running any more.
	buildAbandoned = 24 * time.Hour
	// noBuild stands for no build: no address, or none on record.
	noBuild = 0
)

// fitness says whether a build may be what the world sees.
type fitness string

const (
	fits        fitness = "fits"
	pagesClosed fitness = "pages_closed" // a page or version in it may no longer be public
	noSite      fitness = "no_site"      // its space may not have a site
	overtaken   fitness = "overtaken"    // a newer build is live, or the site was withdrawn
	siteGone    fitness = "site_gone"    // the site was deleted
)

// errNotLive tells why a build did not go live.
func errNotLive(f fitness) error {
	switch f {
	case noSite:
		return apperr.Conflict("space_without_site", "A draft space cannot have a public site.")
	case overtaken:
		return apperr.Conflict("build_overtaken", "A newer build is live, or the site was withdrawn. This build was dropped.")
	case siteGone:
		return apperr.NotFound()
	default:
		return apperr.Conflict("build_outdated", "A page in that build may no longer be public. Publish a new build instead.")
	}
}

// lockSite takes the row of a site until the end of tx, and gives the site as it is now.
func lockSite(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Site, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+siteColumns+` FROM public_sites WHERE id = $1 FOR UPDATE`, id))
}

// judge holds what a build shows to the rule for what the world may see.
func (s *Service) judge(ctx context.Context, q db.Querier, v Site, report Report) (fitness, error) {
	// A draft space never has a site: linking it to a published space takes its site down
	// (spec 073, PUB-610).
	space, err := spaces.LoadIn(ctx, q, v.SpaceID)
	if err != nil {
		return "", err
	}
	if space.PairRole == permissions.PairDraft {
		return noSite, nil
	}
	open, err := s.mayStayPublic(ctx, q, v.SpaceID, report.contents())
	if err != nil {
		return "", err
	}
	if !open {
		return pagesClosed, nil
	}
	return fits, nil
}

// judgeLive holds the live build of a site to the rule. A site without one fits.
func (s *Service) judgeLive(ctx context.Context, q db.Querier, v Site) (fitness, error) {
	if v.LiveBuild == noBuild {
		return fits, nil
	}
	report, onRecord, err := liveReport(ctx, q, v)
	if err != nil {
		return "", err
	}
	// Without its record nobody can say what the address shows, so it does not fit.
	if !onRecord {
		return pagesClosed, nil
	}
	return s.judge(ctx, q, v, report)
}

// withSite does change with the lock on a site, after the files and the record agree. When that
// fails after the files were switched, they are put right again at once; the next Enforce
// does the same when this process ends before that.
func (s *Service) withSite(ctx context.Context, id uuid.UUID, change func(tx pgx.Tx, v Site) error) error {
	entered := false
	err := s.changeSite(ctx, id, func(tx pgx.Tx, v Site) error {
		entered = true
		return change(tx, v)
	})
	if _, refused := apperr.As(err); err == nil || refused || !entered {
		return err
	}
	repair, cancel := context.WithTimeout(context.WithoutCancel(ctx), repairTimeout)
	defer cancel()
	return errors.Join(err, s.changeSite(repair, id, func(pgx.Tx, Site) error { return nil }))
}

func (s *Service) changeSite(ctx context.Context, id uuid.UUID, change func(tx pgx.Tx, v Site) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		v, err := lockSite(ctx, tx, id)
		if err != nil {
			return err
		}
		if v, err = s.putFilesRight(ctx, tx, v); err != nil {
			return err
		}
		return change(tx, v)
	})
}

// goLive makes a finished build what the world sees, when it may be. The judgement is about
// the pages in that build, not about a fresh list.
func (s *Service) goLive(ctx context.Context, c identity.Caller, id uuid.UUID, number int, report *Report) (fitness, error) {
	var verdict fitness
	err := s.withSite(ctx, id, func(tx pgx.Tx, v Site) error {
		current, err := stillCurrent(ctx, tx, v, number)
		if err != nil {
			return err
		}
		if !current {
			verdict = overtaken
			return nil
		}
		if verdict, err = s.judge(ctx, tx, v, *report); err != nil || verdict != fits {
			return err
		}
		if err := switchLive(s.folder(v), number); err != nil {
			return err
		}
		return storeLive(ctx, tx, c, v, number, report)
	})
	if apperr.IsNotFound(err) {
		return siteGone, nil
	}
	return verdict, err
}

// stillCurrent says whether nothing newer than a build is live. A withdrawal removes the
// record of every other build, and going back to an earlier build ends those that are being
// made, so a build that began before either does not count.
func stillCurrent(ctx context.Context, tx pgx.Tx, v Site, number int) (bool, error) {
	var building bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM public_site_builds WHERE site_id = $1 AND number = $2 AND state = 'building')`,
		v.ID, number).Scan(&building)
	return building && number > v.LiveBuild, err
}

// settle holds what is live now to the rule, without changing it. Only a site that fits is tidied
// after that: a clean-up can fail or take long, and must not stand between a closed page and the
// verdict on it. So the verdict counts, also beside an error.
func (s *Service) settle(ctx context.Context, id uuid.UUID) (fitness, error) {
	var verdict fitness
	var strays []string
	err := s.withSite(ctx, id, func(tx pgx.Tx, v Site) (err error) {
		if verdict, err = s.judgeLive(ctx, tx, v); err != nil || verdict != fits {
			return err
		}
		if err = forgetBuilds(ctx, tx, v); err != nil {
			return err
		}
		strays, err = s.strayBuilds(ctx, tx, v)
		return err
	})
	if apperr.IsNotFound(err) {
		return siteGone, nil
	}
	if err != nil || len(strays) == 0 {
		return verdict, err
	}
	return verdict, s.removeStrayBuilds(ctx, id)
}

// withdrawUnfit takes a site down when what is live may not be public, and says whether it did.
// It has a time of its own, because it is the way out when the time of a rebuild is over. With
// again, the site is built once more when there is time, so that it comes back by itself.
func (s *Service) withdrawUnfit(ctx context.Context, id uuid.UUID, again bool) (withdrawn bool, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), repairTimeout)
	defer cancel()
	err = s.withSite(ctx, id, func(tx pgx.Tx, v Site) error {
		verdict, err := s.judgeLive(ctx, tx, v)
		if err != nil || verdict == fits {
			return err
		}
		withdrawn = true
		if err := s.withdrawLocked(ctx, tx, system(), v); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE public_sites SET rule_withdrawn_at = withdrawn_at, build_requested = CASE WHEN $2 THEN now() END WHERE id = $1`, id, again)
		return err
	})
	if apperr.IsNotFound(err) {
		return false, nil
	}
	if err != nil || !withdrawn {
		return false, err
	}
	return true, s.removeStrayBuilds(ctx, id)
}

// withdrawLocked makes the address say that the site was withdrawn, and forgets every other build,
// also one that is still being made. The caller removes their files once that is stored.
func (s *Service) withdrawLocked(ctx context.Context, tx pgx.Tx, c identity.Caller, v Site) error {
	number, err := nextNumber(ctx, tx, v.ID)
	if err != nil {
		return err
	}
	if s.options.PublishDir != "" {
		root := s.folder(v)
		if err := writeWithdrawnBuild(buildFolder(root, number)); err != nil {
			return errors.Join(err, closeAddress(root))
		}
		if err := switchLive(root, number); err != nil {
			return errors.Join(err, closeAddress(root))
		}
	}
	return storeWithdrawn(ctx, tx, c, v, number)
}

func nextNumber(ctx context.Context, tx pgx.Tx, id uuid.UUID) (int, error) {
	var number int
	err := tx.QueryRow(ctx, `SELECT COALESCE(max(number), 0) + 1 FROM public_site_builds WHERE site_id = $1`, id).Scan(&number)
	return number, err
}

// putFilesRight makes the address of a site show what is on record. They differ when a process
// ended, or the database failed, after the files were switched and before that was stored.
func (s *Service) putFilesRight(ctx context.Context, tx pgx.Tx, v Site) (Site, error) {
	if s.options.PublishDir == "" {
		return v, nil
	}
	root := s.folder(v)
	shown, err := shownBuild(root)
	if err != nil {
		return v, err
	}
	recorded, err := recordedBuild(ctx, tx, v)
	if err != nil {
		return v, err
	}
	// An address that shows nothing stays closed until the next build.
	if shown == recorded || shown == noBuild {
		return v, nil
	}
	s.options.Log.Warn("the files of a site did not match its record and were put right", "site", v.ID)
	withdrawn, err := isWithdrawnBuild(buildFolder(root, shown))
	if err != nil {
		return v, err
	}
	if withdrawn {
		if err := s.withdrawLocked(ctx, tx, system(), v); err != nil {
			return v, err
		}
		return lockSite(ctx, tx, v.ID)
	}
	return v, s.showRecorded(ctx, tx, v, recorded)
}

// recordedBuild is what the address of a site has to show: its live build, or the page that says
// that it was withdrawn. The states in the list of builds only tell a person about them.
func recordedBuild(ctx context.Context, q db.Querier, v Site) (int, error) {
	if v.LiveBuild != noBuild {
		return v.LiveBuild, nil
	}
	var withdrawn int
	err := q.QueryRow(ctx, `SELECT COALESCE(max(number), 0) FROM public_site_builds
		WHERE site_id = $1 AND state = 'live' AND report ->> 'withdrawn' = 'true'`, v.ID).Scan(&withdrawn)
	return withdrawn, err
}

// showRecorded points the address of a site back at the build on record and asks for a new
// one. When that build is gone or may not be public, the address shows nothing.
func (s *Service) showRecorded(ctx context.Context, tx pgx.Tx, v Site, recorded int) error {
	root := s.folder(v)
	if recorded == noBuild {
		return closeAddress(root)
	}
	verdict, err := s.judgeLive(ctx, tx, v)
	if err != nil {
		return err
	}
	_, err = os.Stat(buildFolder(root, recorded))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if verdict != fits || err != nil {
		return closeAddress(root)
	}
	if err := switchLive(root, recorded); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE public_sites SET build_requested = now() WHERE id = $1 AND live_build > 0`, v.ID)
	return err
}

func buildFolder(root string, number int) string {
	return filepath.Join(root, buildsFolder, strconv.Itoa(number))
}

// shownBuild reads which build the address of a site shows, or noBuild.
func shownBuild(root string) (int, error) {
	target, err := os.Readlink(filepath.Join(root, liveLink))
	if errors.Is(err, fs.ErrNotExist) {
		return noBuild, nil
	}
	if err != nil {
		return noBuild, err
	}
	return strconv.Atoi(filepath.Base(target))
}

// closeAddress makes the address of a site show nothing.
func closeAddress(root string) error {
	err := os.Remove(filepath.Join(root, liveLink))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func isWithdrawnBuild(dir string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, "index.html")) //nolint:gosec // G304: a folder this package made, named by a number
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return string(data) == withdrawnPage, err
}

// tryBuild runs once until a build fits, or until it cannot help to try again.
func tryBuild(tries int, once func() (fitness, error)) (fitness, error) {
	verdict := pagesClosed
	for range tries {
		var err error
		if verdict, err = once(); err != nil || verdict != pagesClosed {
			return verdict, err
		}
	}
	return verdict, nil
}
