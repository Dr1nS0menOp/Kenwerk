// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Saves, versions and writes without a session of a whiteboard (spec 128, wave WB2).

// elementsOf is a call that adds one note for each text.
func elementsOf(texts ...string) map[string]any {
	var list []any
	for _, text := range texts {
		list = append(list, map[string]any{"kind": "note", "text": text})
	}
	return map[string]any{"elements": list}
}

// trashItem is the id of the one item in the trash of the space.
func (b *boardSetup) trashItem() string {
	b.t.Helper()
	items := b.owner.ok("GET", "/api/v1/spaces/"+b.space+"/trash", nil)["items"].([]any)
	if len(items) != 1 {
		b.t.Fatalf("the trash holds %v", items)
	}
	return items[0].(map[string]any)["id"].(string)
}

// onlyOwnerEdits takes the right to edit from everyone but the owner, in the transaction that holds
// the page: any other would wait for it.
func (b *boardSetup) onlyOwnerEdits(tx pgx.Tx) {
	b.t.Helper()
	if _, err := tx.Exec(context.Background(), `INSERT INTO page_restrictions (page_id, kind, subject_type, subject_id)
		VALUES ($1, 'edit', 'user', $2)`, b.id, b.owner.id); err != nil {
		b.t.Fatal(err)
	}
}

func TestOneSessionMakesOneVersionHoweverOftenItSaves(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	for _, word := range []string{"second", "third", "fourth"} {
		b.save(b.editor, token, word)
		b.wantShown(word)
	}
	b.wantVersions(1)
	before := b.viewer.ok("GET", b.path, nil)
	b.release(b.editor, token)
	b.wantVersions(2)
	b.wantInVersion(2, "fourth")
	after := b.viewer.ok("GET", b.path, nil)
	if before["saved_at"] != after["saved_at"] || after["saved_by"] != b.editor.id {
		t.Errorf("a version of the same save looks like a newer save: %v, then %v", before, after)
	}
	// The history of the page route and the board's own route agree, and search finds the new words.
	b.viewer.want(http.StatusOK, "GET", "/api/v1/pages/"+b.id+"/versions/2", nil)
	if out := b.viewer.want(http.StatusOK, "GET", "/api/v1/search?q=fourth", nil); !strings.Contains(out, "Ideas") {
		t.Errorf("the words of the version are not found: %s", out)
	}
	if n := b.count("SELECT count(*) FROM page_versions WHERE page_id = $1 AND number = 2 AND session_started_at < session_ended_at", b.id); n != 1 {
		t.Error("the version does not say when its session ran")
	}
	details := b.auditDetails("page.published")
	if !slices.ContainsFunc(details, func(d map[string]any) bool {
		return d["kind"] == "whiteboard" && d["session_started_at"] != nil && d["session_ended_at"] != nil
	}) {
		t.Errorf("the audit line of the version is %v", details)
	}
}

func TestASessionThatChangesNothingMakesNoVersion(t *testing.T) {
	b := newBoardSetup(t)
	b.release(b.editor, b.take(b.editor))
	b.wantVersions(1)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	b.save(b.editor, token, "first")
	b.release(b.editor, token)
	b.wantVersions(1)
	b.wantShown("first")
}

func TestTheSweepEndsASessionWhoseLeaseRanOut(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	b.sweep()
	b.wantVersions(1)
	b.wantLocks(1)
	b.lapse()
	b.sweep()
	b.sweep()
	b.wantVersions(2)
	b.wantLocks(0)
	if author, _ := b.wantInVersion(2, "second"); author != b.editor.id {
		t.Errorf("the version is by %s", author)
	}
}

func TestALongSessionMakesAVersionEveryHalfHourAndGoesOn(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	b.sql("UPDATE whiteboard_working SET session_started_at = now() - interval '29 minutes'")
	b.sweep()
	b.wantVersions(1)
	b.sql("UPDATE whiteboard_working SET session_started_at = now() - interval '31 minutes'")
	b.sweep()
	b.sweep()
	b.wantVersions(2)
	b.wantLocks(1)
	b.save(b.editor, token, "third")
	b.release(b.editor, token)
	b.wantVersions(3)
	b.wantInVersion(3, "third")
}

func TestTwentyWritesThroughTheAPIMakeOneVersion(t *testing.T) {
	b := newBoardSetup(t)
	for i := range 20 {
		added := b.editor.ok("POST", b.path+"/elements", elementsOf(fmt.Sprintf("note %d", i)))
		if ids := added["ids"].([]any); len(ids) != 1 || ids[0] == "" {
			t.Fatalf("the answer is %v", added)
		}
	}
	b.sweep()
	b.wantVersions(1)
	b.wantShown("note 19")
	b.sql("UPDATE whiteboard_working SET latest_saved_at = now() - interval '6 minutes'")
	b.sweep()
	b.sweep()
	b.wantVersions(2)
	author, people := b.wantInVersion(2, "note 0")
	if author != b.editor.id || !slices.Equal(people, []string{b.editor.id}) {
		t.Errorf("the version is by %s with %v", author, people)
	}
}

func TestAnAPIWriteIsRefusedWhileSomeoneEditsAndIsWhereTheNextEditorStarts(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	for method, call := range map[string]string{"POST": "/elements", "PUT": "/diagram"} {
		body := elementsOf("note")
		if method == "PUT" {
			body = map[string]any{"diagram": drawingOf("over")}
		}
		details := wantRefused(b.owner, http.StatusConflict, "whiteboard_in_use", method, b.path+call, body)
		if holder, _ := details["holder"].(map[string]any); holder["name"] != "Test editor@example.com" {
			t.Errorf("%s does not say who edits: %v", call, details)
		}
	}
	b.release(b.editor, token)
	b.viewer.want(http.StatusForbidden, "POST", b.path+"/elements", elementsOf("note"))
	b.viewer.want(http.StatusForbidden, "PUT", b.path+"/diagram", map[string]any{"diagram": drawingOf("over")})
	b.owner.want(http.StatusBadRequest, "POST", b.path+"/elements", map[string]any{"elements": []any{}})

	b.owner.ok("PUT", b.path+"/diagram", map[string]any{"diagram": drawingOf("replaced")})
	b.wantVersions(1)
	session := b.editor.ok("POST", b.path+"/lock", map[string]any{})
	if !strings.Contains(session["diagram"].(string), "replaced") || session["version"] != float64(2) {
		t.Fatalf("the series is not closed for the next editor: %v", session)
	}
	if author, _ := b.wantInVersion(2, "replaced"); author != b.owner.id {
		t.Errorf("the series is by %s", author)
	}
}

// A write without a session that waited for someone to take the lock is refused, or their screen
// would save over it.
func TestAnAPIWriteThatWaitedMeetsTheLock(t *testing.T) {
	b, elsewhere := twoBoardNodes(t)
	taken, written := b.inOrder(
		func() <-chan answered { return b.editor.later("POST", b.path+"/lock", map[string]any{}) },
		func() <-chan answered {
			return elsewhere.later("PUT", b.path+"/diagram", map[string]any{"diagram": drawingOf("over")})
		})
	if taken.status != http.StatusOK || written.status != http.StatusConflict {
		t.Fatalf("got %+v and %+v", taken, written)
	}
	refusalDetails(t, "whiteboard_in_use", written.body)
	b.wantShown("first")
}

// Writes of one person go into one version; those of another first make a version of what was there
// (D89), so nobody's work leaves the board without a trace.
func TestAWriteByAnotherPersonFirstMakesAVersion(t *testing.T) {
	b := newBoardSetup(t)
	b.editor.ok("POST", b.path+"/elements", elementsOf("mine"))
	b.editor.ok("PUT", b.path+"/diagram", map[string]any{"diagram": drawingOf("mine too")})
	b.wantVersions(1)
	b.owner.ok("PUT", b.path+"/diagram", map[string]any{"diagram": drawingOf("theirs")})
	b.wantVersions(2)
	if author, people := b.wantInVersion(2, "mine too"); author != b.editor.id || !slices.Equal(people, []string{b.editor.id}) {
		t.Errorf("version 2 is by %s with %v", author, people)
	}
	b.wantShown("theirs")
	b.editor.ok("POST", b.path+"/elements", elementsOf("again"))
	b.wantVersions(3)
	if author, _ := b.wantInVersion(3, "theirs"); author != b.owner.id {
		t.Errorf("version 3 is by %s", author)
	}
	b.wantShown("theirs")
	b.wantShown("again")
}

// Elements reach a board whose last editor went away without letting go, and that session gets its
// version first.
func TestElementsAreAddedAfterASessionWhoseLeaseRanOut(t *testing.T) {
	b := newBoardSetup(t)
	b.save(b.editor, b.take(b.editor), "second")
	b.lapse()
	b.owner.ok("POST", b.path+"/elements", elementsOf("added"))
	b.wantLocks(0)
	b.wantVersions(2)
	b.wantInVersion(2, "second")
	b.wantShown("second")
	b.wantShown("added")
}

// A read that began before a session ended never gives the drawing from before that session.
func TestAReadThatMeetsTheEndOfASessionGivesTheLatestDrawing(t *testing.T) {
	b := newBoardSetup(t)
	b.save(b.editor, b.take(b.editor), "second")
	tx, pid := b.holder()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// The end of the session, written out, so that the read stands still in the middle of it.
	exec("LOCK TABLE page_versions IN ACCESS EXCLUSIVE MODE")
	call := b.viewer.later("GET", b.path+"/diagram", nil)
	b.blockedBy(pid)
	exec(`INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id, summary)
		SELECT gen_random_uuid(), origin_instance_id, page_id, 2, title, replace(document::text, 'first', 'second')::jsonb, schema_version, $2, ''
		FROM page_versions WHERE page_id = $1`, b.id, b.editor.id)
	exec("UPDATE pages SET current_version = 2 WHERE id = $1", b.id)
	exec("UPDATE whiteboard_working SET changed = false, latest_drawing = '' WHERE page_id = $1", b.id)
	commit(t, tx)
	if got := <-call; got.status != http.StatusOK || !strings.Contains(got.body, `value="second"`) {
		t.Fatalf("got %+v", got)
	}
}

// The saves of a session carry a rising number, so one that was held up on its way never replaces a
// newer one.
func TestAnOlderSaveNeverReplacesANewerOne(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	save := func(number int, word string) map[string]any {
		return map[string]any{"token": token, "number": number, "diagram": drawingOf(word)}
	}
	newer, older := b.inOrder(
		func() <-chan answered { return b.editor.later("PUT", b.path+"/working", save(2, "newer")) },
		func() <-chan answered { return b.editor.later("PUT", b.path+"/working", save(1, "older")) })
	if newer.status != http.StatusOK || older.status != http.StatusConflict {
		t.Fatalf("got %+v and %+v", newer, older)
	}
	refusalDetails(t, "save_outdated", older.body)
	b.wantShown("newer")
	// The same number again: the answer tells whose number is the last.
	details := wantRefused(b.editor, http.StatusConflict, "save_outdated", "PUT", b.path+"/working", save(2, "twice"))
	if details["last_number"] != float64(2) {
		t.Errorf("the refusal says %v", details)
	}
	b.editor.want(http.StatusBadRequest, "PUT", b.path+"/working", map[string]any{"token": token, "diagram": drawingOf("bare")})
	b.wantShown("newer")
	b.release(b.editor, token)
	token = b.take(b.editor)
	b.editor.ok("PUT", b.path+"/working", save(1, "next session"))
	b.wantShown("next session")
}

// Two calls that add to the same board both stay: the second starts again from the first.
func TestTwoCallsThatAddElementsBothStay(t *testing.T) {
	b, elsewhere := twoBoardNodes(t)
	add := func(u *user, text string) func() <-chan answered {
		return func() <-chan answered { return u.later("POST", b.path+"/elements", elementsOf(text)) }
	}
	one, two := b.inOrder(add(b.editor, "from here"), add(elsewhere, "from there"))
	if one.status != http.StatusOK || two.status != http.StatusOK {
		t.Fatalf("got %+v and %+v", one, two)
	}
	b.wantShown("from here")
	b.wantShown("from there")
	b.wantShown("first")
}

// A restore waits for nobody to edit, the caller included, and keeps what was not in a version yet.
func TestARestoreIsRefusedUnderTheLockAndKeepsWhatWasUnsaved(t *testing.T) {
	b := newBoardSetup(t)
	restore := "/api/v1/pages/" + b.id + "/versions/1/restore"
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	wantRefused(b.owner, http.StatusConflict, "whiteboard_in_use", "POST", restore, map[string]any{})
	wantRefused(b.editor, http.StatusConflict, "whiteboard_in_use", "POST", restore, map[string]any{})
	b.wantShown("second")

	b.lapse()
	b.viewer.want(http.StatusForbidden, "POST", restore, map[string]any{})
	b.owner.ok("POST", restore, map[string]any{})
	b.wantVersions(3)
	b.wantInVersion(2, "second")
	b.wantInVersion(3, "first")
	b.wantShown("first")
	if saved := b.viewer.ok("GET", b.path, nil); saved["saved_by"] != b.owner.id {
		t.Errorf("a reader is not told of the restore: %v", saved)
	}
	wantRefused(b.editor, http.StatusConflict, "lock_expired", "PUT", b.path+"/working", saveOf(token, drawingOf("late")))
	b.owner.want(http.StatusNotFound, "POST", "/api/v1/pages/"+b.id+"/versions/9/restore", map[string]any{})
}

// A restore that waited meets a lock taken meanwhile, and a version removed meanwhile.
func TestARestoreThatWaitedMeetsWhatChanged(t *testing.T) {
	b, elsewhere := twoBoardNodes(t)
	restore := func() <-chan answered {
		return elsewhere.later("POST", "/api/v1/pages/"+b.id+"/versions/1/restore", map[string]any{})
	}
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	b.release(b.editor, token)
	taken, restored := b.inOrder(func() <-chan answered { return b.editor.later("POST", b.path+"/lock", map[string]any{}) }, restore)
	if taken.status != http.StatusOK || restored.status != http.StatusConflict {
		t.Fatalf("got %+v and %+v", taken, restored)
	}
	refusalDetails(t, "whiteboard_in_use", restored.body)
	b.lapse()

	tx, pid := b.holdPage()
	call := b.editor.later("POST", "/api/v1/pages/"+b.id+"/versions/1/restore", map[string]any{})
	b.blockedBy(pid)
	b.onlyOwnerEdits(tx)
	commit(t, tx)
	if got := <-call; got.status != http.StatusForbidden {
		t.Fatalf("a restore after the right went: %+v", got)
	}

	root := admin(b.env)
	removed, restored := b.inOrder(func() <-chan answered {
		return root.later("DELETE", "/api/v1/admin/pages/"+b.id+"/versions/1", map[string]any{"reason": "a secret"})
	}, restore)
	if removed.status/100 != 2 || restored.status != http.StatusNotFound {
		t.Fatalf("got %+v and %+v", removed, restored)
	}
	b.wantShown("second")
}

// A save that waited while the board went to the trash changes nothing, and nothing brings the
// board back but a person.
func TestASaveAndTheSweepLeaveABoardInTheTrash(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	trashed, saved := b.inOrder(
		func() <-chan answered { return b.owner.later("DELETE", "/api/v1/pages/"+b.id, nil) },
		func() <-chan answered {
			return b.editor.later("PUT", b.path+"/working", saveOf(token, drawingOf("late")))
		})
	if trashed.status/100 != 2 || saved.status != http.StatusNotFound {
		t.Fatalf("got %+v and %+v", trashed, saved)
	}
	b.lapse()
	b.sweep()
	b.sweep()
	b.wantLocks(0)
	b.wantVersions(1)
	if b.count("SELECT count(*) FROM pages WHERE id = $1 AND status = 'trashed'", b.id) != 1 {
		t.Fatal("the board came back from the trash")
	}
	b.owner.ok("POST", "/api/v1/trash/"+b.trashItem()+"/restore", nil)
	b.wantShown("second")
	b.sql("UPDATE whiteboard_working SET latest_saved_at = now() - interval '6 minutes'")
	b.sweep()
	b.wantVersions(2)
}

func TestTheSweepLeavesAnArchivedBoardAsItIs(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	b.owner.ok("POST", "/api/v1/pages/"+b.id+"/archive", map[string]any{})
	b.lapse()
	b.sweep()
	b.wantLocks(0)
	b.wantVersions(1)
	if b.count("SELECT count(*) FROM pages WHERE id = $1 AND archived_at IS NOT NULL", b.id) != 1 {
		t.Fatal("the board left the archive")
	}
}

// A save that waited for a move follows the rights of the space the board came to.
func TestASaveThatWaitedForAMoveFollowsTheNewSpace(t *testing.T) {
	b := newBoardSetup(t)
	other, _ := b.owner.space("OTH")
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	moved, saved := b.inOrder(
		func() <-chan answered {
			return b.owner.later("POST", "/api/v1/pages/"+b.id+"/move", map[string]any{"space_id": other})
		},
		func() <-chan answered {
			return b.editor.later("PUT", b.path+"/working", saveOf(token, drawingOf("late")))
		})
	if moved.status/100 != 2 || saved.status != http.StatusNotFound {
		t.Fatalf("got %+v and %+v", moved, saved)
	}
	b.wantLocks(0)
	b.wantInVersion(2, "second")
}

// A right that went while the save waited for the page counts, and ends the session (D76).
func TestASaveThatWaitedForALostRightIsRefusedAndEndsTheSession(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	tx, pid := b.holdPage()
	call := b.editor.later("PUT", b.path+"/working", saveOf(token, drawingOf("late")))
	b.blockedBy(pid)
	b.onlyOwnerEdits(tx)
	commit(t, tx)
	if got := <-call; got.status != http.StatusForbidden {
		t.Fatalf("got %+v", got)
	}
	b.wantLocks(0)
	b.wantInVersion(2, "second")
	b.wantShown("second")
}

// The same for whoever takes the lock: what was asked before the wait does not count.
func TestATakeoverThatWaitedForALostRightIsRefused(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.owner)
	tx, pid := b.holdPage()
	call := b.editor.later("POST", b.path+"/lock", map[string]any{"takeover": true})
	b.blockedBy(pid)
	b.onlyOwnerEdits(tx)
	commit(t, tx)
	if got := <-call; got.status != http.StatusForbidden {
		t.Fatalf("got %+v", got)
	}
	b.save(b.owner, token, "second")
}

func TestARenameDuringASessionKeepsItsSaves(t *testing.T) {
	b := newBoardSetup(t)
	token := b.take(b.editor)
	b.save(b.editor, token, "second")
	b.owner.ok("PATCH", "/api/v1/pages/"+b.id, map[string]any{"title": "Plans"})
	b.wantShown("second")
	if info := b.viewer.ok("GET", b.path, nil); info["saved_by"] != b.editor.id || info["title"] != "Plans" {
		t.Errorf("the board is told as %v", info)
	}
	b.save(b.editor, token, "third")
	b.release(b.editor, token)
	b.wantVersions(3)
	b.wantInVersion(3, "third")
	if b.count("SELECT count(*) FROM page_versions WHERE page_id = $1 AND number = 3 AND title = 'Plans'", b.id) != 1 {
		t.Error("the version of the session lost the new title")
	}
}

func TestACopyOfABoardIsWhatReadersSee(t *testing.T) {
	b := newBoardSetup(t)
	b.save(b.editor, b.take(b.editor), "second")
	copied := b.owner.ok("POST", "/api/v1/pages/"+b.id+"/copy", map[string]any{})["id"].(string)
	if out := b.viewer.want(http.StatusOK, "GET", "/api/v1/whiteboards/"+copied+"/diagram", nil); !strings.Contains(out, "second") {
		t.Errorf("the copy holds %s", out)
	}
	if info := b.viewer.ok("GET", "/api/v1/whiteboards/"+copied, nil); info["lock"] != nil {
		t.Errorf("the copy came with the lock: %v", info)
	}
}

// A board whose sweep fails waits, so it holds up no other board.
func TestABoardWhoseSweepFailsHoldsUpNoOther(t *testing.T) {
	b := newBoardSetup(t)
	b.save(b.editor, b.take(b.editor), "second")
	b.lapse()
	broken := b.id
	b.addBoard()
	b.save(b.editor, b.take(b.editor), "second")
	b.lapse()
	b.sql(`UPDATE whiteboard_working SET latest_waits_for = '[{"picture": 7}]' WHERE page_id = $1`, broken)
	if err := b.app.Pages().SweepWhiteboards(t.Context()); err == nil {
		t.Fatal("the sweep keeps its failure to itself")
	}
	b.wantVersions(2)
	if b.count("SELECT count(*) FROM whiteboard_working WHERE page_id = $1 AND retry_at > now()", broken) != 1 {
		t.Error("the board that failed does not wait")
	}
	b.sweep()
}
