// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/publishing"
)

// Wave PF2g of spec 122: a run writes the pages of a batch set by set, makes its twins in
// batches, and hands over to a fresh job past a time. The form that writes one page at a time
// stays, for a release of one page and the rare actions; Limits.PageByPage runs a whole run in
// it, so these tests can hold the set-based form equal to it. Two worlds do the same steps, one
// in each form, and everything the runs leave is compared with ids, times and the names of the
// world put in words: the published space, the pairs, the runs, the audit, the events and the
// notifications.

// releaseLimits are the limits of a run: page by page or set by set, in one transaction or in
// batches of two.
func releaseLimits(pageByPage, batched bool) publishing.Limits {
	l := publishing.DefaultLimits()
	l.PageByPage = pageByPage
	l.Pause = 10 * time.Millisecond
	if batched {
		l.OneTransaction, l.BatchSize = 3, 2
	}
	return l
}

// gridWorld is a pair with pages of every shape a run meets, and the steps that change them.
type gridWorld struct {
	pubWorld
	other string
	pages map[string]string
	file  string
}

// newGridWorld builds the pages of the grid, the same in every world.
func newGridWorld(e *env, key string) *gridWorld {
	e.t.Helper()
	g := &gridWorld{pubWorld: newPubWorld(e, key), pages: map[string]string{}}
	g.other, _ = g.admin.space(key + "OTHER")
	add := func(parent, title, text string) string {
		if parent != "" {
			parent = g.pages[parent]
		} else {
			parent = g.draftHome
		}
		g.pages[title] = g.page(g.writer, parent, title, text)
		return g.pages[title]
	}
	add("", "Guide", "the guide")
	add("Guide", "Chapter", "the chapter")
	add("Chapter", "Section", "the section")
	add("", "Annex", "the annex")
	add("", "Forms", "the forms")
	add("", "Left", "left out")
	add("Left", "Under left", "below the left out page")
	add("", "Gone", "deleted after the preview")
	add("", "Away", "moved away after the preview")
	add("", "Archived", "archived later")
	add("", "Secret", "restricted in the draft")
	for i := range 4 {
		add("", fmt.Sprintf("Plain %d", i), fmt.Sprintf("plain words %d", i))
	}
	g.admin.restrict(g.pages["Secret"], "view", g.admin.id, g.writer.id)
	g.leaveOut(g.pages["Left"], true, "not ready")
	g.dress()
	// What the writing sets off lands now, not inside the first round of whichever world runs first.
	e.runJobs()
	e.deliver()
	return g
}

// dress gives the pages of the grid what follows a version: links, a mention, a task, a
// decision, an excerpt, facts, a look, labels and a file.
func (g *gridWorld) dress() {
	g.e.t.Helper()
	g.edit(g.writer, g.pages["Chapter"], "Chapter", docOf(
		paraOf(textOf("see "), pageLinkTo(g.pages["Annex"], ""), textOf(" and "), pageLinkTo(g.pages["Guide"], "top"),
			textOf(" and "), pageLinkTo(g.pages["Gone"], ""), textOf(" and "), pageLinkTo(g.pages["Secret"], ""), textOf(" and "),
			map[string]any{"type": "placeholderLink", "attrs": map[string]any{"title": "A page to write"}}),
		paraOf(textOf("ask "), map[string]any{"type": "mention", "attrs": map[string]any{"id": g.both.id, "kind": "user", "label": "Both"}})))
	g.edit(g.writer, g.pages["Section"], "Section", docOf(
		map[string]any{"type": "taskList", "content": []any{map[string]any{"type": "taskItem",
			"attrs": map[string]any{"checked": false}, "content": []any{paraOf(textOf("a task in a twin"))}}}},
		map[string]any{"type": "decision", "content": []any{textOf("We chose the harbour")}},
		map[string]any{"type": "excerpt", "attrs": map[string]any{"name": "intro"}, "content": []any{para2("inside")}},
		map[string]any{"type": "pageFacts", "content": []any{map[string]any{"type": "table", "content": []any{
			map[string]any{"type": "tableRow", "content": []any{cell("Owner"), cell("Harbour team")}}}}}}))
	g.writer.ok("PATCH", "/api/v1/pages/"+g.pages["Annex"]+"/look", map[string]any{"emoji": "📘", "title_align": "start", "header_position": 50})
	for _, label := range []string{"hr", "policy"} {
		g.writer.ok("POST", "/api/v1/pages/"+g.pages["Annex"]+"/labels", map[string]any{"label": label})
	}
	g.file = g.writer.file(g.pages["Forms"], "form.txt", "form one")
	g.edit(g.writer, g.pages["Forms"], "Forms", docOf(paraOf(textOf("the form")),
		map[string]any{"type": "file", "attrs": map[string]any{"attachment_id": g.file, "filename": "form.txt"}}))
}

// followRun lets every job and consumer that follows a run do its work, and what that sets off.
func (e *env) followRun() {
	e.t.Helper()
	e.runJobs()
	e.deliver()
	e.runJobs()
	e.deliver()
}

// runOneJob runs the next job, and fails the test when there was none or it failed.
func runOneJob(e *env) {
	e.t.Helper()
	if ran, err := e.app.Jobs().RunOnce(context.Background()); err != nil || !ran {
		e.t.Fatalf("a job of the run: %v %v", ran, err)
	}
}

// round is one release of the grid: what changes before the preview and what changes between
// the preview and the run.
type round struct {
	before, afterPreview func(g *gridWorld)
}

// gridRounds are the three releases of the grid: a first release, a release of changes of
// every aspect, and one that brings a page back from the archive and takes one off.
func gridRounds() []round {
	return []round{
		{afterPreview: func(g *gridWorld) {
			g.admin.ok("DELETE", "/api/v1/pages/"+g.pages["Gone"], nil)
			g.admin.ok("POST", "/api/v1/pages/"+g.pages["Away"]+"/move", map[string]any{"space_id": g.other})
		}},
		{before: func(g *gridWorld) {
			g.edit(g.writer, g.pages["Chapter"], "Chapter", docOf(paraOf(textOf("now see "), pageLinkTo(g.pages["Plain 0"], ""))))
			g.edit(g.writer, g.pages["Section"], "Section two", para("the section, renamed"))
			g.writer.ok("PATCH", "/api/v1/pages/"+g.pages["Annex"]+"/look", map[string]any{"emoji": "📗", "title_align": "start", "header_position": 50})
			g.writer.ok("POST", "/api/v1/pages/"+g.pages["Guide"]+"/move", map[string]any{"parent_id": g.pages["Annex"]})
			g.writer.ok("POST", "/api/v1/pages/"+g.pages["Forms"]+"/move", map[string]any{"parent_id": g.pages["Annex"]})
			g.edit(g.writer, g.pages["Forms"], "Forms", docOf(paraOf(textOf("the form, moved")),
				map[string]any{"type": "file", "attrs": map[string]any{"attachment_id": g.file, "filename": "form.txt"}}))
			if status, out := g.writer.newVersion(g.file, "form.txt", "form two"); status != http.StatusCreated {
				g.e.t.Fatalf("a new version of the form: %d %s", status, out)
			}
			g.admin.ok("POST", "/api/v1/pages/"+g.pages["Archived"]+"/archive", map[string]any{})
			g.writer.ok("POST", "/api/v1/pages/"+g.pages["Plain 1"]+"/labels", map[string]any{"label": "later"})
			g.pages["Late"] = g.page(g.writer, g.pages["Annex"], "Late", "made after the first release")
			g.edit(g.writer, g.pages["Plain 2"], "Plain 2", para("plain words, second edition"))
		}, afterPreview: func(g *gridWorld) {
			g.edit(g.writer, g.pages["Plain 2"], "Plain 2", para("plain words, after the preview"))
		}},
		{before: func(g *gridWorld) {
			g.admin.ok("POST", "/api/v1/pages/"+g.pages["Archived"]+"/unarchive", map[string]any{})
			g.edit(g.writer, g.pages["Archived"], "Archived", para("back from the archive"))
			g.admin.ok("DELETE", "/api/v1/pages/"+g.pages["Plain 3"], nil)
			g.edit(g.writer, g.pages["Plain 0"], "Plain 0", docOf(paraOf(textOf("to "), pageLinkTo(g.pages["Late"], ""))))
			g.pages["Annex note"] = g.page(g.writer, g.pages["Annex"], "Annex note", "a note")
		}},
	}
}

// release runs one round on a world with the given limits, and lets every consumer and job
// that follows a run do its work.
func (g *gridWorld) release(r round, l publishing.Limits, note string) map[string]any {
	g.e.t.Helper()
	// The preview plans its batches with the limits, and a run that approval starts before it
	// takes them too, so they are set first.
	g.e.app.PublishingForTest().SetLimits(l)
	if r.before != nil {
		r.before(g)
	}
	preview := g.previewRun(g.admin, runBody{"scope": "space"})
	if r.afterPreview != nil {
		r.afterPreview(g)
	}
	id := preview["id"].(string)
	g.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+g.draft+"/releases/"+id+"/start", map[string]any{"note": note})
	g.e.followRun()
	return g.admin.ok("GET", "/api/v1/spaces/"+g.draft+"/releases/"+id, nil)
}

var (
	uuidPattern = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	timePattern = regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}(:\d{2})?)?`)
	hashPattern = regexp.MustCompile(`\b[0-9a-f]{64}\b`)
)

// names gives every id of a world a name that is the same in another world that did the same:
// spaces by their side, pages by space and title in the order they were made, people by role,
// runs, files, comments and trash items in their order.
func (g *gridWorld) names() map[string]string {
	g.e.t.Helper()
	out := map[string]string{g.draft: "draft", g.published: "published", g.other: "other"}
	for _, u := range []struct {
		u    *user
		name string
	}{{g.admin, "admin"}, {g.writer, "writer"}, {g.reader, "reader"}, {g.both, "both"}, {g.rel, "rel"}} {
		out[u.u.id] = "person:" + u.name
	}
	spaces := []string{g.draft, g.published, g.other}
	add := func(query string, args ...any) {
		rows, err := g.e.app.Pool().Query(context.Background(), query, args...)
		if err != nil {
			g.e.t.Fatal(err)
		}
		defer rows.Close()
		seen := map[string]int{}
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				g.e.t.Fatal(err)
			}
			seen[name]++
			out[id] = fmt.Sprintf("%s#%d", name, seen[name])
		}
		if err := rows.Err(); err != nil {
			g.e.t.Fatal(err)
		}
	}
	space := `CASE space_id WHEN $1 THEN 'draft' WHEN $2 THEN 'published' ELSE 'other' END`
	add(`SELECT id::text, 'page:'||`+space+`||':'||title FROM pages WHERE space_id = ANY($3::uuid[]) ORDER BY id`, spaces[0], spaces[1], spaces)
	add(`SELECT id::text, 'file:'||`+space+`||':'||filename FROM attachments WHERE space_id = ANY($3::uuid[]) ORDER BY id`, spaces[0], spaces[1], spaces)
	add(`SELECT r.id::text, 'run' FROM release_runs r JOIN space_pairs sp ON sp.id = r.pair_id WHERE sp.draft_space_id = $1 ORDER BY r.previewed_at, r.id`, g.draft)
	add(`SELECT id::text, 'pair' FROM space_pairs WHERE draft_space_id = $1`, g.draft)
	add(`SELECT c.id::text, 'comment' FROM comments c JOIN pages p ON p.id = c.page_id WHERE p.space_id = ANY($1::uuid[]) ORDER BY c.id`, spaces)
	add(`SELECT id::text, 'trash' FROM trash_items WHERE space_id = ANY($1::uuid[]) ORDER BY id`, spaces)
	return out
}

// normalise puts ids, times and hashes in words, and the key and names of the world.
func (g *gridWorld) normalise(names map[string]string, s string) string {
	s = uuidPattern.ReplaceAllStringFunc(s, func(id string) string {
		if n, ok := names[id]; ok {
			return n
		}
		return "<id>"
	})
	s = timePattern.ReplaceAllString(s, "<time>")
	s = hashPattern.ReplaceAllString(s, "<hash>")
	key := g.draftKey[:len(g.draftKey)-len("DRAFT")]
	for _, word := range []string{key, strings.ToLower(key)} {
		s = strings.ReplaceAll(s, word, "<world>")
	}
	return s
}

// rowsOf reads one text column of a query, normalised and sorted.
func (g *gridWorld) rowsOf(names map[string]string, label, query string, args ...any) []string {
	g.e.t.Helper()
	rows, err := g.e.app.Pool().Query(context.Background(), query, args...)
	if err != nil {
		g.e.t.Fatalf("%s: %v", label, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			g.e.t.Fatal(err)
		}
		out = append(out, label+" "+g.normalise(names, line))
	}
	if err := rows.Err(); err != nil {
		g.e.t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// sequences reads (object, line) rows in the order the query gives, normalised, and returns
// each object's lines in that order: what the sealer and the consumers see of one object.
func (g *gridWorld) sequences(names map[string]string, label, query string, args ...any) []string {
	g.e.t.Helper()
	rows, err := g.e.app.Pool().Query(context.Background(), query, args...)
	if err != nil {
		g.e.t.Fatalf("%s: %v", label, err)
	}
	defer rows.Close()
	byObject := map[string][]string{}
	for rows.Next() {
		var object, line string
		if err := rows.Scan(&object, &line); err != nil {
			g.e.t.Fatal(err)
		}
		object = g.normalise(names, object)
		byObject[object] = append(byObject[object], g.normalise(names, line))
	}
	if err := rows.Err(); err != nil {
		g.e.t.Fatal(err)
	}
	var out []string
	for object, lines := range byObject {
		out = append(out, label+" "+object+": "+strings.Join(lines, " > "))
	}
	sort.Strings(out)
	return out
}

// state is everything the runs of a world left since a moment: the published space with every
// table that follows a version, the pairs, the runs, the audit, the events and notifications.
func (g *gridWorld) state(since time.Time) []string {
	g.e.t.Helper()
	names := g.names()
	var out []string
	for _, q := range publishedTables() {
		out = append(out, g.rowsOf(names, q.label, q.sql, g.published)...)
	}
	worldSpaces := []string{g.draft, g.published}
	audit := `SELECT object_type||':'||object_id, action||' '||actor_type||' '||actor_id||' '||space_id||' '||result||' '||payload||' '||COALESCE(data, '')
		FROM (SELECT 0 AS part, e.seq AS n, e.object_type, e.object_id, e.action, e.actor_type, e.actor_id, e.space_id, e.result, e.payload, p.data, e.occurred_at
		        FROM audit_events e LEFT JOIN audit_personal p ON p.seq = e.seq
		      UNION ALL SELECT 1, pend, object_type, object_id, action, actor_type, actor_id, space_id, result, payload, data, occurred_at FROM audit_pending) a
		WHERE space_id = ANY($1) AND occurred_at >= $2 ORDER BY part, n`
	out = append(out, g.sequences(names, "audit", audit, worldSpaces, since)...)
	events := `SELECT COALESCE(payload->>'page_id', payload->>'run_id', type), type||' '||payload::text FROM outbox_events
		WHERE created_at >= $2 AND (payload->>'space_id' = ANY($1) OR payload->>'draft_space_id' = ANY($1)) ORDER BY created_at, id`
	out = append(out, g.sequences(names, "event", events, worldSpaces, since)...)
	people := []string{g.admin.id, g.writer.id, g.reader.id, g.both.id, g.rel.id}
	out = append(out, g.rowsOf(names, "notification",
		`SELECT (to_jsonb(n) - 'source_event')::text FROM notifications n WHERE user_id = ANY($1::uuid[]) AND created_at >= $2`, people, since)...)
	return out
}

// publishedTables are the queries of the published space and its pair, by label: every table
// that follows a version, with $1 the published space.
func publishedTables() []struct{ label, sql string } {
	twins := `(SELECT id FROM pages WHERE space_id = $1)`
	return []struct{ label, sql string }{
		{"page", `SELECT (to_jsonb(p) - 'search_vector')::text FROM pages p WHERE space_id = $1`},
		{"version", `SELECT to_jsonb(v)::text FROM page_versions v WHERE page_id IN ` + twins},
		{"label", `SELECT to_jsonb(l)::text FROM page_labels l WHERE page_id IN ` + twins},
		{"tree", `SELECT to_jsonb(t)::text FROM page_tree t WHERE descendant_id IN ` + twins},
		{"link", `SELECT to_jsonb(l)::text FROM page_links l WHERE source_id IN ` + twins},
		{"placeholder", `SELECT to_jsonb(l)::text FROM page_placeholders l WHERE source_id IN ` + twins},
		{"fact", `SELECT to_jsonb(f)::text FROM page_facts f WHERE page_id IN ` + twins},
		{"decision", `SELECT to_jsonb(d)::text FROM page_decisions d WHERE page_id IN ` + twins},
		{"include", `SELECT to_jsonb(i)::text FROM page_includes i WHERE source_id IN ` + twins},
		{"mention", `SELECT to_jsonb(m)::text FROM page_mentions m WHERE page_id IN ` + twins},
		{"task", `SELECT to_jsonb(t)::text FROM page_tasks t WHERE page_id IN ` + twins},
		{"file use", `SELECT to_jsonb(r)::text FROM attachment_refs r WHERE page_id IN ` + twins},
		{"search", `SELECT (to_jsonb(s) - 'search_vector' - 'tsv')::text FROM search_documents s WHERE page_id IN ` + twins},
		{"search working", `SELECT to_jsonb(s)::text FROM search_working s WHERE page_id IN ` + twins},
		{"search title", `SELECT to_jsonb(s)::text FROM search_pages s WHERE page_id IN ` + twins},
		{"file", `SELECT to_jsonb(a)::text FROM attachments a WHERE space_id = $1`},
		{"file version", `SELECT (to_jsonb(v) - 'object_key')::text FROM attachment_versions v WHERE attachment_id IN (SELECT id FROM attachments WHERE space_id = $1)`},
		{"file pair", `SELECT to_jsonb(f)::text FROM file_pairs f WHERE twin_page_id IN ` + twins},
		{"trash", `SELECT to_jsonb(t)::text FROM trash_items t WHERE space_id = $1`},
		{"comment", `SELECT to_jsonb(c)::text FROM comments c WHERE page_id IN ` + twins},
		// The links that became text come in no set order, in either form, so they are put in the
		// order of their titles.
		{"page pair", `SELECT (to_jsonb(pp) || jsonb_build_object('hash_holds', pp.released_hash = COALESCE((SELECT page_pair_content_hash(v.document)
			FROM page_versions v WHERE v.page_id = pp.draft_page_id AND v.number = pp.released_version), ''),
			'text_links', ARRAY(SELECT l FROM unnest(pp.text_links) l ORDER BY (SELECT p.title FROM pages p WHERE p.id = l))))::text
			FROM page_pairs pp JOIN space_pairs sp ON sp.id = pp.pair_id WHERE sp.published_space_id = $1`},
		{"run", `SELECT (to_jsonb(r) - 'heartbeat_at')::text FROM release_runs r JOIN space_pairs sp ON sp.id = r.pair_id WHERE sp.published_space_id = $1`},
		{"run page", `SELECT (to_jsonb(rp) || jsonb_build_object('hash_holds', rp.content_hash = COALESCE((SELECT page_pair_content_hash(v.document)
			FROM page_versions v WHERE v.page_id = rp.draft_page_id AND v.number = rp.draft_version), '')))::text
			FROM release_run_pages rp JOIN release_runs r ON r.id = rp.run_id JOIN space_pairs sp ON sp.id = r.pair_id WHERE sp.published_space_id = $1`},
		{"removal", `SELECT to_jsonb(r)::text FROM release_removals r JOIN space_pairs sp ON sp.id = r.pair_id WHERE sp.published_space_id = $1`},
	}
}

// sameState fails the test with the lines that differ between two worlds.
func sameState(t *testing.T, what string, want, got []string) {
	t.Helper()
	if slices.Equal(want, got) {
		return
	}
	missing, extra := []string{}, []string{}
	for _, l := range want {
		if !slices.Contains(got, l) {
			missing = append(missing, l)
		}
	}
	for _, l := range got {
		if !slices.Contains(want, l) {
			extra = append(extra, l)
		}
	}
	t.Fatalf("%s: the set-based form differs from the form of one page at a time.\nonly page by page:\n  %s\nonly set by set:\n  %s",
		what, strings.Join(missing, "\n  "), strings.Join(extra, "\n  "))
}

// dbNow is the time of the database, from which the rows of a round are read.
func dbNow(e *env) time.Time {
	e.t.Helper()
	var now time.Time
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT clock_timestamp()").Scan(&now); err != nil {
		e.t.Fatal(err)
	}
	return now
}

// TestTheGridOfOneFormIsTheGridOfTheOther checks that the comparison itself holds: two worlds
// that run the same rounds page by page leave the same state, so a difference found below is the
// set-based form's and not the noise of the worlds.
func TestTheGridOfOneFormIsTheGridOfTheOther(t *testing.T) {
	e := newEnv(t)
	one, two := newGridWorld(e, "EQSA"), newGridWorld(e, "EQSB")
	for i, r := range gridRounds()[:2] {
		since := dbNow(e)
		one.release(r, releaseLimits(true, true), fmt.Sprint("Round ", i))
		mid := dbNow(e)
		two.release(r, releaseLimits(true, true), fmt.Sprint("Round ", i))
		sameState(t, fmt.Sprint("round ", i, " of two worlds page by page"), one.state(since), two.state(mid))
	}
}

// TestASetBasedRunWritesWhatAPageByPageRunWrote is the equivalence of spec 122 (PF2g): over the
// grid, in one transaction and in batches, a first release, changes of every aspect, pages
// deleted and moved between the preview and the run, a page changed after the preview, a page
// archived and brought back, a page taken off, a file copied again and links that wait: the
// set-based form leaves the same pages, versions, pairs, runs, audit, events and notifications
// as the form that writes one page at a time.
func TestASetBasedRunWritesWhatAPageByPageRunWrote(t *testing.T) {
	for _, batched := range []bool{false, true} {
		t.Run(fmt.Sprint("batched=", batched), func(t *testing.T) {
			e := newEnv(t)
			old, set := newGridWorld(e, "EQPA"), newGridWorld(e, "EQPB")
			for i, r := range gridRounds() {
				since := dbNow(e)
				oldRun := old.release(r, releaseLimits(true, batched), fmt.Sprint("Round ", i))
				mid := dbNow(e)
				setRun := set.release(r, releaseLimits(false, batched), fmt.Sprint("Round ", i))
				if oldRun["status"] != "done" || setRun["status"] != "done" {
					t.Fatalf("round %d: page by page %v, set by set %v", i, oldRun["status"], setRun["status"])
				}
				sameState(t, fmt.Sprint("round ", i), old.state(since), set.state(mid))
			}
		})
	}
}

// TestASetThatFailsLeavesWhatAPageByPageBatchLeft is the partial failure of PUB-1061 and
// PUB-1065 in both forms: a stored file that went missing stops its page and the pages below it
// while the others go on, and a page that fails in the database undoes its whole batch and stops
// the run, which then resumes with the previewed versions.
func TestASetThatFailsLeavesWhatAPageByPageBatchLeft(t *testing.T) {
	e := newEnv(t)
	old, set := newGridWorld(e, "EQFA"), newGridWorld(e, "EQFB")
	e.sql(`CREATE FUNCTION pf2g_fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.title = 'Plain 2' THEN RAISE EXCEPTION 'injected'; END IF; RETURN NEW; END $$`)
	for _, g := range []*gridWorld{old, set} {
		child := g.page(g.writer, g.pages["Forms"], "Below the form", "below")
		g.pages["Below the form"] = child
		e.sql("UPDATE attachment_versions SET object_key = 'attachments/pf2g-missing' WHERE attachment_id = $1", g.file)
	}
	e.sql(`CREATE TRIGGER pf2g_fail BEFORE INSERT ON page_versions FOR EACH ROW EXECUTE FUNCTION pf2g_fail()`)
	stopped := round{}
	since := dbNow(e)
	oldRun := old.release(stopped, releaseLimits(true, true), "Fails")
	mid := dbNow(e)
	setRun := set.release(stopped, releaseLimits(false, true), "Fails")
	if oldRun["status"] != "stopped" || setRun["status"] != "stopped" {
		t.Fatalf("a run with a page that fails: page by page %v, set by set %v", oldRun["status"], setRun["status"])
	}
	sameState(t, "a stopped run", old.state(since), set.state(mid))
	e.sql("DROP TRIGGER pf2g_fail ON page_versions")
	since = dbNow(e)
	for _, g := range []*gridWorld{old, set} {
		g.e.app.PublishingForTest().SetLimits(releaseLimits(g == old, true))
		g.admin.ok("POST", "/api/v1/spaces/"+g.draft+"/releases/"+e.scalar(`SELECT r.id FROM release_runs r JOIN space_pairs sp ON sp.id = r.pair_id
			WHERE sp.draft_space_id = $1 AND r.status = 'stopped'`, g.draft)+"/resume", nil)
		e.runJobs()
		e.deliver()
	}
	got := outcomes(set.admin.ok("GET", "/api/v1/spaces/"+set.draft+"/releases/"+setRun["id"].(string), nil))
	if got[set.pages["Forms"]] != "skipped:file_missing" || got[set.pages["Below the form"]] != "skipped:below_failed" || got[set.pages["Plain 2"]] != "released:" {
		t.Fatalf("outcomes after the resume: %v", got)
	}
	sameState(t, "a resumed run", old.state(since), set.state(since))
}

// TestARunOfManyPagesSendsFewQueriesAPage is the budget of M5 in spec 122: a first release and a
// release of changes, in batches, send at most 15 queries a page between them, where the form of
// one page at a time sent about 65.
func TestARunOfManyPagesSendsFewQueriesAPage(t *testing.T) {
	e := newEnv(t)
	w := newPubWorld(e, "FEWQ")
	w.manyDraftPages("Part", 6, 19) // 6 sections of 19 pages, the sections and the home page: 121 pages
	l := publishing.DefaultLimits()
	l.OneTransaction, l.BatchSize = 10, 40
	e.app.PublishingForTest().SetLimits(l)
	pages := int64(e.count("SELECT count(*) FROM pages WHERE space_id = $1", w.draft))
	first := w.timedRun(runBody{"scope": "space"})
	if first.out["status"] != "done" || first.out["batches"].(float64) < 2 {
		t.Fatalf("a first release of %d pages: %v", pages, first.out)
	}
	// Every draft page gets a second version, as if each were edited.
	e.sql(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id, summary)
		SELECT gen_random_uuid(), v.origin_instance_id, v.page_id, 2, v.title, jsonb_set(v.document, '{content,0,content,0,text}', '"second edition"'),
			v.schema_version, v.author_id, '' FROM page_versions v JOIN pages p ON p.id = v.page_id WHERE p.space_id = $1 AND p.current_version = 1 AND v.number = 1`, w.draft)
	e.sql(`UPDATE pages SET current_version = 2 WHERE space_id = $1 AND current_version = 1`, w.draft)
	second := w.timedRun(runBody{"scope": "space"})
	if second.out["status"] != "done" {
		t.Fatalf("a release of changes: %v", second.out)
	}
	for _, m := range []measuredRun{first, second} {
		if perPage := float64(m.queries) / float64(pages); perPage > 15 {
			t.Errorf("a run of %d pages sent %d queries, %.1f a page", pages, m.queries, perPage)
		}
	}
	lookOnly, moved := w.aloneShapes()
	for _, m := range []struct {
		name string
		run  measuredRun
	}{{"pages whose look changed", lookOnly}, {"pages that moved", moved}} {
		perPage := float64(m.run.queries) / float64(m.run.out["total"].(float64))
		t.Logf("a run of %v %s: %d queries, %.1f a page, %v batches, run %v, longest transaction %v", m.run.out["total"], m.name,
			m.run.queries, perPage, m.run.out["batches"], m.run.run, m.run.longest)
		if m.run.out["status"] != "done" || perPage > maxAloneQueriesPerPage {
			t.Errorf("a run of %s: %v, %.1f queries a page", m.name, m.run.out["status"], perPage)
		}
	}
}

// maxAloneQueriesPerPage bounds a run of pages that each go alone: those that make no new
// version, as a change of look or a move, are written one at a time as before spec 122. Runs of
// 19 such pages sent 30.3 and 28.4 a page in wave PF2g, with what every run sends once.
const maxAloneQueriesPerPage = 35

// aloneShapes runs the shapes whose pages go alone on the pages of manyDraftPages: a run of the
// pages of one section whose look changed, and one of the pages of another section moved below
// a third.
func (w pubWorld) aloneShapes() (lookOnly, moved measuredRun) {
	w.e.t.Helper()
	sections := strings.Split(w.e.scalar("SELECT string_agg(id::text, ',' ORDER BY position) FROM pages WHERE parent_id = $1", w.draftHome), ",")
	childrenOf := func(section string) []string {
		return strings.Split(w.e.scalar("SELECT string_agg(id::text, ',' ORDER BY position) FROM pages WHERE parent_id = $1", section), ",")
	}
	for _, page := range childrenOf(sections[0]) {
		w.admin.ok("PATCH", "/api/v1/pages/"+page+"/look", map[string]any{"emoji": "📗", "title_align": "start", "header_position": 50})
	}
	lookOnly = w.timedRun(runBody{"scope": "space"})
	for _, page := range childrenOf(sections[1]) {
		w.admin.ok("POST", "/api/v1/pages/"+page+"/move", map[string]any{"parent_id": sections[2]})
	}
	moved = w.timedRun(runBody{"scope": "space"})
	return lookOnly, moved
}

// TestATwinStepThatFailsKeepsTheTwinsOfItsEarlierBatches is D of M5 in spec 122: a first release
// in batches makes its twins in batches too, each its own transaction, so no transaction makes
// every twin of a large run. A twin that fails stops the run with the twins of the earlier
// batches made and unseen; resuming makes the rest and releases every page.
func TestATwinStepThatFailsKeepsTheTwinsOfItsEarlierBatches(t *testing.T) {
	e := newEnv(t)
	e.app.PublishingForTest().SetLimits(releaseLimits(false, true))
	w := newPubWorld(e, "TWINB")
	for i := range 6 {
		w.page(w.writer, w.draftHome, fmt.Sprintf("Page %d", i), "x")
	}
	e.sql(`CREATE FUNCTION pf2g_twin_fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.title = 'Page 4' AND NEW.space_id = '` + w.published + `' THEN RAISE EXCEPTION 'injected'; END IF; RETURN NEW; END $$`)
	e.sql(`CREATE TRIGGER pf2g_twin_fail BEFORE INSERT ON pages FOR EACH ROW EXECUTE FUNCTION pf2g_twin_fail()`)
	run := w.wholeSpace("Twins in batches")
	if run["status"] != "stopped" || run["batches_done"] != 0.0 {
		t.Fatalf("a run whose fifth twin fails: %v", run)
	}
	made := e.count("SELECT count(*) FROM pages WHERE space_id = $1 AND current_version = 0", w.published)
	if made != 4 {
		t.Fatalf("%d twins made before the twin that failed, want the four of the first two batches", made)
	}
	w.reader.want(http.StatusNotFound, "GET", "/api/v1/pages/"+e.scalar(
		"SELECT id FROM pages WHERE space_id = $1 AND current_version = 0 LIMIT 1", w.published), nil)
	e.sql("DROP TRIGGER pf2g_twin_fail ON pages")
	w.admin.ok("POST", "/api/v1/spaces/"+w.draft+"/releases/"+run["id"].(string)+"/resume", nil)
	e.runJobs()
	run = w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+run["id"].(string), nil)
	if run["status"] != "done" || w.publishedCount() != 7 {
		t.Fatalf("resumed: %v, %d published", run["status"], w.publishedCount())
	}
	if n := e.count("SELECT count(*) FROM pages WHERE space_id = $1 AND current_version = 0", w.published); n != 0 {
		t.Fatalf("%d twins without a version after the resume", n)
	}
}

// TestALongRunHandsOverToFreshJobsAndEndsAsOneRun is E of M5 in spec 122: past its time a run
// hands the rest to a fresh job, between batches, and a page deleted or moved between two of its
// jobs is skipped as one deleted before its batch. The run leaves what a run without hand-overs
// left, page by page or set by set.
func TestALongRunHandsOverToFreshJobsAndEndsAsOneRun(t *testing.T) {
	e := newEnv(t)
	plain, handed := newGridWorld(e, "HANDA"), newGridWorld(e, "HANDB")
	jobs := func() int { return e.count("SELECT count(*) FROM jobs WHERE kind = $1", publishing.JobKindRun) }
	mid := round{afterPreview: func(g *gridWorld) {}}
	since := dbNow(e)
	plain.release(mid, releaseLimits(true, true), "Hand over")
	between := dbNow(e)
	before := jobs()
	l := releaseLimits(false, true)
	l.HandOverAfter = time.Nanosecond
	preview := handed.previewRun(handed.admin, runBody{"scope": "space"})
	e.app.PublishingForTest().SetLimits(l)
	id := preview["id"].(string)
	handed.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+handed.draft+"/releases/"+id+"/start", map[string]any{"note": "Hand over"})
	for range 3 { // the twins and two batches, one job each
		runOneJob(e)
	}
	if status := e.scalar("SELECT status FROM release_runs WHERE id = $1", id); status != "running" {
		t.Fatalf("a run between two of its jobs is %s", status)
	}
	e.followRun()
	if n := jobs() - before; n < 4 {
		t.Fatalf("a run of batches of two handed over %d times", n-1)
	}
	run := handed.admin.ok("GET", "/api/v1/spaces/"+handed.draft+"/releases/"+id, nil)
	if run["status"] != "done" {
		t.Fatalf("a run that handed over: %v", run)
	}
	sameState(t, "a run that handed over", plain.state(since), handed.state(between))
	skipsWhatGoesBetweenJobs(t, handed)
}

// skipsWhatGoesBetweenJobs checks that a page deleted or moved between two jobs of a run that
// hands over is skipped as gone.
func skipsWhatGoesBetweenJobs(t *testing.T, g *gridWorld) {
	t.Helper()
	for i := range 4 {
		g.page(g.writer, g.draftHome, fmt.Sprintf("Early %d", i), "x")
	}
	late := []string{g.page(g.writer, g.draftHome, "Late one", "x"), g.page(g.writer, g.draftHome, "Late two", "x")}
	preview := g.previewRun(g.admin, runBody{"scope": "space"})
	id := preview["id"].(string)
	g.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+g.draft+"/releases/"+id+"/start", map[string]any{})
	for range 2 {
		if _, err := g.e.app.Jobs().RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	g.admin.ok("DELETE", "/api/v1/pages/"+late[0], nil)
	g.admin.ok("POST", "/api/v1/pages/"+late[1]+"/move", map[string]any{"space_id": g.other})
	g.e.runJobs()
	got := outcomes(g.admin.ok("GET", "/api/v1/spaces/"+g.draft+"/releases/"+id, nil))
	if got[late[0]] != "skipped:gone" || got[late[1]] != "skipped:gone" {
		t.Fatalf("pages deleted and moved between two jobs of a run: %v", got)
	}
}

// startHandingOver starts a whole-space run of six pages in batches of two that hands over
// after every batch, and returns its id.
func startHandingOver(w *pubWorld) string {
	w.e.t.Helper()
	for i := range 6 {
		w.page(w.writer, w.draftHome, fmt.Sprintf("Page %d", i), "x")
	}
	l := releaseLimits(false, true)
	l.HandOverAfter = time.Nanosecond
	w.e.app.PublishingForTest().SetLimits(l)
	preview := w.previewRun(w.admin, runBody{"scope": "space"})
	id := preview["id"].(string)
	w.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+w.draft+"/releases/"+id+"/start", map[string]any{})
	return id
}

// TestAHandedOverRunThatFindsAnotherRunOfItsPairGoingStops is one run per pair at a time
// (PUB-452, PUB-1060) across a hand-over: a run whose fresh job waited so long that it looked
// stopped, and meanwhile another run of the pair started, stops instead of running beside it, as
// a run whose node died does, and can be resumed.
func TestAHandedOverRunThatFindsAnotherRunOfItsPairGoingStops(t *testing.T) {
	e := newEnv(t)
	w := newPubWorld(e, "HANDSTOP")
	id := startHandingOver(&w)
	if _, err := e.app.Jobs().RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Another run of the pair goes, as one that started while this one looked stopped.
	other := e.scalar(`INSERT INTO release_runs (id, pair_id, scope, status, actor_id, counts, started_at, heartbeat_at)
		SELECT gen_random_uuid(), pair_id, 'space', 'running', actor_id, '{}', now(), now() FROM release_runs WHERE id = $1 RETURNING id`, id)
	e.runJobs()
	if status := e.scalar("SELECT status FROM release_runs WHERE id = $1", id); status != "stopped" {
		t.Fatalf("a handed-over run beside another run of its pair is %s", status)
	}
	if n := e.count("SELECT count(*) FROM release_run_pages WHERE run_id = $1 AND outcome = 'released'", id); n != 0 {
		t.Fatalf("a handed-over run released %d pages beside another run", n)
	}
	e.sql("UPDATE release_runs SET status = 'done', finished_at = now() WHERE id = $1", other)
	w.admin.ok("POST", "/api/v1/spaces/"+w.draft+"/releases/"+id+"/resume", nil)
	e.app.PublishingForTest().SetLimits(releaseLimits(false, true))
	e.runJobs()
	if run := w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+id, nil); run["status"] != "done" {
		t.Fatalf("resumed: %v", run)
	}
}

// TestAHandOverThatWaitedWhileItsRunWasResumedStepsAside is E of M5 against PUB-452: a fresh job
// that waited so long that its run looked stopped, and was resumed, finds the run going under the
// job of the resume, and does nothing, so one run is never carried out by two jobs at once.
func TestAHandOverThatWaitedWhileItsRunWasResumedStepsAside(t *testing.T) {
	e := newEnv(t)
	w := newPubWorld(e, "HANDRES")
	id := startHandingOver(&w)
	waiting := func() string {
		return e.scalar(`SELECT id FROM jobs WHERE kind = $1 AND status = 'queued' AND payload->>'continues' = 'true'
			ORDER BY created_at LIMIT 1`, publishing.JobKindRun)
	}
	runOneJob(e) // the first twins, then the hand-over
	stale := waiting()
	// The fresh job waits past StaleAfter; the run looks stopped and is resumed, and the job of
	// the resume goes first, does a batch and hands over in its turn.
	e.sql("UPDATE release_runs SET heartbeat_at = now() - interval '1 hour' WHERE id = $1", id)
	w.admin.ok("POST", "/api/v1/spaces/"+w.draft+"/releases/"+id+"/resume", nil)
	e.sql("UPDATE jobs SET created_at = now() + interval '1 hour' WHERE id = $1", stale)
	runOneJob(e)
	fresh := waiting()
	if fresh == stale {
		t.Fatal("the job of the resume did not hand over")
	}
	e.sql("UPDATE jobs SET created_at = now() + interval '2 hours' WHERE id = $1", fresh)
	done := e.count("SELECT done FROM release_runs WHERE id = $1", id)
	runOneJob(e) // the job that waited
	if n := e.count("SELECT done FROM release_runs WHERE id = $1", id); n != done {
		t.Fatalf("the job that waited wrote %d pages of a run another job carries on", n-done)
	}
	if n := e.count(`SELECT count(*) FROM jobs WHERE kind = $1 AND status = 'queued'`, publishing.JobKindRun); n != 1 {
		t.Fatalf("%d jobs carry the run on, want the one of the resume", n)
	}
	e.app.PublishingForTest().SetLimits(releaseLimits(false, true))
	e.runJobs()
	if run := w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+id, nil); run["status"] != "done" || w.publishedCount() != 7 {
		t.Fatalf("the run after the resume: %v, %d published", run["status"], w.publishedCount())
	}
	if n := e.count(`SELECT count(*) FROM (SELECT object_id, action FROM audit_pending UNION ALL SELECT object_id, action FROM audit_events) a
		WHERE object_id = $1 AND action = 'release.run'`, id); n != 1 {
		t.Fatalf("the run ended %d times", n)
	}
}

// runOnOneConnection holds the given number of connections of the pool and runs every job, and
// returns the error of a job that waited for one of them until the deadline.
func runOnOneConnection(e *env, others int) error {
	e.t.Helper()
	for range others {
		c, err := e.app.Pool().Acquire(context.Background())
		if err != nil {
			e.t.Fatal(err)
		}
		defer c.Release()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for {
		ran, err := e.app.Jobs().RunOnce(ctx)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !ran {
			return nil
		}
	}
}

// TestARunNeverWaitsForASecondConnection is M7 of spec 122 for the release: a run holds one
// connection, and nothing it does inside a transaction asks the pool for another, also when it
// takes twins off and sends copies of files to the trash. Every other connection of a small pool
// is held, so a second ask would wait until the deadline.
func TestARunNeverWaitsForASecondConnection(t *testing.T) {
	e := newEnvWith(t, smallPool(3))
	w := newPubWorld(e, "ONECONN")
	gone := w.page(w.writer, w.draftHome, "Taken off", "x")
	forms := w.page(w.writer, w.draftHome, "Forms", "x")
	file := w.writer.file(forms, "form.txt", "form")
	w.edit(w.writer, forms, "Forms", docOf(map[string]any{"type": "file", "attrs": map[string]any{"attachment_id": file, "filename": "form.txt"}}))
	for i := range 3 {
		w.page(w.writer, w.draftHome, fmt.Sprintf("Page %d", i), "x")
	}
	for _, batched := range []bool{false, true} {
		e.app.PublishingForTest().SetLimits(releaseLimits(false, batched))
		w.wholeSpace("")
		w.admin.ok("DELETE", "/api/v1/pages/"+gone, nil)
		w.edit(w.writer, forms, "Forms", para("no form any more"))
		gone = w.page(w.writer, w.draftHome, "Taken off again", "x")
		preview := w.previewRun(w.admin, runBody{"scope": "space"})
		w.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+w.draft+"/releases/"+preview["id"].(string)+"/start", map[string]any{})
		if err := runOnOneConnection(e, 2); err != nil {
			t.Fatalf("batched=%v: a run waited for a second connection: %v", batched, err)
		}
		run := w.admin.ok("GET", "/api/v1/spaces/"+w.draft+"/releases/"+preview["id"].(string), nil)
		if run["status"] != "done" {
			t.Fatalf("batched=%v: %v", batched, run)
		}
		forms = w.page(w.writer, w.draftHome, fmt.Sprintf("Forms %v", batched), "x")
		file = w.writer.file(forms, "form.txt", "form")
		w.edit(w.writer, forms, "Forms", docOf(map[string]any{"type": "file", "attrs": map[string]any{"attachment_id": file, "filename": "form.txt"}}))
	}
}

// runOnTwoWorkersBesidePublish runs every job on two workers at once while the writer of a world
// publishes one of its pages, and returns what failed.
func runOnTwoWorkersBesidePublish(busy *gridWorld) error {
	var wg sync.WaitGroup
	failures := make([]error, 3)
	for i := range 2 {
		wg.Go(func() {
			for {
				ran, err := busy.e.app.Jobs().RunOnce(context.Background())
				if err != nil || !ran {
					failures[i] = err
					return
				}
			}
		})
	}
	wg.Go(func() {
		status, out := busy.writer.do("POST", "/api/v1/pages/"+busy.pages["Plain 1"]+"/publish", map[string]any{"title": "Plain 1",
			"document": para("published during the run"), "base_version": 1})
		if status != http.StatusOK {
			failures[2] = fmt.Errorf("a publish during a run: %d %s", status, out)
		}
	})
	wg.Wait()
	return errors.Join(failures...)
}

// TestRunsOfTwoPairsAtOnceWriteWhatEachWroteAlone is the outcome of releases at the same time:
// pairs released at once, set by set on two workers, leave what each left released alone page by
// page, and a person's publish in the draft during a run makes its own newer version that waits
// for the next release (PUB-1062).
func TestRunsOfTwoPairsAtOnceWriteWhatEachWroteAlone(t *testing.T) {
	e := newEnv(t)
	alone := []*gridWorld{newGridWorld(e, "TOGA"), newGridWorld(e, "TOGB")}
	together := []*gridWorld{newGridWorld(e, "TOGC"), newGridWorld(e, "TOGD")}
	busy := newGridWorld(e, "TOGE")
	first := gridRounds()[0]
	since := dbNow(e)
	for _, g := range alone {
		g.release(first, releaseLimits(true, true), "Together")
	}
	between := dbNow(e)
	e.app.PublishingForTest().SetLimits(releaseLimits(false, true))
	runs := map[*gridWorld]string{}
	for _, g := range append(slices.Clone(together), busy) {
		preview := g.previewRun(g.admin, runBody{"scope": "space"})
		first.afterPreview(g)
		runs[g] = preview["id"].(string)
		g.admin.want(http.StatusAccepted, "POST", "/api/v1/spaces/"+g.draft+"/releases/"+runs[g]+"/start", map[string]any{"note": "Together"})
	}
	if err := runOnTwoWorkersBesidePublish(busy); err != nil {
		t.Fatal(err)
	}
	e.followRun()
	for g, id := range runs {
		if run := g.admin.ok("GET", "/api/v1/spaces/"+g.draft+"/releases/"+id, nil); run["status"] != "done" {
			t.Fatalf("a run beside others: %v", run)
		}
	}
	if s := busy.status(busy.admin, busy.pages["Plain 1"]); s["status"] != "changed" {
		t.Fatalf("a page published during the run: %v", s)
	}
	if doc := busy.reader.want(http.StatusOK, "GET", "/api/v1/pages/"+busy.twin(busy.pages["Plain 1"]), nil); !strings.Contains(doc, "plain words 1") {
		t.Fatalf("a run took a version published during it: %s", doc)
	}
	for i := range together {
		sameState(t, fmt.Sprint("pair ", i, " released beside others"), alone[i].state(since), together[i].state(between))
	}
}

// TestARunThatGivesAWaitingLinkATwinMarksThePageThatHoldsIt is the end of a run at the largest
// size (spec 122, M5): a page whose link stayed text, because its target had no twin, is marked
// Changed with links waiting when a whole-space run gives the target one (PUB-306, PUB-512).
func TestARunThatGivesAWaitingLinkATwinMarksThePageThatHoldsIt(t *testing.T) {
	e := newEnv(t)
	w := newPubWorld(e, "WAITL")
	target := w.page(w.writer, w.draftHome, "Target", "x")
	w.leaveOut(target, false, "")
	// The holder sits below a page of its own, so no sibling of the target's is compared again
	// when the target's twin takes its place.
	shelf := w.page(w.writer, w.draftHome, "Shelf", "x")
	holder := w.page(w.writer, shelf, "Holder", "x")
	w.edit(w.writer, holder, "Holder", docOf(paraOf(textOf("to "), pageLinkTo(target, ""))))
	w.page(w.writer, w.draftHome, "Other", "x")
	w.wholeSpace("")
	if aspects := w.aspects(holder); slices.Contains(aspects, "links") {
		t.Fatalf("a page whose link still leads nowhere: %v", aspects)
	}
	w.admin.ok("DELETE", "/api/v1/pages/"+target+"/leave-out", nil)
	w.wholeSpace("")
	if aspects := w.aspects(holder); !slices.Contains(aspects, "links") {
		t.Fatalf("a page whose waiting link a run gave a twin: %v", aspects)
	}
}
