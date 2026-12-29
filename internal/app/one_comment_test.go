// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/url"
	"reflect"
	"testing"
)

// listedComment finds a comment in the list of its page as u sees it, as a thread or as a reply.
func listedComment(u *user, page, id string) map[string]any {
	u.e.t.Helper()
	list := u.ok("GET", "/api/v1/pages/"+page+"/comments", nil)
	for _, part := range []string{"threads", "inline"} {
		for _, item := range list[part].([]any) {
			thread := item.(map[string]any)
			if thread["id"] == id {
				return thread
			}
			for _, r := range thread["replies"].([]any) {
				if reply := r.(map[string]any); reply["id"] == id {
					return reply
				}
			}
		}
	}
	u.e.t.Fatalf("comment %s is not in the list: %v", id, list)
	return nil
}

// Every route that answers one comment answers it as the list of the page does: what the caller
// may do with it, its replies, its reactions and the names in it.
func TestOneCommentIsAnsweredAsTheListAnswersIt(t *testing.T) {
	e := newEnv(t)
	owner, editor, viewer, space := e.team("ENG")
	page := owner.page(space, nil, "Plan", "x")
	path := "/api/v1/pages/" + page + "/comments"
	mentioning := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{
		map[string]any{"type": "text", "text": "Ask "}, map[string]any{"type": "mention", "attrs": map[string]any{"id": owner.id}}}}}}
	same := func(what string, u *user, got map[string]any) {
		t.Helper()
		if want := listedComment(u, page, got["id"].(string)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n answered %v\n listed   %v", what, got, want)
		}
	}

	thread := editor.ok("POST", path, map[string]any{"body": mentioning})
	if can := thread["can"].(map[string]any); can["edit"] != true || can["delete"] != true || can["resolve"] != true {
		t.Errorf("the writer of a comment may edit, delete and resolve it: %v", can)
	}
	same("a new thread", editor, thread)
	id := thread["id"].(string)

	reply := viewer.ok("POST", path, map[string]any{"body": para("A reply"), "parent_id": id})
	if can := reply["can"].(map[string]any); can["edit"] != true || can["resolve"] != false {
		t.Errorf("a reply is not resolved on its own: %v", can)
	}
	same("a reply", viewer, reply)

	owner.ok("PUT", "/api/v1/comments/"+id+"/reactions/"+url.PathEscape("👍"), nil)
	same("a thread its writer changed", editor, editor.ok("PATCH", "/api/v1/comments/"+id, map[string]any{"body": para("Changed")}))
	same("a thread an administrator of the space changed", owner, owner.ok("PATCH", "/api/v1/comments/"+id, map[string]any{"body": para("Again")}))

	quoted := viewer.ok("POST", path, map[string]any{"body": para("On the words"), "anchor": map[string]any{"kind": "text", "exact": "x"}})
	same("a thread on words of the page", viewer, quoted)
}
