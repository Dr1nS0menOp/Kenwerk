// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeLinkWhile asks for a public link of the home page, holds it after its check and before it
// writes anything, runs closePage and delivers its events, and gives the answer.
func (s *siteEnv) makeLinkWhile(closePage func()) (int, string) {
	s.t.Helper()
	ctx := context.Background()
	tx, err := s.app.Pool().Begin(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The build lists the files of the page with their scan state; the check before it does not.
	if _, err := tx.Exec(ctx, `LOCK TABLE file_quarantine IN ACCESS EXCLUSIVE MODE`); err != nil {
		s.t.Fatal(err)
	}
	type answer struct {
		status int
		body   string
	}
	done := make(chan answer, 1)
	go func() {
		status, body := s.owner.do("PUT", "/api/v1/pages/"+s.home+"/public-link", map[string]any{})
		done <- answer{status, body}
	}()
	s.waitForLockWaits(1)
	closePage()
	s.deliver()
	if err := tx.Rollback(ctx); err != nil {
		s.t.Fatal(err)
	}
	a := <-done
	return a.status, a.body
}

// openLinks counts the links that are live and the folders the world can read.
func (s *siteEnv) openLinks() (live, folders int) {
	s.t.Helper()
	entries, err := os.ReadDir(filepath.Join(s.dir, "links"))
	if err != nil && !os.IsNotExist(err) {
		s.t.Fatal(err)
	}
	return s.count(`SELECT count(*) FROM public_links WHERE withdrawn_at IS NULL`), len(entries)
}

func TestALinkOfAPageThatClosesMeanwhileIsNotLeftOpen(t *testing.T) {
	for name, closePage := range map[string]func(s *siteEnv){
		"restricted": func(s *siteEnv) { s.owner.restrict(s.home, "view", s.owner.id) },
		"archived":   func(s *siteEnv) { s.owner.ok("POST", "/api/v1/pages/"+s.home+"/archive", map[string]any{}) },
		"trashed":    func(s *siteEnv) { s.owner.ok("DELETE", "/api/v1/pages/"+s.home, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			s := siteSetup(t)
			status, body := s.makeLinkWhile(func() { closePage(s) })
			if live, folders := s.openLinks(); live != 0 || folders != 0 {
				t.Errorf("%d links on record and %d folders open, want none", live, folders)
			}
			if status != http.StatusConflict || !strings.Contains(body, "page_not_public") {
				t.Errorf("answer %d %s, want 409 page_not_public", status, body)
			}
		})
	}
}

func TestALinkThatCouldNotBeWithdrawnIsAnErrorAndGoesWithTheNextCheck(t *testing.T) {
	s := siteSetup(t)
	other := s.owner.page(s.space, nil, "Other", "x")
	s.sql(`CREATE FUNCTION refuse_withdrawal() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$`)
	s.sql(`CREATE TRIGGER refuse_withdrawal BEFORE UPDATE ON public_links FOR EACH ROW EXECUTE FUNCTION refuse_withdrawal()`)
	status, _ := s.makeLinkWhile(func() { s.owner.restrict(s.home, "view", s.owner.id) })
	if status != http.StatusInternalServerError {
		t.Errorf("answer %d, want 500", status)
	}
	if live, _ := s.openLinks(); live != 1 {
		t.Fatalf("%d links on record, want the one that could not be withdrawn", live)
	}

	s.sql(`DROP TRIGGER refuse_withdrawal ON public_links`)
	s.owner.restrict(other, "view", s.owner.id)
	s.deliver()
	if live, folders := s.openLinks(); live != 0 || folders != 0 {
		t.Fatalf("%d links on record and %d folders open after the next check, want none", live, folders)
	}
}
