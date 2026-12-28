// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestASiteThatShowsNothingIsNotLookedAt(t *testing.T) {
	s := siteSetup(t)
	tx, _ := s.holder()
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM public_sites WHERE id = $1 FOR UPDATE`, s.site); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.app.Sites().Enforce(ctx); err != nil {
		t.Fatalf("the check waited for a site that was never published: %v", err)
	}
}

func TestALinkThatCannotBeWithdrawnDoesNotKeepTheOthersOpen(t *testing.T) {
	s := siteSetup(t)
	other := s.owner.page(s.space, nil, "Other", "other words")
	for _, page := range []string{s.home, other} {
		s.owner.ok("PUT", "/api/v1/pages/"+page+"/public-link", map[string]any{})
		s.owner.restrict(page, "view", s.owner.id)
	}
	s.sql(`CREATE FUNCTION refuse_first() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.page_id = (SELECT page_id FROM public_links ORDER BY id LIMIT 1) THEN RAISE EXCEPTION 'no'; END IF;
		RETURN NEW; END $$`)
	s.sql(`CREATE TRIGGER refuse_first BEFORE UPDATE ON public_links FOR EACH ROW EXECUTE FUNCTION refuse_first()`)
	if err := s.app.Sites().Enforce(context.Background()); err == nil {
		t.Error("a link that is still open counts as handled")
	}
	if n := s.count(`SELECT count(*) FROM public_links WHERE page_id = $1 AND withdrawn_at IS NULL`, other); n != 0 {
		t.Error("the link after the one that failed is open")
	}
	s.sql(`DROP TRIGGER refuse_first ON public_links`)
	s.deliver()
	if live, folders := s.openLinks(); live != 0 || folders != 0 {
		t.Errorf("the next check left links open: %d on record, %d folders", live, folders)
	}
}

func TestTheRegularCheckClosesWhatNoEventClosed(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.owner.ok("PUT", "/api/v1/pages/"+s.home+"/public-link", map[string]any{})
	s.deliver()
	s.owner.restrict(s.home, "view", s.owner.id)
	s.sql(`DELETE FROM outbox_events`)
	s.runTask("check-public-sites")
	if s.live("welcome.html") != "" {
		t.Error("the page is still on the site")
	}
	if live, folders := s.openLinks(); live != 0 || folders != 0 {
		t.Errorf("its public link is open: %d on record, %d folders", live, folders)
	}
}

func TestChoosingPagesWhileTheSiteIsDeletedDoesNotDeadlock(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	const gate = 471147
	s.sql(`CREATE FUNCTION wait_at_gate() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock(471147); RETURN NULL; END $$`)
	s.sql(`CREATE TRIGGER wait_at_gate BEFORE INSERT ON public_site_pages FOR EACH STATEMENT EXECUTE FUNCTION wait_at_gate()`)
	tx, _ := s.holder()
	if _, err := tx.Exec(context.Background(), `SELECT pg_advisory_xact_lock($1)`, gate); err != nil {
		t.Fatal(err)
	}
	chosen, deleted := make(chan int, 1), make(chan int, 1)
	go func() {
		status, _ := s.owner.do("PUT", "/api/v1/sites/"+s.site+"/pages", map[string]any{"page_ids": []string{s.home}})
		chosen <- status
	}()
	s.waitForLockWaits(1)
	go func() {
		status, _ := s.owner.do("DELETE", "/api/v1/sites/"+s.site, nil)
		deleted <- status
	}()
	s.waitForLockWaits(2)
	if err := tx.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if status := <-chosen; status != http.StatusNoContent {
		t.Errorf("choosing pages: %d", status)
	}
	if status := <-deleted; status != http.StatusNoContent {
		t.Errorf("deleting the site: %d", status)
	}
}
