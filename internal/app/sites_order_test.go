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
)

func TestACleanUpThatFailsDoesNotKeepAClosedPagePublic(t *testing.T) {
	s := siteSetup(t)
	other := s.owner.page(s.space, nil, "Other", "other words")
	s.choose(s.home, other)
	s.publish()
	s.owner.restrict(s.home, "view", s.owner.id)
	s.sql(`CREATE FUNCTION refuse_forget() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$`)
	s.sql(`CREATE TRIGGER refuse_forget BEFORE DELETE ON public_site_builds FOR EACH STATEMENT EXECUTE FUNCTION refuse_forget()`)
	if err := s.app.Sites().Enforce(context.Background()); err == nil {
		t.Error("nobody hears that the clean-up failed")
	}
	if s.live("welcome.html") != "" {
		t.Error("the closed page is still on the site")
	}
	if !strings.Contains(s.live("other.html"), "other words") {
		t.Error("the site was taken down, and only its clean-up failed")
	}
}

func TestAFolderThatCannotBeRemovedDoesNotKeepAClosedPagePublic(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may remove every folder")
	}
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	stray := filepath.Join(s.target(), "builds", "9")
	if err := os.MkdirAll(stray, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stray, "index.html"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stray, 0o500); err != nil { //nolint:gosec // G302: the test is about a folder without a right to write
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stray, 0o700) }) //nolint:gosec // G302: gives the folder back, so that it can be removed
	s.owner.restrict(s.home, "view", s.owner.id)
	if err := s.app.Sites().Enforce(context.Background()); err == nil {
		t.Error("nobody hears that the clean-up failed")
	}
	if s.live("welcome.html") != "" {
		t.Error("the closed page is still on the site")
	}
}

// outOfTime closes a page of a site and lets the time for the rebuild without it run out.
func (s *siteEnv) outOfTime() {
	s.t.Helper()
	s.owner.restrict(s.home, "view", s.owner.id)
	tx, _ := s.holder()
	if _, err := tx.Exec(context.Background(), `LOCK TABLE file_quarantine IN ACCESS EXCLUSIVE MODE`); err != nil {
		s.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	if err := s.app.Sites().Enforce(ctx); err != nil {
		s.t.Fatal(err)
	}
	if err := tx.Rollback(context.Background()); err != nil {
		s.t.Fatal(err)
	}
	if !strings.Contains(s.live("index.html"), "withdrawn") {
		s.t.Fatal("the site was not taken down")
	}
}

func TestASiteThatWasOnlyShortOfTimeComesBackWithoutTheClosedPage(t *testing.T) {
	s := siteSetup(t)
	other := s.owner.page(s.space, nil, "Other", "other words")
	s.choose(s.home, other)
	s.publish()
	s.outOfTime()
	s.runTask("build-sites")
	if !strings.Contains(s.live("other.html"), "other words") {
		t.Error("the site stayed down")
	}
	if s.live("welcome.html") != "" {
		t.Error("the closed page came back")
	}
}

func TestASiteThatAPersonWithdrewIsNotBuiltAgain(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.sql(`UPDATE public_sites SET build_requested = now() WHERE id = $1`, s.site)
	s.owner.want(http.StatusNoContent, "POST", "/api/v1/sites/"+s.site+"/withdraw", map[string]any{})
	// A node of the previous release builds whatever has a request.
	if n := s.count(`SELECT count(*) FROM public_sites WHERE build_requested IS NOT NULL`); n != 0 {
		t.Error("the withdrawn site still has a request for a build")
	}
	s.runTask("build-sites")
	if !strings.Contains(s.live("index.html"), "withdrawn") {
		t.Fatal("the site is back")
	}
}
