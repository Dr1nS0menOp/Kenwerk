// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/kenwerk/kenwerk/internal/outward"
)

// What a write of a site does with answers that are not what a whole space gives (spec 125, D64,
// D71 and D72), and what every import does with blocked types and long names.

const noFile = `SELECT count(*) FROM attachments WHERE filename = $1`

// filesOfHome answers the list of files of the home page with these, each of size bytes.
func filesOfHome(size int, ids ...string) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/pages/9101/attachments" {
			return false
		}
		files := make([]string, len(ids))
		for i, id := range ids {
			files[i] = fmt.Sprintf(`{"id":%q,"status":"current","title":"%s.txt","fileSize":%d,"version":{"number":1,"authorId":"acct-a"}}`, id, id, size)
		}
		_, _ = w.Write([]byte(`{"results":[` + strings.Join(files, ",") + `],"_links":{}}`))
		return true
	}
}

func text(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }

func wantDoneWithFiles(t *testing.T, e *env, run map[string]any, made int, counted map[string]float64) {
	t.Helper()
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, siteOfReport(run), counted)
	e.wantCounts(countCheck{"files", attachmentsMade, nil, made}, countCheck{"staged rows left", stagedRows, nil, 0})
}

func TestAFileOverTheLimitThatDoesNotSayItsLengthStaysOut(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	door.answer = func(att, _ string) (int, io.ReadCloser) {
		if att == "att1" {
			// What the outward client gives once more came than it may; this door has no such client.
			return http.StatusOK, io.NopCloser(io.MultiReader(strings.NewReader("four"), iotest.ErrReader(outward.ErrBodyTooLarge)))
		}
		return http.StatusOK, text("four")
	}
	d.setOverride(filesOfHome(4, "att1", "att2"))
	run := admin.writeRun(readRun(t, admin, d))
	wantDoneWithFiles(t, e, run, 1, map[string]float64{"files_failed": 1})
}

func TestFilesTheSiteDoesNotHaveStayOutHoweverManyThereAre(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	door.answer = func(string, string) (int, io.ReadCloser) { return http.StatusNotFound, text("") }
	d.setOverride(filesOfHome(3, "att1", "att2", "att3", "att4", "att5", "att6", "att7"))
	run := admin.writeRun(readRun(t, admin, d))
	wantDoneWithFiles(t, e, run, 0, map[string]float64{"files_failed": 7})
}

// The site refuses a token without the scope with a 403, which the client stops at.
func TestFilesTheSiteRefusesStopTheWrite(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	door.direct = true
	door.answer = func(string, string) (int, io.ReadCloser) { return http.StatusForbidden, text("") }
	d.setOverride(filesOfHome(3, "att1", "att2", "att3", "att4", "att5", "att6", "att7", "att8", "att9", "att10", "att11", "att12"))
	run := admin.writeRun(readRun(t, admin, d))
	if run["state"] != "failed" || len(door.downloads()) >= 12 {
		t.Fatalf("%+v %v", run, door.downloads())
	}
}

func TestAFileThatIsNotAsLargeAsListedStaysOut(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	door.answer = func(att, _ string) (int, io.ReadCloser) {
		return http.StatusOK, text(map[string]string{"att1": "cut", "att2": "<html>error</html>", "att3": "as listed"}[att])
	}
	d.setOverride(filesOfHome(9, "att1", "att2", "att3"))
	run := admin.writeRun(readRun(t, admin, d))
	wantDoneWithFiles(t, e, run, 1, map[string]float64{"files_failed": 2})
}

const otherKey = "attachments/of-another-job"

// takenOver puts the key of another job on the row of the download that goes on, as that job would.
func (e *env) takenOver() {
	if _, err := e.app.Pool().Exec(context.Background(), `UPDATE import_staged_files SET object_key = $1 WHERE NOT ready`, otherKey); err != nil {
		e.t.Error(err)
	}
}

func TestADownloadThatAnotherJobTookOverIsNotMarkedAsDone(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	door.answer = func(string, string) (int, io.ReadCloser) {
		e.takenOver()
		return http.StatusOK, text("four")
	}
	d.setOverride(filesOfHome(4, "att1"))
	run := admin.writeRun(readRun(t, admin, d))
	if run["state"] != "running" {
		t.Fatalf("%+v", run)
	}
	e.wantCounts(countCheck{"the row of the other job", `SELECT count(*) FROM import_staged_files WHERE object_key = $1 AND NOT ready`, []any{otherKey}, 1},
		countCheck{"what was stored, queued", queuedFiles, nil, 1}, countCheck{"files", attachmentsMade, nil, 0})
}

func TestADownloadThatFailsDoesNotDropTheRowOfAnotherJob(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	// Asked while the second file is downloaded: the end of the run removes every row.
	kept := -1
	door.answer = func(att, _ string) (int, io.ReadCloser) {
		if att == "att2" {
			kept = e.count(`SELECT count(*) FROM import_staged_files WHERE object_key = $1`, otherKey)
			return http.StatusOK, text("four")
		}
		e.takenOver()
		return http.StatusOK, io.NopCloser(iotest.ErrReader(errors.New("cut off")))
	}
	d.setOverride(filesOfHome(4, "att1", "att2"))
	admin.writeRun(readRun(t, admin, d))
	if kept != 1 {
		t.Fatalf("%d rows of the other job are left", kept)
	}
}

// overdue is a download that brings nothing until the time of its job is up.
type overdue struct{ ctx context.Context }

func (o overdue) Read([]byte) (int, error) {
	<-o.ctx.Done()
	return 0, o.ctx.Err()
}

func (o overdue) Close() error { return nil }

func TestADownloadThatTheTimeOfAJobEndsKeepsItsCountOfTries(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	door := e.downloads()
	d.setOverride(filesOfHome(4, "att1"))
	id := readRun(t, admin, d)
	admin.setToken(id)
	admin.ok("POST", "/api/v1/imports/"+id+"/run", map[string]any{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	door.answer = func(string, string) (int, io.ReadCloser) { return http.StatusOK, overdue{ctx: ctx} }
	// The job ends with the error of its time, which is what this test is about.
	if _, err := e.app.Jobs().RunOnce(ctx); err != nil {
		t.Log(err)
	}
	if len(door.downloads()) != 1 {
		t.Fatalf("downloaded %v", door.downloads())
	}
	e.wantCounts(countCheck{"the row of the try", `SELECT count(*) FROM import_staged_files WHERE NOT ready AND attempts >= 1`, nil, 1})
}

func TestAWriteHandedOnKeepsWhoTheAccountsAreOutOfItsJobs(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	e.downloads()
	d.setOverride(twoFiles)
	id := readRun(t, admin, d)
	e.app.Exchange().SetHandOverAfter(time.Nanosecond)
	if run := admin.writeRun(id); run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	if n := e.count(`SELECT count(*) FROM jobs WHERE result::text LIKE '%"user_key"%'`); n != 0 {
		t.Fatalf("%d jobs keep who the accounts are in their result", n)
	}
}

func TestAVersionThatTheListGivesWithoutItsTextLeavesTheTextThatWasRead(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/pages/9101/versions" {
			return false
		}
		_, _ = w.Write([]byte(`{"results":[{"number":5,"authorId":"acct-a"},{"number":4,"authorId":"acct-a","page":{"id":"9101","title":"Home"}},
			{"number":2,"authorId":"acct-a","page":{"id":"9101","title":"Home","body":{}}}],"_links":{}}`))
		return true
	})
	run := admin.writeRun(id)
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, siteOfReport(run), map[string]float64{"versions_unread": 1, "changed_during": 0})
	e.wantCounts(countCheck{"the versions of the home page", versionsOfPage, []any{"Home"}, 1},
		countCheck{"the text that was read", `SELECT count(*) FROM page_versions v JOIN pages p ON p.id = v.page_id
			WHERE p.title = 'Home' AND v.document::text LIKE '%Welcome%'`, nil, 1})
}

func TestVersionsPastWhatAPageKeepsAreCounted(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/pages/9101/versions" {
			return false
		}
		versions := make([]string, 1005)
		for i := range versions {
			versions[i] = siteVersion(1005-i, "acct-a", "<p>v</p>")
		}
		_, _ = w.Write([]byte(`{"results":[` + strings.Join(versions, ",") + `],"_links":{}}`))
		return true
	})
	run := admin.writeRun(id)
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	wantReport(t, siteOfReport(run), map[string]float64{"over_limit": 5})
}

func TestTheListOfVersionsIsNotReadPastWhatAPageKeeps(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	var asked atomic.Int32
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/wiki/api/v2/pages/9101/versions" {
			return false
		}
		asked.Add(1)
		versions := make([]string, 1000)
		for i := range versions {
			versions[i] = siteVersion(1005-i, "acct-a", "<p>v</p>")
		}
		_, _ = w.Write([]byte(`{"results":[` + strings.Join(versions, ",") +
			`],"_links":{"next":"/wiki/api/v2/pages/9101/versions?cursor=more"}}`))
		return true
	})
	run := admin.writeRun(id)
	if run["state"] != "done" || asked.Load() != 1 {
		t.Fatalf("%d lists asked: %+v", asked.Load(), run)
	}
	wantReport(t, siteOfReport(run), map[string]float64{"over_limit": 5})
}

func TestRepliesPastWhatAPageKeepsAreCounted(t *testing.T) {
	_, admin, d, _ := importSiteEnv(t)
	id := readRun(t, admin, d)
	d.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/children") || !strings.Contains(r.URL.Path, "-comments/") {
			return false
		}
		var replies []string
		if r.URL.Path == "/wiki/api/v2/footer-comments/9501/children" {
			for i := range 1002 {
				replies = append(replies, `{"id":"`+strconv.Itoa(20000+i)+`","status":"current","version":{"number":1},"body":{"storage":{"value":"<p>r</p>"}}}`)
			}
		}
		_, _ = w.Write([]byte(`{"results":[` + strings.Join(replies, ",") + `],"_links":{}}`))
		return true
	})
	run := admin.writeRun(id)
	if run["state"] != "done" {
		t.Fatalf("%+v", run)
	}
	// The page holds its one comment and 999 replies.
	wantReport(t, siteOfReport(run), map[string]float64{"over_limit": 3})
}

// block sets the blocked file types, as the administrator who is here already.
func (u *user) blockTypes(types ...string) {
	u.e.t.Helper()
	settings := u.ok("GET", "/api/v1/admin/settings", nil)
	settings["blocked_file_types"] = types
	u.ok("PUT", "/api/v1/admin/settings", settings)
}

// warningText is the warnings of a run in one text.
func warningText(run map[string]any) string {
	return fmt.Sprint(run["report"].(map[string]any)["warnings"])
}

const oneBlocked = "1 files are of a type that is not allowed here"

func TestAFileOfABlockedTypeStaysOutOfAWriteFromASite(t *testing.T) {
	e, admin, d, _ := importSiteEnv(t)
	admin.blockTypes("exe")
	door := e.downloads()
	door.answer = func(att, _ string) (int, io.ReadCloser) {
		return http.StatusOK, text(map[string]string{"att1": "MZ program", "att2": "plain words"}[att])
	}
	d.setOverride(filesOfHome(0, "att1", "att2"))
	run := admin.writeRun(readRun(t, admin, d))
	wantDoneWithFiles(t, e, run, 1, map[string]float64{"files_blocked": 1, "files_failed": 0})
	if !strings.Contains(warningText(run), oneBlocked) {
		t.Fatal(warningText(run))
	}
}

// longName is a name of more than 255 bytes in characters of three each.
func longName(ending string) string { return strings.Repeat("\u65e5", 90) + ending }

// cutName is longName cut to what a file may be named: 83 characters and the ending.
func cutName(ending string) string { return strings.Repeat("\u65e5", (255-len(ending))/3) + ending }

func TestAConfluenceBackupCutsLongFileNamesAndLeavesBlockedTypesOut(t *testing.T) {
	e, admin := confluenceSetup(t)
	admin.blockTypes("exe")
	s := newSyntheticSpace()
	s.b.File(s.home, longName("-a.txt"), "key-1", []byte("one"))
	s.b.File(s.home, longName("-b.txt"), "key-1", []byte("two"))
	s.b.File(s.home, "tool.bin", "key-1", []byte("MZ program"))
	run := admin.confluenceRead(s.b)
	if !strings.Contains(warningText(run), oneBlocked) {
		t.Fatal(warningText(run))
	}
	id := run["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "SYNCOPY"})
	done := admin.carryOut(id)
	if done["state"] != "done" || !strings.Contains(warningText(done), oneBlocked) {
		t.Fatalf("%+v", done)
	}
	e.wantCounts(countCheck{"files", attachmentsMade, nil, 3},
		countCheck{"the first long name", noFile, []any{cutName(".txt")}, 1},
		countCheck{"the second, apart from it", `SELECT count(*) FROM attachments WHERE filename LIKE '%(2).txt'`, nil, 1},
		countCheck{"the program", noFile, []any{"tool.bin"}, 0})
}

func TestABundleCutsLongFileNamesAndLeavesBlockedTypesOut(t *testing.T) {
	e, admin, owner, space := bundleSetup(t)
	page := e.scalar(`SELECT page_id::text FROM attachments WHERE filename = 'a.txt'`)
	owner.upload(page, "b.log", "lines")
	e.sql(`UPDATE attachments SET filename = $1 WHERE filename = 'a.txt'`, longName(".txt"))
	data := bundleOf(t, owner, space)
	admin.blockTypes("log")
	status, got := admin.post("/api/v1/admin/bundles?filename=b.zip", data)
	if status != http.StatusAccepted {
		t.Fatalf("%d %v", status, got)
	}
	e.runJobs()
	id := got["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "COPY"})
	done := admin.carryOut(id)
	if done["state"] != "done" || !strings.Contains(warningText(done), oneBlocked) {
		t.Fatalf("%+v", done)
	}
	e.wantCounts(countCheck{"the cut name", noFile, []any{cutName(".txt")}, 1},
		countCheck{"the blocked file, only where it was", noFile, []any{"b.log"}, 1})
}
