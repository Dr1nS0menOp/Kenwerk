// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// These tests hold a build or a rollback in the middle with a lock on a table it reads there,
// change something, and let it go on.

// asksForABuild queues a build of the site, to be run by runBuilds.
func (s *siteEnv) asksForABuild() {
	s.t.Helper()
	s.owner.want(http.StatusAccepted, "POST", "/api/v1/sites/"+s.site+"/publish", map[string]any{"confirm": siteName})
}

func (s *siteEnv) runBuilds() error {
	for {
		ran, err := s.app.Jobs().RunOnce(context.Background())
		if err != nil || !ran {
			return err
		}
	}
}

// holding runs work, which stops at its first read of table. Then it does meanwhile, delivers
// the events of that, and lets both go on until they end.
func (s *siteEnv) holding(table string, work func() error, meanwhile func()) {
	s.t.Helper()
	tx, _ := s.holder()
	if _, err := tx.Exec(context.Background(), `LOCK TABLE `+table+` IN ACCESS EXCLUSIVE MODE`); err != nil {
		s.t.Fatal(err)
	}
	worked := make(chan error, 1)
	go func() { worked <- work() }()
	s.waitForLockWaits(1)
	meanwhile()

	delivered := make(chan error, 1)
	go func() { delivered <- s.app.DeliverEvents(context.Background()) }()
	pending := s.endsOrWaits(delivered)
	if err := tx.Rollback(context.Background()); err != nil {
		s.t.Fatal(err)
	}
	if err := <-worked; err != nil {
		s.t.Fatal(err)
	}
	if pending {
		if err := <-delivered; err != nil {
			s.t.Fatal(err)
		}
	}
}

// endsOrWaits waits until the delivery ended, or waits for a lock beside the work that is held.
func (s *siteEnv) endsOrWaits(delivered <-chan error) (pending bool) {
	s.t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case err := <-delivered:
			if err != nil {
				s.t.Fatal(err)
			}
			return false
		case <-deadline:
			s.t.Fatal("the delivery neither ended nor waited for a lock")
		case <-time.After(20 * time.Millisecond):
			if s.count(`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) > 1 {
				return true
			}
		}
	}
}

func (s *siteEnv) target() string {
	s.t.Helper()
	return filepath.Join(s.dir, s.scalar(`SELECT target FROM public_sites WHERE id = $1`, s.site))
}

func TestAPageThatClosesDuringTheFirstBuildIsNotOnTheSite(t *testing.T) {
	for name, closePage := range map[string]func(s *siteEnv){
		"restricted": func(s *siteEnv) { s.owner.restrict(s.home, "view", s.owner.id) },
		"archived":   func(s *siteEnv) { s.owner.ok("POST", "/api/v1/pages/"+s.home+"/archive", map[string]any{}) },
		"trashed":    func(s *siteEnv) { s.owner.ok("DELETE", "/api/v1/pages/"+s.home, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			s := siteSetup(t)
			s.choose(s.home)
			s.asksForABuild()
			s.holding("file_quarantine", s.runBuilds, func() { closePage(s) })
			if s.live("welcome.html") != "" {
				t.Fatal("a closed page is on the site")
			}
			if s.live("index.html") == "" {
				t.Fatal("the site without that page was not built")
			}
			// Not for a moment either: only the build without the page went live.
			if n := s.auditActions("site.published"); n != 1 {
				t.Fatalf("%d builds went live, want one", n)
			}
		})
	}
}

func TestASlowBuildDoesNotBringAClosedPageBack(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.asksForABuild()
	s.holding("file_quarantine", s.runBuilds, func() { s.owner.restrict(s.home, "view", s.owner.id) })
	if s.live("welcome.html") != "" {
		t.Fatal("the slower build put a closed page back")
	}
	if n := s.count(`SELECT count(*) FROM public_site_builds WHERE site_id = $1 AND state = 'building'`, s.site); n != 0 {
		t.Fatalf("%d builds are left unfinished on record", n)
	}
	folders, err := os.ReadDir(filepath.Join(s.target(), "builds"))
	if err != nil {
		t.Fatal(err)
	}
	if kept := s.count(`SELECT count(*) FROM public_site_builds WHERE site_id = $1 AND state IN ('live', 'old')`, s.site); len(folders) != kept {
		t.Fatalf("%d folders of builds, want the %d that are live or kept", len(folders), kept)
	}
}

func TestAWithdrawnSiteStaysWithdrawnWhenABuildEndsLater(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.asksForABuild()
	s.holding("file_quarantine", s.runBuilds, func() {
		s.owner.want(http.StatusNoContent, "POST", "/api/v1/sites/"+s.site+"/withdraw", map[string]any{})
	})
	if s.live("welcome.html") != "" || !strings.Contains(s.live("index.html"), "withdrawn") {
		t.Fatalf("the site is back: %q", s.live("index.html"))
	}
	if n := s.count(`SELECT count(*) FROM public_sites WHERE id = $1 AND live_build = 0 AND withdrawn_at IS NOT NULL`, s.site); n != 1 {
		t.Fatal("the site is not withdrawn on record")
	}

	// Publishing it again is a choice of its own, and works.
	s.publish()
	if !strings.Contains(s.live("welcome.html"), "welcome words") {
		t.Fatal("a withdrawn site cannot be published again")
	}
}

func TestADeletedSiteStaysGoneWhenABuildEndsLater(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	target := s.target()
	s.asksForABuild()
	s.holding("file_quarantine", s.runBuilds, func() {
		s.owner.want(http.StatusNoContent, "DELETE", "/api/v1/sites/"+s.site, nil)
	})
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("the folder of a deleted site is there: %v", err)
	}
}

func TestABuildOfASpaceThatBecomesADraftSpaceDoesNotGoLive(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.asksForABuild()
	s.holding("file_quarantine", s.runBuilds, func() {
		s.owner.ok("POST", "/api/v1/spaces/"+s.space+"/publishing/link", map[string]any{"new_space": map[string]any{"key": "PUBREAD", "name": "Readers"}})
	})
	if s.live("index.html") != "" {
		t.Fatal("a draft space has a site")
	}
}

func TestARollbackDoesNotLeaveAPageOpenThatClosesMeanwhile(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.choose()
	s.publish()
	if s.live("welcome.html") != "" {
		t.Fatal("the second build still holds the page")
	}
	// The rollback reads the versions last, after it asked which pages may be public.
	s.holding("page_versions", func() error {
		s.owner.do("POST", "/api/v1/sites/"+s.site+"/rollback", map[string]any{"number": 1})
		return nil
	}, func() { s.owner.restrict(s.home, "view", s.owner.id) })
	if s.live("welcome.html") != "" {
		t.Fatal("the rollback put a closed page on the site")
	}
}

func TestARollbackDoesNotUndoAWithdrawalOfThatMoment(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.publish()
	withdrawn := make(chan error, 1)
	waits := false
	s.holding("page_versions", func() error {
		s.owner.do("POST", "/api/v1/sites/"+s.site+"/rollback", map[string]any{"number": 1})
		return nil
	}, func() {
		go func() {
			var err error
			if status, body := s.owner.do("POST", "/api/v1/sites/"+s.site+"/withdraw", map[string]any{}); status != http.StatusNoContent {
				err = fmt.Errorf("the withdrawal: %d %s", status, body)
			}
			withdrawn <- err
		}()
		waits = s.endsOrWaits(withdrawn)
	})
	if !waits {
		t.Error("the withdrawal did not wait for the rollback")
	} else if err := <-withdrawn; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.live("index.html"), "withdrawn") {
		t.Fatalf("the address does not say that the site was withdrawn: %q", s.live("index.html"))
	}
	if n := s.count(`SELECT count(*) FROM public_sites WHERE id = $1 AND live_build = 0 AND withdrawn_at IS NOT NULL`, s.site); n != 1 {
		t.Fatal("the site is not withdrawn on record")
	}
}

func TestARollbackHoldsAgainstABuildThatBeganBefore(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.publish()
	s.asksForABuild()
	s.holding("file_quarantine", s.runBuilds, func() {
		s.owner.want(http.StatusNoContent, "POST", "/api/v1/sites/"+s.site+"/rollback", map[string]any{"number": 1})
	})
	if n := s.count(`SELECT live_build FROM public_sites WHERE id = $1`, s.site); n != 1 {
		t.Fatalf("build %d is live, and the person chose build 1", n)
	}
	if exists(t, filepath.Join(s.target(), "builds", "3")) {
		t.Error("the build that was dropped left its files")
	}
	s.publish()
	if n := s.count(`SELECT live_build FROM public_sites WHERE id = $1`, s.site); n != 4 {
		t.Fatalf("build %d is live after a new choice to publish, want 4", n)
	}
}

func TestABuildThatCannotBeStoredLeavesTheSiteOnRecord(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.owner.publish(s.home, "Welcome", 1, docWith("newer words"))
	s.sql(`CREATE FUNCTION refuse_live() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$`)
	s.sql(`CREATE TRIGGER refuse_live BEFORE UPDATE OF live_build ON public_sites FOR EACH ROW EXECUTE FUNCTION refuse_live()`)
	s.publish()
	if got := s.live("welcome.html"); !strings.Contains(got, "welcome words") {
		t.Fatalf("the address shows another build than the one on record: %q", got)
	}
}

// strayBuild points the address of the site at a build that is not on record, as a process
// leaves it that ends between the switch and the record.
func (s *siteEnv) strayBuild(number int, index string) {
	s.t.Helper()
	root := s.target()
	dir := filepath.Join(root, "builds", strconv.Itoa(number))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(index), 0o600); err != nil {
		s.t.Fatal(err)
	}
	live := filepath.Join(root, "live")
	if err := os.Remove(live); err != nil && !os.IsNotExist(err) {
		s.t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("builds", strconv.Itoa(number)), live); err != nil {
		s.t.Fatal(err)
	}
}

// closeAnotherPage makes the public rule run, over a page that is on no site.
func (s *siteEnv) closeAnotherPage() {
	s.t.Helper()
	s.owner.restrict(s.owner.page(s.space, nil, "Elsewhere", "x"), "view", s.owner.id)
	s.deliver()
}

func TestTheNextCheckPutsFilesRightThatWereSwitchedButNotStored(t *testing.T) {
	const strayNumber = 7
	t.Run("a live site goes back to the build on record", func(t *testing.T) {
		s := siteSetup(t)
		s.choose(s.home)
		s.publish()
		s.strayBuild(strayNumber, "stray")
		s.closeAnotherPage()
		if !strings.Contains(s.live("welcome.html"), "welcome words") {
			t.Fatalf("%q", s.live("index.html"))
		}
	})
	t.Run("a site that was never published shows nothing", func(t *testing.T) {
		s := siteSetup(t)
		s.strayBuild(strayNumber, "stray")
		s.closeAnotherPage()
		if got := s.live("index.html"); got != "" {
			t.Fatalf("%q", got)
		}
	})
	t.Run("a withdrawal that was not stored is finished", func(t *testing.T) {
		s := siteSetup(t)
		s.choose(s.home)
		s.publish()
		s.owner.want(http.StatusNoContent, "POST", "/api/v1/sites/"+s.site+"/withdraw", map[string]any{})
		withdrawn := s.live("index.html")
		s.publish()
		s.strayBuild(strayNumber, withdrawn)
		s.closeAnotherPage()
		if s.live("index.html") != withdrawn {
			t.Fatal("the site is open again")
		}
		if n := s.count(`SELECT count(*) FROM public_sites WHERE id = $1 AND live_build = 0 AND withdrawn_at IS NOT NULL`, s.site); n != 1 {
			t.Fatal("the site is not withdrawn on record")
		}
	})
}
