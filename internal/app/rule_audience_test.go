// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Who may read what a rule says (spec 121, wave AU7): a word taken from something that only some
// people may read is sent only to those people, and the readers of the values answer an account
// only what it may see.

// editorsOnlyComment is a comment of the page that only those who may edit can read.
func editorsOnlyComment(e *env, author *user, page, text string) string {
	e.t.Helper()
	id := author.comment(page, text)
	e.sql("UPDATE comments SET editors_only = true WHERE id = $1", id)
	return id
}

func TestAnEditorsOnlyWordIsSentOnlyToThoseWhoMayEdit(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	editor := e.user("editor@example.com", identity.PermUseProduct)
	owner.grant(space, "user", editor.id, permissions.TemplateEditor)
	owner.rule(space, "To the reader", tell("page.commented", reader.id, "Said: {comment.text}"))
	owner.rule(space, "To the editor", tell("page.commented", editor.id, "Said: {comment.text}"))
	editorsOnlyComment(e, owner, page, "a draft for editors")
	e.settle()
	if got := e.ruleTexts(reader.id); len(got) != 0 {
		t.Fatalf("a word for editors reached someone who may not edit: %q", got)
	}
	if got := e.ruleTexts(editor.id); len(got) != 1 || got[0] != "Said: a draft for editors" {
		t.Fatalf("a word for editors did not reach an editor: %q", got)
	}
}

func TestAnEditorsOnlyWordNeverGoesIntoAComment(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Echo", map[string]any{"trigger": map[string]any{"kind": "page.commented"},
		"actions": []map[string]any{{"type": "add_comment", "text": "Echo: {comment.text}"}}})
	editorsOnlyComment(e, owner, page, "a draft for editors")
	e.settle()
	if notes := stepNotes(lastRun(owner, id)); len(notes) != 1 || notes[0] != "skipped:value_not_available" {
		t.Fatalf("the step was not skipped: %v", notes)
	}
	if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1", page); n != 1 {
		t.Fatalf("a comment with the word was made: %d comments", n)
	}
}

func TestAPersonIsNamedInAMessageOnlyToThoseWhoMaySeeThem(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	colleague := e.user("colleague@example.com", identity.PermUseProduct)
	owner.grant(space, "user", colleague.id, permissions.TemplateViewer)
	// The account of the rule and the colleague may view every profile; the reader shares no space with the person named.
	for _, viewer := range []string{owner.id, colleague.id} {
		e.sql("INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, $2)", viewer, identity.PermViewProfiles)
	}
	owner.rule(space, "To the reader", tell("person.mentioned", reader.id, "{person.name} was named"))
	owner.rule(space, "To the colleague", tell("person.mentioned", colleague.id, "{person.name} was named"))
	stranger := e.user("stranger@example.com", identity.PermUseProduct)
	mentionAs(e, owner, page, stranger)
	if got := e.ruleTexts(reader.id); len(got) != 0 {
		t.Fatalf("a name reached someone who may not see the person: %q", got)
	}
	if got := e.ruleTexts(colleague.id); len(got) != 1 || got[0] != "Test stranger@example.com was named" {
		t.Fatalf("the name did not reach someone who may see the person: %q", got)
	}
}

func TestTheNamesOfThePageAndOfACommentAreLeftOutForAnAccountThatMayNotSeeThePerson(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	stranger := e.user("stranger@example.com", identity.PermUseProduct)
	e.sql("UPDATE pages SET created_by = $2, owner_id = $2 WHERE id = $1", page, stranger.id)
	for _, value := range []string{"{page.author}", "{page.owner}"} {
		id := owner.rule(space, "Tell "+value, tell("page.commented", owner.id, value))
		e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", id, reader.id)
	}
	comment := owner.comment(page, "hello")
	e.sql("UPDATE comments SET author_id = $2 WHERE id = $1", comment, stranger.id)
	id := owner.rule(space, "Tell the author", tell("page.commented", owner.id, "{comment.author}"))
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", id, reader.id)
	e.settle()
	if got := e.ruleTexts(owner.id); len(got) != 0 {
		t.Fatalf("a name reached an account that may not see the person: %q", got)
	}
	if notes := stepNotes(lastRun(owner, id)); len(notes) != 1 || notes[0] != "skipped:value_not_available" {
		t.Fatalf("the author of a comment was named: %v", notes)
	}
}

func TestTheLabelAfterALookupIsTheLabelOfThePageThatWasLabelled(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	other := owner.page(space, nil, "Other", "x")
	owner.ok("POST", "/api/v1/pages/"+other+"/labels", map[string]any{"label": "old"})
	owner.ok("POST", "/api/v1/pages/"+other+"/labels", map[string]any{"label": "zzz"})
	definition := map[string]any{"trigger": map[string]any{"kind": "page.labelled"}, "actions": []map[string]any{
		{"type": "find_pages", "label": "old"},
		{"type": "notify", "to": "user", "target_id": reader.id, "text": "Labelled {label.name} (found {found.title})"}}}
	owner.rule(space, "Tell", definition)
	e.settle()
	before := len(e.ruleTexts(reader.id))
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "fresh"})
	e.settle()
	got := e.ruleTexts(reader.id)
	if len(got) != before+1 || got[len(got)-1] != "Labelled fresh (found Other)" {
		t.Fatalf("the label was not the one put on the labelled page: %q", got)
	}
}

// refusal keeps only the error of a read: a reader gives its view and its error, and the test asks
// only whether it was refused.
func refusal[View any](_ View, err error) error { return err }

// ruleReaders are the readers a rule reads through, each asked for one thing of the team's space.
func ruleReaders(e *env, owner *user, space, page string) map[string]func(identity.Caller) error {
	ctx := context.Background()
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "urgent"})
	file := uuid.MustParse(owner.file(page, "plan.txt", "hello"))
	comment := uuid.MustParse(owner.comment(page, "hello"))
	owner.publish(page, "Plan", 1, taskDoc(map[string]any{"checked": false}, "Write it"))
	var task uuid.UUID
	if err := e.app.Pool().QueryRow(ctx, "SELECT id FROM page_tasks WHERE page_id = $1", page).Scan(&task); err != nil {
		e.t.Fatal(err)
	}
	pageID, spaceID := uuid.MustParse(page), uuid.MustParse(space)
	return map[string]func(identity.Caller) error{
		"a task":        func(c identity.Caller) error { return refusal(e.app.Tasks().ForRule(ctx, c, task)) },
		"a file":        func(c identity.Caller) error { return refusal(e.app.Attachments().ForRule(ctx, c, file)) },
		"a space":       func(c identity.Caller) error { return refusal(e.app.Spaces().ForRule(ctx, c, spaceID)) },
		"a comment":     func(c identity.Caller) error { return refusal(e.app.Comments().ForRule(ctx, c, comment)) },
		"the label":     func(c identity.Caller) error { return refusal(e.app.Pages().NewestLabel(ctx, c, pageID)) },
		"the page":      func(c identity.Caller) error { return refusal(e.app.Pages().ForRule(ctx, c, pageID)) },
		"the page text": func(c identity.Caller) error { return refusal(e.app.Pages().DocumentForRule(ctx, c, pageID)) },
	}
}

func TestTheReadersOfARuleGiveNothingToAnAccountThatMayNotSeeTheThing(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	outsider := identity.Caller{UserID: uuid.MustParse(e.user("outsider@example.com", identity.PermUseProduct).id)}
	inside := identity.Caller{UserID: uuid.MustParse(owner.id)}
	for name, read := range ruleReaders(e, owner, space, page) {
		if err := read(inside); err != nil {
			t.Errorf("%s is not given to an account that may see it: %v", name, err)
		}
		if err := read(outsider); !apperr.IsNotFound(err) {
			t.Errorf("%s is given to an account that may not see it: %v", name, err)
		}
	}
}
func TestACommentThatWasRemovedIsNotGivenToARule(t *testing.T) {
	e := newEnv(t)
	owner, _, _, page := ruleTeam(t, e)
	inside := identity.Caller{UserID: uuid.MustParse(owner.id)}
	trashed, purged := owner.comment(page, "one"), owner.comment(page, "two")
	owner.do("DELETE", "/api/v1/comments/"+trashed, nil)
	e.sql("UPDATE comments SET purged = true WHERE id = $1", purged)
	for name, id := range map[string]string{"trashed": trashed, "purged": purged} {
		if _, err := e.app.Comments().ForRule(context.Background(), inside, uuid.MustParse(id)); !apperr.IsNotFound(err) {
			t.Errorf("a %s comment is given to a rule: %v", name, err)
		}
	}
}
