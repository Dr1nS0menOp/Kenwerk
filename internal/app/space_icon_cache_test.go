// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"testing"
)

// The picture of a space is sent like a file: the browser keeps a copy but asks before each use, so
// the access rule runs on every view and a kept copy never outlives the right to see it (ARC-167).

// spaceWithAPicture is a space whose owner set a picture, a person who may see it, and its route.
func spaceWithAPicture(t *testing.T) (e *env, owner, viewer *user, space, path string) {
	t.Helper()
	e = newEnv(t)
	owner, _, viewer, space = e.team("ENG")
	path = "/api/v1/spaces/" + space + "/icon"
	resp, _ := e.do(owner.c, "POST", path, pngHeader, "Content-Type", "application/octet-stream")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("picture: %d", resp.StatusCode)
	}
	return e, owner, viewer, space, path
}

func TestASpacePictureIsKeptButAskedAboutBeforeEachUse(t *testing.T) {
	e, _, viewer, _, path := spaceWithAPicture(t)
	resp, body := e.do(viewer.c, "GET", path, "")
	etag := resp.Header.Get("ETag")
	if resp.StatusCode != http.StatusOK || body != pngHeader || etag == "" {
		t.Fatalf("%d %q %q", resp.StatusCode, body, etag)
	}
	if got := resp.Header.Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("cache: %q", got)
	}
	resp, body = e.do(viewer.c, "GET", path, "", "If-None-Match", etag)
	if resp.StatusCode != http.StatusNotModified || body != "" {
		t.Fatalf("a kept copy was not confirmed: %d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("Content-Security-Policy") == "" {
		t.Fatal("a 304 lost its policy")
	}
}

func TestASpacePictureAnswersNotModifiedButStillChecksAccess(t *testing.T) {
	e, _, viewer, space, path := spaceWithAPicture(t)
	resp, _ := e.do(viewer.c, "GET", path, "")
	etag := resp.Header.Get("ETag")
	e.sql("DELETE FROM space_grants WHERE space_id = $1 AND subject_id = $2", space, viewer.id)
	if resp, _ = e.do(viewer.c, "GET", path, "", "If-None-Match", etag); resp.StatusCode == http.StatusNotModified || resp.StatusCode == http.StatusOK {
		t.Fatalf("a kept copy got past the loss of access: %d", resp.StatusCode)
	}
}

func TestANewSpacePictureChangesItsTag(t *testing.T) {
	e, owner, viewer, _, path := spaceWithAPicture(t)
	first, _ := e.do(viewer.c, "GET", path, "")
	e.do(owner.c, "POST", path, pngHeader+"\x00\x01", "Content-Type", "application/octet-stream")
	resp, body := e.do(viewer.c, "GET", path, "", "If-None-Match", first.Header.Get("ETag"))
	if resp.StatusCode != http.StatusOK || body != pngHeader+"\x00\x01" {
		t.Fatalf("a replaced picture was taken for the old one: %d", resp.StatusCode)
	}
	if resp.Header.Get("ETag") == first.Header.Get("ETag") {
		t.Fatal("two pictures share one tag")
	}
}
