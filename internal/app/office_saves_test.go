// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/officedocs"
)

func TestASaveOfTheEngineIsAVersionByItsPerson(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	stamp := f.stamp()
	wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
	saved := f.save("a", stamp, "second")
	wantStatus(t, "PutFile", saved, 200)
	if w.content() != "second" || w.versions() != 2 {
		t.Fatalf("%q in %d versions", w.content(), w.versions())
	}
	if by := w.scalar("SELECT uploaded_by::text FROM attachment_versions WHERE attachment_id = $1 AND number = 2", w.file); by != w.editor.id {
		t.Fatalf("version 2 is by %s", by)
	}
	if saved.field(t, "LastModifiedTime") != f.stamp() {
		t.Fatal("the engine was told another time than the next CheckFileInfo tells it")
	}
	event := w.lastAudit("office.file_saved", w.file)
	if event.ActorID != w.editor.id || w.auditDetails("office.file_saved")[0]["version"] != 2.0 {
		t.Fatalf("the audit log holds %+v", event)
	}
	wantStatus(t, "the next save", f.save("a", saved.field(t, "LastModifiedTime").(string), "third"), 200)
}

func TestASaveOverAChangeFromOutsideAsksThePeople(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	stamp := f.stamp()
	wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
	if status, body := w.owner.uploadVersion(w.file, "plan.docx", "from outside"); status != 201 && status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	refused := f.save("a", stamp, "from the engine")
	if refused.status != 409 || refused.field(t, "COOLStatusCode") != 1010.0 || refused.header.Get("X-WOPI-Lock") != "" {
		t.Fatalf("a stale save: %d %s", refused.status, refused.body)
	}
	if w.content() != "from outside" {
		t.Fatal("the change from outside was lost")
	}
	wantStatus(t, "a person who chose to overwrite", f.save("a", "", "from the engine"), 200)
	if w.content() != "from the engine" || w.versions() != 3 {
		t.Fatal("the choice of the person was not followed")
	}
}

func TestRenamingAFileIsNoChangeOfIt(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	stamp := f.stamp()
	w.owner.ok("PATCH", "/api/v1/attachments/"+w.file, map[string]any{"filename": "renamed.docx"})
	wantStatus(t, "a save after a rename", f.save("", stamp, "second"), 200)
}

func TestASaveUnderAnotherLockIsRefusedWithTheLockThatHolds(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	stamp := f.stamp()
	wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
	for _, lock := range []string{"b", ""} {
		got := f.save(lock, stamp, "changed")
		if got.status != 409 || got.header.Get("X-WOPI-Lock") != "a" || got.body != "" {
			t.Fatalf("a save under %q: %d %v %q", lock, got.status, got.header, got.body)
		}
	}
	w.sql("UPDATE office_sessions SET lock_expires_at = now()")
	wantStatus(t, "a save after the lock ran out", f.save("a", stamp, "second"), 200)
	if w.versions() != 2 {
		t.Fatalf("%d versions", w.versions())
	}
}

func TestLocksFollowTheProtocolAndBelongToNoPerson(t *testing.T) {
	w := newOfficeWorld(t)
	editor, owner := w.open(w.editor), w.open(w.owner)
	if editor.name != owner.name {
		t.Fatal("two people on one file are not in one session")
	}
	conflict := func(what string, got engineAnswer, held string) {
		t.Helper()
		if got.status != 409 || got.header.Get("X-WOPI-Lock") != held {
			t.Fatalf("%s: %d, held %q, want 409 and %q", what, got.status, got.header.Get("X-WOPI-Lock"), held)
		}
	}
	held := func(want string) {
		t.Helper()
		if got := editor.lockCall("GET_LOCK", ""); got.status != 200 || got.header.Get("X-WOPI-Lock") != want {
			t.Fatalf("the lock is %q (%d), want %q", got.header.Get("X-WOPI-Lock"), got.status, want)
		}
	}
	held("")
	conflict("refreshing no lock", editor.lockCall("REFRESH_LOCK", "a"), "")
	conflict("releasing no lock", editor.lockCall("UNLOCK", "a"), "")
	wantStatus(t, "taking the lock", editor.lockCall("LOCK", "a"), 200)
	w.sql("UPDATE office_sessions SET lock_expires_at = now() + interval '1 minute'")
	wantStatus(t, "taking it again as someone else", owner.lockCall("LOCK", "a"), 200)
	if w.count("SELECT count(*) FROM office_sessions WHERE lock_expires_at > now() + interval '29 minutes'") != 1 {
		t.Fatal("taking a lock again did not refresh it")
	}
	conflict("taking another lock", owner.lockCall("LOCK", "b"), "a")
	conflict("refreshing another lock", owner.lockCall("REFRESH_LOCK", "b"), "a")
	conflict("releasing another lock", owner.lockCall("UNLOCK", "b"), "a")
	conflict("replacing another lock", owner.lockCall("UNLOCK_AND_RELOCK", "c", "X-WOPI-OldLock", "b"), "a")
	held("a")
	w.sql("UPDATE office_sessions SET lock_expires_at = now() + interval '1 minute'")
	wantStatus(t, "refreshing the lock", owner.lockCall("REFRESH_LOCK", "a"), 200)
	if w.count("SELECT count(*) FROM office_sessions WHERE lock_expires_at > now() + interval '29 minutes'") != 1 {
		t.Fatal("the lock was not refreshed")
	}
	wantStatus(t, "replacing the lock", owner.lockCall("UNLOCK_AND_RELOCK", "c", "X-WOPI-OldLock", "a"), 200)
	held("c")
	wantStatus(t, "releasing the lock", editor.lockCall("UNLOCK", "c"), 200)
	held("")
}

func TestALockThatRanOutHoldsNothing(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	expire := func() {
		wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
		w.sql("UPDATE office_sessions SET lock_expires_at = now()")
	}
	expire()
	if got := f.lockCall("GET_LOCK", ""); got.header.Get("X-WOPI-Lock") != "" {
		t.Fatalf("a lock that ran out still shows: %q", got.header.Get("X-WOPI-Lock"))
	}
	wantStatus(t, "refreshing it", f.lockCall("REFRESH_LOCK", "a"), 409)
	wantStatus(t, "releasing it", f.lockCall("UNLOCK", "a"), 409)
	wantStatus(t, "replacing it", f.lockCall("UNLOCK_AND_RELOCK", "b", "X-WOPI-OldLock", "a"), 409)
	wantStatus(t, "taking another", f.lockCall("LOCK", "b"), 200)
}

func TestWhatIsNoLockAndNoCallOfTheProtocolIsRefused(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	for _, lock := range []string{"", strings.Repeat("x", 1025), "caf\u00e9"} {
		wantStatus(t, "taking a lock that is none", f.lockCall("LOCK", lock), 400)
	}
	wantStatus(t, "replacing without the old lock", f.lockCall("UNLOCK_AND_RELOCK", "b"), 400)
	for _, override := range []string{"", "PUT_RELATIVE", "RENAME_FILE", "DELETE", "PUT", "lock"} {
		wantStatus(t, "the call "+override, f.lockCall(override, "a"), 501)
	}
}

func TestAFilePastTheUploadLimitIsNeitherSavedNorHandedOut(t *testing.T) {
	w := newOfficeWorld(t)
	root := admin(w.env)
	f := w.open(w.editor)
	stamp := f.stamp()
	large := strings.Repeat("x", 1<<20+1)
	wantStatus(t, "a save within the limit", f.save("", stamp, large), 200)
	stamp = f.stamp()
	root.ok("PUT", "/api/v1/admin/settings", map[string]any{"trash_retention_days": 30, "max_upload_mib": 1})
	wantStatus(t, "a save past the limit", f.save("", stamp, large+"x"), 413)
	unknownLength := w.send("POST", f.uri("/contents"), f.signed("/contents", saveHeaders("", stamp)...), io.MultiReader(strings.NewReader(large)))
	wantStatus(t, "a save that does not tell its length", unknownLength, 413)
	wantStatus(t, "reading a file past the limit", f.read(), 413)
	if w.versions() != 2 {
		t.Fatalf("%d versions, want 2", w.versions())
	}
}

func TestAFileInQuarantineReachesNoEngine(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	w.sql(`INSERT INTO file_quarantine (id, object_key, attachment_id, state)
		SELECT $2, object_key, attachment_id, 'pending' FROM attachment_versions WHERE attachment_id = $1`, w.file, uuid.New())
	if got := f.read(); got.status != 404 || got.body != "" {
		t.Fatalf("GetFile of a file in quarantine: %d %q", got.status, got.body)
	}
	if _, err := w.tryOpen(w.editor, w.file, 0); errorKindOf(err) != http.StatusNotFound {
		t.Fatalf("a file in quarantine opened: %v", err)
	}
	if w.count("SELECT count(*) FROM office_tokens") != 1 {
		t.Fatal("a token was made for a file in quarantine")
	}
}

// slowBody gives its first half, says so when it is asked for more, and waits before it gives the rest.
type slowBody struct {
	halfway       chan struct{}
	rest          chan struct{}
	first, second string
	stop          sync.Once
}

func newSlowBody() *slowBody { return slowBodyOf("late ", "save") }

func slowBodyOf(first, second string) *slowBody {
	return &slowBody{halfway: make(chan struct{}), rest: make(chan struct{}), first: first, second: second}
}

func (b *slowBody) Read(p []byte) (int, error) {
	if b.first != "" {
		n := copy(p, b.first)
		b.first = b.first[n:]
		return n, nil
	}
	b.stop.Do(func() {
		close(b.halfway)
		<-b.rest
	})
	if b.second == "" {
		return 0, io.EOF
	}
	n := copy(p, b.second)
	b.second = b.second[n:]
	return n, nil
}

// saveSlowly starts a save and returns when it was allowed and half its body was read.
func (f openFile) saveSlowly(lock, stamp string) (body *slowBody, result <-chan error) {
	f.w.t.Helper()
	body = newSlowBody()
	return body, f.startSave(body, officedocs.SaveRequest{Lock: lock, LoadedStamp: stamp})
}

// startSave sends a slow body as a save. It goes to the module and not over the network, where nothing
// tells how far the server is.
func (f openFile) startSave(body *slowBody, in officedocs.SaveRequest) <-chan error {
	f.w.t.Helper()
	call, err := f.w.app.Office().Authenticate(context.Background(), officedocs.IncomingCall{Token: f.token, File: f.name,
		RequestURI: f.uri("/contents"), Header: f.signed("/contents")}, identity.RequestMeta{})
	if err != nil {
		f.w.t.Fatal(err)
	}
	in.Body = body
	return f.w.untilHalfway(body, func() error {
		_, err := f.w.app.Office().Save(context.Background(), call, in)
		return err
	})
}

// untilHalfway starts a write that reads body and returns when half of it was read. The channel gives
// what the write ended with.
func (e *env) untilHalfway(body *slowBody, write func() error) <-chan error {
	e.t.Helper()
	ended := make(chan error, 1)
	go func() { ended <- write() }()
	select {
	case <-body.halfway:
	case err := <-ended:
		e.t.Fatalf("the write ended before its body: %v", err)
	}
	return ended
}

// reasonOf is why a save was refused: the reason of a refusal, or which conflict it met.
func reasonOf(err error) string {
	var refusal *officedocs.Refusal
	var conflict *officedocs.LockConflict
	switch {
	case errors.As(err, &refusal):
		return refusal.Reason
	case errors.As(err, &conflict):
		return "held under " + conflict.Held
	case errors.Is(err, officedocs.ErrChanged):
		return "changed"
	}
	return fmt.Sprint(err)
}

// changeDuringSave takes away what a save rests on, and reason is why the save is then refused.
type changeDuringSave struct {
	change func(w *officeWorld, f openFile)
	reason string
}

func changesDuringSave() map[string]changeDuringSave {
	return map[string]changeDuringSave{
		"the right to edit goes": {func(w *officeWorld, _ openFile) { w.owner.restrict(w.page, "edit", w.owner.id) }, "no_edit_right"},
		"the login ends":         {func(w *officeWorld, _ openFile) { w.editor.ok("POST", "/api/v1/auth/logout", nil) }, "login_ended"},
		"a second factor is asked": {func(w *officeWorld, _ openFile) {
			w.sql("UPDATE sessions SET needs_second_factor = true WHERE user_id = $1", w.editor.id)
		}, "login_ended"},
		"the login passes its limit": {func(w *officeWorld, _ openFile) {
			w.sql("UPDATE sessions SET created_at = now() - interval '25 hours' WHERE user_id = $1", w.editor.id)
		}, "login_ended"},
		"the account is shut": {func(w *officeWorld, _ openFile) {
			w.sql("UPDATE users SET status = 'disabled' WHERE id = $1", w.editor.id)
		}, "login_ended"},
		"the account reaches its end": {func(w *officeWorld, _ openFile) {
			w.sql("UPDATE users SET expires_at = now() WHERE id = $1", w.editor.id)
		}, "login_ended"},
		"the login passes its idle limit": {func(w *officeWorld, _ openFile) {
			w.sql("UPDATE sessions SET last_seen_at = now() - interval '9 hours' WHERE user_id = $1", w.editor.id)
		}, "login_ended"},
		"the token expires":                    {func(w *officeWorld, _ openFile) { w.sql("UPDATE office_tokens SET expires_at = now()") }, "token_expired"},
		"the session of the file ends":         {func(w *officeWorld, _ openFile) { w.endSession(w.owner) }, "item_session_ended"},
		"the session of the file is forgotten": {func(w *officeWorld, _ openFile) { w.sql("DELETE FROM office_sessions") }, "item_session_ended"},
		"another lock is taken": {func(w *officeWorld, f openFile) {
			wantStatus(w.t, "another lock", f.lockCall("UNLOCK_AND_RELOCK", "b", "X-WOPI-OldLock", "a"), 200)
		}, "held under b"},
		"another version is stored": {func(w *officeWorld, _ openFile) { w.owner.uploadVersion(w.file, "plan.docx", "from outside") }, "changed"},
	}
}

// Everything that allowed a save may end while its body is on the way. What decided before the body
// decides again after it, so none of it lets the save through.
func TestASaveIsDecidedAgainAfterItsBody(t *testing.T) {
	for name, c := range changesDuringSave() {
		t.Run(name, func(t *testing.T) {
			w := newOfficeWorld(t)
			f := w.open(w.editor)
			stamp := f.stamp()
			wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
			body, result := f.saveSlowly("a", stamp)
			c.change(w, f)
			versions, removals := w.versions(), w.queuedRemovals()
			close(body.rest)
			if got := reasonOf(<-result); got != c.reason {
				t.Fatalf("the save ended with %s, want %s", got, c.reason)
			}
			if w.versions() != versions || w.content() == "late save" {
				t.Fatal("the save went through")
			}
			if w.queuedRemovals() != removals+1 {
				t.Fatal("the bytes of the refused save stay behind")
			}
		})
	}
}

func TestTwoSavesOfOneVersionAtOnceDoNotBothGoThrough(t *testing.T) {
	w := newOfficeWorld(t)
	f, g := w.open(w.editor), w.open(w.owner)
	stamp := f.stamp()
	first, firstResult := f.saveSlowly("", stamp)
	second, secondResult := g.saveSlowly("", stamp)
	// The first is stopped inside its transaction, so the second comes to its own checks before the
	// version of the first can be seen.
	w.slowInserts("attachment_versions", 1)
	close(first.rest)
	w.waitForASleepingStatement()
	close(second.rest)
	results := []error{<-firstResult, <-secondResult}
	refused := slices.DeleteFunc(slices.Clone(results), func(err error) bool { return err == nil })
	if len(refused) != 1 || reasonOf(refused[0]) != "changed" || w.versions() != 2 {
		t.Fatalf("the saves ended with %v in %d versions, want one refused and 2 versions", results, w.versions())
	}
}

// What a save rests on cannot change between its last check and its version: a change made meanwhile
// waits until the save is done.
func TestNothingComesBetweenTheChecksOfASaveAndItsVersion(t *testing.T) {
	for name, change := range map[string]func(w *officeWorld, f openFile){
		"another lock": func(w *officeWorld, f openFile) {
			wantStatus(w.t, "another lock", f.lockCall("UNLOCK_AND_RELOCK", "b", "X-WOPI-OldLock", "a"), 200)
		},
		"the end of the session": func(w *officeWorld, _ openFile) { w.endSession(w.owner) },
		"a logout":               func(w *officeWorld, _ openFile) { w.editor.ok("POST", "/api/v1/auth/logout", nil) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newOfficeWorld(t)
			f := w.open(w.editor)
			stamp := f.stamp()
			wantStatus(t, "a lock", f.lockCall("LOCK", "a"), 200)
			body, result := f.saveSlowly("a", stamp)
			w.slowInserts("attachment_versions", 1)
			close(body.rest)
			w.waitForASleepingStatement()
			change(w, f)
			if w.versions() != 2 {
				t.Fatal("the change did not wait for the save it could still stop")
			}
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		})
	}
}

// letIn is a call of f that passed every check.
func (f openFile) letIn() *officedocs.Call {
	f.w.t.Helper()
	call, err := f.w.app.Office().Authenticate(context.Background(), officedocs.IncomingCall{Token: f.token, File: f.name,
		RequestURI: f.uri(""), Header: f.signed("")}, identity.RequestMeta{})
	if err != nil {
		f.w.t.Fatal(err)
	}
	return call
}

// A call that was let in before the end of a session may arrive at the lock after it.
func TestACallFromBeforeTheEndOfASessionTakesNoLockInTheNext(t *testing.T) {
	w := newOfficeWorld(t)
	call := w.open(w.editor).letIn()
	w.endSession(w.owner)
	if err := w.app.Office().Lock(context.Background(), call, "a"); reasonOf(err) != "item_session_ended" {
		t.Fatalf("the lock was given: %v", err)
	}
	if w.count("SELECT count(*) FROM office_sessions WHERE lock_value IS NOT NULL") != 0 {
		t.Fatal("the new session is locked by a call of the old one")
	}
}

// The same lock may hold in the next session, so its value alone must not let an old call at it.
func TestACallFromBeforeTheEndOfASessionLeavesTheLockOfTheNextAlone(t *testing.T) {
	w := newOfficeWorld(t)
	call := w.open(w.editor).letIn()
	w.endSession(w.owner)
	wantStatus(t, "a lock in the next session", w.open(w.owner).lockCall("LOCK", "a"), 200)
	w.sql("UPDATE office_sessions SET lock_expires_at = now() + interval '1 minute'")
	office := w.app.Office()
	for name, change := range map[string]func() error{
		"refreshed": func() error { return office.RefreshLock(context.Background(), call, "a") },
		"replaced":  func() error { return office.Relock(context.Background(), call, "a", "b") },
		"released":  func() error { return office.Unlock(context.Background(), call, "a") },
	} {
		if err := change(); reasonOf(err) != "item_session_ended" {
			t.Errorf("the lock of the next session was %s: %v", name, err)
		}
		if w.count("SELECT count(*) FROM office_sessions WHERE lock_value = 'a' AND lock_expires_at < now() + interval '2 minutes'") != 1 {
			t.Fatalf("the lock of the next session was %s by a call of the old one", name)
		}
	}
}

func TestASaveOfNoBytesIsRefused(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	stamp := f.stamp()
	removals := w.queuedRemovals()
	w.wantRefused("an empty save", f.save("", stamp, ""), 400, "empty_file")
	if w.content() != "first" || w.versions() != 1 || w.queuedRemovals() != removals {
		t.Fatalf("%q in %d versions", w.content(), w.versions())
	}
	wantStatus(t, "a save of one byte", f.save("", stamp, "x"), 200)
}

// The engine may break off halfway a file. What came of it is no version.
func TestASaveThatBreaksOffMakesNoVersion(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	for _, half := range []int{200, 200_000} {
		if status := f.breakOff(strings.Repeat("x", half)); status < 400 || w.versions() != 1 || w.content() != "first" {
			t.Errorf("%d bytes of twice as many were answered %d and left %d versions", half, status, w.versions())
		}
	}
}

// breakOff sends half as the first half of a save, and returns the status of the answer.
func (f openFile) breakOff(half string) int {
	t := f.w.t
	t.Helper()
	h := f.signed("/contents", saveHeaders("", f.stamp())...)
	conn, err := net.Dial("tcp", f.w.listener.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	request := &bytes.Buffer{}
	_, _ = fmt.Fprintf(request, "POST %s HTTP/1.1\r\nHost: engine\r\nContent-Length: %d\r\n", f.uri("/contents"), 2*len(half))
	if err := h.Write(request); err != nil {
		t.Fatal(err)
	}
	request.WriteString("\r\n" + half)
	if _, err := conn.Write(request.Bytes()); err != nil {
		t.Fatal(err)
	}
	// Only the sending side is closed, so the answer says when Kenwerk is done with the call.
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestMaintenanceHoldsSavesAndLetsReading(t *testing.T) {
	w := newOfficeWorld(t)
	root := admin(w.env)
	f := w.open(w.editor)
	stamp := f.stamp()
	root.ok("PUT", "/api/v1/admin/maintenance", map[string]any{"on": true, "message": ""})
	wantStatus(t, "reading during maintenance", f.read(), 200)
	wantStatus(t, "saving during maintenance", f.save("", stamp, "second"), 503)
	root.ok("PUT", "/api/v1/admin/maintenance", map[string]any{"on": false, "message": ""})
	wantStatus(t, "saving after maintenance", f.save("", stamp, "second"), 200)
}

// Each call reads what it checks and nothing per person or per file in the session, so a call costs
// the same however many people are in it (spec 126, load budget).
func TestTheCallsOfTheEngineKeepToTheirNumberOfQueries(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	stamp := f.stamp()
	for _, c := range []struct {
		name  string
		limit int64
		call  func() engineAnswer
	}{
		{"opening the file", 32, func() engineAnswer {
			w.open(w.owner)
			return engineAnswer{status: 200}
		}},
		{"CheckFileInfo", 13, f.info},
		{"GetFile", 12, f.read},
		{"LOCK", 22, func() engineAnswer { return f.lockCall("LOCK", "a") }},
		{"PutFile", 78, func() engineAnswer { return f.save("a", stamp, "second") }},
	} {
		before := db.Queries(w.app.Pool())
		wantStatus(t, c.name, c.call(), 200)
		n := db.Queries(w.app.Pool()) - before
		t.Logf("%s: %d queries", c.name, n)
		if n > c.limit {
			t.Errorf("%s takes %d queries, more than %d", c.name, n, c.limit)
		}
	}
}

// A save that replaces a version goes another way than one that adds a version, and with the scanner on
// it asks for the verdict as well, so it is measured apart (spec 126, D50).
func TestASaveThatReplacesAVersionKeepsToItsNumberOfQueries(t *testing.T) {
	const limit = 73
	for name, newWorld := range map[string]func(t *testing.T) *officeItemWorld{
		"without a scanner": newOfficeItemWorld,
		"with a scanner":    func(t *testing.T) *officeItemWorld { return newScannedItemWorld(t).officeItemWorld },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			f := w.openItem(w.owner, map[string]any{})
			f.saveAs(automaticSave, "one")
			headers := f.signed("/contents", append(saveHeaders("", f.stamp()), automaticSave, "true")...)
			before := db.Queries(w.app.Pool())
			wantStatus(t, "the save", w.send("POST", f.uri("/contents"), headers, strings.NewReader("two")), http.StatusOK)
			n := db.Queries(w.app.Pool()) - before
			t.Logf("a save that replaces a version: %d queries", n)
			if n > limit {
				t.Errorf("it takes %d queries, more than %d", n, limit)
			}
			if w.versions() != 2 {
				t.Errorf("%d versions, want 2: the save did not replace one", w.versions())
			}
		})
	}
}

// While a file comes in slowly it holds a place of the engine's own, so past those places the engine
// waits and people do not (D43).
func TestASlowSaveOfTheEngineHoldsAPlaceOfItsOwn(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	places := max(int(w.app.Pool().Config().MaxConns)/4, 1)
	send := func(body io.Reader) <-chan engineAnswer {
		h := f.signed("/contents", saveHeaders("", "an older version")...)
		answered := make(chan engineAnswer, 1)
		go func() {
			answer, _ := w.trySend("POST", f.uri("/contents"), h, body)
			answered <- answer
		}()
		return answered
	}
	// A save of an older version is refused at once, but its body is read to the end first.
	var slow []*io.PipeWriter
	var answers []<-chan engineAnswer
	for range places {
		body, end := io.Pipe()
		slow, answers = append(slow, end), append(answers, send(body))
		// Past what the connection buffers, a write ends only when Kenwerk reads the body.
		if _, err := end.Write(bytes.Repeat([]byte("x"), 16<<20)); err != nil {
			t.Fatal(err)
		}
	}
	next := send(strings.NewReader("x"))
	select {
	case got := <-next:
		t.Errorf("one more file was let in beside %d: %d", places, got.status)
	case <-time.After(time.Second):
	}
	w.owner.page(w.space, nil, "Saved meanwhile", "x")
	for i := range slow {
		_ = slow[i].Close()
		wantStatus(t, "a slow save of an older version", <-answers[i], 409)
	}
	if t.Failed() {
		return
	}
	wantStatus(t, "the save that waited", <-next, 409)
}

// A save asks everything again inside its transaction. Every question goes through it: a save that
// waited there for a second connection could wait for ever once every connection is held by a save.
func TestASaveNeedsNoSecondConnection(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	stamp := f.stamp()
	// A limit that cannot be read is the configured hour, which this login is past. So a save that
	// asks for the limit on a second connection is refused once it stops waiting.
	w.sql(`INSERT INTO settings (key, value) VALUES ('section.access', '{"idle_minutes": 240}')`)
	w.sql("UPDATE sessions SET last_seen_at = now() - interval '2 hours' WHERE user_id = $1", w.editor.id)
	pool := w.app.Pool()
	for range pool.Config().MaxConns - 1 {
		c, err := pool.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Release()
	}
	wantStatus(t, "a save on the last connection", f.save("", stamp, "second"), 200)
}

func (w *officeWorld) endSession(by *user) {
	w.t.Helper()
	if err := w.tryEndSession(by); err != nil {
		w.t.Fatal(err)
	}
}

func (w *officeWorld) tryEndSession(by *user) error {
	return w.app.Office().EndSession(context.Background(), officeCaller(by), uuid.MustParse(w.file))
}

func officeCaller(u *user) identity.Caller {
	return identity.CallerFor(u.principal(), identity.RequestMeta{})
}
