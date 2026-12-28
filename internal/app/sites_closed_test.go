// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
