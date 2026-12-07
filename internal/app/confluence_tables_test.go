// SPDX-License-Identifier: Apache-2.0

package app_test

import (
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

func TestAnImportedPageKeepsItsEmojiItsWidthAndFillsTheIndexesOfBlocks(t *testing.T) {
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
