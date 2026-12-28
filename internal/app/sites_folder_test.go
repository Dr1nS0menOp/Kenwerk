// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/config"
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
	site, link := s.strangers()
	made := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if err := os.Chtimes(link, made, made); err != nil {
		t.Fatal(err)
	}
	unknown, err := s.app.Sites().FindUnknown(context.Background())
	if err != nil || len(unknown.Sites) != 1 || unknown.Sites[0] != filepath.Base(site) || len(unknown.Links) != 1 {
		t.Fatalf("unknown are %+v: %v", unknown, err)
	}
	if got := unknown.Links[0]; got.Hash != startOfHash(link) || !got.Changed.Equal(made) {
		t.Errorf("the link is reported as %+v", got)
	}
}

// startOfHash is what an operator finds with sha256sum, as docs/operations/public-sites.md says.
func startOfHash(link string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Base(link))))[:12]
}

func TestTheLogTellsWhichLinkIsLeftAloneWithoutItsAddress(t *testing.T) {
	dir, logs := t.TempDir(), &lockedBuffer{}
	e := newEnvLogging(t, func(c *config.Config) { c.PublishDir = dir }, slog.New(slog.NewJSONHandler(logs, nil)))
	s := &siteEnv{env: e, dir: dir}
	site, link := s.strangers()
	if err := s.app.Sites().ReportUnknownFolders(context.Background()); err != nil {
		t.Fatal(err)
	}
	said := logs.String()
	if !strings.Contains(said, filepath.Base(site)) || !strings.Contains(said, startOfHash(link)) {
		t.Errorf("the log does not tell which site and link are left alone: %s", said)
	}
	if strings.Contains(said, filepath.Base(link)) {
		t.Error("the log holds the secret address of a link")
	}
}

func TestAFolderThatCannotBeOpenedIsReportedAndDoesNotKeepADeletedSite(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	stranger := filepath.Join(s.dir, "handbook-01234567")
	if err := os.MkdirAll(stranger, 0o750); err != nil {
		t.Fatal(err)
	}
	// A link to itself refuses root as well, which a mode does not.
	if err := os.Symlink("builds", filepath.Join(stranger, "builds")); err != nil {
		t.Fatal(err)
	}
	target := s.target()
	s.sql(`DELETE FROM public_sites`)
	if err := s.app.Sites().Enforce(context.Background()); err != nil {
		t.Error("a folder of somebody else makes the check fail:", err)
	}
	if exists(t, target) {
		t.Error("the deleted site is still public")
	}
	unknown, err := s.app.Sites().FindUnknown(context.Background())
	if err != nil || !slices.Contains(unknown.Sites, filepath.Base(stranger)) {
		t.Errorf("the folder that cannot be opened is not reported: %+v, %v", unknown, err)
	}
}

func TestALinkThatCannotBeRemovedDoesNotKeepTheOthersPublic(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may remove every folder")
	}
	s := siteSetup(t)
	links := filepath.Join(s.dir, "links")
	stuck, other := filepath.Join(links, strings.Repeat("0a", 16)), filepath.Join(links, strings.Repeat("f0", 16))
	for _, link := range []string{stuck, other} {
		if err := os.MkdirAll(filepath.Join(link, "files"), 0o750); err != nil {
			t.Fatal(err)
		}
		s.sql(`INSERT INTO public_folders (mark) VALUES (encode(sha256(convert_to($1, 'UTF8')), 'hex'))`, filepath.Base(link))
	}
	if err := os.Chmod(stuck, 0o500); err != nil { //nolint:gosec // G302: the test is about a folder without a right to write
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) }) //nolint:gosec // G302: gives the folder back, so that it can be removed
	if err := s.app.Sites().Enforce(context.Background()); err == nil {
		t.Error("nobody hears that a link could not be removed")
	}
	if exists(t, other) {
		t.Error("the other link is still public")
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
