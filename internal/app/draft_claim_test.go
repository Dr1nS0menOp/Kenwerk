// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// twoWindows is one person with the same page open for editing twice.
type twoWindows struct {
	t          *testing.T
	e          *env
	who        *user
	page, path string
}

func openTwice(t *testing.T) twoWindows {
	t.Helper()
	e := newEnv(t)
	who := e.user("a@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, _ := who.space("ENG")
	page := who.page(space, nil, "Page", "start")
	return twoWindows{t: t, e: e, who: who, page: page, path: "/api/v1/pages/" + page}
}

func draftText(text string) map[string]any {
	return map[string]any{"title": "Page", "document": para(text), "base_version": 1}
}

// claiming is the end of an address that says which draft an editor leaves and which ones it knew.
func claiming(revision string, replaces ...string) string {
	return "?revision=" + revision + "&replaces=" + strings.Join(replaces, ",")
}

// save stores a text as an editor that knew the named revisions, and answers the one it left.
func (w twoWindows) save(text string, replaces ...string) string {
	w.t.Helper()
	revision := uuid.NewString()
	w.who.ok("PUT", w.path+"/draft"+claiming(revision, replaces...), draftText(text))
	return revision
}

func (w twoWindows) wantDraft(text, revision string) {
	w.t.Helper()
	d := w.who.ok("GET", w.path+"/draft", nil)
	if !strings.Contains(mustJSON(w.t, d["document"]), text) || d["revision"] != revision {
		w.t.Fatalf("the draft is not %q of revision %s: %v", text, revision, d)
	}
}

func (w twoWindows) wantVersion(number int) {
	w.t.Helper()
	if head, _ := headOf(w.who, w.page); head != number {
		w.t.Fatalf("the page is at version %d, want %d", head, number)
	}
}

func (w twoWindows) refuses(method, path string, body map[string]any) {
	w.t.Helper()
	if out := w.who.want(http.StatusConflict, method, w.path+path, body); errorCode(w.t, out) != "draft_changed" {
		w.t.Fatalf("refused for another reason: %s", out)
	}
}

func TestAnOlderWindowDoesNotReplaceTheDraftOfANewerOne(t *testing.T) {
	w := openTwice(t)
	newer := w.save("newer words")
	w.refuses("PUT", "/draft"+claiming(uuid.NewString()), draftText("older words"))
	w.wantDraft("newer words", newer)
	older := w.save("older words", newer)
	w.wantDraft("older words", older)
}

func TestAnEditorThatMissedAnAnswerGoesOnWithItsOwnDraft(t *testing.T) {
	w := openTwice(t)
	first := w.save("one")
	// The answer to this one is lost, so the editor names both from here on.
	second := w.save("one two", first)
	third := w.save("one two three", first, second)
	w.wantDraft("one two three", third)
}

// A browser or a proxy may send a request again when its answer got lost on the way.
func TestASaveThatIsSentTwiceIsNoConflictWithItself(t *testing.T) {
	w := openTwice(t)
	first := w.save("one")
	again := "/draft" + claiming(uuid.NewString(), first)
	w.who.ok("PUT", w.path+again, draftText("one two"))
	w.who.ok("PUT", w.path+again, draftText("one two"))
	// The late copy of it must not take the place of what the editor saved since.
	last := w.save("one two three", fmt.Sprint(w.who.ok("GET", w.path+"/draft", nil)["revision"]))
	w.refuses("PUT", again, draftText("one two"))
	w.wantDraft("one two three", last)
}

func TestADraftMadeAgainAfterADiscardIsAnotherOne(t *testing.T) {
	w := openTwice(t)
	first := w.save("thrown away")
	w.who.want(http.StatusNoContent, "DELETE", w.path+"/draft", nil)
	again := w.save("made again")
	w.refuses("PUT", "/draft"+claiming(uuid.NewString(), first), draftText("older words"))
	w.wantDraft("made again", again)
}

func TestADraftThatIsGoneIsNoConflict(t *testing.T) {
	w := openTwice(t)
	revision := w.save("words", uuid.NewString())
	w.wantDraft("words", revision)
}

func TestOfManySavesAtOnceOnlyOneReplacesTheDraft(t *testing.T) {
	w := openTwice(t)
	first := w.save("start")
	const windows = 8
	revisions, answers := make([]string, windows), make([]<-chan int, windows)
	for i := range windows {
		revisions[i] = uuid.NewString()
		address, body := w.path+"/draft"+claiming(revisions[i], first), mustJSON(t, draftText(fmt.Sprintf("window %d.", i)))
		answers[i] = inBackground(func() int { return w.e.statusOf(w.who, "PUT", address, body) })
	}
	winner := -1
	for i, answer := range answers {
		status := <-answer
		if status == http.StatusOK && winner < 0 {
			winner = i
		} else if status != http.StatusConflict {
			t.Fatalf("window %d got %d, after window %d replaced the draft", i, status, winner)
		}
	}
	if winner < 0 {
		t.Fatal("no window replaced the draft")
	}
	w.wantDraft(fmt.Sprintf("window %d.", winner), revisions[winner])
}

func TestAPublishDoesNotRemoveANewerDraftOfAnotherWindow(t *testing.T) {
	w := openTwice(t)
	newer := w.save("newer words")
	w.refuses("POST", "/publish"+claiming(uuid.NewString()), draftText("older words"))
	w.wantDraft("newer words", newer)
	w.wantVersion(1)
	w.who.ok("POST", w.path+"/publish"+claiming(uuid.NewString(), newer), draftText("newer words"))
	w.wantVersion(2)
	w.who.want(http.StatusNotFound, "GET", w.path+"/draft", nil)
}

// whilePublishing starts a publish, lets it read what it needs, and runs something before it may go on.
func (w twoWindows) whilePublishing(publish func() int, meanwhile func()) int {
	w.t.Helper()
	tx, _ := w.e.holder()
	if _, err := tx.Exec(context.Background(), "SELECT 1 FROM pages WHERE id = $1 FOR NO KEY UPDATE", w.page); err != nil {
		w.t.Fatal(err)
	}
	answer := inBackground(publish)
	w.e.waitForLockWaits(1)
	meanwhile()
	if err := tx.Commit(context.Background()); err != nil {
		w.t.Fatal(err)
	}
	return <-answer
}

func TestASaveThatComesDuringAPublishIsNotRemovedByIt(t *testing.T) {
	w := openTwice(t)
	first := w.save("first words")
	var newer string
	address, body := w.path+"/publish"+claiming(uuid.NewString(), first), mustJSON(t, draftText("first words"))
	status := w.whilePublishing(func() int { return w.e.statusOf(w.who, "POST", address, body) },
		func() { newer = w.save("newer words", first) })
	if status != http.StatusConflict {
		t.Fatalf("the publish answered %d", status)
	}
	w.wantVersion(1)
	w.wantDraft("newer words", newer)
}

func TestASaveThatComesDuringAScheduledPublishGoesOutWithTheNextRun(t *testing.T) {
	w := openTwice(t)
	first := w.save("first words")
	w.who.ok("PUT", w.path+"/schedule", map[string]any{"at": "2099-01-01T00:00:00Z"})
	w.e.makeDue(w.page)
	var newer string
	w.whilePublishing(func() int {
		if err := w.e.app.Pages().PublishDue(context.Background()); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	}, func() { newer = w.save("newer words", first) })
	w.wantVersion(1)
	w.wantDraft("newer words", newer)

	runDue(w.e)
	if head, text := headOf(w.who, w.page); head != 2 || !strings.Contains(text, "newer words") {
		t.Fatalf("version %d: %s", head, text)
	}
	if n := scheduleFailedCount(w.e, w.who, "refused"); n != 0 {
		t.Fatalf("told %d times that the publish did not go out", n)
	}
}

func TestACallerThatSaysNothingReplacesTheDraftAsBefore(t *testing.T) {
	w := openTwice(t)
	first := w.save("words")
	w.who.ok("PUT", w.path+"/draft", draftText("from a script"))
	d := w.who.ok("GET", w.path+"/draft", nil)
	if d["revision"] == nil || d["revision"] == first {
		t.Fatalf("a new text kept its old revision: %v", d["revision"])
	}
	w.refuses("PUT", "/draft"+claiming(uuid.NewString(), first), draftText("older words"))
	w.who.ok("POST", w.path+"/publish", draftText("from a script"))
	w.who.want(http.StatusNotFound, "GET", w.path+"/draft", nil)
}

// A node of the previous release writes drafts without naming the column.
func TestADraftWrittenByThePreviousReleaseGetsARevisionOfItsOwn(t *testing.T) {
	w := openTwice(t)
	first := w.save("words")
	w.e.sql("UPDATE drafts SET title = 'By the previous release', updated_at = now()")
	w.refuses("PUT", "/draft"+claiming(uuid.NewString(), first), draftText("older words"))
}

// The warning about an old draft touches its row, and is no new text.
func TestAWarningAboutADraftLeavesItsRevision(t *testing.T) {
	w := openTwice(t)
	revision := w.save("words")
	w.e.sql("UPDATE drafts SET warned_at = now()")
	w.wantDraft("words", revision)
}

func TestADraftFromBeforeRevisionsIsReplacedOnceByTheWindowsThatOpenedIt(t *testing.T) {
	w := openTwice(t)
	w.save("words")
	w.e.sql("ALTER TABLE drafts DISABLE TRIGGER drafts_revision")
	w.e.sql("UPDATE drafts SET revision = NULL")
	w.e.sql("ALTER TABLE drafts ENABLE TRIGGER drafts_revision")
	newer := w.save("newer words")
	w.refuses("PUT", "/draft"+claiming(uuid.NewString()), draftText("older words"))
	w.wantDraft("newer words", newer)
}

// draftWithProposals gives a person a private draft that holds the first proposal.
func (p turns) draftWithProposals(u *user) map[string]any {
	p.e.t.Helper()
	body := map[string]any{"title": "Page", "document": proposing(added(proposalID(1), u.id)), "base_version": 1, "level": 2}
	u.ok("PUT", "/api/v1/pages/"+p.page+"/draft"+claiming(uuid.NewString()), body)
	delete(body, "level")
	return body
}

// Sharing only proposals, and publishing without saying anything of them, end the draft in ways of their own.
func TestAPublishWithProposalsLeavesANewerDraftAlone(t *testing.T) {
	p := newTurns(t)
	text := p.draftWithProposals(p.anna)
	sharesOnly := sharing(1, 0, proposing(added(proposalID(1), p.anna.id)))
	for name, body := range map[string]map[string]any{"sharing only": sharesOnly, "saying nothing of them": text} {
		t.Run(name, func(t *testing.T) {
			out := p.anna.want(http.StatusConflict, "POST", "/api/v1/pages/"+p.page+"/publish"+claiming(uuid.NewString()), body)
			if errorCode(t, out) != "draft_changed" {
				t.Fatalf("refused for another reason: %s", out)
			}
			p.wantVersions(1)
			p.e.wantRows(1, "SELECT count(*) FROM drafts WHERE page_id = $1", p.page)
		})
	}
}

func TestASaveNamesALimitedNumberOfRevisions(t *testing.T) {
	w := openTwice(t)
	many := make([]string, 101)
	for i := range many {
		many[i] = uuid.NewString()
	}
	w.who.want(http.StatusBadRequest, "PUT", w.path+"/draft"+claiming(uuid.NewString(), many...), draftText("words"))
	w.who.want(http.StatusBadRequest, "POST", w.path+"/publish"+claiming(uuid.NewString(), many...), draftText("words"))
	w.save("words", many[:100]...)
}

func TestAClaimThatCannotBeReadIsRefused(t *testing.T) {
	w := openTwice(t)
	for _, address := range []string{"/draft?revision=1", "/draft?revision=", "/draft?replaces=1"} {
		w.who.want(http.StatusBadRequest, "PUT", w.path+address, draftText("words"))
	}
	w.who.want(http.StatusBadRequest, "POST", w.path+"/publish?replaces=1", draftText("words"))
	w.who.want(http.StatusNotFound, "GET", w.path+"/draft", nil)
}
