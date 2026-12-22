// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Who hears of a comment kept for editors, and of a file readers do not have yet (spec 127, D59).

// keptPageText is the text of the pages that editorsComment hangs its words on.
const keptPageText = "some words here"

// editorsComment posts a comment kept for those who may edit the page, on the words of the page.
func (u *user) editorsComment(page string, body map[string]any) string {
	u.e.t.Helper()
	anchor := map[string]any{"kind": "text", "exact": "words", "prefix": "some ", "suffix": " here", "offset": 5, "version": 1}
	return u.ok("POST", "/api/v1/pages/"+page+"/comments",
		map[string]any{"body": body, "anchor": anchor, "editors_only": true})["id"].(string)
}

// keptSetup is a space with two pages: kept, which only owner and keeper may edit, and other,
// labelled "old", which every editor of the space may edit.
type keptSetup struct {
	e                             *env
	owner, reader, editor, keeper *user
	space, kept, other            string
}

func newKeptSetup(t *testing.T) keptSetup {
	t.Helper()
	e := newEnv(t)
	owner, reader, space, _ := ruleTeam(t, e)
	s := keptSetup{e: e, owner: owner, reader: reader, space: space,
		editor: e.user("editor@example.com", identity.PermUseProduct),
		keeper: e.user("keeper@example.com", identity.PermUseProduct)}
	owner.grant(space, "user", s.editor.id, permissions.TemplateEditor)
	owner.grant(space, "user", s.keeper.id, permissions.TemplateEditor)
	s.kept = owner.page(space, nil, "Kept", keptPageText)
	s.other = owner.page(space, nil, "Other", "x")
	owner.ok("POST", "/api/v1/pages/"+s.other+"/labels", map[string]any{"label": "old"})
	owner.restrict(s.kept, "edit", owner.id, s.keeper.id)
	e.settle()
	return s
}

// onFound is a rule that tells a person on the page that a Find pages step found.
func (s keptSetup) onFound(person, text string) string {
	return s.owner.rule(s.space, "Elsewhere "+person, map[string]any{"trigger": map[string]any{"kind": "page.commented"},
		"actions": []map[string]any{{"type": "find_pages", "label": "old"},
			{"type": "notify", "to": "user", "target_id": person, "text": text}}})
}

// forEachOld is the same rule as onFound with a For each step, over the pages long unchanged.
func (s keptSetup) forEachOld(person, text string) string {
	set := map[string]any{"kind": "inactive", "months": 12}
	return s.owner.rule(s.space, "Each "+person, map[string]any{"trigger": map[string]any{"kind": "page.commented"},
		"actions": []map[string]any{forEachStep(set, map[string]any{"type": "notify", "to": "user", "target_id": person, "text": text})}})
}

func TestAWordForEditorsAsksForEditingThePageOfTheComment(t *testing.T) {
	for name, forEach := range map[string]bool{"Find pages": false, "For each": true} {
		t.Run(name, func(t *testing.T) {
			s := newKeptSetup(t)
			elsewhere := s.onFound
			if forEach {
				ageing(s.e, s.other)
				elsewhere = s.forEachOld
			}
			toEditor := elsewhere(s.editor.id, "Said: {comment.text}")
			elsewhere(s.keeper.id, "Said: {comment.text}")

			s.owner.editorsComment(s.kept, commentBody("a draft for editors"))
			s.e.settle()

			if got := s.e.ruleTexts(s.editor.id); len(got) != 0 {
				t.Fatalf("who may not edit the page of the comment was told %q", got)
			}
			if !forEach {
				wantStep(s.owner, toEditor, "skipped:nobody_may_hear")
			}
			if got := s.e.ruleTexts(s.keeper.id); len(got) != 1 || got[0] != "Said: a draft for editors" {
				t.Fatalf("who may edit the page of the comment was told %q", got)
			}
		})
	}
}

func TestAMessageAboutAWordForEditorsGoesWithTheRightToEdit(t *testing.T) {
	for name, find := range map[string]bool{"on the page of the comment": false, "on another page": true} {
		t.Run(name, func(t *testing.T) {
			s := newKeptSetup(t)
			if find {
				s.onFound(s.keeper.id, "Said: {comment.text}")
			} else {
				s.owner.rule(s.space, "Here", tell("page.commented", s.keeper.id, "Said: {comment.text}"))
			}
			s.owner.editorsComment(s.kept, commentBody("a draft for editors"))
			s.e.settle()
			if len(s.keeper.said()) != 1 || s.keeper.unread() == 0 {
				t.Fatalf("the keeper reads %v, %d unread", s.keeper.said(), s.keeper.unread())
			}
			before := s.keeper.unread()

			s.owner.restrict(s.kept, "edit", s.owner.id)

			if got := s.keeper.said(); len(got) != 0 {
				t.Fatalf("the keeper still reads %q", got)
			}
			if got := s.keeper.unread(); got >= before {
				t.Fatalf("still %d unread", got)
			}
		})
	}
}

func TestEveryMessageAboutACommentForEditorsIsForEditors(t *testing.T) {
	for _, tc := range []struct{ name, trigger, text string }{
		{"words of its own", "page.commented", "Someone commented"},
		{"the author", "page.commented", "{comment.author} commented"},
		{"the address", "page.commented", "See {comment.url}"},
		{"a mention", "person.mentioned", "Someone was named"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newKeptSetup(t)
			toReader := s.owner.rule(s.space, "To the reader", tell(tc.trigger, s.reader.id, tc.text))
			s.owner.rule(s.space, "To the keeper", tell(tc.trigger, s.keeper.id, tc.text))

			s.owner.editorsComment(s.kept, commentBody("Over to ", mention(s.editor.id, "Anna")))
			s.e.settle()

			if got := s.e.ruleTexts(s.reader.id); len(got) != 0 {
				t.Fatalf("a reader was told %q", got)
			}
			wantStep(s.owner, toReader, "skipped:nobody_may_hear")
			if got := s.e.ruleTexts(s.keeper.id); len(got) != 1 {
				t.Fatalf("an editor was told %q", got)
			}
		})
	}
}

func TestAStepThatIsNoMessageGetsNothingOfACommentForEditors(t *testing.T) {
	for value, want := range map[string]string{
		"{comment.author}": "skipped:value_not_available",
		"{comment.url}":    "skipped:value_not_available",
		"{starter.name}":   "skipped:value_not_available",
		"Seen":             "done:",
	} {
		t.Run(value, func(t *testing.T) {
			s := newKeptSetup(t)
			rule := s.owner.rule(s.space, "Echo", map[string]any{"trigger": map[string]any{"kind": "page.commented"},
				"actions": []map[string]any{{"type": "add_comment", "text": value}}})

			s.owner.editorsComment(s.kept, commentBody("a draft for editors"))
			s.e.settle()

			if notes := stepNotes(firstRun(s.owner, rule)); len(notes) != 1 || notes[0] != want {
				t.Fatalf("the step ended %v, want %s", notes, want)
			}
		})
	}
}

// firstRun is the oldest run of a rule: what a rule comments on starts it once more, and that run
// is skipped as its own.
func firstRun(u *user, rule string) map[string]any {
	u.e.t.Helper()
	runs := u.ok("GET", "/api/v1/rules/"+rule+"/runs", nil)["runs"].([]any)
	return runs[len(runs)-1].(map[string]any)
}

// A comment that was closed to readers after it was posted is for editors all the same.
func TestTheAuthorOfACommentClosedToReadersLaterIsForEditors(t *testing.T) {
	s := newKeptSetup(t)
	s.owner.rule(s.space, "To the reader", tell("page.commented", s.reader.id, "{comment.author}"))
	editorsOnlyComment(s.e, s.owner, s.kept, "a draft for editors")
	s.e.settle()

	if got := s.e.ruleTexts(s.reader.id); len(got) != 0 {
		t.Fatalf("a reader was told %q", got)
	}
}

func TestAMessageAboutAFileReadersDoNotHaveYetIsNotForThem(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "ATW")
	page := w.controlled("Procedure", "approved words")
	w.approve(page)
	toReader := w.admin.rule(w.space, "To the reader", eventRuleBody("attachment.added", "notify", "user", w.reader.id, "A file was added"))
	w.admin.rule(w.space, "To the author", eventRuleBody("attachment.added", "notify", "user", w.author.id, "A file was added"))

	w.author.file(page, "secretdraft.pdf", "%PDF-1.4 words")
	e.settle()

	if got := e.ruleTexts(w.reader.id); len(got) != 0 {
		t.Fatalf("a reader was told %q", got)
	}
	wantStep(w.admin, toReader, "skipped:nobody_may_hear")
	if len(w.author.said()) != 1 || w.author.unread() == 0 {
		t.Fatalf("the author reads %v", w.author.said())
	}
	before := w.author.unread()

	w.admin.grant(w.space, "user", w.author.id, permissions.TemplateViewer)

	if got := w.author.said(); len(got) != 0 {
		t.Fatalf("who no longer sees the file still reads %q", got)
	}
	if got := w.author.unread(); got >= before {
		t.Fatalf("still %d unread", got)
	}
}

func TestARuleWhoseAccountMayNotSeeAnAddedFileDoesNothing(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "ATX")
	page := w.controlled("Procedure", "approved words")
	w.approve(page)
	rule := w.admin.rule(w.space, "Added", eventRuleBody("attachment.added", "notify", "user", w.author.id, "A file was added"))
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", rule, w.reader.id)

	w.author.file(page, "secretdraft.pdf", "%PDF-1.4 words")
	e.settle()

	if got := e.ruleTexts(w.author.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
	wantRunReport(w.admin, rule, "not_visible")
}

func TestAStepThatIsNoMessageWritesNothingOfAFileReadersDoNotHave(t *testing.T) {
	for name, controlled := range map[string]bool{"a controlled page": true, "a plain page": false} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			w := newControlWorld(e, "ATY")
			page := w.admin.page(w.space, nil, "Plain", "x")
			want := "done:"
			if controlled {
				page = w.controlled("Procedure", "approved words")
				w.approve(page)
				want = "skipped:value_not_available"
			}
			rule := w.admin.rule(w.space, "Note", map[string]any{"trigger": map[string]any{"kind": "attachment.added"},
				"actions": []map[string]any{{"type": "add_comment", "text": "Added {attachment.name}"}}})

			w.author.file(page, "secretdraft.pdf", "%PDF-1.4 words")
			e.settle()

			if notes := stepNotes(firstRun(w.admin, rule)); len(notes) != 1 || notes[0] != want {
				t.Fatalf("the step ended %v, want %s", notes, want)
			}
		})
	}
}

// A person named by a change of a group is named only to those who may see that person.
func TestANewMemberIsNotNamedToAPersonWhoMayNotSeeThem(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	recipient := e.user("recipient@example.com", identity.PermUseProduct)
	newcomer := e.user("newcomer@example.com", identity.PermUseProduct)
	group := root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Team"})["id"].(string)
	rule := root.enabledInstanceRule("Joined", eventRuleBody("group.member_added", "notify", "user", recipient.id, "{person.name} joined"))

	root.want(http.StatusNoContent, "PUT", "/api/v1/admin/groups/"+group+"/members/"+newcomer.id, nil)
	e.settle()

	if got := e.ruleTexts(recipient.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
	wantStep(root, rule, "skipped:nobody_may_hear")
}

// A change of a group is about no page and no space, so only the account itself says who is told.
func TestAChangeOfAGroupTellsNoDeactivatedPerson(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	former := e.user("former@example.com", identity.PermUseProduct)
	newcomer := e.user("newcomer@example.com", identity.PermUseProduct)
	told := root.groupWith("Told", former)
	group := root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Team"})["id"].(string)
	rule := root.enabledInstanceRule("Joined", eventRuleBody("group.member_added", "notify", "group", told, "Someone joined"))
	e.sql("UPDATE users SET status = $2 WHERE id = $1", former.id, identity.StatusDisabled)

	root.want(http.StatusNoContent, "PUT", "/api/v1/admin/groups/"+group+"/members/"+newcomer.id, nil)
	e.settle()

	if got := e.ruleTexts(former.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
	wantStep(root, rule, "skipped:nobody_may_hear")
}

// A pass tells of no more pages than a rule may run in an hour, so the pass does not pause the
// rule, and the next one, more than an hour later, tells of the rest.
func TestAPassOfDuePagesKeepsARuleUnderItsLimit(t *testing.T) {
	for _, limit := range []int{1, 3} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			e := newEnv(t)
			owner, reader, space, _ := ruleTeam(t, e)
			owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": limit})
			for i := range 2 * limit {
				page := owner.page(space, nil, fmt.Sprint("Due ", i), "x")
				owner.ok("PUT", "/api/v1/pages/"+page+"/review", map[string]any{"on": "2020-01-01"})
			}
			rule := owner.rule(space, "Due", eventRuleBody("page.review_due", "notify", "user", reader.id, "due"))

			for pass := 1; pass <= 2; pass++ {
				e.remindReviews()
				e.settle()
				e.sql("UPDATE automation_runs SET created_at = created_at - $1::interval", (61 * time.Minute).String())

				if got := e.outboxCount("page.review_due"); got != pass*limit {
					t.Fatalf("after pass %d, %d pages were told of", pass, got)
				}
			}
			if read := owner.ok("GET", "/api/v1/rules/"+rule, nil); read["enabled"] != true {
				t.Fatalf("the rule was paused: %v", read["paused_reason"])
			}
			if got := len(e.ruleTexts(reader.id)); got != 2*limit {
				t.Fatalf("%d messages", got)
			}
		})
	}
}
