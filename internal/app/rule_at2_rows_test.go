// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"
)

// A stored message about a file, and a run of a comment that a node of the previous release
// queued (spec 127, D59).

// fileRows is a space with a plain page that holds a file, and a reader who was told of it.
type fileRows struct {
	e             *env
	owner, reader *user
	space, page   string
	file          string
}

// toldOfAFile adds a file to a page of a space with the rule that body describes, and expects the
// reader to read its message.
func toldOfAFile(t *testing.T, body func(reader string) map[string]any, prepare func(owner *user, space string)) fileRows {
	t.Helper()
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	prepare(owner, space)
	owner.rule(space, "Files", body(reader.id))
	f := fileRows{e: e, owner: owner, reader: reader, space: space, page: page}
	f.file = owner.file(page, "plan.txt", "the plan")
	e.settle()
	if len(reader.said()) != 1 || reader.unread() != 1 {
		t.Fatalf("the reader reads %q, %d unread", reader.said(), reader.unread())
	}
	return f
}

func (f fileRows) wantUnlisted() {
	f.e.t.Helper()
	if got := f.reader.said(); len(got) != 0 {
		f.e.t.Fatalf("the reader still reads %q", got)
	}
	if got := f.reader.unread(); got != 0 {
		f.e.t.Fatalf("still %d unread", got)
	}
}

func toldAdded(reader string) map[string]any {
	return tell("attachment.added", reader, "New file {attachment.name}")
}

func nothingToPrepare(*user, string) {}

func TestAMessageAboutAFileGoesWithTheRightToSeeThePageOfTheFile(t *testing.T) {
	onAnotherPage := func(reader string) map[string]any {
		return map[string]any{"trigger": map[string]any{"kind": "attachment.added"},
			"actions": []map[string]any{{"type": "find_pages", "label": "old"},
				{"type": "notify", "to": "user", "target_id": reader, "text": "New file {attachment.name}"}}}
	}
	labelled := func(owner *user, space string) {
		other := owner.page(space, nil, "Other", "x")
		owner.ok("POST", "/api/v1/pages/"+other+"/labels", map[string]any{"label": "old"})
	}
	f := toldOfAFile(t, onAnotherPage, labelled)

	f.owner.restrict(f.page, "view", f.owner.id)

	f.wantUnlisted()
}

func TestAMessageAboutAFileInTheTrashIsNotListed(t *testing.T) {
	f := toldOfAFile(t, toldAdded, nothingToPrepare)

	f.owner.want(http.StatusNoContent, "DELETE", "/api/v1/attachments/"+f.file, nil)

	f.wantUnlisted()
}

func TestAMessageAboutAMovedFileFollowsThePageTheFileIsOn(t *testing.T) {
	for name, closed := range map[string]bool{"to a page the reader may not view": true, "to a page the reader may view": false} {
		t.Run(name, func(t *testing.T) {
			f := toldOfAFile(t, toldAdded, nothingToPrepare)
			to := f.owner.page(f.space, nil, "Elsewhere", "x")
			if closed {
				f.owner.restrict(to, "view", f.owner.id)
			}

			f.owner.ok("POST", "/api/v1/attachments/"+f.file+"/move", map[string]any{"page_id": to})

			if closed {
				f.wantUnlisted()
			} else if got := f.reader.said(); len(got) != 1 {
				t.Fatalf("the reader reads %q", got)
			}
		})
	}
}

// A page that comes under control pins its files at the next approval, and a file changed after
// that is not what its readers have.
func TestAMessageAboutAFileChangedSinceTheReadersVersionIsNotListed(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "ATC")
	page := w.author.page(w.space, w.home, "Plain first", "words")
	w.admin.rule(w.space, "Files", toldAdded(w.reader.id))
	w.author.file(page, "plan.txt", "the plan")
	e.settle()
	file := w.author.ok("GET", "/api/v1/pages/"+page+"/attachments", nil)["attachments"].([]any)[0].(map[string]any)["id"].(string)
	w.author.ok("PUT", "/api/v1/pages/"+page+"/workflow", map[string]any{"workflow_id": w.workflow})
	w.publishDoc(page, "Plain first", fileTile(file, "plan.txt", "words"))
	w.approve(page)
	if got := w.reader.said(); len(got) != 1 || w.reader.unread() == 0 {
		t.Fatalf("the reader reads %q", got)
	}
	before := w.reader.unread()

	w.author.file(page, "plan.txt", "a changed plan")

	if got := w.reader.said(); len(got) != 0 {
		t.Fatalf("the reader still reads %q", got)
	}
	if got := w.reader.unread(); got >= before {
		t.Fatalf("still %d unread", got)
	}
}

// A reviewer of an open round sees the working version, so a message about a file of it is theirs.
func TestAReviewerReadsTheMessageAboutAFileOfTheRound(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "ATR")
	flow := w.workflowOf("Reviewed", reviewedDef(review("any", 0, entry("user", w.r1.id))))
	page := w.reviewedPage(flow, "Procedure")
	w.answer(w.r1, page, "approve")
	w.admin.rule(w.space, "Files", toldAdded(w.r1.id))

	w.author.file(page, "annex.txt", "new annex")
	w.publishAs(w.author, page, "Procedure", "second words", false)
	w.step(page, "submit")
	e.settle()

	if got := w.r1.said(); len(got) != 1 || !strings.HasPrefix(got[0], "New file annex.txt") || w.r1.unread() == 0 {
		t.Fatalf("the reviewer reads %q", got)
	}
}

// A page that comes under control is for its reviewers until a version is approved, and so is
// what a rule told them of its files before.
func TestAReviewerReadsTheMessageAboutAFileOfAPageNeverApproved(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "ATS")
	flow := w.workflowOf("Reviewed", reviewedDef(review("any", 0, entry("user", w.r1.id))))
	w.admin.rule(w.space, "Files", toldAdded(w.r1.id))
	page := w.author.page(w.space, w.home, "Procedure", "words")
	w.author.file(page, "annex.txt", "new annex")
	e.settle()

	w.author.ok("PUT", "/api/v1/pages/"+page+"/workflow", map[string]any{"workflow_id": flow})
	w.step(page, "submit")

	if got := w.r1.said(); len(got) != 1 {
		t.Fatalf("the reviewer reads %q", got)
	}
}

// queuedByThePreviousRelease lets the events become runs, and takes from each what a node of the
// previous release does not write.
func queuedByThePreviousRelease(e *env) {
	e.deliver()
	e.sql("UPDATE automation_runs SET context = context - 'editors_only' - 'removed_id' WHERE state = 'queued'")
}

func TestARunOfAnEarlierReleaseAboutACommentForEditorsIsForEditors(t *testing.T) {
	for _, tc := range []struct {
		name, trigger, text string
		lost                string
	}{
		{"words of its own", "page.commented", "Someone commented", ""},
		{"who started it", "page.commented", "{starter.name} commented", ""},
		{"a mention", "person.mentioned", "Someone was named", ""},
		{"a mention, the name", "person.mentioned", "{person.name} was named", ""},
		{"a mention whose event is gone", "person.mentioned", "Someone was named", "outbox_events"},
		{"a comment that is gone", "page.commented", "Someone commented", "comments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newKeptSetup(t)
			toReader := s.owner.rule(s.space, "To the reader", tell(tc.trigger, s.reader.id, tc.text))
			s.owner.rule(s.space, "To the keeper", tell(tc.trigger, s.keeper.id, tc.text))

			s.owner.editorsComment(s.kept, commentBody("Over to ", mention(s.editor.id, "Anna")))
			queuedByThePreviousRelease(s.e)
			if tc.lost != "" {
				s.e.sql("DELETE FROM " + tc.lost)
			}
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

func TestAStepOfAnEarlierReleasesRunGetsNothingOfACommentForEditors(t *testing.T) {
	for _, trigger := range []string{"page.commented", "person.mentioned"} {
		t.Run(trigger, func(t *testing.T) {
			s := newKeptSetup(t)
			rule := s.owner.rule(s.space, "Echo", map[string]any{"trigger": map[string]any{"kind": trigger},
				"actions": []map[string]any{{"type": "add_comment", "text": "{starter.name}"}}})

			s.owner.editorsComment(s.kept, commentBody("Over to ", mention(s.editor.id, "Anna")))
			queuedByThePreviousRelease(s.e)
			s.e.settle()

			if notes := stepNotes(firstRun(s.owner, rule)); len(notes) != 1 || notes[0] != "skipped:value_not_available" {
				t.Fatalf("the step ended %v", notes)
			}
		})
	}
}

// What a run of an earlier release lacks holds nothing back where the comment is for readers, or
// where there is no comment.
func TestARunOfAnEarlierReleaseStillReachesReaders(t *testing.T) {
	for name, tc := range map[string]struct {
		trigger string
		act     func(s keptSetup)
	}{
		"a comment for readers": {"page.commented", func(s keptSetup) { s.owner.comment(s.other, "hello") }},
		"a mention in a comment": {"person.mentioned", func(s keptSetup) {
			s.owner.ok("POST", "/api/v1/pages/"+s.other+"/comments",
				map[string]any{"body": commentBody("Over to ", mention(s.editor.id, "Anna"))})
		}},
		"a mention in a page": {"person.mentioned", func(s keptSetup) {
			s.owner.ok("POST", "/api/v1/pages/"+s.other+"/publish",
				map[string]any{"title": "Other", "document": commentBody("Over to ", mention(s.editor.id, "Anna")), "base_version": 1})
		}},
		"a file": {"attachment.added", func(s keptSetup) { s.owner.file(s.other, "a.txt", "a") }},
	} {
		t.Run(name, func(t *testing.T) {
			s := newKeptSetup(t)
			s.owner.rule(s.space, "To the reader", tell(tc.trigger, s.reader.id, "News"))

			tc.act(s)
			queuedByThePreviousRelease(s.e)
			s.e.settle()

			if got := s.e.ruleTexts(s.reader.id); len(got) != 1 {
				t.Fatalf("the reader was told %q", got)
			}
		})
	}
}

// The removal of a file that the readers' version never held is news for those who see the
// working version.
func TestTheRemovalOfAFileReadersNeverHadIsNotForThem(t *testing.T) {
	for name, tc := range map[string]struct{ earlier, eventGone bool }{
		"a run of this release": {}, "a run of an earlier release": {earlier: true},
		"a run of an earlier release whose event is gone": {earlier: true, eventGone: true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			w := newControlWorld(e, "ATG")
			page := w.controlled("Procedure", "approved words")
			w.approve(page)
			file := w.author.file(page, "secretdraft.txt", "words")
			toReader := w.admin.rule(w.space, "To the reader", tell("attachment.removed", w.reader.id, "A file was removed"))
			w.admin.rule(w.space, "To the author", tell("attachment.removed", w.author.id, "A file was removed"))
			e.settle()

			w.author.want(http.StatusNoContent, "DELETE", "/api/v1/attachments/"+file, nil)
			if tc.earlier {
				queuedByThePreviousRelease(e)
			}
			if tc.eventGone {
				e.sql("DELETE FROM outbox_events")
			}
			e.settle()

			if got := e.ruleTexts(w.reader.id); len(got) != 0 {
				t.Fatalf("a reader was told %q", got)
			}
			wantStep(w.admin, toReader, "skipped:nobody_may_hear")
			if got := e.ruleTexts(w.author.id); len(got) != 1 {
				t.Fatalf("the author was told %q", got)
			}
		})
	}
}

func TestTheRemovalOfAFileOfAPlainPageIsForItsReaders(t *testing.T) {
	f := toldOfAFile(t, toldAdded, nothingToPrepare)
	f.owner.rule(f.space, "Gone", tell("attachment.removed", f.reader.id, "A file was removed"))

	f.owner.want(http.StatusNoContent, "DELETE", "/api/v1/attachments/"+f.file, nil)
	f.e.settle()

	if got := f.reader.said(); len(got) != 1 || !strings.HasPrefix(got[0], "A file was removed") {
		t.Fatalf("the reader reads %q", got)
	}
}

func TestARuleWhoseAccountSeesNoWorkingVersionHearsNothingOfARemovedDraftFile(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "ATH")
	page := w.controlled("Procedure", "approved words")
	w.approve(page)
	file := w.author.file(page, "secretdraft.txt", "words")
	rule := w.admin.rule(w.space, "Gone", tell("attachment.removed", w.author.id, "A file was removed"))
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", rule, w.reader.id)
	e.settle()

	w.author.want(http.StatusNoContent, "DELETE", "/api/v1/attachments/"+file, nil)
	e.settle()

	if got := e.ruleTexts(w.author.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
	wantRunReport(w.admin, rule, "not_visible")
}
