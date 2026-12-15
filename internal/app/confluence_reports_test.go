// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// settingsOfBlock are the settings of the first dynamic block of this kind that the last version
// of a page holds, as the browser sends them to the block route.
func settingsOfBlock(t *testing.T, e *env, page, kind string) map[string]any {
	t.Helper()
	var raw string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT document::text FROM page_versions WHERE page_id = $1 ORDER BY number DESC LIMIT 1`, page).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var doc document.Node
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	var found map[string]any
	document.Walk(doc, func(n document.Node) {
		if n.Type == document.TypeDynamic && n.Attrs["kind"] == kind && found == nil {
			found, _ = n.Attrs["settings"].(map[string]any)
		}
	})
	if found == nil {
		t.Fatalf("the page holds no %s block: %s", kind, raw)
	}
	return found
}

// TestAnImportedListByLabelShowsEachReaderOnlyWhatTheyMaySeeAndOnlyOfThisSpace is the check of
// who sees what for the macros of wave CI1c: the list is a block like any other, so a page that
// the reader may not open is not in it, and a page of another space is never in it.
func TestAnImportedListByLabelShowsEachReaderOnlyWhatTheyMaySeeAndOnlyOfThisSpace(t *testing.T) {
	e, admin := confluenceSetup(t)
	reader := e.user("reader@example.com", identity.PermUseProduct)
	elsewhere, elsewhereHome := admin.space("ELSE")
	other := admin.page(elsewhere, elsewhereHome, "Elsewhere page", "x")
	admin.ok("POST", "/api/v1/pages/"+other+"/labels", map[string]any{"label": "alpha"})

	b := testutil.NewConfluenceBackup()
	home := b.Page("Lists", 0, 0, "key-1", macroBody("contentbylabel", `<ac:parameter ac:name="labels">alpha</ac:parameter>`, "")+
		macroBody("tasks-report-macro", `<ac:parameter ac:name="status">incomplete</ac:parameter>`, "")+macroBody("document-state", "", ""))
	b.Label(b.Page("Open one", home, 0, "key-1", "<p>open</p>"), "alpha")
	closed := b.Page("Closed one", home, 1, "key-1", "<p>closed</p>")
	b.Label(closed, "alpha")
	// Nobody is matched to this account, so the page stays closed to everyone but the importer.
	b.Restrict(closed, "View", "key-9", "")
	b.Page("Tasks", home, 2, "key-1", twoTasks)

	run := admin.confluenceRead(b)
	id := run["id"].(string)
	requireWarningAbout(t, run, "document-state")
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "REPSYN"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "REPSYN")
	admin.grant(space, "user", reader.id, permissions.TemplateViewer)
	listsPage := pageOfTitle(t, e, space, "Lists")

	labelled := settingsOfBlock(t, e, listsPage, "filter_list")
	asReader := rowTitles(reader.block("filter_list", listsPage, labelled))
	asAdmin := rowTitles(admin.block("filter_list", listsPage, labelled))
	if !slices.Contains(asReader, "Open one") || slices.Contains(asReader, "Closed one") || slices.Contains(asReader, "Elsewhere page") {
		t.Errorf("the reader sees %v", asReader)
	}
	if !slices.Contains(asAdmin, "Closed one") || slices.Contains(asAdmin, "Elsewhere page") {
		t.Errorf("the importer sees %v", asAdmin)
	}

	tasks := settingsOfBlock(t, e, listsPage, "task_report")
	if got := rowTitles(reader.block("task_report", listsPage, tasks)); len(got) != 2 {
		t.Errorf("the open tasks of the space are %v", got)
	}
}

// requireWarningAbout fails the test when no warning of the report of a run names the macro.
func requireWarningAbout(t *testing.T, run map[string]any, macro string) {
	t.Helper()
	if !slices.ContainsFunc(warningsOf(run), func(w string) bool { return strings.Contains(w, macro) }) {
		t.Errorf("the report does not say what became of the %s macro: %v", macro, warningsOf(run))
	}
}

// warningsOf are the warnings of the report of a run.
func warningsOf(run map[string]any) []string {
	var out []string
	list, _ := run["report"].(map[string]any)["warnings"].([]any)
	for _, w := range list {
		out = append(out, w.(string))
	}
	return out
}
