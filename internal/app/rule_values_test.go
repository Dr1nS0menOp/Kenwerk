// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The values of a rule (spec 121, wave AU7): which exist, which a step may use, and that a value of
// something the rule's account may not see is never filled in.

// ruleTexts lists what the rules said to a person, oldest first.
func (e *env) ruleTexts(userID string) []string {
	e.t.Helper()
	rows, err := e.app.Pool().Query(context.Background(),
		"SELECT COALESCE(data->>'text', '') FROM notifications WHERE user_id = $1 AND type = 'rule' ORDER BY created_at, id", userID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, text)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// tell is a rule that tells one person a text when its trigger happens.
func tell(trigger, person, text string) map[string]any {
	return map[string]any{"trigger": map[string]any{"kind": trigger},
		"actions": []map[string]any{{"type": "notify", "to": "user", "target_id": person, "text": text}}}
}

// lastRun is the newest run of a rule, with its steps.
func lastRun(u *user, rule string) map[string]any {
	u.e.t.Helper()
	return u.ok("GET", "/api/v1/rules/"+rule+"/runs", nil)["runs"].([]any)[0].(map[string]any)
}

func stepNotes(run map[string]any) []string {
	out := []string{}
	for _, s := range run["steps"].([]any) {
		step := s.(map[string]any)
		note, _ := step["note"].(string)
		out = append(out, step["state"].(string)+":"+note)
	}
	return out
}

func TestAValueThatDoesNotExistIsAProblemBesideItsField(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	got := owner.ok("POST", "/api/v1/spaces/"+space+"/rules/check", checkBody(onComment(
		map[string]any{"type": "notify", "to": "owner", "text": "See {page.titel}"})))
	problems := got["problems"].([]any)
	if len(problems) != 1 {
		t.Fatalf("problems %v", problems)
	}
	p := problems[0].(map[string]any)
	if p["code"] != "unknown_value" || p["field"] != "text" || p["value"] != "page.titel" || p["where"] != "step/0" {
		t.Fatalf("the problem does not say where it is: %v", p)
	}
}

func TestARuleWithAValueThatDoesNotExistCannotBeTurnedOn(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	body := map[string]any{"name": "Typo", "enabled": true, "definition": onComment(
		map[string]any{"type": "notify", "to": "owner", "text": "See {page.titel}"})}
	owner.want(400, "POST", "/api/v1/spaces/"+space+"/rules", body)
	body["enabled"] = false
	id := owner.want(201, "POST", "/api/v1/spaces/"+space+"/rules", body)
	if !strings.Contains(id, "unknown_value") {
		t.Fatalf("the saved rule does not show its problem: %s", id)
	}
}

func TestAValueNothingGivesAtThatStepIsAProblemToo(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	schedule := map[string]any{"trigger": map[string]any{"kind": "schedule", "every": "daily", "at": "09:00"},
		"actions": []map[string]any{{"type": "add_comment", "text": "{comment.text}"}}}
	problems := owner.ok("POST", "/api/v1/spaces/"+space+"/rules/check", checkBody(schedule))["problems"].([]any)
	var codes []string
	for _, p := range problems {
		codes = append(codes, p.(map[string]any)["code"].(string))
	}
	if !slices.Contains(codes, "value_not_given") {
		t.Fatalf("codes %v", codes)
	}
}

func TestTheCheckGivesEachStepTheValuesItMayUse(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	definition := map[string]any{"trigger": map[string]any{"kind": "schedule", "every": "daily", "at": "09:00"},
		"actions": []map[string]any{{"type": "add_comment", "text": "x"}, {"type": "find_pages", "label": "old"}, {"type": "notify", "to": "owner", "text": "x"}, {"type": "archive"}}}
	values := owner.ok("POST", "/api/v1/spaces/"+space+"/rules/check", checkBody(definition))["values"].(map[string]any)
	names := func(step string) []string {
		out := []string{}
		for _, v := range values[step].([]any) {
			out = append(out, v.(map[string]any)["name"].(string))
		}
		return out
	}
	if slices.Contains(names("step/0"), "found.title") || !slices.Contains(names("step/0"), "space.name") || !slices.Contains(names("step/0"), "rule.name") {
		t.Fatalf("before the lookup: %v", names("step/0"))
	}
	if !slices.Contains(names("step/2"), "found.title") {
		t.Fatalf("after the lookup: %v", names("step/2"))
	}
	if _, listed := values["step/3"]; listed {
		t.Fatal("an archive step takes no words, so it is offered no values")
	}
	if _, listed := values["step/1"]; listed {
		t.Fatal("a lookup takes no words, so it is offered no values")
	}
}

func TestTheValuesThereAreAreOpenToAnyoneSignedIn(t *testing.T) {
	e := newEnv(t)
	_, reader, _, _ := ruleTeam(t, e)
	got := reader.ok("GET", "/api/v1/rule-values", nil)["values"].([]any)
	if len(got) < 20 {
		t.Fatalf("only %d values", len(got))
	}
	kinds := map[string]bool{}
	for _, v := range got {
		kinds[v.(map[string]any)["kind"].(string)] = true
	}
	for _, kind := range []string{"rule", "starter", "space", "page", "comment", "task", "attachment", "label", "person"} {
		if !kinds[kind] {
			t.Errorf("no value of kind %s", kind)
		}
	}
	if status, _ := e.do(e.client(), "GET", "/api/v1/rule-values", ""); status.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a session: %d", status.StatusCode)
	}
	if status, _ := e.doToken(reader.scopedToken("people:read"), "GET", "/api/v1/rule-values", nil); status != http.StatusForbidden {
		t.Errorf("a token that does not read content: %d", status)
	}
}

func TestACommentGivesItsWordsItsAuthorAndItsPlace(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.rule(space, "Tell", tell("page.commented", reader.id, "{comment.author} wrote {comment.text} about [{comment.words}] in {space.name} at {comment.url}"))
	id := owner.ok("POST", "/api/v1/pages/"+page+"/comments", map[string]any{"body": commentBody("Looks fine"),
		"anchor": map[string]any{"kind": "text", "exact": "x", "prefix": "", "suffix": "", "offset": 0, "version": 1}})["id"].(string)
	e.settle()
	got := e.ruleTexts(reader.id)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Test owner@example.com wrote Looks fine about [x] in ") || !strings.HasSuffix(got[0], "#comment-"+id) {
		t.Fatalf("the comment was not filled in: %q", got)
	}
}

func TestACommentOnThePageHasNoWords(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.rule(space, "Tell", tell("page.commented", reader.id, "[{comment.words}]"))
	owner.comment(page, "hello")
	e.settle()
	if got := e.ruleTexts(reader.id); len(got) != 1 || got[0] != "[]" {
		t.Fatalf("a comment on the page is on no words, and says so: %q", got)
	}
}

func TestAnEditorsOnlyCommentIsNeverFilledInForAnAccountThatMayNotEdit(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	// The rule acts as the reader, who may read the page and may not edit it.
	id := owner.rule(space, "Tell", tell("page.commented", owner.id, "Said: {comment.text}"))
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", id, reader.id)
	comment := owner.comment(page, "a secret for editors")
	e.sql("UPDATE comments SET editors_only = true WHERE id = $1", comment)
	e.settle()
	if got := e.ruleTexts(owner.id); len(got) != 0 {
		t.Fatalf("an editors-only comment reached someone who may not edit: %q", got)
	}
	run := lastRun(owner, id)
	if notes := stepNotes(run); len(notes) != 1 || notes[0] != "skipped:value_not_available" {
		t.Fatalf("the log does not say the value was left out: %v", notes)
	}
	if strings.Contains(strings.ToLower(run["report"].(string)+stepNotes(run)[0]), "secret") {
		t.Fatal("the log holds the words")
	}
}

func TestATaskGivesItsTextItsPersonAndItsDay(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	owner.grant(space, "user", anna.id, permissions.TemplateEditor)
	owner.publish(page, "Plan", 1, taskDoc(map[string]any{"checked": false}, "Write it ", mention(anna.id, "Anna"), dateNode("2031-05-17")))
	owner.rule(space, "Tell", tell("task.ticked", reader.id, "{task.person} did {task.text} due {task.due}: {task.state}"))
	task := tasksOf(anna, "")[0]["id"].(string)
	anna.ok("POST", "/api/v1/tasks/"+task+"/done", map[string]any{"done": true})
	e.settle()
	got := e.ruleTexts(reader.id)
	if len(got) != 1 || got[0] != "Test anna@example.com did Write it due 2031-05-17: done" {
		t.Fatalf("the task was not filled in: %q", got)
	}
}

func TestTheNameOfThePersonOfATaskIsLeftOutForAnAccountThatMayNotSeeThem(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	stranger := e.user("stranger@example.com", identity.PermUseProduct)
	owner.publish(page, "Plan", 1, taskDoc(map[string]any{"checked": false}, "Write it ", mention(stranger.id, "Stranger")))
	// The rule acts as the reader, who shares no space with the stranger and may not view profiles.
	id := owner.rule(space, "Tell", tell("task.ticked", owner.id, "{task.person} did {task.text}"))
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", id, reader.id)
	var task string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT id::text FROM page_tasks WHERE page_id = $1", page).Scan(&task); err != nil {
		t.Fatal(err)
	}
	owner.ok("POST", "/api/v1/tasks/"+task+"/done", map[string]any{"done": true})
	e.settle()
	if got := e.ruleTexts(owner.id); len(got) != 0 {
		t.Fatalf("a name reached an account that may not see the person: %q", got)
	}
	if notes := stepNotes(lastRun(owner, id)); len(notes) != 1 || notes[0] != "skipped:value_not_available" {
		t.Fatalf("the log does not say the value was left out: %v", notes)
	}
}

func TestAFileGivesItsNameItsTypeAndItsSize(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.rule(space, "Tell", tell("attachment.added", reader.id, "{attachment.name} is {attachment.type}, {attachment.size}, at {attachment.url}"))
	file := owner.file(page, "plan.txt", "hello")
	e.settle()
	got := e.ruleTexts(reader.id)
	if len(got) != 1 || !strings.HasPrefix(got[0], "plan.txt is text/plain") || !strings.Contains(got[0], ", 5 B, at ") || !strings.HasSuffix(got[0], "/attachments/"+file+"/content") {
		t.Fatalf("the file was not filled in: %q", got)
	}
}

func TestALabelGivesItsName(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.rule(space, "Tell", tell("page.labelled", reader.id, "Labelled {label.name}"))
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "Urgent"})
	e.settle()
	if got := e.ruleTexts(reader.id); len(got) != 1 || got[0] != "Labelled urgent" {
		t.Fatalf("the label was not filled in: %q", got)
	}
}

func TestAPersonMentionedGivesTheirName(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	anna := e.user("anna@example.com", identity.PermUseProduct, identity.PermViewProfiles)
	owner.grant(space, "user", anna.id, permissions.TemplateViewer)
	id := owner.rule(space, "Tell", tell("person.mentioned", reader.id, "{person.name} was named: {person.profile}"))
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", id, anna.id)
	owner.ok("POST", "/api/v1/pages/"+page+"/comments", map[string]any{"body": commentBody("Over to ", mention(anna.id, "Anna"))})
	e.settle()
	got := e.ruleTexts(reader.id)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Test anna@example.com was named: ") || !strings.HasSuffix(got[0], "/people/"+anna.id) {
		t.Fatalf("the person was not filled in: %q", got)
	}
}

// mentionAs makes the owner mention a person in a comment, and settles what the rules do.
func mentionAs(e *env, owner *user, page string, person *user) {
	e.t.Helper()
	owner.ok("POST", "/api/v1/pages/"+page+"/comments", map[string]any{"body": commentBody("Over to ", mention(person.id, "Anna"))})
	e.settle()
}

func TestAPersonIsNamedOnlyToAnAccountThatMaySeeThem(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	// The rule acts as the reader, who holds no permission to view profiles.
	id := owner.rule(space, "Tell", tell("person.mentioned", owner.id, "{person.name} was named"))
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", id, reader.id)

	// Nobody the account shares a space with, and no permission to view profiles: not named.
	stranger := e.user("stranger@example.com", identity.PermUseProduct)
	mentionAs(e, owner, page, stranger)
	if got := e.ruleTexts(owner.id); len(got) != 0 {
		t.Fatalf("a name reached an account that may not see the person: %q", got)
	}
	if notes := stepNotes(lastRun(owner, id)); len(notes) != 1 || notes[0] != "skipped:value_not_available" {
		t.Fatalf("notes %v", notes)
	}

	// A person in a space the account sees is named, whatever the account may view of profiles.
	colleague := e.user("colleague@example.com", identity.PermUseProduct)
	owner.grant(space, "user", colleague.id, permissions.TemplateViewer)
	mentionAs(e, owner, page, colleague)
	if got := e.ruleTexts(owner.id); len(got) != 1 || got[0] != "Test colleague@example.com was named" {
		t.Fatalf("texts %q", got)
	}

	// With the permission to view profiles, anyone is named, to those who may see them too.
	for _, viewer := range []string{reader.id, owner.id} {
		e.sql("INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, $2)", viewer, identity.PermViewProfiles)
	}
	mentionAs(e, owner, page, stranger)
	if got := e.ruleTexts(owner.id); len(got) != 2 || got[1] != "Test stranger@example.com was named" {
		t.Fatalf("texts %q", got)
	}
}

func TestTheStarterIsNamedToAnAccountThatSharesTheirSpace(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Tell", tell("page.commented", owner.id, "Started by {starter.name}"))
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", id, reader.id)
	owner.comment(page, "hello")
	e.settle()
	if got := e.ruleTexts(owner.id); len(got) != 1 || got[0] != "Started by Test owner@example.com" {
		t.Fatalf("texts %q", got)
	}
}
func TestThePageAndTheSpaceGiveTheirProperties(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "alpha"})
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "beta"})
	owner.rule(space, "Tell", tell("page.commented", reader.id, "{page.title}|{page.labels}|{space.key}|{page.author}|{page.owner}|{rule.name}"))
	owner.comment(page, "hello")
	e.settle()
	got := e.ruleTexts(reader.id)
	if len(got) != 1 || got[0] != "Plan|alpha, beta|RUL|Test owner@example.com|Test owner@example.com|Tell" {
		t.Fatalf("texts %q", got)
	}
}

func TestAValueThatLooksLikeAPlaceholderIsNotFilledInAgain(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.rule(space, "Tell", tell("page.commented", reader.id, "{comment.text} {rule.name}"))
	owner.comment(page, "{rule.name}")
	e.settle()
	if got := e.ruleTexts(reader.id); len(got) != 1 || got[0] != "{rule.name} Tell" {
		t.Fatalf("a value was read as an instruction: %q", got)
	}
}

func TestAValueIsCutAtAThousandWords(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.rule(space, "Tell", tell("page.commented", reader.id, "{comment.text}"))
	owner.comment(page, strings.Repeat("a", 1500))
	e.settle()
	got := e.ruleTexts(reader.id)
	if len(got) != 1 || len([]rune(got[0])) != 1000 || !strings.HasSuffix(got[0], "…") {
		t.Fatalf("a long comment was not cut: %d", len([]rune(strings.Join(got, ""))))
	}
}

func TestARuleThatWasOnWithAValueThatDoesNotExistStopsAndSaysSo(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id := owner.rule(space, "Tell", tell("page.commented", reader.id, "See {page.title}"))
	// A rule made before values were judged: it said {page.titel} and the person never knew.
	e.sql(`UPDATE automation_rules SET definition = jsonb_set(definition, '{actions,0,text}', '"See {page.titel}"') WHERE id = $1`, id)
	owner.comment(page, "hello")
	e.settle()
	run := lastRun(owner, id)
	if run["state"] != "skipped" || run["report"] != "rule_has_problems" {
		t.Fatalf("run %v", run)
	}
	if got := e.ruleTexts(reader.id); len(got) != 0 {
		t.Fatalf("a message went out with its placeholder as it was typed: %q", got)
	}
}

func TestAStepAfterALookupFillsInThePageFound(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "old"})
	definition := map[string]any{"trigger": map[string]any{"kind": "page.commented"}, "actions": []map[string]any{
		{"type": "find_pages", "label": "old"},
		{"type": "notify", "to": "user", "target_id": reader.id, "text": "Found {found.title} and {page.title}"}}}
	owner.rule(space, "Tell", definition)
	owner.comment(page, "hello")
	e.settle()
	if got := e.ruleTexts(reader.id); len(got) != 1 || got[0] != "Found Plan and Plan" {
		t.Fatalf("texts %q", got)
	}
}

func TestARuleOfASpaceHearsThatAFileWasRemovedAndKnowsItsSpace(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.rule(space, "Tell", tell("attachment.removed", reader.id, "A file left {space.name}"))
	file := owner.file(page, "plan.txt", "hello")
	owner.ok("DELETE", "/api/v1/attachments/"+file, nil)
	e.settle()
	if got := e.ruleTexts(reader.id); len(got) != 1 || !strings.HasPrefix(got[0], "A file left ") {
		t.Fatalf("the rule did not hear the removal: %q", got)
	}
}
