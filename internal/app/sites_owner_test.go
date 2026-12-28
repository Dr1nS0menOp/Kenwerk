// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const ownerOfFolder = ".kenwerk-installation"

// strangers makes a site and a public link in the folder that are not on record here.
func (s *siteEnv) strangers() (site, link string) {
	s.t.Helper()
	site = filepath.Join(s.dir, "handbook-01234567")
	link = filepath.Join(s.dir, "links", strings.Repeat("ab", 16))
	for _, dir := range []string{filepath.Join(site, "builds", "1"), link} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			s.t.Fatal(err)
		}
	}
	return site, link
}

func (s *siteEnv) folderOwner() string {
	s.t.Helper()
	owner, err := os.ReadFile(filepath.Join(s.dir, ownerOfFolder))
	if err != nil {
		s.t.Fatal(err)
	}
	return strings.TrimSpace(string(owner))
}

func (s *siteEnv) installation() string {
	s.t.Helper()
	return s.scalar(`SELECT origin_instance_id::text FROM spaces WHERE id = $1`, s.space)
}

func TestTheFolderOfAnotherInstallationIsLeftAlone(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.owner.ok("PUT", "/api/v1/pages/"+s.home+"/public-link", map[string]any{})
	other := s.owner.page(s.space, nil, "Other", "x")
	site, link := s.strangers()
	const stranger = "0192f0c1-0000-7000-8000-000000000001"
	if err := os.WriteFile(filepath.Join(s.dir, ownerOfFolder), []byte(stranger+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	s.owner.restrict(s.home, "view", s.owner.id)
	s.deliver()
	if !exists(t, site) || !exists(t, link) {
		t.Error("a site or a link of the other installation is gone")
	}
	if s.folderOwner() != stranger {
		t.Error("the folder was taken over")
	}
	// What this installation made there itself still has to close.
	if s.live("welcome.html") != "" || !strings.Contains(s.live("index.html"), "withdrawn") {
		t.Error("its own site holds a closed page")
	}
	if n := s.count(`SELECT count(*) FROM public_links WHERE withdrawn_at IS NULL`); n != 0 {
		t.Error("its own link of a closed page is open")
	}

	for _, ask := range []struct{ method, path string }{
		{"POST", "/api/v1/sites/" + s.site + "/publish"}, {"PUT", "/api/v1/pages/" + other + "/public-link"},
	} {
		if answer := s.owner.want(http.StatusConflict, ask.method, ask.path, map[string]any{"confirm": siteName}); !strings.Contains(answer, "publish_folder_taken") {
			t.Errorf("%s: %s", ask.path, answer)
		}
	}
}

func TestAFolderWithoutAnOwnerIsTakenOverAndTidied(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	if err := os.Remove(filepath.Join(s.dir, ownerOfFolder)); err != nil {
		t.Fatal(err)
	}
	site, link := s.strangers()
	s.closeAnotherPage()
	if s.folderOwner() != s.installation() {
		t.Errorf("the owner is %q", s.folderOwner())
	}
	if exists(t, site) || exists(t, link) {
		t.Error("a site or a link that is not on record is still there")
	}
	if !strings.Contains(s.live("welcome.html"), "welcome words") {
		t.Error("the site on record is gone")
	}
}

func TestNodesThatStartAtOnceMakeOneOwner(t *testing.T) {
	s := siteSetup(t)
	if err := os.RemoveAll(filepath.Join(s.dir, ownerOfFolder)); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	const nodes = 8
	for range nodes {
		wg.Go(func() {
			if err := s.app.Sites().ClaimFolder(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || s.folderOwner() != s.installation() {
		t.Fatalf("%d entries, the owner is %q", len(entries), s.folderOwner())
	}
}
