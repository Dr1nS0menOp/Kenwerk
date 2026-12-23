// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// storeBased is a store by a browser that noted which version the shared draft agrees with.
func (l liveTeam) storeBased(title, words string, base int, writers ...*user) (int, string) {
	authors := []string{}
	for _, w := range writers {
		authors = append(authors, w.id)
	}
	body, err := json.Marshal(map[string]any{"state": "AQID", "title": title, "document": para(words), "authors": authors, "base": base})
	if err != nil {
		return 0, err.Error()
	}
	return l.service("PUT", "/collab/documents/"+l.doc, string(body))
}

func (l liveTeam) draft(title, words string, base int) {
	l.e.t.Helper()
	if status, out := l.storeBased(title, words, base, l.editor); status != 204 {
		l.e.t.Fatalf("status %d: %s", status, out)
	}
}

// ordinaryTeam is a team whose published page is not live yet.
func ordinaryTeam(t *testing.T) liveTeam {
	t.Helper()
	c := newCollabTeam(t)
	return liveTeam{collabTeam: c, doc: c.page}
}

func TestConvertingAsksAgainBeforeAnOlderDraftReplacesNewerContent(t *testing.T) {
	for name, base := range map[string]int{"older": 1, "no such version": 999} {
		t.Run(name, func(t *testing.T) {
			l := ordinaryTeam(t)
			l.draft("Shared", "old words", base)
			l.editor.publish(l.doc, "Shared", 1, para("newer words"))
			body := map[string]any{"kind": "live", "publish_draft": true}
			got := l.editor.want(409, "POST", "/api/v1/pages/"+l.doc+"/kind", body)
			if !strings.Contains(got, "newer_content_replaced") {
				t.Fatalf("newer content is not replaced on the first yes: %s", got)
			}
			if _, doc := headOf(l.reader, l.doc); !strings.Contains(doc, "newer words") {
				t.Fatalf("a refused conversion changes nothing: %s", doc)
			}
			body["replace_newer"] = true
			l.editor.ok("POST", "/api/v1/pages/"+l.doc+"/kind", body)
			if _, doc := headOf(l.reader, l.doc); !strings.Contains(doc, "old words") {
				t.Fatalf("the second yes publishes the draft: %s", doc)
			}
		})
	}
}

func TestConvertingKeepsANameGivenSinceTheDraft(t *testing.T) {
	l := ordinaryTeam(t)
	l.draft("Shared", "typed words", 1)
	l.editor.ok("PATCH", "/api/v1/pages/"+l.doc, map[string]any{"title": "Renamed"})
	got := l.editor.ok("POST", "/api/v1/pages/"+l.doc+"/kind", map[string]any{"kind": "live", "publish_draft": true})
	if got["title"] != "Renamed" {
		t.Fatalf("the newer name stays: %v", got["title"])
	}
	title := func() any { return l.editor.ok("GET", "/api/v1/pages/"+l.doc, nil)["title"] }
	// The shared draft still holds the name it began with.
	l.draft("Shared", "typed more", 2)
	l.run()
	if title() != "Renamed" {
		t.Fatalf("the next version undoes the rename: %v", title())
	}
	l.draft("Retitled", "typed more", 2)
	l.run()
	if title() != "Retitled" {
		t.Fatalf("a name changed in the draft is not published: %v", title())
	}
}

func TestConvertingTakesThePageOffItsSiteAndLink(t *testing.T) {
	s := siteSetup(t, func(c *config.Config) { c.CollabURL, c.CollabToken = "http://127.0.0.1:1", collabToken })
	page := s.owner.page(s.space, nil, "Running notes", "open words")
	s.choose(page)
	s.publish()
	path := s.owner.ok("PUT", "/api/v1/pages/"+page+"/public-link", map[string]any{})["path"].(string)
	if s.live("running-notes.html") == "" || linkFile(s, path, "index.html") == "" {
		t.Fatal("the page is not public to begin with")
	}
	s.owner.ok("POST", "/api/v1/pages/"+page+"/kind", map[string]any{"kind": "live"})
	s.deliver()
	if s.live("running-notes.html") != "" {
		t.Fatal("still on the site")
	}
	if linkFile(s, path, "index.html") != "" {
		t.Fatal("still behind its link")
	}
}

func TestANotedVersionThatDoesNotExistIsIgnored(t *testing.T) {
	l := newLiveTeam(t)
	l.draft("Notes", "typed", 1)
	l.run()
	l.editor.publish(l.doc, "Notes", 2, para("by a script"))
	l.draft("Notes", "typed more", 999)
	l.run()
	if l.versions() != 3 || l.paused() != "changed" {
		t.Fatalf("versions %d, paused %q", l.versions(), l.paused())
	}
	l.editor.want(409, "POST", "/api/v1/pages/"+l.doc+"/publish",
		map[string]any{"title": "Notes", "document": para("typed more"), "base_version": 999, "shared_draft": true})
}

func TestAStoreThatNamesNobodyDoesNotKeepTheWriterBefore(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("one"), l.editor)
	l.store("Notes", liveParagraph("two"))
	l.run()
	if l.versions() != 1 || l.paused() != "writer" {
		t.Fatalf("versions %d, paused %q", l.versions(), l.paused())
	}
}

func TestArchivingWithTextWaitingPausesAndSaysSo(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("waiting"), l.editor)
	l.editor.ok("POST", "/api/v1/pages/"+l.doc+"/archive", map[string]any{})
	l.run()
	if l.versions() != 1 || l.paused() != "writer" || l.e.auditActions("page.live_paused") != 1 {
		t.Fatalf("versions %d, paused %q", l.versions(), l.paused())
	}
}

func TestADigestNamesWhoWasPublishedNotWhoTypedSince(t *testing.T) {
	l := newLiveTeam(t)
	writer := l.second()
	l.store("Notes", liveParagraph("published"), writer)
	l.run()
	l.store("Notes", liveParagraph("still typing"), l.editor)
	l.digest()
	if n := l.e.count("SELECT count(*) FROM live_documents WHERE page_id = $1 AND told_by = $2", l.doc, writer.id); n != 1 {
		t.Fatal("the digest names somebody whose text nobody can read yet")
	}
}

func TestAWebhookHearsADigestOnlyWhenItsOwnerMaySeeTheDocument(t *testing.T) {
	c := newCollabTeam(t, func(c *config.Config) { c.OutwardAllowPrivate, c.OutwardAllowLoopbackInTests = true, true })
	doc := c.editor.ok("POST", "/api/v1/pages", map[string]any{"space_id": c.space, "title": "Notes", "kind": "live"})["id"].(string)
	l := liveTeam{collabTeam: c, doc: doc}
	r := newReceiver(t)
	root := l.e.user("root@example.com", identity.AllGlobalPermissions...)
	root.ok("PUT", "/api/v1/admin/outgoing-hosts", map[string]any{"hosts": []string{"127.0.0.1"}})
	hook := func(path string) string {
		made := l.editor.ok("POST", "/api/v1/spaces/"+l.space+"/webhooks",
			map[string]any{"address": r.URL + path, "events": []string{"page.live_digest"}})
		return made["webhook"].(map[string]any)["id"].(string)
	}
	hook("/editor")
	l.exec("UPDATE webhook_endpoints SET owner_id = $1 WHERE id = $2", l.reader.id, hook("/reader"))
	l.editor.ok("PUT", "/api/v1/pages/"+l.doc+"/restrictions", map[string]any{"kind": "view",
		"subjects": []any{map[string]any{"type": "user", "id": l.editor.id}}})
	l.store("Notes", liveParagraph("closed words"), l.editor)
	l.run()
	l.digest()
	l.e.sendHooks()
	heard := map[string]int{}
	for i, req := range r.requests {
		if strings.Contains(r.bodies[i], `"type":"page.live_digest"`) {
			heard[req.URL.Path]++
		}
	}
	if heard["/editor"] != 1 || heard["/reader"] != 0 {
		t.Fatalf("heard %v", heard)
	}
}

func TestAnEditorsOnlyCommentOnAnAutomaticVersionStaysForEditorsAndKeepsIt(t *testing.T) {
	l := newLiveTeam(t)
	l.aged(3)
	l.exec("UPDATE pages SET current_version = 2 WHERE id = $1", l.doc)
	anchor := map[string]any{"kind": "text", "exact": "a", "prefix": "", "suffix": "", "offset": 0, "version": 2}
	l.editor.ok("POST", "/api/v1/pages/"+l.doc+"/comments",
		map[string]any{"body": commentBody("for editors"), "anchor": anchor, "editors_only": true})
	if got := mustJSON(t, l.reader.ok("GET", "/api/v1/pages/"+l.doc+"/comments", nil)); strings.Contains(got, "for editors") {
		t.Fatalf("a reader sees it: %s", got)
	}
	l.exec("UPDATE pages SET current_version = 5 WHERE id = $1", l.doc)
	l.thinned()
	if l.e.count("SELECT count(*) FROM page_versions WHERE page_id = $1 AND number = 2", l.doc) != 1 {
		t.Fatal("the version the comment is on is gone")
	}
}

func TestAStoreDuringAPublishWaitsForTheNextVersion(t *testing.T) {
	l := newLiveTeam(t)
	l.store("Notes", liveParagraph("first"), l.editor)
	l.exec("UPDATE live_documents SET due_at = now() - interval '1 second' WHERE page_id = $1", l.doc)
	done := make(chan string, 1)
	l.holding("SELECT 1 FROM live_documents WHERE page_id = $1 FOR UPDATE", func() {
		go func() { done <- errorText(l.e.app.Pages().PublishLive(context.Background())) }()
		l.waitForLocks(1)
		go func() { _, out := l.storeBased("Notes", "second", 1, l.editor); done <- out }()
		l.waitForLocks(2)
	})
	for range 2 {
		if out := <-done; out != "" {
			t.Fatal(out)
		}
	}
	l.run()
	if _, doc := headOf(l.reader, l.doc); !strings.Contains(doc, "second") {
		t.Fatalf("the text stored during the publish is lost: %s", doc)
	}
}

func TestAStoreDuringAConversionIsNotForgotten(t *testing.T) {
	l := ordinaryTeam(t)
	l.draft("Shared", "x", 1)
	done := make(chan string, 1)
	l.holding("SELECT 1 FROM collab_documents WHERE page_id = $1 FOR UPDATE", func() {
		go func() { _, out := l.storeBased("Shared", "typed meanwhile", 1, l.editor); done <- out }()
		l.waitForLocks(1)
	}, "UPDATE pages SET live = true WHERE id = $1")
	if out := <-done; out != "" {
		t.Fatal(out)
	}
	if l.e.count("SELECT count(*) FROM live_documents WHERE page_id = $1 AND due_at IS NOT NULL", l.doc) != 1 {
		t.Fatal("the store did not see that the page is live")
	}
}

func errorText(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}

// holding runs during inside a transaction that holds the row lock of query, then runs the
// statements after it and commits.
func (l liveTeam) holding(query string, during func(), after ...string) {
	l.e.t.Helper()
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, l.e.app.Pool(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, query, l.doc); err != nil {
			return err
		}
		during()
		for _, statement := range after {
			if _, err := tx.Exec(ctx, statement, l.doc); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		l.e.t.Fatal(err)
	}
}

// waitForLocks waits until n statements wait for a lock.
func (l liveTeam) waitForLocks(n int) {
	l.e.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if l.e.count("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") >= n {
			return
		}
	}
	l.e.t.Fatalf("fewer than %d statements wait", n)
}

func TestNoLiveDocumentIsOfferedWhereASpaceRequiresApproval(t *testing.T) {
	c := newCollabTeam(t)
	if _, err := c.e.app.Pool().Exec(context.Background(), "UPDATE spaces SET approval_required = true WHERE id = $1", c.space); err != nil {
		t.Fatal(err)
	}
	if got := c.editor.ok("GET", "/api/v1/spaces/"+c.space, nil)["can"].(map[string]any)["page.live"]; got != false {
		t.Fatalf("offered: %v", got)
	}
}

// history gives the document automatic versions 2 to last, all made on one day three weeks ago.
func (l liveTeam) history(last int) {
	l.e.t.Helper()
	l.exec(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id, summary, automatic, created_at)
		SELECT gen_random_uuid(), v.origin_instance_id, v.page_id, n, v.title, v.document, v.schema_version, v.author_id, '', true,
			date_trunc('day', now() - interval '21 days') + make_interval(mins => n)
		FROM page_versions v, generate_series(2, $2) n WHERE v.page_id = $1 AND v.number = 1`, l.doc, last)
	l.exec("UPDATE pages SET current_version = $2 WHERE id = $1", l.doc, last)
}

func TestThinningMovesTheWritersOfARemovedVersionToTheOneThatStays(t *testing.T) {
	l := newLiveTeam(t)
	l.history(4)
	l.exec("INSERT INTO page_version_authors (page_id, number, user_id) VALUES ($1, 2, $2), ($1, 3, $3), ($1, 4, $3)",
		l.doc, l.reader.id, l.editor.id)
	l.thinned()
	if n := l.e.count("SELECT count(*) FROM page_version_authors WHERE page_id = $1 AND number = 4", l.doc); n != 2 {
		t.Fatalf("version 4 names %d writers, want both", n)
	}
}

// demanded is a filler for every column a table demands and does not fill itself.
func demanded(ctx context.Context, tx pgx.Tx, table string) (map[string]any, error) {
	rows, err := tx.Query(ctx, `SELECT column_name, data_type FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND is_nullable = 'NO' AND column_default IS NULL`, table)
	if err != nil {
		return nil, err
	}
	fillers := map[string]any{"uuid": uuid.New(), "integer": 1, "bigint": 1, "smallint": 1, "boolean": false,
		"timestamp with time zone": time.Now(), "date": time.Now(), "jsonb": "{}", "ARRAY": []string{}}
	values := map[string]any{}
	var name, kind string
	_, err = pgx.ForEachRow(rows, []any{&name, &kind}, func() error {
		switch filler, known := fillers[kind]; {
		case known:
			values[name] = filler
		case kind == "bytea":
			values[name] = []byte(uuid.NewString())
		default:
			values[name] = uuid.NewString()
		}
		return nil
	})
	return values, err
}

// insertRow writes a row that holds only what set names, filling what else the table demands,
// without its foreign keys: thinning looks at the page and the version only.
func insertRow(ctx context.Context, tx pgx.Tx, table string, set map[string]any) error {
	values, err := demanded(ctx, tx, table)
	if err != nil {
		return err
	}
	for column, value := range set {
		values[column] = value
	}
	columns, places, args := []string{}, []string{}, []any{}
	for column, value := range values {
		args = append(args, value)
		columns = append(columns, pgx.Identifier{column}.Sanitize())
		places = append(places, "$"+strconv.Itoa(len(args)))
	}
	_, err = tx.Exec(ctx, "INSERT INTO "+pgx.Identifier{table}.Sanitize()+" ("+strings.Join(columns, ",")+") VALUES ("+
		strings.Join(places, ",")+")", args...)
	return err
}

// pointer is a row that names one version of a page.
type pointer struct {
	table string
	set   map[string]any
}

func versionPointers(page string) []pointer {
	return []pointer{
		{"comments", map[string]any{"page_id": page, "anchor": `{"version": 2}`}},
		{"drafts", map[string]any{"page_id": page, "base_version": 3}},
		{"recent_pages", map[string]any{"page_id": page, "seen_version": 4}},
		{"page_view_people", map[string]any{"page_id": page, "last_version": 5}},
		{"page_verifications", map[string]any{"page_id": page, "version": 6}},
		{"approval_rounds", map[string]any{"page_id": page, "base_version": 7, "status": "closed"}},
		{"approval_rounds", map[string]any{"page_id": page, "approved_version": 8, "status": "approved"}},
		{"public_links", map[string]any{"page_id": page, "version": 9}},
		{"import_items", map[string]any{"page_id": page, "version": 10}},
		{"release_run_pages", map[string]any{"draft_page_id": page, "draft_version": 11, "action": "update"}},
		{"page_proposal_texts", map[string]any{"page_id": page, "base_version": 17}},
		{"release_run_pages", map[string]any{"draft_page_id": uuid.New(), "draft_version": 1, "twin_page_id": page, "twin_version": 12, "action": "update"}},
	}
}

// pointToVersions points at each of the versions 2 to 17 in one of the ways a version is kept for.
func (l liveTeam) pointToVersions() {
	l.e.t.Helper()
	page := l.doc
	updates := []string{
		"UPDATE live_documents SET agreed_version = 13, told_version = 14 WHERE page_id = $1",
		`INSERT INTO collab_documents (page_id, state, title, authors, base_version) VALUES ($1, '\x01', '', '{}', 15)`,
		"UPDATE page_versions SET restored_from = 16 WHERE page_id = $1 AND number = 20",
	}
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, l.e.app.Pool(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL session_replication_role = replica"); err != nil {
			return err
		}
		for _, p := range versionPointers(page) {
			if err := insertRow(ctx, tx, p.table, p.set); err != nil {
				return fmt.Errorf("%s: %w", p.table, err)
			}
		}
		for _, statement := range updates {
			if _, err := tx.Exec(ctx, statement, page); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		l.e.t.Fatal(err)
	}
}

func TestThinningSparesEveryVersionThatSomethingPointsTo(t *testing.T) {
	l := newLiveTeam(t)
	l.history(20)
	page, ctx := l.doc, context.Background()
	l.pointToVersions()
	l.thinned()
	var left []int
	if err := l.e.app.Pool().QueryRow(ctx, "SELECT array_agg(number ORDER BY number) FROM page_versions WHERE page_id = $1", page).Scan(&left); err != nil {
		t.Fatal(err)
	}
	// 1 is a person's, 2 to 17 are pointed to and 20 is current and the last of its day.
	want := []int{1}
	for n := 2; n <= 17; n++ {
		want = append(want, n)
	}
	want = append(want, 20)
	if !slices.Equal(left, want) {
		t.Fatalf("left %v, want %v", left, want)
	}
}
