// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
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

// spaceWithAStoredPicture is spaceWithAPicture on a data folder the test knows, so it can reach the
// stored file.
func spaceWithAStoredPicture(t *testing.T) (e *env, owner, viewer *user, path, dataDir string) {
	t.Helper()
	dataDir = t.TempDir()
	e = newEnvWith(t, func(c *config.Config) { c.DataDir = dataDir })
	var space string
	owner, _, viewer, space = e.team("ENG")
	path = "/api/v1/spaces/" + space + "/icon"
	if resp, _ := e.do(owner.c, "POST", path, pngHeader, "Content-Type", "application/octet-stream"); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("picture: %d", resp.StatusCode)
	}
	return e, owner, viewer, path, dataDir
}

// A copy that is confirmed costs the access check and one row: the picture is not read again, so a 304
// is given even while the stored file cannot be read.
func TestAConfirmedSpacePictureIsNotReadAgain(t *testing.T) {
	e, _, viewer, path, dataDir := spaceWithAStoredPicture(t)
	resp, _ := e.do(viewer.c, "GET", path, "")
	etag := resp.Header.Get("ETag")
	sum := sha256.Sum256([]byte(pngHeader))
	if etag != `"`+hex.EncodeToString(sum[:])+`"` {
		t.Fatalf("the tag %s is not the hash of the picture", etag)
	}
	if err := os.RemoveAll(filepath.Join(dataDir, "objects", "space-icons")); err != nil {
		t.Fatal(err)
	}
	if resp, _ := e.do(viewer.c, "GET", path, "", "If-None-Match", etag); resp.StatusCode != http.StatusNotModified {
		t.Fatalf("a kept copy was read again to be confirmed: %d", resp.StatusCode)
	}
}

// A new picture is served only once its change is written: while the change waits for the space, the
// picture and its tag are the old ones, and a change that does not go through leaves them so.
func TestANewSpacePictureShowsOnlyOnceItIsWritten(t *testing.T) {
	e, owner, viewer, space, path := spaceWithAPicture(t)
	before, _ := e.do(viewer.c, "GET", path, "")
	tx, pid := e.holder()
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM spaces WHERE id = $1 FOR UPDATE`, space); err != nil {
		t.Fatal(err)
	}
	uploaded := inBackground(func() int {
		resp, _ := e.do(owner.c, "POST", path, pngHeader+"\x00\x02", "Content-Type", "application/octet-stream")
		return resp.StatusCode
	})
	e.blockedBy(pid)
	resp, body := e.do(viewer.c, "GET", path, "")
	if body != pngHeader || resp.Header.Get("ETag") != before.Header.Get("ETag") {
		t.Fatalf("a picture whose change is not written yet is served: %q %s", body, resp.Header.Get("ETag"))
	}
	if err := tx.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	awaitStatus(t, uploaded, "the new picture", http.StatusNoContent)
	if _, body := e.do(viewer.c, "GET", path, ""); body != pngHeader+"\x00\x02" {
		t.Fatalf("the new picture is not served once written: %q", body)
	}
}

// A picture that a release before stored, under the one key it kept for a space, is still served,
// with the hash of its bytes as its tag.
func TestASpacePictureOfAReleaseBeforeIsServedWithItsHash(t *testing.T) {
	e, _, viewer, path, dataDir := spaceWithAStoredPicture(t)
	space := e.scalar(`SELECT id::text FROM spaces WHERE icon_object <> ''`)
	legacy := filepath.Join(dataDir, "objects", "space-icons", space)
	if err := os.WriteFile(legacy, []byte(pngHeader+"\x00\x03"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.sql(`UPDATE spaces SET icon_object = 'space-icons/' || id::text WHERE id = $1`, space)
	resp, body := e.do(viewer.c, "GET", path, "")
	sum := sha256.Sum256([]byte(pngHeader + "\x00\x03"))
	if resp.StatusCode != http.StatusOK || body != pngHeader+"\x00\x03" || resp.Header.Get("ETag") != `"`+hex.EncodeToString(sum[:])+`"` {
		t.Fatalf("%d %q %s", resp.StatusCode, body, resp.Header.Get("ETag"))
	}
	if resp, _ := e.do(viewer.c, "GET", path, "", "If-None-Match", resp.Header.Get("ETag")); resp.StatusCode != http.StatusNotModified {
		t.Fatalf("a kept copy of a picture of a release before was not confirmed: %d", resp.StatusCode)
	}
}

// Every upload has a file of its own, and the file a new picture or the removal of the picture
// replaces is queued for removal.
func TestAReplacedSpacePictureIsQueuedForRemoval(t *testing.T) {
	e, owner, _, space, path := spaceWithAPicture(t)
	first := e.scalar(`SELECT icon_object FROM spaces WHERE id = $1`, space)
	e.do(owner.c, "POST", path, pngHeader, "Content-Type", "application/octet-stream")
	second := e.scalar(`SELECT icon_object FROM spaces WHERE id = $1`, space)
	if second == first {
		t.Fatal("a second upload of the same picture took the file of the first")
	}
	queued := `SELECT count(*) FROM storage_deletions WHERE object_key = $1`
	if e.count(queued, first) != 1 || e.count(queued, second) != 0 {
		t.Fatal("the replaced picture is not queued for removal, or the new one is")
	}
	if resp, _ := e.do(owner.c, "DELETE", path, ""); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("removal: %d", resp.StatusCode)
	}
	if e.count(queued, second) != 1 {
		t.Fatal("the picture of a space that went back to its letter is not queued for removal")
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
