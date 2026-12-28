// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/db"
)

// strangers makes a site and a public link in the folder that this installation did not make.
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

func TestSitesAndLinksOfAnotherInstallationAreLeftAloneAndReported(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.owner.ok("PUT", "/api/v1/pages/"+s.home+"/public-link", map[string]any{})
	site, link := s.strangers()

	s.closeAnotherPage()
	s.owner.restrict(s.home, "view", s.owner.id)
	s.deliver()
	if !exists(t, site) || !exists(t, link) {
		t.Error("a site or a link of the other installation is gone")
	}
	// What this installation made there itself still has to close.
	if s.live("welcome.html") != "" {
		t.Error("its own site holds a closed page")
	}
	if live, folders := s.openLinks(); live != 0 || folders != 1 {
		t.Errorf("its own link of a closed page is open: %d on record, %d folders", live, folders)
	}
}

func TestWhatThisInstallationDidNotMakeIsReported(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.owner.ok("PUT", "/api/v1/pages/"+s.home+"/public-link", map[string]any{})
	site, _ := s.strangers()
	sites, links, err := s.app.Sites().UnknownFolders(context.Background())
	if err != nil || len(sites) != 1 || sites[0] != filepath.Base(site) || links != 1 {
		t.Errorf("unknown are the sites %q and %d links: %v", sites, links, err)
	}
}

func TestTheFolderOfASiteThatIsLiveStays(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.closeAnotherPage()
	if !strings.Contains(s.live("welcome.html"), "welcome words") {
		t.Error("a check of what is public took a live site away")
	}
}

func TestTheFolderOfALinkGoesWhenItsPageIsDeletedForGood(t *testing.T) {
	s := siteSetup(t)
	page := s.owner.page(s.space, nil, "Leaflet", "x")
	s.owner.ok("PUT", "/api/v1/pages/"+page+"/public-link", map[string]any{})
	s.owner.ok("DELETE", "/api/v1/pages/"+page, nil)
	s.purge(s.owner, page)
	s.deliver()
	if live, folders := s.openLinks(); live != 0 || folders != 0 {
		t.Errorf("%d links on record, %d folders", live, folders)
	}
}

func TestTheFolderOfALinkGoesOnlyWhenItsMakingWasCutOff(t *testing.T) {
	s := siteSetup(t)
	made := filepath.Join(s.dir, "links", strings.Repeat("cd", 16))
	if err := os.MkdirAll(made, 0o750); err != nil {
		t.Fatal(err)
	}
	s.sql(`INSERT INTO public_folders (mark, building_since) VALUES (encode(sha256(convert_to($1, 'UTF8')), 'hex'), now())`, filepath.Base(made))
	s.closeAnotherPage()
	if !exists(t, made) {
		t.Fatal("the folder of a link that is being made is gone")
	}
	s.sql(`UPDATE public_folders SET building_since = building_since - interval '2 days'`)
	s.closeAnotherPage()
	if exists(t, made) {
		t.Error("what was left when the making stopped is still public")
	}
}

func TestWhatThePreviousReleaseMadeIsKnownAsMadeHere(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.owner.ok("PUT", "/api/v1/pages/"+s.home+"/public-link", map[string]any{})
	target := s.target()
	s.sql(`DELETE FROM public_folders`)
	s.closeAnotherPage()
	s.sql(`DELETE FROM public_sites`)
	s.sql(`DELETE FROM public_links`)
	s.closeAnotherPage()
	if _, folders := s.openLinks(); exists(t, target) || folders != 0 {
		t.Errorf("the site is there: %t, and %d links", exists(t, target), folders)
	}
}

func TestTheUpgradeKnowsASiteThatWasDeletedBefore(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	target := s.target()
	if err := s.app.SealAudit(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.sql(`DELETE FROM public_sites`)
	s.sql(`DELETE FROM public_folders`)
	s.closeAnotherPage()
	if !exists(t, target) {
		t.Fatal("a folder that is not known as made here is gone")
	}
	migrations, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.Name == "public_links_and_folders" {
			s.sql(m.SQL)
		}
	}
	s.closeAnotherPage()
	if exists(t, target) {
		t.Error("the folder of the deleted site is still public")
	}
}
