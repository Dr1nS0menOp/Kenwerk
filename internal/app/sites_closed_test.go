// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
)

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

// purge deletes for good what is in the trash. A space takes an administrator of the
// installation, and a page one of its space.
func (s *siteEnv) purge(who *user, object string) {
	s.t.Helper()
	item := s.scalar(`SELECT id::text FROM trash_items WHERE object_id = $1`, object)
	who.want(http.StatusNoContent, "DELETE", "/api/v1/trash/"+item, nil)
}

func TestNothingOfAPurgedSpaceStaysInTheFolderForSites(t *testing.T) {
	for name, between := range map[string]func(s *siteEnv){
		"before the event of the trash is handled": func(*siteEnv) {},
		"after it is handled":                      func(s *siteEnv) { s.deliver() },
	} {
		t.Run(name, func(t *testing.T) {
			s := siteSetup(t)
			s.choose(s.home)
			s.publish()
			s.deliver()
			target := s.target()
			s.owner.ok("DELETE", "/api/v1/spaces/"+s.space, nil)
			between(s)
			s.purge(s.admin, s.space)
			s.deliver()
			if exists(t, target) {
				t.Fatal("the folder of the site is still there")
			}
		})
	}
}

func TestTheFolderOfASiteThatIsMadeOrBuiltStays(t *testing.T) {
	s := siteSetup(t)
	written := filepath.Join(s.target(), "builds", "1")
	if err := os.MkdirAll(written, 0o750); err != nil {
		t.Fatal(err)
	}
	s.sql(`INSERT INTO public_site_builds (site_id, number, state) VALUES ($1, 1, 'building')`, s.site)
	noSites := []string{"certificates", "backup-20260101"}
	// A site that was made here has an id that ends like the second name.
	s.sql(`INSERT INTO public_folders (mark) VALUES ('20260101')`)
	for _, name := range noSites {
		if err := os.MkdirAll(filepath.Join(s.dir, name), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	s.closeAnotherPage()
	if !exists(t, written) {
		t.Error("the folder of a build that is being written is gone")
	}
	for _, name := range noSites {
		if !exists(t, filepath.Join(s.dir, name)) {
			t.Errorf("%s is no site, and it is gone", name)
		}
	}
}

func TestABuildThatNeverEndedLeavesNoFiles(t *testing.T) {
	s := siteSetup(t)
	written := filepath.Join(s.target(), "builds", "1")
	if err := os.MkdirAll(written, 0o750); err != nil {
		t.Fatal(err)
	}
	s.sql(`INSERT INTO public_site_builds (site_id, number, state, started_at) VALUES ($1, 1, 'building', now() - interval '2 days')`, s.site)
	s.closeAnotherPage()
	if exists(t, written) {
		t.Fatal("the files of a build that ended two days ago are there")
	}
}

func TestAnEarlierBuildOfAPurgedPageIsNotKept(t *testing.T) {
	s := siteSetup(t)
	other := s.owner.page(s.space, nil, "Other", "other words")
	s.choose(s.home, other)
	s.publish()
	s.choose(s.home)
	s.publish()
	earlier := filepath.Join(s.target(), "builds", "1")
	if !exists(t, earlier) {
		t.Fatal("the earlier build was not kept")
	}
	s.owner.ok("DELETE", "/api/v1/pages/"+other, nil)
	s.purge(s.owner, other)
	s.deliver()
	if exists(t, earlier) {
		t.Error("the files of an earlier build hold a page that was deleted for good")
	}
	if n := s.count(`SELECT count(*) FROM public_site_builds WHERE site_id = $1 AND number = 1`, s.site); n != 0 {
		t.Error("that build is still on record")
	}
	if !strings.Contains(s.live("welcome.html"), "welcome words") {
		t.Error("the live build was touched")
	}
}

// pairSite is a public site of the published space of a pair.
func pairSite(t *testing.T, key string) (pubWorld, *siteEnv) {
	t.Helper()
	dir := t.TempDir()
	e := newEnvWith(t, func(c *config.Config) { c.PublishDir = dir })
	root := e.user("admin@example.com", identity.AllGlobalPermissions...)
	root.want(http.StatusNoContent, "PUT", "/api/v1/admin/export-policy", map[string]any{"rules": []any{}, "limits": map[string]any{
		"max_export_mib": 100, "max_import_mib": 100, "public_sites_enabled": true, "public_links_enabled": true}})
	w := newPubWorld(e, key)
	s := &siteEnv{env: e, dir: dir, owner: w.admin, admin: root, space: w.published}
	s.site = w.admin.ok("POST", "/api/v1/spaces/"+w.published+"/sites", map[string]any{"name": siteName, "address": "https://docs.example.org"})["id"].(string)
	return w, s
}

// showTwin puts a page of the published space on the site and under a public link.
func (s *siteEnv) showTwin(twin string) {
	s.t.Helper()
	s.choose(twin)
	s.publish()
	s.owner.ok("PUT", "/api/v1/pages/"+twin+"/public-link", map[string]any{})
	s.deliver()
	if !strings.Contains(s.live("retired.html"), "retired words") {
		s.t.Fatal("the page is not on the site")
	}
}

func (s *siteEnv) wantTwinClosed() {
	s.t.Helper()
	if strings.Contains(s.live("retired.html"), "retired words") {
		s.t.Error("the page is still on the site")
	}
	if live, folders := s.openLinks(); live != 0 || folders != 0 {
		s.t.Errorf("its public link is open: %d on record, %d folders", live, folders)
	}
}

func TestATwinThatIsTakenOffLeavesTheSiteAndItsLink(t *testing.T) {
	w, s := pairSite(t, "TAKEN")
	page := w.page(w.writer, w.draftHome, "Retired", "retired words")
	w.release(w.admin, page, "")
	s.showTwin(w.twin(page))
	w.runAll(w.admin, runBody{"scope": "take_off", "page_ids": []string{page}}, "Retired")
	s.deliver()
	s.wantTwinClosed()
}

func TestATwinReleasedBelowARestrictionLeavesTheSiteAndItsLink(t *testing.T) {
	w, s := pairSite(t, "BELOW")
	closed := w.page(w.writer, w.draftHome, "Closed", "x")
	page := w.page(w.writer, w.draftHome, "Retired", "retired words")
	w.release(w.admin, closed, "")
	w.release(w.admin, page, "")
	s.showTwin(w.twin(page))
	w.admin.restrict(w.twin(closed), "view", w.admin.id)
	s.deliver()
	if !strings.Contains(s.live("retired.html"), "retired words") {
		t.Fatal("the page left the site before it was moved")
	}
	w.writer.ok("POST", "/api/v1/pages/"+page+"/move", map[string]any{"parent_id": closed})
	// The event of the move is about the page in the draft space, and comes before the release.
	s.deliver()
	if !strings.Contains(s.live("retired.html"), "retired words") {
		t.Fatal("the page left the site before it was released")
	}
	w.release(w.admin, page, "")
	s.deliver()
	s.wantTwinClosed()
}

func TestARebuildThatRunsOutOfTimeTakesTheSiteDownAndKeepsNobodyWaiting(t *testing.T) {
	s := siteSetup(t)
	other := s.owner.page(s.space, nil, "Other", "other words")
	second := s.owner.ok("POST", "/api/v1/spaces/"+s.space+"/sites", map[string]any{"name": siteName})["id"].(string)
	for _, site := range []string{second, s.site} {
		s.site = site
		s.choose(s.home, other)
		s.publish()
	}
	s.owner.ok("PUT", "/api/v1/pages/"+s.home+"/public-link", map[string]any{})
	s.deliver()
	s.owner.restrict(s.home, "view", s.owner.id)

	tx, _ := s.holder()
	if _, err := tx.Exec(context.Background(), `LOCK TABLE file_quarantine IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	const handlerTime = 8 * time.Second // longer than what a rebuild leaves of it
	ctx, cancel := context.WithTimeout(context.Background(), handlerTime)
	defer cancel()
	if err := s.app.Sites().Enforce(ctx); err != nil {
		t.Errorf("Enforce: %v", err)
	}
	for _, site := range []string{second, s.site} {
		s.site = site
		if !strings.Contains(s.live("index.html"), "withdrawn") {
			t.Errorf("site %s is not withdrawn: %q", site, s.live("index.html"))
		}
	}
	if live, folders := s.openLinks(); live != 0 || folders != 0 {
		t.Errorf("the public link is open: %d on record, %d folders", live, folders)
	}
	if ctx.Err() != nil {
		t.Error("nothing of the time was left")
	}
}

func TestASiteIsNotTakenDownBecauseTheProcessStops(t *testing.T) {
	s := siteSetup(t)
	other := s.owner.page(s.space, nil, "Other", "other words")
	s.choose(s.home, other)
	s.publish()
	s.owner.restrict(s.home, "view", s.owner.id)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	tx, _ := s.holder()
	if _, err := tx.Exec(ctx, `LOCK TABLE file_quarantine IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- s.app.Sites().Enforce(ctx) }()
	s.waitForLockWaits(1)
	stop()
	if err := <-ended; err == nil {
		t.Fatal("the event counts as handled")
	}
	if err := tx.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.deliver()
	if s.live("welcome.html") != "" || !strings.Contains(s.live("other.html"), "other words") {
		t.Fatal("the next try did not build the site again")
	}
}

func TestTheBuildOnRecordIsTheOneThatIsShownAndJudged(t *testing.T) {
	s := siteSetup(t)
	other := s.owner.page(s.space, nil, "Other", "other words")
	s.choose(other)
	s.publish()
	s.choose(other, s.home)
	s.publish()
	s.sql(`UPDATE public_site_builds SET state = 'live' WHERE site_id = $1`, s.site)
	s.sql(`UPDATE public_sites SET live_build = 1 WHERE id = $1`, s.site)
	s.owner.restrict(s.home, "view", s.owner.id)
	s.deliver()
	if strings.Contains(s.live("welcome.html"), "welcome words") {
		t.Fatal("the build on record was judged, and another one is shown")
	}
}

func TestALiveBuildThatIsNotOnRecordDoesNotStay(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.sql(`DELETE FROM public_site_builds WHERE site_id = $1`, s.site)
	s.owner.restrict(s.home, "view", s.owner.id)
	s.deliver()
	if strings.Contains(s.live("welcome.html"), "welcome words") {
		t.Fatal("a build without a record counts as fit")
	}
	// The files of a build that counts as fit go as strays, and then nothing answers.
	if s.live("index.html") == "" {
		t.Fatal("the address shows nothing at all")
	}
}

// shownFile puts a page with a file on the site and under a public link, and gives both ids.
func (s *siteEnv) shownFile() (page, file string) {
	s.t.Helper()
	page = s.owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": s.space, "title": "Papers"})["id"].(string)
	file = s.owner.file(page, "plan.txt", "file words")
	s.owner.publish(page, "Papers", 0, map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "image", "attrs": map[string]any{"attachment_id": file, "alt": "The plan"}}}})
	s.choose(page)
	s.publish()
	s.owner.ok("PUT", "/api/v1/pages/"+page+"/public-link", map[string]any{})
	if s.live("files/1.txt") != "file words" {
		s.t.Fatal("the file is not on the site")
	}
	return page, file
}

// waysAFileGoes are all after which a file that is shown may not be public any more.
func waysAFileGoes() map[string]func(s *siteEnv, file string) {
	return map[string]func(s *siteEnv, file string){
		"deleted": func(s *siteEnv, file string) { s.owner.want(204, "DELETE", "/api/v1/attachments/"+file, nil) },
		"deleted for good": func(s *siteEnv, file string) {
			s.owner.want(204, "DELETE", "/api/v1/attachments/"+file, nil)
			s.purge(s.owner, file)
		},
		"moved to another page": func(s *siteEnv, file string) {
			s.owner.ok("POST", "/api/v1/attachments/"+file+"/move", map[string]any{"page_id": s.home})
		},
		"its version removed": func(s *siteEnv, file string) {
			if status, body := s.owner.uploadVersion(file, "plan.txt", "newer words"); status >= 300 {
				s.t.Fatalf("a new version: %d %s", status, body)
			}
			s.owner.want(204, "DELETE", "/api/v1/attachments/"+file+"/versions/1", nil)
		},
		"rejected by the scanner": func(s *siteEnv, file string) {
			s.sql(`INSERT INTO file_quarantine (id, object_key, attachment_id, state, scanned_at)
				SELECT gen_random_uuid(), object_key, attachment_id, 'rejected', now() FROM attachment_versions WHERE attachment_id = $1`, file)
			s.sql(`INSERT INTO outbox_events (id, type, payload) SELECT gen_random_uuid(), 'attachment.scan_rejected',
				jsonb_build_object('attachment_id', id, 'page_id', page_id, 'space_id', space_id) FROM attachments WHERE id = $1`, file)
		},
	}
}

func TestAFileThatMayNotBeShownLeavesTheSiteAndTheLink(t *testing.T) {
	for name, take := range waysAFileGoes() {
		for _, kept := range []bool{true, false} {
			title := name
			if !kept {
				title += ", of a build without a list of its files"
			}
			t.Run(title, func(t *testing.T) {
				s := siteSetup(t)
				_, file := s.shownFile()
				if !kept {
					s.sql(`UPDATE public_site_builds SET report = report - 'files' WHERE site_id = $1`, s.site)
					s.sql(`UPDATE public_links SET files = NULL`)
				}
				// The file was there before the link, and both longer ago than a clock can be off.
				s.sql(`UPDATE attachment_versions SET created_at = created_at - interval '2 minutes'`)
				s.sql(`UPDATE public_links SET created_at = created_at - interval '1 minute'`)
				take(s, file)
				s.deliver()
				if s.live("files/1.txt") == "file words" {
					t.Error("the file is still on the site")
				}
				if s.live("papers.html") == "" {
					t.Error("the page itself left the site")
				}
				if live, folders := s.openLinks(); live != 0 || folders != 0 {
					t.Errorf("the public link that holds it is open: %d on record, %d folders", live, folders)
				}
			})
		}
	}
}

func TestAChangeOfAFileThatIsNotShownLeavesSiteAndLinkAlone(t *testing.T) {
	s := siteSetup(t)
	page, file := s.shownFile()
	notShown := s.owner.file(page, "private.txt", "not shown")
	if status, body := s.owner.uploadVersion(file, "plan.txt", "newer words"); status >= 300 {
		t.Fatalf("a new version: %d %s", status, body)
	}
	s.owner.want(204, "DELETE", "/api/v1/attachments/"+notShown, nil)
	s.deliver()
	if n := s.auditActions("site.published"); n != 1 || s.live("files/1.txt") != "file words" {
		t.Errorf("%d builds went live, want the first one alone", n)
	}
	if live, folders := s.openLinks(); live != 1 || folders != 1 {
		t.Errorf("the link is not open: %d on record, %d folders", live, folders)
	}
}

func TestTheNextCheckFindsAFileThatWasDeletedForGood(t *testing.T) {
	s := siteSetup(t)
	_, file := s.shownFile()
	s.owner.want(204, "DELETE", "/api/v1/attachments/"+file, nil)
	s.purge(s.owner, file)
	s.sql(`DELETE FROM outbox_events`)
	s.closeAnotherPage()
	if s.live("files/1.txt") == "file words" {
		t.Error("the file is still on the site")
	}
	if live, folders := s.openLinks(); live != 0 || folders != 0 {
		t.Errorf("the public link that holds it is open: %d on record, %d folders", live, folders)
	}
}
