// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"slices"
	"testing"
)

// The triggers of wave AU11 (spec 121, PLT-059, PLT-060).

func TestADatabaseAndAFolderEachStartTheirOwnRule(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, _ := ruleTeam(t, e)
	owner.rule(space, "Database", tell("database.created", reader.id, "a database"))
	owner.rule(space, "Folder", tell("folder.created", reader.id, "a folder"))

	owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": space, "title": "Sums", "kind": "database"})
	e.settle()
	if got := e.ruleTexts(reader.id); !slices.Equal(got, []string{"a database"}) {
		t.Fatalf("a database told %q", got)
	}
	owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": space, "title": "Group", "kind": "folder"})
	owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": space, "title": "Plain"})
	e.settle()
	if got := e.ruleTexts(reader.id); !slices.Equal(got, []string{"a database", "a folder"}) {
		t.Fatalf("a folder and a page told %q", got)
	}
}

func TestATaskTicksReopensAndChangesAreToldApart(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.publish(page, "Plan", 1, taskDoc(map[string]any{"checked": false}, "Write it"))
	owner.rule(space, "Ticked", tell("task.ticked", reader.id, "ticked {task.text}"))
	owner.rule(space, "Reopened", tell("task.reopened", reader.id, "reopened {task.text} as {task.state}"))
	owner.rule(space, "Changed", tell("task.changed", reader.id, "changed {task.text}"))
	var task string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT id::text FROM page_tasks WHERE page_id = $1", page).Scan(&task); err != nil {
		t.Fatal(err)
	}

	owner.ok("POST", "/api/v1/tasks/"+task+"/done", map[string]any{"done": true})
	e.settle()
	got := e.ruleTexts(reader.id)
	slices.Sort(got)
	if want := []string{"changed Write it", "ticked Write it"}; !slices.Equal(got, want) {
		t.Fatalf("a task set to done told %q, want %q", got, want)
	}
	owner.ok("POST", "/api/v1/tasks/"+task+"/done", map[string]any{"done": false})
	e.settle()
	got = e.ruleTexts(reader.id)
	slices.Sort(got)
	if want := []string{"changed Write it", "changed Write it", "reopened Write it as open", "ticked Write it"}; !slices.Equal(got, want) {
		t.Fatalf("a task set to open told %q, want %q", got, want)
	}
}

func TestFilesAreToldApartByTheKindOfPageTheyAreOn(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	post := owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": space, "title": "News", "kind": "post"})["id"].(string)
	// The reader is told only of pages they can see, so the post is published.
	owner.publish(post, "News", 0, para("hello"))
	for _, trigger := range []string{"attachment.added_page", "attachment.added_post", "attachment.removed_page", "attachment.removed_post"} {
		owner.rule(space, trigger, tell(trigger, reader.id, trigger))
	}
	// A rule made before these triggers hears every file, as it always did.
	owner.rule(space, "Old", tell("attachment.added", reader.id, "old: added"))

	onPage := owner.file(page, "plan.txt", "hello")
	onPost := owner.file(post, "news.txt", "hello")
	e.settle()
	got := e.ruleTexts(reader.id)
	slices.Sort(got)
	if want := []string{"attachment.added_page", "attachment.added_post", "old: added", "old: added"}; !slices.Equal(got, want) {
		t.Fatalf("two files told %q, want %q", got, want)
	}
	owner.want(204, "DELETE", "/api/v1/attachments/"+onPage, nil)
	owner.want(204, "DELETE", "/api/v1/attachments/"+onPost, nil)
	e.settle()
	got = e.ruleTexts(reader.id)
	slices.Sort(got)
	want := []string{"attachment.added_page", "attachment.added_post", "attachment.removed_page", "attachment.removed_post", "old: added", "old: added"}
	if !slices.Equal(got, want) {
		t.Fatalf("two files removed told %q, want %q", got, want)
	}
}
