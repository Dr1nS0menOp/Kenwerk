// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// The lock of a whiteboard (spec 128, wave WB2). The races run on PostgreSQL: a transaction of the
// test holds the page while the other side is seen to wait for it.

// boardSetup is a space with a whiteboard, whose first version says "first".
type boardSetup struct {
	*env
	owner, editor, viewer *user
	space, id, path       string
}

func newBoardSetup(t *testing.T) *boardSetup {
	t.Helper()
	e := newEnvWith(t, withDrawingService)
	b := &boardSetup{env: e}
	b.owner, b.editor, b.viewer, b.space = e.team("ENG")
	b.addBoard()
	return b
}

func (b *boardSetup) addBoard() {
	b.t.Helper()
	body := map[string]any{"space_id": b.space, "title": "Ideas", "kind": "whiteboard", "diagram": drawingOf("first")}
	b.id = b.owner.ok("POST", "/api/v1/pages", body)["id"].(string)
	b.path = "/api/v1/whiteboards/" + b.id
}

// take gives u the lock and answers its token.
func (b *boardSetup) take(u *user) string {
	b.t.Helper()
	return u.ok("POST", b.path+"/lock", map[string]any{})["token"].(string)
}

// lastSave numbers the saves of these tests: over all sessions, so it rises within each.
var lastSave atomic.Int64

func saveOf(token, drawing string) map[string]any {
	return map[string]any{"token": token, "number": lastSave.Add(1), "diagram": drawing}
}

func (b *boardSetup) save(u *user, token, word string) map[string]any {
	b.t.Helper()
	return u.ok("PUT", b.path+"/working", saveOf(token, drawingOf(word)))
}

func (b *boardSetup) release(u *user, token string) {
	b.t.Helper()
	u.ok("DELETE", b.path+"/lock", map[string]any{"token": token})
}

// lapse lets the lease of the board run out.
func (b *boardSetup) lapse() {
	b.t.Helper()
	b.sql("UPDATE whiteboard_locks SET expires_at = now() - interval '1 second' WHERE page_id = $1", b.id)
}

func (b *boardSetup) sweep() {
	b.t.Helper()
	b.runTask("sweep-whiteboards")
}

func (b *boardSetup) wantVersions(n int) {
	b.t.Helper()
	if got := b.count("SELECT count(*) FROM page_versions WHERE page_id = $1", b.id); got != n {
		b.t.Fatalf("the board has %d versions, want %d", got, n)
	}
}

func (b *boardSetup) wantLocks(n int) {
	b.t.Helper()
	if got := b.count("SELECT count(*) FROM whiteboard_locks WHERE page_id = $1", b.id); got != n {
		b.t.Fatalf("the board has %d locks, want %d", got, n)
	}
}

// wantShown fails unless readers see word on the board.
func (b *boardSetup) wantShown(word string) {
	b.t.Helper()
	if out := b.viewer.want(http.StatusOK, "GET", b.path+"/diagram", nil); !strings.Contains(out, `value="`+word+`"`) {
		b.t.Fatalf("readers do not see %q: %s", word, out)
	}
}

// wantInVersion fails unless a version holds word, and answers who took part in it.
func (b *boardSetup) wantInVersion(number int, word string) (author string, contributors []string) {
	b.t.Helper()
	var held bool
	err := b.app.Pool().QueryRow(context.Background(), `SELECT strpos(document::text, $3) > 0, author_id::text,
			ARRAY(SELECT a.user_id::text FROM page_version_authors a WHERE a.page_id = $1 AND a.number = $2 ORDER BY 1)
		FROM page_versions WHERE page_id = $1 AND number = $2`, b.id, number, word).Scan(&held, &author, &contributors)
	if err != nil {
		b.t.Fatal(err)
	}
	if !held {
		b.t.Fatalf("version %d does not hold %q", number, word)
	}
	return author, contributors
}

// wantRefused fails unless a call is refused with a status and a code, and answers the details.
func wantRefused(u *user, status int, code, method, path string, body any) map[string]any {
	u.e.t.Helper()
	return refusalDetails(u.e.t, code, u.want(status, method, path, body))
}

// refusalDetails fails unless out refuses with a code, and answers the details beside it.
func refusalDetails(t *testing.T, code, out string) map[string]any {
	t.Helper()
	var answer struct {
		Error struct {
			Code    string         `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Error.Code != code {
		t.Fatalf("refused with %q, want %q: %s", answer.Error.Code, code, out)
	}
	return answer.Error.Details
}

// answered is what a call that ran beside the test got back.
type answered struct {
	status int
	body   string
}

// later makes a call beside the test.
func (u *user) later(method, path string, body any) <-chan answered {
	done := make(chan answered, 1)
	go func() {
		status, out := u.do(method, path, body)
		done <- answered{status, out}
	}()
	return done
}

// holdPage locks the row of the board's page in a transaction of the test.
func (b *boardSetup) holdPage() (pgx.Tx, int) {
	b.t.Helper()
	tx, pid := b.holder()
	if _, err := tx.Exec(context.Background(), "SELECT 1 FROM pages WHERE id = $1 FOR UPDATE", b.id); err != nil {
		b.t.Fatal(err)
	}
	return tx, pid
}

func commit(t *testing.T, tx pgx.Tx) {
	t.Helper()
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// inOrder starts two calls that both wait for the page, the first before the second, lets the page
// go and answers what each got.
func (b *boardSetup) inOrder(first, second func() <-chan answered) (one, two answered) {
	b.t.Helper()
	tx, pid := b.holdPage()
	a := first()
	ahead := b.blockedBy(pid)
	c := second()
	b.blockedBy(pid, ahead)
	commit(b.t, tx)
	return <-a, <-c
}

func TestOnePersonAtATimeHoldsAWhiteboard(t *testing.T) {
	b := newBoardSetup(t)
	session := b.editor.ok("POST", b.path+"/lock", map[string]any{})
	if session["version"] != float64(1) || !strings.Contains(session["diagram"].(string), "first") || session["expires_at"] == nil {
		t.Fatalf("the session is %v", session)
	}
	token := session["token"].(string)
	if b.count("SELECT count(*) FROM whiteboard_locks WHERE strpos(encode(token_hash, 'escape'), $1) > 0", token) != 0 {
		t.Fatal("the table holds the token itself")
	}

	details := wantRefused(b.owner, http.StatusConflict, "whiteboard_in_use", "POST", b.path+"/lock", map[string]any{})
	holder, _ := details["holder"].(map[string]any)
	if holder["id"] != b.editor.id || holder["name"] != "Test editor@example.com" || details["taken_at"] == nil {
		t.Errorf("the refusal does not say who edits: %v", details)
	}
	// The same person in a second tab meets the lock as anyone does.
	wantRefused(b.editor, http.StatusConflict, "whiteboard_in_use", "POST", b.path+"/lock", map[string]any{})
	lock, _ := b.viewer.ok("GET", b.path, nil)["lock"].(map[string]any)
	if holder, _ := lock["holder"].(map[string]any); holder["id"] != b.editor.id {
		t.Errorf("a reader is not told who edits: %v", lock)
	}

	b.editor.ok("PUT", b.path+"/lock", map[string]any{"token": token})
	b.release(b.editor, token)
	if info := b.viewer.ok("GET", b.path, nil); info["lock"] != nil {
		t.Errorf("a free board is told as held: %v", info)
	}
	wantRefused(b.editor, http.StatusConflict, "lock_expired", "DELETE", b.path+"/lock", map[string]any{"token": token})
	b.wantVersions(1)
}

func TestASaveNeedsTheLockAndItsToken(t *testing.T) {
	b := newBoardSetup(t)
	save := func(u *user, status int, code, token string) {
		t.Helper()
		wantRefused(u, status, code, "PUT", b.path+"/working", saveOf(token, drawingOf("sneaked")))
		b.wantShown("first")
	}
	save(b.editor, http.StatusConflict, "lock_expired", "")
	token := b.take(b.editor)
	save(b.editor, http.StatusConflict, "taken_over", token+"x")
	wantRefused(b.editor, http.StatusConflict, "taken_over", "PUT", b.path+"/lock", map[string]any{"token": token + "x"})
	// A token is worth nothing in the hands of another person.
	save(b.owner, http.StatusConflict, "taken_over", token)
	save(b.viewer, http.StatusForbidden, "forbidden", token)
	wantRefused(b.owner, http.StatusConflict, "taken_over", "PUT", b.path+"/lock", map[string]any{"token": token})
	wantRefused(b.owner, http.StatusConflict, "taken_over", "DELETE", b.path+"/lock", map[string]any{"token": token})

	b.save(b.editor, token, "second")
	b.wantShown("second")
	b.lapse()
	wantRefused(b.editor, http.StatusConflict, "lock_expired", "PUT", b.path+"/working", saveOf(token, drawingOf("late")))
	wantRefused(b.editor, http.StatusConflict, "lock_expired", "PUT", b.path+"/lock", map[string]any{"token": token})
	b.wantShown("second")
}

// The gate for drawings is the only way in: what it refuses is refused as a save too.
func TestASaveAndAnAPIWritePassTheGateForDrawings(t *testing.T) {
	b := newBoardSetup(t)
	hostile := strings.Replace(drawingOf("x"), "rounded=0;", "image=https://example.com/a.png;", 1)
	b.owner.want(http.StatusBadRequest, "PUT", b.path+"/diagram", map[string]any{"diagram": hostile})
	token := b.take(b.editor)
	for _, drawing := range []string{hostile, "<svg/>", ""} {
		b.editor.want(http.StatusBadRequest, "PUT", b.path+"/working", saveOf(token, drawing))
	}
	b.wantShown("first")
}

func TestATakeoverEndsTheOtherSessionWithAVersion(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	session := b.owner.ok("POST", b.path+"/lock", map[string]any{"takeover": true})
	if session["version"] != float64(2) || !strings.Contains(session["diagram"].(string), "second") {
		t.Fatalf("the new holder starts from %v", session)
	}
	if author, people := b.wantInVersion(2, "second"); author != b.editor.id || !slices.Equal(people, []string{b.editor.id}) {
		t.Errorf("version 2 is by %s with %v", author, people)
	}
	details := wantRefused(b.editor, http.StatusConflict, "taken_over", "PUT", b.path+"/working", saveOf(token, drawingOf("late")))
	if holder, _ := details["holder"].(map[string]any); holder["id"] != b.owner.id {
		t.Errorf("the old holder is not told who took over: %v", details)
	}
	b.wantShown("second")
	if b.auditActions("whiteboard.lock_taken_over") != 1 {
		t.Error("the takeover is not in the audit log")
	}
	b.viewer.want(http.StatusForbidden, "POST", b.path+"/lock", map[string]any{"takeover": true})
}

// Losing the right to edit ends the session at the next save or renewal, with its version.
func TestWhoLosesTheRightToEditLosesTheLock(t *testing.T) {
	for _, call := range []string{"/working", "/lock"} {
		b := newBoardSetup(t)
		token := b.take(b.editor)
		b.save(b.editor, token, "second")
		b.owner.restrict(b.id, "edit", b.owner.id)
		body := map[string]any{"token": token}
		if call == "/working" {
			body["diagram"] = drawingOf("late")
		}
		b.editor.want(http.StatusForbidden, "PUT", b.path+call, body)
		b.wantShown("second")
		b.wantLocks(0)
		b.wantInVersion(2, "second")
	}
}

// Who lost the right may still let go, and the session gets its version.
func TestWhoLostTheRightToEditMayStillRelease(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	b.owner.restrict(b.id, "edit", b.owner.id)
	b.release(b.editor, token)
	b.wantLocks(0)
	b.wantInVersion(2, "second")
}

// The token is enough also when the board itself is out of sight; without it nothing is told.
func TestWhoLostSightOfABoardMayStillRelease(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	b.owner.restrict(b.id, "view", b.owner.id)
	b.editor.want(http.StatusNotFound, "DELETE", b.path+"/lock", map[string]any{"token": token + "x"})
	b.wantLocks(1)
	b.release(b.editor, token)
	b.wantLocks(0)
	b.wantInVersion(2, "second")
}

func TestTheWriteRoutesOfAWhiteboardCloseWithThePartAndForOtherKinds(t *testing.T) {
	b := newBoardSetup(t)
	page := b.owner.page(b.space, nil, "Words", "text")
	calls := func(path string) {
		t.Helper()
		b.owner.want(http.StatusNotFound, "POST", path+"/lock", map[string]any{})
		b.owner.want(http.StatusNotFound, "PUT", path+"/lock", map[string]any{"token": "x"})
		b.owner.want(http.StatusNotFound, "PUT", path+"/working", saveOf("x", drawingOf("x")))
		b.owner.want(http.StatusNotFound, "PUT", path+"/diagram", map[string]any{"diagram": drawingOf("x")})
		b.owner.want(http.StatusNotFound, "POST", path+"/elements", elementsOf("x"))
	}
	calls("/api/v1/whiteboards/" + page)
	admin(b.env).want(http.StatusNoContent, "PUT", "/api/v1/admin/experimental", map[string]any{"on": []string{}})
	calls(b.path)
	b.owner.want(http.StatusNotFound, "DELETE", b.path+"/lock", map[string]any{"token": "x"})
}

// Who may not change the board is told so whatever they send, before the body is read.
func TestTheWriteRoutesOfAWhiteboardAskForTheRightBeforeTheBody(t *testing.T) {
	b := newBoardSetup(t)
	stranger := b.user("stranger@example.com", identity.PermUseProduct)
	b.take(b.editor)
	for _, route := range []struct{ method, path string }{
		{"POST", "/lock"}, {"PUT", "/lock"}, {"DELETE", "/lock"}, {"PUT", "/working"}, {"PUT", "/diagram"}, {"POST", "/elements"},
	} {
		stranger.want(http.StatusNotFound, route.method, b.path+route.path, "no object")
		b.viewer.want(http.StatusForbidden, route.method, b.path+route.path, "no object")
		b.editor.want(http.StatusBadRequest, route.method, b.path+route.path, "no object")
	}
	b.wantLocks(1)
}

// twoBoardNodes is newBoardSetup with a second node on the same database, and the owner logged in
// there.
func twoBoardNodes(t *testing.T) (*boardSetup, *user) {
	t.Helper()
	tdb, dataDir := testutil.Database(t), t.TempDir()
	node := func(c *config.Config) {
		withDrawingService(c)
		c.DataDir = dataDir
	}
	b := &boardSetup{env: newEnvOn(t, tdb, node, slog.New(slog.DiscardHandler))}
	second := newEnvOn(t, tdb, node, slog.New(slog.DiscardHandler))
	b.owner, b.editor, b.viewer, b.space = b.team("ENG")
	b.addBoard()
	client := second.client()
	if got := second.login(client, b.owner.email, adminPassword); got != http.StatusOK {
		t.Fatalf("login on the second node: %d", got)
	}
	return b, &user{e: second, c: client, email: b.owner.email, id: b.owner.id}
}

func TestOfTwoPeopleOnTwoNodesOneGetsTheLock(t *testing.T) {
	b, elsewhere := twoBoardNodes(t)
	first, second := b.inOrder(
		func() <-chan answered { return b.editor.later("POST", b.path+"/lock", map[string]any{}) },
		func() <-chan answered { return elsewhere.later("POST", b.path+"/lock", map[string]any{}) })
	if first.status != http.StatusOK || second.status != http.StatusConflict {
		t.Fatalf("got %+v and %+v", first, second)
	}
	details := refusalDetails(t, "whiteboard_in_use", second.body)
	if holder, _ := details["holder"].(map[string]any); holder["id"] != b.editor.id {
		t.Errorf("the other is not told who has it: %v", details)
	}
	b.wantLocks(1)
}

// A save that waited for a takeover meets the lock as it became, and one that came first is in the
// session's version.
func TestATakeoverAndASaveFollowEachOther(t *testing.T) {
	b, elsewhere := twoBoardNodes(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	save := func(word string) func() <-chan answered {
		return func() <-chan answered {
			return b.editor.later("PUT", b.path+"/working", saveOf(token, drawingOf(word)))
		}
	}
	takeover := func() <-chan answered {
		return elsewhere.later("POST", b.path+"/lock", map[string]any{"takeover": true})
	}
	saved, taken := b.inOrder(save("third"), takeover)
	if saved.status != http.StatusOK || taken.status != http.StatusOK || !strings.Contains(taken.body, "third") {
		t.Fatalf("a save before the takeover: %+v %+v", saved, taken)
	}
	b.wantInVersion(2, "third")

	token = b.editor.ok("POST", b.path+"/lock", map[string]any{"takeover": true})["token"].(string)
	taken, saved = b.inOrder(takeover, save("late"))
	if taken.status != http.StatusOK || saved.status != http.StatusConflict {
		t.Fatalf("a save after the takeover: %+v %+v", taken, saved)
	}
	refusalDetails(t, "taken_over", saved.body)
	b.wantShown("third")
	b.wantVersions(2)
}

// A lease ends by the clock, not by when the transaction began: a renewal or a save that waited past
// its end is too late.
func TestARenewalAndASaveThatWaitedPastTheLeaseAreTooLate(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	for path, body := range map[string]map[string]any{"/lock": {"token": token}, "/working": saveOf(token, drawingOf("late"))} {
		tx, pid := b.holdPage()
		b.sql("UPDATE whiteboard_locks SET expires_at = clock_timestamp() + interval '2 seconds' WHERE page_id = $1", b.id)
		call := b.editor.later("PUT", b.path+path, body)
		b.blockedBy(pid)
		time.Sleep(2100 * time.Millisecond)
		commit(t, tx)
		got := <-call
		if got.status != http.StatusConflict {
			t.Fatalf("%s: got %+v", path, got)
		}
		refusalDetails(t, "lock_expired", got.body)
	}
	b.wantShown("first")
}

// The lease that ran out in the meantime is taken over by nobody but one new holder.
func TestALapsedLockIsTakenWithoutATakeover(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	b.lapse()
	session := b.owner.ok("POST", b.path+"/lock", map[string]any{})
	if session["version"] != float64(2) {
		t.Errorf("the session of the lapsed lock got no version: %v", session)
	}
	if b.auditActions("whiteboard.lock_taken_over") != 0 {
		t.Error("taking a free board counts as a takeover")
	}
}

// A release and the sweep make one version of a session together, whichever comes first.
func TestAReleaseAndTheSweepMakeOneVersion(t *testing.T) {
	for _, sweepFirst := range []bool{false, true} {
		b := newBoardSetup(t)
		token := b.take(b.editor)
		b.save(b.editor, token, "second")
		b.sql("UPDATE whiteboard_working SET session_started_at = now() - interval '31 minutes' WHERE page_id = $1", b.id)
		release := func() <-chan answered {
			return b.editor.later("DELETE", b.path+"/lock", map[string]any{"token": token})
		}
		sweep := func() <-chan answered {
			done := make(chan answered, 1)
			go func() {
				if err := b.app.Pages().SweepWhiteboards(context.Background()); err != nil {
					done <- answered{http.StatusInternalServerError, err.Error()}
					return
				}
				done <- answered{status: http.StatusOK}
			}()
			return done
		}
		first, second := release, sweep
		if sweepFirst {
			first, second = sweep, release
		}
		one, two := b.inOrder(first, second)
		if one.status != http.StatusOK || two.status != http.StatusOK {
			t.Fatalf("sweep first %v: %+v %+v", sweepFirst, one, two)
		}
		b.wantVersions(2)
		b.wantLocks(0)
	}
}
