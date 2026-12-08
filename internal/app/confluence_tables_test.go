// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// twoTasks is a text with a task whose date has long passed and one that is far ahead, both for
// the same person.
const twoTasks = `<ac:task-list>` +
	`<ac:task><ac:task-id>1</ac:task-id><ac:task-status>incomplete</ac:task-status><ac:task-body>Old ` +
	`<ac:link><ri:user ri:userkey="key-1"/></ac:link> <time datetime="2020-01-02"/></ac:task-body></ac:task>` +
	`<ac:task><ac:task-id>2</ac:task-id><ac:task-status>incomplete</ac:task-status><ac:task-body>New ` +
	`<ac:link><ri:user ri:userkey="key-1"/></ac:link> <time datetime="2099-01-02"/></ac:task-body></ac:task>` +
	`</ac:task-list>`

func TestAnImportedTaskThatIsOverdueIsNeverRemindedOf(t *testing.T) {
	e, admin := confluenceSetup(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	b := testutil.NewConfluenceBackup()
	b.Person("key-1", "account-1")
	b.Page("Tasks", 0, 0, "key-1", twoTasks)
	id := admin.confluenceRead(b)["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "TASKSYN", "accounts": map[string]any{"account-1": member.id}})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "TASKSYN")
	e.wantCounts(
		countCheck{"tasks of the page", `SELECT count(*) FROM page_tasks WHERE space_id = $1 AND assignee_id = $2`, []any{space, member.id}, 2},
		countCheck{"a task that is past due is told", `SELECT count(*) FROM page_tasks WHERE space_id = $1 AND due_on < current_date AND due_notified`, []any{space}, 1},
		countCheck{"a task ahead keeps its reminder", `SELECT count(*) FROM page_tasks WHERE space_id = $1 AND due_on > current_date AND NOT due_notified`, []any{space}, 1},
	)
}

// macroBody is a macro of the storage format with its parameters and body, as the tests write it.
func macroBody(name, params, body string) string {
	rich := ""
	if body != "" {
		rich = `<ac:rich-text-body>` + body + `</ac:rich-text-body>`
	}
	return `<ac:structured-macro ac:name="` + name + `">` + params + rich + `</ac:structured-macro>`
}

// macroBackup is a space of two pages that include each other, with the macros that have an
// equal here: page properties, a file, the page tree, a contents table and a Jira key.
func macroBackup() *testutil.ConfluenceBackup {
	b := testutil.NewConfluenceBackup()
	b.Page("Other", 0, 1, "key-1", macroBody("include", `<ac:parameter ac:name=""><ac:link><ri:page ri:content-title="Home"/></ac:link></ac:parameter>`, ""))
	home := b.Page("Home", 0, 0, "key-1",
		macroBody("include", `<ac:parameter ac:name=""><ac:link><ri:page ri:content-title="Other"/></ac:link></ac:parameter>`, "")+
			macroBody("details", `<ac:parameter ac:name="id">plan</ac:parameter>`, `<table><tbody><tr><th>Owner</th><td>Ada</td></tr></tbody></table>`)+
			macroBody("view-file", `<ac:parameter ac:name="name"><ri:attachment ri:filename="plan.txt"/></ac:parameter>`, "")+
			macroBody("pagetree", `<ac:parameter ac:name="root">@self</ac:parameter>`, "")+
			macroBody("toc", `<ac:parameter ac:name="maxLevel">3</ac:parameter>`, "")+
			`<p>Ticket <ac:structured-macro ac:name="jira"><ac:parameter ac:name="key">ABC-12</ac:parameter><ac:parameter ac:name="serverId">srv-1</ac:parameter></ac:structured-macro></p>`)
	b.File(home, "plan.txt", "key-1", []byte("plan"))
	return b
}

func TestImportedMacrosBecomeBlocksThatReadBackAndFillTheIndexes(t *testing.T) {
	e, admin := confluenceSetup(t)
	run := admin.confluenceRead(macroBackup())
	id := run["id"].(string)
	report := run["report"].(map[string]any)["confluence"].(map[string]any)
	macros, _ := report["macros"].(map[string]any)
	servers, _ := report["jira_sites"].(map[string]any)
	if macros["include"] != 2.0 || macros["details"] != 1.0 || macros["jira"] != 1.0 || servers["srv-1"] != 1.0 {
		t.Fatalf("macros %v, sites %v", macros, servers)
	}
	if notes, _ := report["notes"].(map[string]any); len(notes) != 0 {
		t.Fatalf("a macro that has an equal stayed a note: %v", notes)
	}
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "MACROSYN", "jira_sites": map[string]any{"srv-1": "https://jira.example.org"}})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "MACROSYN")
	homePage, otherPage := pageOfTitle(t, e, space, "Home"), pageOfTitle(t, e, space, "Other")
	e.wantCounts(
		countCheck{"includes of the loop", `SELECT count(*) FROM page_includes WHERE source_id IN ($1, $2) AND target_id IN ($1, $2)`, []any{homePage, otherPage}, 2},
		countCheck{"page properties", `SELECT count(*) FROM page_facts WHERE page_id = $1 AND facts_id = 'plan' AND key = 'Owner'`, []any{homePage}, 1},
		countCheck{"the file is used", `SELECT count(*) FROM attachments WHERE page_id = $1 AND filename = 'plan.txt'`, []any{homePage}, 1},
	)
	// The page is shown, and the loop of includes stops where it closes.
	admin.ok("GET", "/api/v1/pages/"+homePage, nil)
	var body string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT document::text FROM page_versions WHERE page_id = $1 ORDER BY number DESC LIMIT 1`, homePage).Scan(&body); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"https://jira.example.org/browse/ABC-12", `"embedded_page"`, `"page_tree"`, `"toc"`, `"pageFacts"`, `"file"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lost %q: %s", want, body)
		}
	}
}

func TestFoldersAndDatabasesComeInAsWhatTheyAreAndAnAppIsOnlyCounted(t *testing.T) {
	e, admin := confluenceSetup(t)
	b := testutil.NewConfluenceBackup()
	home := b.Page("Home", 0, 0, "key-1", "<p>x</p>")
	b.Add("content", map[string]string{"contentid": "900", "contenttype": "FOLDER", "title": "Docs", "content_status": "current", "parentid": "0"})
	b.Add("content", map[string]string{"contentid": "901", "contenttype": "DATABASE", "title": "Table", "content_status": "current", "parentid": "900"})
	b.Add("content", map[string]string{"contentid": "902", "contenttype": "CUSTOM", "pluginkey": "com.example.app:thing", "content_status": "current"})
	b.Page("Inside", 900, 0, "key-1", "<p>a</p>")
	// A folder that is the home page of the space cannot be one here: the space has no home.
	b.SetHome(900)
	_ = home
	run := admin.confluenceRead(b)
	report := run["report"].(map[string]any)["confluence"].(map[string]any)
	plugins, _ := report["plugins"].(map[string]any)
	if report["folders"] != 1.0 || report["databases"] != 1.0 || plugins["com.example.app:thing"] != 1.0 {
		t.Fatalf("%+v", report)
	}
	id := run["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "KINDSYN"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "KINDSYN")
	e.wantCounts(
		countCheck{"folder", `SELECT count(*) FROM pages WHERE space_id = $1 AND title = 'Docs' AND kind = 'folder'`, []any{space}, 1},
		countCheck{"page below the folder", `SELECT count(*) FROM pages c JOIN pages f ON f.id = c.parent_id WHERE c.space_id = $1 AND c.title = 'Inside' AND f.title = 'Docs'`, []any{space}, 1},
		countCheck{"database page", `SELECT count(*) FROM pages WHERE space_id = $1 AND title = 'Table' AND kind = 'page'`, []any{space}, 1},
		countCheck{"no home page", `SELECT count(*) FROM spaces WHERE id = $1 AND home_page_id IS NULL`, []any{space}, 1},
	)
}

func TestAnImportedPageKeepsItsEmojiAndItsWidth(t *testing.T) {
	e, admin := confluenceSetup(t)
	b := testutil.NewConfluenceBackup()
	home := b.Page("Home", 0, 0, "key-1", "<p>x</p>")
	b.Property(home, "titleEmoji", "1f680")
	b.Property(home, "contentAppearance", "full-width")
	plain := b.Page("Plain", 0, 1, "key-1", "<p>x</p>")
	b.Property(plain, "titleEmoji", "not an emoji")
	id := admin.confluenceRead(b)["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "LOOKSYN"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "LOOKSYN")
	e.wantCounts(
		countCheck{"emoji and width", `SELECT count(*) FROM pages WHERE space_id = $1 AND title = 'Home' AND emoji = $2 AND full_width`, []any{space, "\U0001F680"}, 1},
		countCheck{"a bad emoji costs nothing", `SELECT count(*) FROM pages WHERE space_id = $1 AND title = 'Plain' AND emoji = '' AND NOT full_width`, []any{space}, 1},
	)
	report := admin.ok("GET", "/api/v1/imports/"+id, nil)["report"].(map[string]any)["confluence"].(map[string]any)
	if props, _ := report["properties"].(map[string]any); props["titleEmoji"] != 2.0 {
		t.Fatalf("%+v", report["properties"])
	}
}
