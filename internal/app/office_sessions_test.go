// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/officedocs"
)

// errorKindOf is the status an expected error answers with, or 0 when there is none.
func errorKindOf(err error) int {
	e, ok := apperr.As(err)
	if !ok {
		return 0
	}
	return map[apperr.Kind]int{apperr.KindNotFound: http.StatusNotFound, apperr.KindForbidden: http.StatusForbidden,
		apperr.KindConflict: http.StatusConflict}[e.Kind]
}

func TestOpeningAFileTakesTheRightToViewItAndIsRecorded(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	if f.opened.Mode != officedocs.ModeEdit {
		t.Fatalf("an editor opens to %s", f.opened.Mode)
	}
	details := w.auditDetails("office.session_opened")
	if len(details) != 1 || details[0]["mode"] != "edit" || details[0]["page_id"] != w.page {
		t.Fatalf("the audit log holds %v", details)
	}
	w.owner.restrict(w.page, "view", w.owner.id)
	if _, err := w.tryOpen(w.editor, w.file, 0); errorKindOf(err) != http.StatusNotFound {
		t.Fatalf("a hidden file opened: %v", err)
	}
	if _, err := w.tryOpen(w.owner, w.file, 7); errorKindOf(err) != http.StatusNotFound {
		t.Fatalf("a version that does not exist opened: %v", err)
	}
	if _, err := w.tryOpen(w.owner, w.owner.file(w.page, "notes.exe", "x"), 0); errorKindOf(err) != http.StatusConflict {
		t.Fatalf("a type the engine does not know opened: %v", err)
	}
	if w.count("SELECT count(*) FROM office_tokens") != 1 {
		t.Fatal("a refused opening left a token")
	}
}

func TestATokenLivesNoLongerThanItsLogin(t *testing.T) {
	w := newOfficeWorld(t)
	w.sql("UPDATE sessions SET expires_at = now() + interval '30 minutes' WHERE user_id = $1", w.editor.id)
	if end := time.Until(w.open(w.editor).opened.ExpiresAt); end > 31*time.Minute {
		t.Fatalf("the token lives %s with a login of 30 minutes", end)
	}
	w.sql("UPDATE sessions SET expires_at = now() + interval '20 hours' WHERE user_id = $1", w.owner.id)
	if end := time.Until(w.open(w.owner).opened.ExpiresAt); end > 8*time.Hour+time.Minute || end < 7*time.Hour {
		t.Fatalf("the token lives %s with a login of 20 hours", end)
	}
	if w.count("SELECT count(*) FROM office_tokens WHERE expires_at > now() + interval '481 minutes'") != 0 {
		t.Fatal("a token is stored with a longer life than was told")
	}
}

func TestTheEngineStillSavesShortlyAfterItsPersonLeft(t *testing.T) {
	w := newOfficeWorld(t)
	f, other := w.open(w.editor), w.open(w.owner)
	stamp := f.stamp()
	closeAs := func(u *user, token string) {
		t.Helper()
		if err := w.app.Office().Close(context.Background(), u.principal(), token); err != nil {
			t.Fatal(err)
		}
	}
	closeAs(w.editor, other.token)
	if w.count("SELECT count(*) FROM office_tokens WHERE closing") != 0 {
		t.Fatal("someone closed the token of another person")
	}
	closeAs(w.editor, f.token)
	wantStatus(t, "the save on the way out", f.save("", stamp, "second"), 200)
	const ending = `SELECT count(*) FROM office_tokens WHERE closing AND expires_at BETWEEN now() + interval '1 minute' AND now() + interval '2 minutes'`
	if w.count(ending) != 1 {
		t.Fatal("the token does not end two minutes after its person left")
	}
	wantStatus(t, "the person who stayed", other.info(), 200)
}

func TestTheSixthOpenFileEndsTheFirst(t *testing.T) {
	w := newOfficeWorld(t)
	for range 5 {
		w.open(w.editor)
	}
	w.open(w.owner)
	const closing = `SELECT count(*) FROM office_tokens WHERE closing AND expires_at <= now() + interval '2 minutes'`
	if w.count(closing) != 0 {
		t.Fatal("a token ended before the limit")
	}
	w.open(w.editor)
	if w.count(closing) != 1 || w.count("SELECT count(*) FROM office_tokens a WHERE closing AND EXISTS (SELECT 1 FROM office_tokens b WHERE b.user_id = a.user_id AND b.created_at < a.created_at)") != 0 {
		t.Fatal("the sixth file did not end the oldest token, or ended another")
	}
}

func TestEndingTheSessionOfAFileCutsEveryoneOff(t *testing.T) {
	w := newOfficeWorld(t)
	f, g := w.open(w.editor), w.open(w.owner)
	stamp := f.stamp()
	wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
	w.endSession(w.owner)
	// Before anybody opens the file again, because opening lets go of a lock nobody can release.
	if w.count("SELECT count(*) FROM office_sessions WHERE lock_value IS NOT NULL") != 0 {
		t.Fatal("the lock outlived its session")
	}
	w.wantRefused("saving into a session that ended", f.save("a", stamp, "late"), 401, "item_session_ended")
	wantStatus(t, "reading in a session that ended", g.read(), 401)
	if w.content() != "first" {
		t.Fatal("a session that ended still saved")
	}
	again := w.open(w.editor)
	if again.name == f.name {
		t.Fatal("the file keeps its name, so the engine lets people back into the old session")
	}
	// An old token on the new name is still a token of the old session.
	f.name = again.name
	wantStatus(t, "an old token in the new session", f.info(), 401)
	if got := again.lockCall("GET_LOCK", ""); got.status != 200 || got.header.Get("X-WOPI-Lock") != "" {
		t.Fatalf("the new session starts locked: %d %q", got.status, got.header.Get("X-WOPI-Lock"))
	}
	wantStatus(t, "saving in the new session", again.save("", again.stamp(), "second"), 200)
	if event := w.lastAudit("office.session_ended", w.file); event.ActorID != w.owner.id {
		t.Fatalf("the audit log holds %+v", event)
	}
}

func TestOnlySomeoneWhoDecidesWhoReachesThePageEndsASession(t *testing.T) {
	w := newOfficeWorld(t)
	if err := w.tryEndSession(w.owner); err != nil || w.auditActions("office.session_ended") != 0 {
		t.Fatalf("ending a session that is not there: %v", err)
	}
	f := w.open(w.editor)
	if err := w.tryEndSession(w.viewer); errorKindOf(err) != http.StatusForbidden {
		t.Fatalf("a viewer ended the session: %v", err)
	}
	wantStatus(t, "after the refused end", f.info(), 200)
}

func TestAnOlderVersionOpensToReadUnderANameOfItsOwn(t *testing.T) {
	w := newOfficeWorld(t)
	now := w.open(w.editor)
	wantStatus(t, "a save", now.save("", now.stamp(), "second"), 200)
	old := w.openAt(w.editor, w.file, 1)
	if old.opened.Mode != officedocs.ModeView || old.name == now.name {
		t.Fatalf("version 1 opens to %s as %s", old.opened.Mode, old.name)
	}
	if got := old.read(); got.status != 200 || got.body != "first" {
		t.Fatalf("version 1 reads %d %q", got.status, got.body)
	}
	old.name = now.name
	wantStatus(t, "a token for version 1 on the file as it is", old.read(), 404)
	now.name += "-v1"
	wantStatus(t, "a token for the file on version 1", now.read(), 404)
}

func TestAReaderOfAControlledPageOpensOnlyTheApprovedVersion(t *testing.T) {
	w := newOfficeWorld(t)
	c := newControlWorld(w.env, "DCO")
	page := c.controlled("Form", "approved text")
	file := c.author.file(page, "form.docx", "approved form")
	c.publishDoc(page, "Form", fileTile(file, "form.docx", "approved text"))
	c.approve(page)
	c.author.file(page, "form.docx", "changed form")
	for _, version := range []int{0, 2} {
		if _, err := w.tryOpen(c.reader, file, version); errorKindOf(err) != http.StatusNotFound {
			t.Errorf("a reader opened version %d: %v", version, err)
		}
	}
	if got := w.openAt(c.reader, file, 1).read(); got.body != "approved form" {
		t.Fatalf("the approved version reads %d %q", got.status, got.body)
	}
}

func TestTokensAndSessionsAreForgottenAfterTheirTime(t *testing.T) {
	w := newOfficeWorld(t)
	w.open(w.editor)
	w.open(w.owner)
	w.sql("UPDATE office_tokens SET expires_at = now() - interval '59 minutes' WHERE user_id = $1", w.owner.id)
	w.sql("UPDATE office_sessions SET opened_at = now() - interval '8 hours 59 minutes'")
	w.runTask("purge-office-tokens")
	if w.count("SELECT count(*) FROM office_tokens") != 2 || w.count("SELECT count(*) FROM office_sessions") != 1 {
		t.Fatal("a token or session went too soon")
	}
	w.sql("UPDATE office_tokens SET expires_at = now() - interval '61 minutes' WHERE user_id = $1", w.owner.id)
	w.sql("UPDATE office_sessions SET opened_at = now() - interval '9 hours 1 minute'")
	w.runTask("purge-office-tokens")
	if w.count("SELECT count(*) FROM office_tokens") != 1 || w.count("SELECT count(*) FROM office_sessions") != 0 {
		t.Fatal("what is over was not forgotten")
	}
}

func TestOpeningAFileAgainKeepsItsSession(t *testing.T) {
	w := newOfficeWorld(t)
	first := w.open(w.editor)
	w.sql("UPDATE office_sessions SET opened_at = now() - interval '10 hours'")
	second := w.open(w.owner)
	w.runTask("purge-office-tokens")
	if first.name != second.name {
		t.Fatal("the second person got another session")
	}
	wantStatus(t, "after the clean-up", second.info(), 200)
}

// An engine that stopped, or whose people all lost their tokens, never releases its lock. Whoever opens
// the file next must not wait half an hour for it.
func TestALockNobodyCanReleaseIsGoneWhenTheFileOpensAgain(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
	other := w.open(w.owner)
	if got := other.lockCall("GET_LOCK", ""); got.header.Get("X-WOPI-Lock") != "a" {
		t.Fatal("a second person took the lock away from the first")
	}
	w.sql("UPDATE office_tokens SET expires_at = now()")
	again := w.open(w.editor)
	if again.name != f.name {
		t.Fatal("the file got another name")
	}
	wantStatus(t, "another lock", again.lockCall("LOCK", "b"), 200)
}

// Only someone who may edit, with a login that still is, can release a lock. Whoever else has the file
// open does not keep it for the next person, and someone who just left still may (D34).
func TestOnlyATokenThatCanReleaseTheLockKeepsIt(t *testing.T) {
	for name, c := range map[string]struct {
		leave func(w *officeWorld, f openFile)
		keeps bool
	}{
		"after a logout": {leave: func(w *officeWorld, _ openFile) { w.editor.want(204, "POST", "/api/v1/auth/logout", nil) }},
		"with only a viewer left": {leave: func(w *officeWorld, f openFile) {
			w.open(w.viewer)
			w.sql("UPDATE office_tokens SET expires_at = now() WHERE user_id = $1", w.editor.id)
		}},
		"while the engine may still save for who left": {keeps: true, leave: func(w *officeWorld, f openFile) {
			if err := w.app.Office().Close(context.Background(), w.editor.principal(), f.token); err != nil {
				w.t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOfficeWorld(t)
			f := w.open(w.editor)
			wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
			c.leave(w, f)
			held := w.open(w.owner).lockCall("GET_LOCK", "").header.Get("X-WOPI-Lock")
			if (held == "a") != c.keeps {
				t.Fatalf("the next person finds the lock %q", held)
			}
		})
	}
}

func TestAFileThatIsGoneIsGoneForTheEngine(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	w.owner.want(204, "DELETE", "/api/v1/attachments/"+w.file, nil)
	wantStatus(t, "reading a removed file", f.read(), 404)
	if err := w.app.Office().EndSession(context.Background(), officeCaller(w.owner), uuid.New()); errorKindOf(err) != http.StatusNotFound {
		t.Fatalf("ending the session of a file that does not exist: %v", err)
	}
}
