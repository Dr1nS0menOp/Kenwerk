// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// What the drawing screen of a whiteboard asks of the server (spec 128, wave WB3).

// savedAtOf gives the bytes of the time in an answer. The screen compares them and never reads them.
func savedAtOf(t *testing.T, out string) string {
	t.Helper()
	var answer struct {
		SavedAt json.RawMessage `json:"saved_at"`
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.SavedAt == nil {
		t.Fatalf("no saved_at in %s", out)
	}
	return string(answer.SavedAt)
}

// lapseAndTakeAgain is what happens to someone whose computer slept: the lease ran out, a version is
// made of the work, and the same person takes the lock again. It answers the token and the time.
func (b *boardSetup) lapseAndTakeAgain(u *user) (token, savedAt string) {
	b.t.Helper()
	b.lapse()
	b.sweep()
	out := u.want(http.StatusOK, "POST", b.path+"/lock", map[string]any{})
	var session struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(out), &session); err != nil {
		b.t.Fatal(err)
	}
	return session.Token, savedAtOf(b.t, out)
}

func TestWhoTakesTheLockAgainLearnsWhetherTheBoardChanged(t *testing.T) {
	b := newBoardSetup(t)
	first := b.editor.want(http.StatusOK, "POST", b.path+"/lock", map[string]any{})
	if got := savedAtOf(t, first); got != "null" {
		t.Fatalf("a board nobody saved was saved at %s", got)
	}
	token, _ := b.lapseAndTakeAgain(b.editor)

	mine := savedAtOf(t, b.editor.want(http.StatusOK, "PUT", b.path+"/working", saveOf(token, drawingOf("mine"))))
	token, again := b.lapseAndTakeAgain(b.editor)
	if again != mine {
		t.Fatalf("the lock says %s of the save that was answered with %s", again, mine)
	}
	b.release(b.editor, token)

	other := b.take(b.owner)
	theirs := savedAtOf(t, b.owner.want(http.StatusOK, "PUT", b.path+"/working", saveOf(other, drawingOf("theirs"))))
	token, again = b.lapseAndTakeAgain(b.editor)
	if again != theirs || again == mine {
		t.Fatalf("the lock says %s after a save of someone else at %s", again, theirs)
	}
	b.release(b.editor, token)

	b.owner.ok("POST", "/api/v1/pages/"+b.id+"/versions/1/restore", map[string]any{})
	if _, restored := b.lapseAndTakeAgain(b.editor); restored == theirs {
		t.Fatal("the lock does not tell that a version was restored")
	}
}

// The last save can wait for the scanner while readers still see the one before it. Who takes the lock
// again goes on from the last save, so its time is the one to compare.
func TestWhoTakesTheLockAgainHearsOfASaveThatWaitsForThePictureInIt(t *testing.T) {
	b := newScannedBoard(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "clean")
	waiting := savedAtOf(t, b.editor.want(http.StatusOK, "PUT", b.path+"/working", saveOf(token, pictureBoard("pictured", "a"))))
	if _, again := b.lapseAndTakeAgain(b.editor); again != waiting {
		t.Fatalf("the lock says %s of the save that was answered with %s", again, waiting)
	}
	if shown := savedAtOf(t, b.viewer.want(http.StatusOK, "GET", b.path, nil)); shown == waiting {
		t.Fatal("readers are told of a save they do not see")
	}
}

// A tab that is still open for one person sends nothing for the next who signs in on the same browser.
func TestATabOfAnotherPersonNeitherHoldsNorSavesAWhiteboard(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "before")
	save, err := json.Marshal(saveOf(token, drawingOf("after")))
	if err != nil {
		t.Fatal(err)
	}
	lock := `{"token":"` + token + `"}`
	calls := []struct{ method, path, body string }{
		{"POST", b.path + "/lock", `{}`},
		{"POST", b.path + "/lock", `{"takeover":true}`},
		{"PUT", b.path + "/lock", lock},
		{"PUT", b.path + "/working", string(save)},
		{"DELETE", b.path + "/lock", lock},
	}
	for _, call := range calls {
		resp, out := b.do(b.owner.c, call.method, call.path, call.body, personHeader, b.editor.id)
		if !isPersonChanged(resp, out) {
			t.Errorf("%s %s %s: %d %s", call.method, call.path, call.body, resp.StatusCode, out)
		}
	}
	// The first person still holds the board as it was, and their own tab goes on.
	if resp, out := b.do(b.editor.c, "PUT", b.path+"/lock", lock, personHeader, b.editor.id); resp.StatusCode != http.StatusOK {
		t.Fatalf("the lock of the first person: %d %s", resp.StatusCode, out)
	}
	b.wantShown("before")
}

func TestASpaceSaysWhetherItTakesWhiteboards(t *testing.T) {
	offered := func(u *user, space string) any {
		u.e.t.Helper()
		return u.ok("GET", "/api/v1/spaces/"+space, nil)["can"].(map[string]any)["page.whiteboard"]
	}
	e := newEnvWith(t, withDrawingService)
	owner, editor, viewer, space := e.team("ENG")
	if got := offered(editor, space); got != true {
		t.Errorf("where a page can be made: %v", got)
	}
	if got := offered(viewer, space); got != nil {
		t.Errorf("for someone who only reads: %v", got)
	}
	controlled, _ := owner.space("CTL")
	controlSpace(owner, controlled)
	if got := offered(owner, controlled); got != false {
		t.Errorf("in a controlled space: %v", got)
	}
	admin(e).want(http.StatusNoContent, "PUT", "/api/v1/admin/experimental", map[string]any{"on": []string{}})
	if got := offered(editor, space); got != false {
		t.Errorf("with the part off: %v", got)
	}

	bare := newEnv(t)
	_, editor, _, space = bare.team("ENG")
	if got := offered(editor, space); got != false {
		t.Errorf("without a drawing service: %v", got)
	}
}

func TestASpaceThatCanTakeWhiteboardsStaysWithinItsQueryBudget(t *testing.T) {
	b := newBoardSetup(t)
	budget := queryBudgets["the space with a drawing service"]
	if got := queriesOf(t, b.env, b.editor, "/api/v1/spaces/"+b.space); got != budget {
		t.Fatalf("it costs %d queries, its budget is %d", got, budget)
	}
}

func TestTheCapabilitiesSayWhetherWhiteboardsAreOn(t *testing.T) {
	// Without a drawing service, whose own capability says so.
	e := newEnv(t)
	root := admin(e)
	on := func() any { return root.ok("GET", "/api/v1/system/capabilities", nil)["whiteboards"] }
	if got := on(); got != true {
		t.Errorf("the part is on: %v", got)
	}
	root.want(http.StatusNoContent, "PUT", "/api/v1/admin/experimental", map[string]any{"on": []string{}})
	if got := on(); got != false {
		t.Errorf("the part is off: %v", got)
	}
}

func TestAWhiteboardReadAsAPageLeavesItsDrawingOut(t *testing.T) {
	b := newBoardSetup(t)
	page := b.viewer.ok("GET", "/api/v1/pages/"+b.id, nil)
	if _, has := page["document"]; has || page["kind"] != "whiteboard" {
		t.Fatalf("kind %v, with a document: %v", page["kind"], has)
	}
	text := b.owner.page(b.space, nil, "Words", "x")
	if page := b.viewer.ok("GET", "/api/v1/pages/"+text, nil); page["document"] == nil {
		t.Fatal("a page lost its document")
	}
}

func TestAReadingScreenOfAWhiteboardStaysWithinItsQueryBudget(t *testing.T) {
	b := newBoardSetup(t)
	b.save(b.editor, b.take(b.editor), "second")
	budget := queryBudgets["a whiteboard someone reads"]
	if got := queriesOf(t, b.env, b.viewer, b.path); got != budget {
		t.Fatalf("it costs %d queries, its budget is %d", got, budget)
	}
}

func TestAWhiteboardOpensWhenOnlyRenamesOfItAreLeftInHistory(t *testing.T) {
	b := newBoardSetup(t)
	b.owner.ok("PATCH", "/api/v1/pages/"+b.id, map[string]any{"title": "Better ideas"})
	admin(b.env).want(http.StatusNoContent, "DELETE", "/api/v1/admin/pages/"+b.id+"/versions/1", map[string]any{"reason": "a secret"})
	b.wantShown("first")
	board := b.viewer.ok("GET", b.path, nil)
	if board["title"] != "Better ideas" || board["saved_at"] == nil {
		t.Fatalf("the board is %v", board)
	}
}

func TestAReadingScreenSeesNobodyOnceTheLeaseRanOut(t *testing.T) {
	b := newBoardSetup(t)
	b.take(b.editor)
	if held, _ := b.viewer.ok("GET", b.path, nil)["lock"].(map[string]any); held == nil || held["holder"].(map[string]any)["id"] != b.editor.id {
		t.Fatalf("the board is held by %v", held)
	}
	b.lapse()
	if held := b.viewer.ok("GET", b.path, nil)["lock"]; held != nil {
		t.Fatalf("the board is still held by %v", held)
	}
}
