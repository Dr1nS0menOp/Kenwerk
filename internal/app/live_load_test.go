// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// The load budget of live documents (spec 127), measured on generated data beside 60,000 other
// pages: 200 documents that are written at once, the claim of the periodic task, and the
// nightly thinning. It runs only with KENWERK_LOAD_BUDGET set and logs what it measures.
const (
	liveLoadDocuments = 200
	liveLoadFillers   = 60000
	liveLoadHistory   = 500
)

func TestTheLoadOfLiveDocuments(t *testing.T) {
	if os.Getenv("KENWERK_LOAD_BUDGET") == "" {
		t.Skip("set KENWERK_LOAD_BUDGET to measure")
	}
	l := newLiveTeam(t)
	l.exec(`WITH made AS (
			INSERT INTO pages (id, origin_instance_id, space_id, parent_id, position, title, status, current_version,
				created_by, updated_by, owner_id, kind, published_at)
			SELECT gen_random_uuid(), p.origin_instance_id, p.space_id, p.id, n, 'Filler ' || n, 'published', 1,
				p.created_by, p.created_by, p.created_by, 'page', now()
			FROM pages p, generate_series(1, $2) n WHERE p.id = $1
			RETURNING id, parent_id)
		INSERT INTO page_tree (ancestor_id, descendant_id, depth)
		SELECT t.ancestor_id, m.id, t.depth + 1 FROM made m JOIN page_tree t ON t.descendant_id = m.parent_id
		UNION ALL SELECT m.id, m.id, 0 FROM made m`, l.page, liveLoadFillers)

	docs := []string{l.doc}
	for len(docs) < liveLoadDocuments {
		docs = append(docs, l.editor.ok("POST", "/api/v1/pages", map[string]any{"space_id": l.space, "title": "Notes", "kind": "live"})["id"].(string))
	}
	l.measurePublishing(docs)
	l.measureFeed()
	l.measureThinning()
}

// measurePublishing stores the text of every document, then times the claim and the versions.
func (l liveTeam) measurePublishing(docs []string) {
	t, ctx := l.e.t, context.Background()
	t.Helper()
	text := strings.Repeat("A sentence of ordinary length that somebody typed during a meeting. ", 60)
	started := time.Now()
	for _, doc := range docs {
		one := l
		one.doc = doc
		one.store("Notes", liveParagraph(text), l.editor)
	}
	t.Logf("store: %v a document (%d documents of %d characters)", time.Since(started)/liveLoadDocuments, liveLoadDocuments, len(text))
	l.exec("UPDATE live_documents SET due_at = now() - interval '1 second' WHERE due_at IS NOT NULL")
	l.exec("ANALYZE")

	rows, err := l.e.app.Pool().Query(ctx, "EXPLAIN (ANALYZE, BUFFERS) SELECT page_id FROM live_documents WHERE due_at <= now() ORDER BY due_at LIMIT 200")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		t.Log("claim: " + line)
	}
	rows.Close()

	started = time.Now()
	l.publishTask()
	took := time.Since(started)
	made := l.e.count("SELECT count(*) FROM page_versions WHERE automatic")
	t.Logf("publish: %d versions in %v, %v each; 1.7 a second take %.1f%% of one connection's time", made, took,
		took/time.Duration(made), 100*1.7*(took/time.Duration(made)).Seconds())

	started = time.Now()
	l.publishTask()
	t.Logf("a claim with nothing due: %v", time.Since(started))

}

// measureFeed times the feed without and with a digest of every document.
func (l liveTeam) measureFeed() {
	t := l.e.t
	t.Helper()
	// The feed with a digest of every one of them.
	feedTime := func(tab string) time.Duration {
		began := time.Now()
		for range 7 {
			l.reader.ok("GET", "/api/v1/feed?tab="+tab, nil)
		}
		return time.Since(began) / 7
	}
	without := map[string]time.Duration{"recent": feedTime("recent"), "for_you": feedTime("for_you")}
	l.exec("UPDATE live_documents SET told_at = now(), told_version = agreed_version + 1, told_by = $1", l.editor.id)
	l.exec("ANALYZE")
	for tab, before := range without {
		t.Logf("feed %s: %v without digests, %v with %d", tab, before, feedTime(tab), liveLoadDocuments)
	}
}

// measureThinning gives every document an old history and times thinning it.
func (l liveTeam) measureThinning() {
	t, ctx := l.e.t, context.Background()
	t.Helper()
	// An old history: a version every hour, far enough back that most of it goes.
	l.exec(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id, summary, automatic, created_at)
		SELECT gen_random_uuid(), v.origin_instance_id, v.page_id, 2 + n, v.title, v.document, v.schema_version, v.author_id, '', true,
			now() - interval '30 days' + make_interval(hours => n)
		FROM page_versions v, generate_series(1, $1) n WHERE v.automatic AND v.number = 2`, liveLoadHistory)
	l.exec(`UPDATE pages SET current_version = $1 WHERE live`, liveLoadHistory+2)
	l.exec(`UPDATE live_documents SET agreed_version = $1, told_version = $1`, liveLoadHistory+2)
	l.exec(`UPDATE collab_documents SET base_version = $1`, liveLoadHistory+2)
	l.exec("ANALYZE")
	before := l.e.count("SELECT count(*) FROM page_versions WHERE automatic")
	started := time.Now()
	if err := l.e.app.Pages().ThinLiveVersions(ctx); err != nil {
		t.Fatal(err)
	}
	took := time.Since(started)
	gone := before - l.e.count("SELECT count(*) FROM page_versions WHERE automatic")
	t.Logf("thinning: %d of %d automatic versions removed in %v (%v a document)", gone, before, took, took/liveLoadDocuments)
}
