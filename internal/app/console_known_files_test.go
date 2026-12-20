// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ageStoredFiles makes every stored file two days old, past the day the console waits before it
// calls a file unused.
func ageStoredFiles(t *testing.T, dataDir string) {
	t.Helper()
	old := time.Now().Add(-48 * time.Hour)
	root, err := os.OpenRoot(filepath.Join(dataDir, "objects"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return root.Chtimes(path, old, old)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The console never lists the picture of a space, the upload of an import that waits or a finished
// export as unused, so removing unused files never takes them, however old they are.
func TestTheConsoleNeverListsALiveSpacePictureOrImportUploadAsUnused(t *testing.T) {
	e, admin, dataDir := importsEnv(t)
	space, _ := admin.space("KEPT")
	if resp, _ := e.do(admin.c, "POST", "/api/v1/spaces/"+space+"/icon", pngHeader, "Content-Type", "application/octet-stream"); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("picture: %d", resp.StatusCode)
	}
	id := admin.startMarkdownRead(space, "a.md", []byte("# a"))
	e.runJobs()
	if run := admin.export(map[string]any{"space_id": space, "format": "html"}); run["state"] != "done" {
		t.Fatalf("export: %v", run)
	}
	ageStoredFiles(t, dataDir)
	for _, f := range admin.ok("GET", "/api/v1/admin/storage/unused", nil)["files"].([]any) {
		key := f.(map[string]any)["key"].(string)
		if strings.HasPrefix(key, "space-icons/") || strings.HasPrefix(key, "imports/") || strings.HasPrefix(key, "exports/") {
			t.Errorf("the console lists %s, which is in use, as unused", key)
		}
	}
	admin.ok("POST", "/api/v1/admin/storage/unused", nil)
	if !uploadExists(dataDir, id) {
		t.Fatal("removing unused files took the upload of an import that waits")
	}
}
