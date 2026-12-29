// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// TestSearchCostOnGeneratedPages measures searches and saves on KENWERK_SEARCH_COST_PAGES generated
// pages, each with 300 words from a vocabulary of 20,000 in which low numbers are common. One page in
// five has words with accents, and one in fifty a paragraph of Japanese. It names no table that a
// release adds, so the same file runs on an older release and the two can be laid side by side.
func TestSearchCostOnGeneratedPages(t *testing.T) {
	count, err := strconv.Atoi(os.Getenv("KENWERK_SEARCH_COST_PAGES"))
	if err != nil || count <= 0 {
		t.Skip("KENWERK_SEARCH_COST_PAGES is not set")
	}
	e := newEnv(t)
	owner, editor, viewer, space := e.team("GEN")
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	model := owner.page(space, nil, "Model", "the model page")
	began := time.Now()
	generatePages(e, model, count)
	t.Logf("%d pages written in %v", count, time.Since(began).Round(time.Second))
	generateNames(e)
	e.sql("ANALYZE")
	t.Logf("with their files, comments, tasks and people in %v", time.Since(began).Round(time.Second))
	logSearches(t, owner, editor, viewer)
	logLists(t, viewer, root, space)
	logWriting(t, e)
	logLongTexts(t, e, viewer)
	logIndexes(t, e)
}

func timeOf(u *user, path string) time.Duration {
	return medianOf(u, "GET", path, nil).Round(100 * time.Microsecond)
}

// logSearches takes turns between people, as one may search only so often in a minute.
func logSearches(t *testing.T, people ...*user) {
	for i, s := range []struct{ name, text string }{
		{"a word on every page", "report"},
		{"a word on a fifth", "coördinatie"},
		{"the same, no accent", "coordinatie"},
		{"a rare word", "woord19999"},
		{"two words", "woord500 woord700"},
		{"a typo", "Genertaed"},
		{"nothing found", "zqxjvwkq"},
		{"a quoted phrase", `"annual report"`},
		{"with NOT", "woord500 NOT coordinatie"},
		{"NOT with an accent", "woord500 NOT coördinatie"},
		{"Japanese", "東京"},
	} {
		query, u := url.QueryEscape(s.text), people[i%len(people)]
		t.Logf("%-22s results %8v, newest first %8v, box %8v", s.name,
			timeOf(u, "/api/v1/search?q="+query), timeOf(u, "/api/v1/search?sort=date&q="+query), timeOf(u, "/api/v1/search/quick?q="+query))
	}
}

// logLists measures what reads names: comments and tasks by an index, the last two row by row.
func logLists(t *testing.T, viewer, root *user, space string) {
	for _, word := range []string{"coördinatie", "coordinatie"} {
		t.Logf("%s in comments %v, in tasks %v", word, timeOf(viewer, "/api/v1/search?kind=comment&q="+url.QueryEscape(word)),
			timeOf(viewer, "/api/v1/search?kind=task&q="+url.QueryEscape(word)))
	}
	t.Logf("people %v", timeOf(viewer, "/api/v1/people?q=naam7"))
	t.Logf("the filter of the page tree %v, the list of users %v", timeOf(viewer, "/api/v1/spaces/"+space+"/tree/find?q=zqxjvwkq"),
		timeOf(root, "/api/v1/admin/users?q=zqxjvwkq"))
}

// logLongTexts measures a word that stands in the titles of 25 pages of about 100 KB, and not in their text.
func logLongTexts(t *testing.T, e *env, viewer *user) {
	e.sql(`UPDATE search_documents SET title = 'Zebra', body = repeat('filler wórds and more ', 5000)
		WHERE page_id IN (SELECT page_id FROM search_documents WHERE title LIKE 'Generated%' ORDER BY page_id LIMIT 25)`)
	e.sql("UPDATE pages SET title = 'Zebra' WHERE id IN (SELECT page_id FROM search_documents WHERE title = 'Zebra')")
	t.Logf("a word in the titles of 25 long pages %v", timeOf(viewer, "/api/v1/search?q=zebra"))
}

func logWriting(t *testing.T, e *env) {
	for _, kind := range []string{"woord", "coördinatie"} {
		began := time.Now()
		e.sql(`UPDATE search_documents SET title = title || ' ' WHERE page_id IN (SELECT page_id FROM search_documents
			WHERE title LIKE 'Generated%' AND (body LIKE '%coördinatie%') = ($1 = 'coördinatie') ORDER BY page_id LIMIT 500)`, kind)
		t.Logf("writing an entry with %-12s %v", kind, (time.Since(began) / 500).Round(10*time.Microsecond))
	}
	began := time.Now()
	e.sql(`UPDATE search_documents SET body = body || ' “quoted”' WHERE page_id IN (SELECT page_id FROM search_documents
		WHERE title LIKE 'Generated%' AND body NOT LIKE '%coördinatie%' ORDER BY page_id LIMIT 500)`)
	t.Logf("writing an entry with a curly quote %v", (time.Since(began) / 500).Round(10*time.Microsecond))
	// The largest text an entry holds is 400,000 bytes (maxBodyBytes of package search).
	for name, body := range map[string]string{
		"plain words": "'woord' || n || ' '", "words with accents": "'coördinatie' || n || ' '", "Japanese": "chr(19968 + n % 5000) || '東'",
	} {
		began := time.Now()
		e.sql(`UPDATE search_documents SET body = (SELECT left(string_agg(` + body + `, ''), 390000) FROM generate_series(1, 60000) n)
			WHERE page_id = (SELECT min(page_id::text)::uuid FROM search_documents WHERE title LIKE 'Generated%')`)
		t.Logf("writing the largest entry, %-20s %v", name, time.Since(began).Round(time.Millisecond))
	}
}

func logIndexes(t *testing.T, e *env) {
	for _, index := range strings.Fields(e.scalar(`SELECT COALESCE(string_agg(c.relname, ' ' ORDER BY c.relname), '') FROM pg_class c
		WHERE c.relkind = 'i' AND c.relname ~ '(_words_idx|_trgm_idx|tsv_idx)$'`)) {
		began := time.Now()
		e.sql("REINDEX INDEX " + index)
		t.Logf("index %-36s %10s, built in %v", index, e.scalar("SELECT pg_size_pretty(pg_relation_size($1::regclass))", index), time.Since(began).Round(time.Millisecond))
	}
	t.Logf("search_documents %s, search_pages %s", e.scalar("SELECT pg_size_pretty(pg_total_relation_size('search_documents'))"),
		e.scalar("SELECT pg_size_pretty(pg_total_relation_size('search_pages'))"))
}

// generatePages copies the model page count times, with entries of their own in the index.
func generatePages(e *env, model string, count int) {
	e.sql(`INSERT INTO pages (id, origin_instance_id, space_id, parent_id, position, title, status, current_version,
			created_by, updated_by, kind)
		SELECT gen_random_uuid(), p.origin_instance_id, p.space_id, p.parent_id, 1000 + n,
			'Generated ' || CASE WHEN n % 5 = 0 THEN 'coördinatie ' ELSE '' END || n, 'published', 1, p.created_by, p.updated_by, 'page'
		FROM pages p, generate_series(1, $2) n WHERE p.id = $1`, model, count)
	e.sql(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id)
		SELECT gen_random_uuid(), v.origin_instance_id, p.id, 1, p.title, v.document, v.schema_version, v.author_id
		FROM pages p JOIN page_versions v ON v.page_id = $1 AND v.number = 1 WHERE p.title LIKE 'Generated %'`, model)
	e.sql(`INSERT INTO search_documents (page_id, title, body)
		SELECT p.id, p.title, 'annual report ' || CASE WHEN p.position::int % 5 = 0 THEN 'de coördinatie van de één naar de tweeëntwintigste café ' ELSE '' END
			|| CASE WHEN p.position::int % 50 = 0 THEN '明日は東京タワーに行きました。会議の資料を確認してください。' ELSE '' END
			|| (SELECT string_agg('woord' || (20000 * power(random(), 3))::int, ' ') FROM generate_series(1, 300) i WHERE p.id IS NOT NULL)
		FROM pages p WHERE p.title LIKE 'Generated %'`)
}

// generateNames gives each generated page one file, one comment and one task, one in five with an
// accent, and adds 20,000 people.
func generateNames(e *env) {
	const about = `CASE WHEN p.position::int % 5 = 0 THEN 'coördinatie ' ELSE 'planning ' END || p.position::int`
	e.sql(`INSERT INTO attachments (id, origin_instance_id, space_id, page_id, filename, status, created_by)
		SELECT gen_random_uuid(), p.origin_instance_id, p.space_id, p.id, ` + about + ` || '.txt', 'active', p.created_by
		FROM pages p WHERE p.title LIKE 'Generated %'`)
	e.sql(`INSERT INTO comments (id, origin_instance_id, space_id, page_id, author_id, body)
		SELECT gen_random_uuid(), p.origin_instance_id, p.space_id, p.id, p.created_by, jsonb_build_object('type', 'doc', 'content',
			jsonb_build_array(jsonb_build_object('type', 'paragraph', 'content', jsonb_build_array(jsonb_build_object('type', 'text', 'text',
			'please look at the ' || ` + about + ` || ' before the meeting of next week and tell the others')))))
		FROM pages p WHERE p.title LIKE 'Generated %'`)
	e.sql(`INSERT INTO page_tasks (id, page_id, space_id, text, creator_id, position)
		SELECT gen_random_uuid(), p.id, p.space_id, 'finish the ' || ` + about + `, p.created_by, 0 FROM pages p WHERE p.title LIKE 'Generated %'`)
	e.sql(`INSERT INTO users (id, origin_instance_id, type, status, email, display_name)
		SELECT gen_random_uuid(), (SELECT origin_instance_id FROM users LIMIT 1), 'member', 'active', 'cost' || n || '@example.com', 'Jörg Naam' || n
		FROM generate_series(1, 20000) n`)
}
