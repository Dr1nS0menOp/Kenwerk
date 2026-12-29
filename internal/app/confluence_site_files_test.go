// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/kenwerk/kenwerk/internal/confluenceapi"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// The files of a space that was read from a site (spec 125, wave CI2b).

// downloadDoor answers the downloads of the invented site, which the real door takes from a host of
// the vendor that no test reaches. Every other call goes through.
type downloadDoor struct {
	next confluenceapi.Getter

	mu    sync.Mutex
	asked []string
	// answer says what a download of attachment att at version brings.
	answer func(att, version string) (int, io.ReadCloser)
	// direct says that the site answers itself, and does not send the download on to another host.
	direct bool
}

func (d *downloadDoor) Get(ctx context.Context, req outward.GetRequest) (*outward.Stream, error) {
	u, err := url.Parse(req.URL)
	if err != nil || !strings.HasSuffix(u.Path, "/download") {
		return d.next.Get(ctx, req)
	}
	parts := strings.Split(u.Path, "/")
	att, version := parts[len(parts)-2], u.Query().Get("version")
	d.mu.Lock()
	d.asked = append(d.asked, att+":"+version)
	answer := d.answer
	d.mu.Unlock()
	status, body := http.StatusOK, io.NopCloser(strings.NewReader("content of "+att+" at "+version))
	if answer != nil {
		status, body = answer(att, version)
	}
	return &outward.Stream{Status: status, Header: http.Header{}, Body: body, Redirected: !d.direct}, nil
}

func (d *downloadDoor) downloads() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.asked...)
}

func (e *env) downloads() *downloadDoor {
	door := &downloadDoor{}
	e.app.Exchange().WrapDoor(func(next confluenceapi.Getter) confluenceapi.Getter {
		door.next = next
		return door
	})
	return door
}

// twoFiles is the invented site with two files on the home page, the first at its second version.
func twoFiles(w http.ResponseWriter, r *http.Request) bool {
	file := func(id, title string, version int) string {
		return `{"id":"` + id + `","status":"current","title":"` + title + `","fileSize":23,"mediaType":"text/plain",
			"createdAt":"2024-03-01T10:00:00.000Z","version":{"number":` + strconv.Itoa(version) + `,"authorId":"acct-a"}}`
	}
	switch r.URL.Path {
	case "/wiki/api/v2/pages/9101/attachments":
		_, _ = w.Write([]byte(`{"results":[` + file("att9601", "notes.txt", 2) + `,` + file("att9602", "more.txt", 1) + `],"_links":{}}`))
	case "/wiki/api/v2/attachments/att9601/versions":
		_, _ = w.Write([]byte(`{"results":[{"number":2,"authorId":"acct-a"},{"number":1,"authorId":"acct-c"}],"_links":{}}`))
	default:
		return false
	}
	return true
}

const (
	stagedRows      = `SELECT count(*) FROM import_staged_files`
	attachmentsMade = `SELECT count(*) FROM attachments`
	versionsMade    = `SELECT count(*) FROM attachment_versions`
	queuedFiles     = `SELECT count(*) FROM storage_deletions WHERE object_key LIKE 'attachments/%'`
)

func TestTheFilesOfASpaceReadFromASiteComeAlong(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	d.setOverride(twoFiles)
	run := admin.writeRun(readRun(t, admin, d))
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, run["report"].(map[string]any), map[string]float64{"files": 2})
	// What stays behind is counted (D20): the first file has one version before its current one.
	if got := fmt.Sprint(run["report"].(map[string]any)["warnings"]); !strings.Contains(got, "1 older versions of files stay out") {
		t.Fatalf("warnings %s", got)
	}
	e.wantCounts(countCheck{"files", attachmentsMade, nil, 2}, countCheck{"their versions", versionsMade, nil, 2},
		countCheck{"staged rows left", stagedRows, nil, 0}, countCheck{"files of the space queued for removal", queuedFiles, nil, 0})
	// The current version of each, and nothing older: that is off until it is chosen.
	if got := strings.Join(door.downloads(), " "); got != "att9601:2 att9602:1" {
		t.Fatalf("downloaded %q", got)
	}
}

func TestOlderVersionsOfFilesComeAlongWhenChosen(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	d.setOverride(twoFiles)
	id := readRun(t, admin, d)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"older_file_versions": true})
	run := admin.writeRun(id)
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	e.wantCounts(countCheck{"files", attachmentsMade, nil, 2}, countCheck{"their versions", versionsMade, nil, 3},
		countCheck{"the versions of the first", `SELECT max(v.number) FROM attachment_versions v JOIN attachments a ON a.id = v.attachment_id
			WHERE a.filename = 'notes.txt'`, nil, 2})
	if got := strings.Join(door.downloads(), " "); got != "att9601:1 att9601:2 att9602:1" {
		t.Fatalf("downloaded %q", got)
	}
	// A reader gets the newest version, and the next upload of the name follows it.
	file := e.scalar(`SELECT id::text FROM attachments WHERE filename = 'notes.txt'`)
	wantContent := func(want string) {
		t.Helper()
		status, body := admin.do("GET", "/api/v1/attachments/"+file+"/content", nil)
		if status != http.StatusOK || body != want {
			t.Fatalf("%d %q, want %q", status, body, want)
		}
	}
	wantContent("content of att9601 at 2")
	if status, body := admin.uploadVersion(file, "notes.txt", "newer words"); status != http.StatusCreated {
		t.Fatalf("an upload after the import: %d %s", status, body)
	}
	wantContent("newer words")
}

func TestAFileThatCannotBeDownloadedStaysOutAndIsCounted(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	door.answer = func(att, _ string) (int, io.ReadCloser) {
		if att == "att9602" {
			return http.StatusNotFound, io.NopCloser(strings.NewReader(""))
		}
		return http.StatusOK, io.NopCloser(strings.NewReader("content of att9601 at 2"))
	}
	d.setOverride(twoFiles)
	run := admin.writeRun(readRun(t, admin, d))
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, siteOfReport(run), map[string]float64{"files_failed": 1})
	wantReport(t, run["report"].(map[string]any), map[string]float64{"files": 1})
	e.wantCounts(countCheck{"files", attachmentsMade, nil, 1}, countCheck{"staged rows left", stagedRows, nil, 0})
}

func TestAJobHandsOnBetweenTheFilesOfAPageAndDownloadsEachOnce(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	d.setOverride(twoFiles)
	id := readRun(t, admin, d)
	e.app.Exchange().SetHandOverAfter(time.Nanosecond)
	run := admin.writeRun(id)
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	if got := door.downloads(); len(got) != 2 {
		t.Fatalf("downloaded %v", got)
	}
	e.wantCounts(countCheck{"files", attachmentsMade, nil, 2})
}

// stoppedAfterFiles writes a run that is refused after the files of its first page were downloaded.
func stoppedAfterFiles(t *testing.T, e *env, admin *user, d *importSiteDouble) string {
	t.Helper()
	// The read lists the files, so both are there before it.
	d.setOverride(twoFiles)
	id := readRun(t, admin, d)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/wiki/api/v2/pages/9101/restriction-state" {
			w.WriteHeader(http.StatusUnauthorized)
			return true
		}
		return twoFiles(w, r)
	})
	if run := admin.writeRun(id); run["state"] != "failed" {
		t.Fatalf("%+v", run)
	}
	return id
}

func TestAWriteThatGoesOnUsesTheFilesItDownloadedBefore(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	id := stoppedAfterFiles(t, e, admin, d)
	e.wantCounts(countCheck{"staged and waiting", stagedRows + ` WHERE ready AND NOT consumed`, nil, 2})
	d.setOverride(twoFiles)
	if run := admin.writeRun(id); run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	if got := door.downloads(); len(got) != 2 {
		t.Fatalf("downloaded %v", got)
	}
	e.wantCounts(countCheck{"files", attachmentsMade, nil, 2})
}

func TestAWriteThatNeverGoesOnLeavesNothingInTheStorage(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	e.downloads()
	// The store that the objects of imports are in, which holds those of attachments too.
	var store storage.Store
	e.app.Exchange().WrapStore(func(s storage.Store) storage.Store {
		store = s
		return s
	})
	id := stoppedAfterFiles(t, e, admin, d)
	keys := []string{e.scalar(`SELECT min(object_key) FROM import_staged_files`), e.scalar(`SELECT max(object_key) FROM import_staged_files`)}
	for _, key := range keys {
		src, err := store.Open(context.Background(), key)
		if err != nil {
			t.Fatalf("%s is not stored: %v", key, err)
		}
		_ = src.Close()
	}
	// Within its day the run can go on, so what was downloaded stays.
	e.purge()
	e.wantCounts(countCheck{"staged rows", stagedRows, nil, 2})
	e.sql(`UPDATE import_runs SET finished_at = now() - interval '25 hours' WHERE id = $1`, id)
	e.purge()
	e.wantCounts(countCheck{"staged rows", stagedRows, nil, 0})
	e.sql(`UPDATE storage_deletions SET queued_at = now() - interval '7 hours'`)
	if _, err := e.app.Attachments().DrainDeletions(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if src, err := store.Open(context.Background(), key); err == nil {
			_ = src.Close()
			t.Fatalf("%s is still stored", key)
		}
	}
}

// endless is a download that never ends by itself: it gives a little every while.
type endless struct{ closed chan struct{} }

func (r endless) Read(p []byte) (int, error) {
	select {
	case <-r.closed:
		return 0, io.ErrClosedPipe
	case <-time.After(100 * time.Millisecond):
		return copy(p, "more "), nil
	}
}

func (r endless) Close() error { return nil }

func TestRemovingTheConnectionStopsADownloadThatGoesOnAndQueuesItsHalfFile(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	started := make(chan struct{})
	var once sync.Once
	closed := make(chan struct{})
	t.Cleanup(func() { close(closed) })
	door.answer = func(string, string) (int, io.ReadCloser) {
		once.Do(func() { close(started) })
		return http.StatusOK, endless{closed: closed}
	}
	d.setOverride(twoFiles)
	id := readRun(t, admin, d)
	admin.setToken(id)
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	done := make(chan error, 1)
	go func() { _, err := e.app.Jobs().RunOnce(context.Background()); done <- err }()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("no download began")
	}
	admin.want(http.StatusNoContent, "DELETE", "/api/v1/admin/confluence-connections/"+id, nil)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the download went on after the connection was removed")
	}
	e.wantCounts(countCheck{"staged rows", stagedRows, nil, 0}, countCheck{"queued removals", queuedFiles, nil, 1})
}

// stageRow puts a row of a download of the first file in the staged files, as a job before would have.
func (e *env) stageRow(run string, size int64, ready bool, attempts int) {
	e.sql(`INSERT INTO import_staged_files (run_id, source, object_key, size, ready, attempts) VALUES ($1, 'file:9601:2', 'attachments/before', $2, $3, $4)`,
		run, size, ready, attempts)
}

func TestTheFilesOfOneRunHaveALimit(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	d.setOverride(twoFiles)
	id := readRun(t, admin, d)
	e.sql(`INSERT INTO import_staged_files (run_id, source, object_key, size, ready) VALUES ($1, 'file:1:1', 'attachments/before', $2, true)`,
		id, int64(1)<<50)
	run := admin.writeRun(id)
	reason, _ := run["report"].(map[string]any)["reason"].(string)
	if run["state"] != "failed" || !strings.Contains(reason, "larger than an import takes") || len(door.downloads()) != 0 {
		t.Fatalf("%+v %v", run, door.downloads())
	}
}

func TestADownloadThatWasCutOffTwiceIsNotBegunAgain(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	d.setOverride(twoFiles)
	id := readRun(t, admin, d)
	e.stageRow(id, 0, false, 2)
	run := admin.writeRun(id)
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, siteOfReport(run), map[string]float64{"files_failed": 1})
	if got := strings.Join(door.downloads(), " "); got != "att9602:1" {
		t.Fatalf("downloaded %q", got)
	}
	// What the cut off download left is queued for removal with the end of the run.
	e.wantCounts(countCheck{"queued removals", queuedFiles, nil, 1})
}

// A site that lists files and gives none is found: the write stops, and does not go on to make pages
// without their files.
func TestAWriteStopsWhenTenFilesInARowBreakOff(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	door.answer = func(string, string) (int, io.ReadCloser) {
		return http.StatusOK, io.NopCloser(iotest.ErrReader(errors.New("cut off")))
	}
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/pages/9101/attachments" {
			return false
		}
		var files []string
		for i := range 12 {
			n := strconv.Itoa(9700 + i)
			files = append(files, `{"id":"att`+n+`","status":"current","title":"f`+n+`.txt","fileSize":5,"mediaType":"text/plain",
				"version":{"number":1,"authorId":"acct-a"}}`)
		}
		_, _ = w.Write([]byte(`{"results":[` + strings.Join(files, ",") + `],"_links":{}}`))
		return true
	})
	run := admin.writeRun(readRun(t, admin, d))
	if run["state"] != "failed" {
		t.Fatalf("%+v", run)
	}
	if got := door.downloads(); len(got) != 10 {
		t.Fatalf("downloaded %v", got)
	}
}
