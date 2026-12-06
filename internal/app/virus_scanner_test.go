// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/virusscan/virusscantest"
)

const scannerPart = "virus_scanner"

// withScanner configures a scanner at address, as KENWERK_VIRUS_SCANNER_URL does, with the
// limits of one file at their defaults.
func withScanner(address string) func(*config.Config) {
	return func(c *config.Config) {
		c.VirusScannerURL, c.VirusScannerTimeout = address, 5*time.Second
		c.VirusScannerMaxFileMiB, c.VirusScannerMaxScanMiB = 100, 400
	}
}

// setScanning turns the experimental part on or off, as an administrator does in the console.
func setScanning(admin *user, on bool) {
	admin.e.t.Helper()
	var parts []string
	for _, part := range admin.ok("GET", "/api/v1/admin/experimental", nil)["on"].([]any) {
		if part != scannerPart {
			parts = append(parts, part.(string))
		}
	}
	if on {
		parts = append(parts, scannerPart)
	}
	admin.want(204, "PUT", "/api/v1/admin/experimental", map[string]any{"on": parts})
}

// scannerSetup is an installation whose files wait for the scanner at address, with an
// administrator, an owner of a space and a page of it.
type scannerSetup struct {
	*env
	admin, owner *user
	space, page  string
}

func newScannerSetup(t *testing.T, change func(*config.Config)) *scannerSetup {
	t.Helper()
	e := newEnvWith(t, change)
	s := &scannerSetup{env: e, admin: admin(e), owner: e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)}
	s.space, _ = s.owner.space("ENG")
	s.page = s.owner.page(s.space, nil, "Report", "words")
	setScanning(s.admin, true)
	return s
}

func (s *scannerSetup) scan() {
	s.t.Helper()
	s.runTask("scan-files")
}

// contentOf is the address of the current version of a file.
func contentOf(file string) string { return "/api/v1/attachments/" + file + "/content" }

// uploadedID reads the id of the file an upload answered with.
func uploadedID(t *testing.T, body string) string {
	t.Helper()
	found := regexp.MustCompile(`"id":"([^"]+)"`).FindStringSubmatch(body)
	if found == nil {
		t.Fatalf("no file in %s", body)
	}
	return found[1]
}

// wantServed fails unless u gets content at path.
func wantServed(e *env, u *user, path, content string) {
	e.t.Helper()
	if resp, body := e.do(u.c, "GET", path, ""); resp.StatusCode != 200 || body != content {
		e.t.Fatalf("%s: %d %s, want %q", path, resp.StatusCode, body, content)
	}
}

// wantHeldBack fails unless u is refused path as not found, with code when it is not empty, and
// the answer holds nothing of the file.
func wantHeldBack(e *env, u *user, path, code string) {
	e.t.Helper()
	resp, body := e.do(u.c, "GET", path, "")
	if resp.StatusCode != 404 || strings.Contains(body, "EICAR") || (code != "" && errorCode(e.t, body) != code) {
		e.t.Fatalf("%s was served while in quarantine: %d %s", path, resp.StatusCode, body)
	}
}

// heldFiles is the list of files in quarantine of the administration.
func (s *scannerSetup) heldFiles() []map[string]any {
	s.t.Helper()
	var out []map[string]any
	for _, f := range s.admin.ok("GET", "/api/v1/admin/virus-scanner", nil)["files"].([]any) {
		out = append(out, f.(map[string]any))
	}
	return out
}

// wantAttention fails unless the attention list of the administration holds kind, or does not.
func (s *scannerSetup) wantAttention(kind string, held bool) {
	s.t.Helper()
	if out := s.admin.want(200, "GET", "/api/v1/admin/attention", nil); strings.Contains(out, `"`+kind+`"`) != held {
		s.t.Fatalf("attention %s should be %v: %s", kind, held, out)
	}
}

// quarantineOf is the quarantine field of a file in the list of its page.
func quarantineOf(u *user, page, file string) any {
	u.e.t.Helper()
	return rowsOf(u, page)[file]["quarantine"]
}

func TestAScannerThatIsDownKeepsTheFileInQuarantineAndTriesAgain(t *testing.T) {
	s := newScannerSetup(t, withScanner(virusscantest.Down(t)))
	file := s.owner.file(s.page, "plan.txt", "clean words")
	s.scan()

	wantHeldBack(s.env, s.owner, contentOf(file), "file_being_scanned")
	held := s.heldFiles()
	if len(held) != 1 || held[0]["state"] != "pending" || held[0]["attempts"] != float64(1) || held[0]["problem"] != attachments.ProblemUnreachable {
		t.Fatalf("%+v", held)
	}
	if strings.Contains(s.admin.want(200, "GET", "/api/v1/admin/virus-scanner", nil), "127.0.0.1") {
		t.Fatal("the address of the scanner must never be shown")
	}
	// The next try waits: running again at once does not ask the scanner again.
	s.scan()
	if got := s.heldFiles()[0]["attempts"]; got != float64(1) {
		t.Fatalf("tried again before its time: %v", got)
	}
	// What the capabilities say does not depend on whether the scanner answers.
	if got := s.owner.ok("GET", "/api/v1/system/capabilities", nil); got["virus_scanner"] != true {
		t.Fatalf("%v", got)
	}
}

func TestAScannerThatIsDownIsNamedAndAFileThatWaitsLongNeedsAttention(t *testing.T) {
	s := newScannerSetup(t, withScanner(virusscantest.Down(t)))
	s.owner.file(s.page, "plan.txt", "clean words")
	s.scan()
	s.runTask("check-helpers")
	if view := s.admin.ok("GET", "/api/v1/admin/virus-scanner", nil); view["answering"] != false || view["configured"] != true {
		t.Fatalf("%+v", view)
	}
	s.wantAttention("helpers_down", true)
	s.wantAttention("files_waiting", false)
	s.sql("UPDATE file_quarantine SET queued_at = now() - interval '1 hour'")
	s.wantAttention("files_waiting", true)
}

func TestAScannerThatGivesNoVerdictKeepsTheFileUntilOneDoes(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	clamd.Answer(func([]byte) string { return "INSTREAM size limit exceeded. ERROR" })
	s := newScannerSetup(t, withScanner(clamd.Address))
	file := s.owner.file(s.page, "plan.txt", "clean words")
	s.scan()
	wantHeldBack(s.env, s.owner, contentOf(file), "file_being_scanned")
	clamd.Answer(nil)
	s.sql("UPDATE file_quarantine SET next_try_at = now()")
	s.scan()
	wantServed(s.env, s.owner, contentOf(file), "clean words")
}

func TestWithoutAScannerConfiguredFilesWait(t *testing.T) {
	s := newScannerSetup(t, func(*config.Config) {})
	file := s.owner.file(s.page, "plan.txt", "clean words")
	s.scan()
	wantHeldBack(s.env, s.owner, contentOf(file), "file_being_scanned")
	view := s.admin.ok("GET", "/api/v1/admin/virus-scanner", nil)
	if view["configured"] != false || view["counts"].(map[string]any)["pending"] != float64(1) {
		t.Fatalf("%+v", view)
	}
}

func TestEICARIsRejectedAndNeverServed(t *testing.T) {
	s := newScannerSetup(t, withScanner(virusscantest.NewClamd(t).Address))
	file := s.owner.file(s.page, "invoice.pdf", string(virusscantest.EICAR()))
	s.scan()

	wantHeldBack(s.env, s.owner, contentOf(file), "file_rejected")
	for _, path := range []string{"/api/v1/attachments/" + file + "/versions/1/content",
		"/api/v1/attachments/" + file + "/preview.pdf", "/api/v1/pages/" + s.page + "/attachments.zip"} {
		wantHeldBack(s.env, s.owner, path, "")
	}
	if got := quarantineOf(s.owner, s.page, "invoice.pdf"); got != "rejected" {
		t.Fatalf("the list must say so: %v", got)
	}
	facts := s.owner.ok("POST", "/api/v1/attachments/lookup", map[string]any{"ids": []string{file}})["files"].([]any)
	if len(facts) != 1 || facts[0].(map[string]any)["quarantine"] != "rejected" {
		t.Fatalf("the tile in a page must say so: %v", facts)
	}
	held := s.heldFiles()[0]
	if held["state"] != "rejected" || held["finding"] != virusscantest.EICARFinding || held["filename"] != "invoice.pdf" {
		t.Fatalf("%+v", held)
	}
	if s.auditActions("attachment.scan_rejected") != 1 || s.outboxCount("attachment.scan_rejected") != 1 {
		t.Fatal("a rejection is audited and announced")
	}
	s.wantAttention("files_rejected", true)
}

func TestARejectedFileStaysRejectedWhenScannedAgainOrTurnedOff(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	s := newScannerSetup(t, withScanner(clamd.Address))
	file := s.owner.file(s.page, "invoice.pdf", string(virusscantest.EICAR()))
	s.scan()

	// Scanning it again asks the scanner, which decides again: nothing else lets it out.
	s.admin.want(204, "POST", "/api/v1/admin/virus-scanner/files/"+s.heldFiles()[0]["id"].(string)+"/scan", nil)
	if s.auditActions("attachment.scan_requested") != 1 {
		t.Fatal("asking again is audited")
	}
	s.scan()
	wantHeldBack(s.env, s.owner, contentOf(file), "file_rejected")
	if len(clamd.Scanned()) != 2 {
		t.Fatalf("the scanner was asked %d times", len(clamd.Scanned()))
	}
	// Turning the part off releases what waits, never what was rejected.
	setScanning(s.admin, false)
	s.scan()
	wantHeldBack(s.env, s.owner, contentOf(file), "file_rejected")
}

func TestACleanFileIsReleasedAfterItsScan(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	s := newScannerSetup(t, withScanner(clamd.Address))
	status, body := s.owner.upload(s.page, "plan.txt", "clean words")
	if status != 201 || !strings.Contains(body, `"quarantine":"pending"`) {
		t.Fatalf("the upload must say that the file waits: %d %s", status, body)
	}
	file := uploadedID(t, body)
	wantHeldBack(s.env, s.owner, contentOf(file), "file_being_scanned")
	if got := quarantineOf(s.owner, s.page, "plan.txt"); got != "pending" {
		t.Fatalf("%v", got)
	}

	s.scan()
	wantServed(s.env, s.owner, contentOf(file), "clean words")
	if got := quarantineOf(s.owner, s.page, "plan.txt"); got != nil {
		t.Fatalf("a released file has no state: %v", got)
	}
	if s.auditActions("attachment.scan_passed") != 1 || len(clamd.Scanned()) != 1 || string(clamd.Scanned()[0]) != "clean words" {
		t.Fatal("the scanner gets the file, and the pass is audited")
	}
}

func TestANewVersionWaitsWhileTheOneBeforeStillOpens(t *testing.T) {
	s := newScannerSetup(t, withScanner(virusscantest.NewClamd(t).Address))
	file := s.owner.file(s.page, "plan.txt", "clean words")
	s.scan()
	if status, _ := s.owner.newVersion(file, "plan.txt", "newer words"); status != 201 {
		t.Fatalf("%d", status)
	}
	wantHeldBack(s.env, s.owner, contentOf(file), "file_being_scanned")
	wantServed(s.env, s.owner, "/api/v1/attachments/"+file+"/versions/1/content", "clean words")
	s.scan()
	wantServed(s.env, s.owner, contentOf(file), "newer words")
}

// quarantineSite is a page with an image and EICAR in quarantine, public links allowed.
type quarantineSite struct {
	*scannerSetup
	site *siteEnv
}

func newQuarantineSite(t *testing.T) *quarantineSite {
	t.Helper()
	dir := t.TempDir()
	s := newScannerSetup(t, func(c *config.Config) {
		c.PublishDir = dir
		withScanner(virusscantest.NewClamd(t).Address)(c)
	})
	s.admin.want(204, "PUT", "/api/v1/admin/export-policy", map[string]any{"rules": []any{}, "limits": map[string]any{
		"max_export_mib": 100, "max_import_mib": 100, "public_sites_enabled": true, "public_links_enabled": true}})
	_, shown := s.owner.upload(s.page, "photo.jpg", string(jpegWithMetadata(t)))
	s.owner.file(s.page, "virus.txt", string(virusscantest.EICAR()))
	s.owner.publish(s.page, "Report", 1, map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "image", "attrs": map[string]any{"attachment_id": uploadedID(t, shown), "alt": "A view"}}}})
	return &quarantineSite{scannerSetup: s, site: &siteEnv{env: s.env, dir: dir, owner: s.owner, admin: s.admin, space: s.space, home: s.page}}
}

// exported is what a Markdown export of the page holds, by name, failing on any trace of EICAR.
func (q *quarantineSite) exported() []string {
	q.t.Helper()
	run := q.owner.export(map[string]any{"space_id": q.space, "root_id": q.page, "format": "markdown"})
	var names []string
	for name, content := range zipNames(q.t, q.owner.exportFile(run["id"].(string))) {
		if strings.Contains(content, "EICAR") || strings.Contains(name, "virus") {
			q.t.Fatalf("a rejected file went into the export: %s", name)
		}
		names = append(names, name)
	}
	return names
}

// linkedImage is the image as a new public link of the page serves it, or nothing.
func (q *quarantineSite) linkedImage() string {
	q.t.Helper()
	// A new link each time, so it is built from the files as they are now; the first time there
	// is none to remove, which answers as it may.
	q.owner.do("DELETE", "/api/v1/pages/"+q.page+"/public-link", nil)
	link := q.owner.ok("PUT", "/api/v1/pages/"+q.page+"/public-link", map[string]any{})
	return linkFile(q.site, link["path"].(string), "files/1.jpg")
}

func hasPhoto(names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return strings.HasSuffix(name, "photo.jpg") })
}

func TestAFileInQuarantineIsLeftOutOfExportsCopiesAndPublicLinks(t *testing.T) {
	q := newQuarantineSite(t)
	if hasPhoto(q.exported()) || q.linkedImage() != "" {
		t.Fatal("a file in quarantine went into an export or onto a public link")
	}
	copied := q.owner.ok("POST", "/api/v1/pages/"+q.page+"/copy", map[string]any{})["id"].(string)
	if copies := rowsOf(q.owner, copied); copies["photo.jpg"]["quarantine"] != "pending" || copies["virus.txt"]["quarantine"] != "pending" {
		t.Fatalf("a copy carries the quarantine along: %+v", copies)
	}

	// After the scan the clean files come out, copies too, and the rejected ones never.
	q.scan()
	if copies := rowsOf(q.owner, copied); copies["photo.jpg"]["quarantine"] != nil || copies["virus.txt"]["quarantine"] != "rejected" {
		t.Fatalf("each copy is scanned itself: %+v", copies)
	}
	if q.linkedImage() == "" || !hasPhoto(q.exported()) {
		t.Fatal("a released image goes onto the link and into the export")
	}
}

func TestAFileInQuarantineStaysOutOfZipsAndBundlesAndAReleaseCarriesItsState(t *testing.T) {
	e := newEnvWith(t, withScanner(virusscantest.NewClamd(t).Address))
	setScanning(admin(e), true)
	w := newPubWorld(e, "SCAN")
	page := w.page(w.writer, w.draftHome, "Forms", "f")
	form := w.writer.file(page, "form.txt", "the form")
	virus := w.writer.file(page, "virus.txt", string(virusscantest.EICAR()))
	// A release copies the files the page shows.
	fileNode := func(id, name string) map[string]any {
		return map[string]any{"type": "file", "attrs": map[string]any{"attachment_id": id, "filename": name}}
	}
	w.edit(w.writer, page, "Forms", docOf(fileNode(form, "form.txt"), fileNode(virus, "virus.txt")))
	e.runTask("scan-files")

	resp, body := e.do(w.writer.c, http.MethodGet, "/api/v1/pages/"+page+"/attachments.zip", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a zip of the files that passed: %d", resp.StatusCode)
	}
	wantOnlyTheForm(t, "the zip of the files", zipNames(t, []byte(body)))
	wantOnlyTheForm(t, "the bundle", zipNames(t, bundleOf(t, w.admin, w.draft)))

	// The copy for the readers keeps what the scanner said.
	w.release(w.admin, page, "")
	released := rowsOf(w.admin, w.twin(page))
	if released["form.txt"]["quarantine"] != nil || released["virus.txt"]["quarantine"] != "rejected" {
		t.Fatalf("the released copies: %+v", released)
	}
}

// wantOnlyTheForm fails when what holds files holds EICAR, or not the form that passed.
func wantOnlyTheForm(t *testing.T, what string, files map[string]string) {
	t.Helper()
	hasForm := false
	for name, content := range files {
		if strings.Contains(content, "EICAR") || strings.Contains(name, "virus") {
			t.Fatalf("%s holds the rejected file: %s", what, name)
		}
		hasForm = hasForm || content == "the form"
	}
	if !hasForm {
		t.Fatalf("%s left out the file that passed", what)
	}
}

// heldFile is the row of the quarantine of the administration for the file named name.
func (s *scannerSetup) heldFile(name string) map[string]any {
	s.t.Helper()
	for _, f := range s.heldFiles() {
		if f["filename"] == name {
			return f
		}
	}
	s.t.Fatalf("%s is not in the quarantine", name)
	return nil
}

// zipOfZeros is a zip of one member of size zero bytes, which packs into a few kilobytes.
func zipOfZeros(t *testing.T, size int) string {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.Create("zeros.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(make([]byte, size)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestAFilePastTheScannerLimitsWaitsUntilSomeoneActs(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	s := newScannerSetup(t, func(c *config.Config) {
		withScanner(clamd.Address)(c)
		c.VirusScannerMaxFileMiB, c.VirusScannerMaxScanMiB = 1, 4
	})
	packed := s.owner.file(s.page, "packed.zip", zipOfZeros(t, 1<<20+1))
	s.scan()
	s.scan()
	wantHeldBack(s.env, s.owner, contentOf(packed), "file_being_scanned")
	held := s.heldFile("packed.zip")
	if held["state"] != "pending" || held["problem"] != attachments.ProblemTooLarge || held["attempts"] != float64(1) || len(clamd.Scanned()) != 0 {
		t.Fatalf("a file past the limits is neither sent nor tried again by itself: %+v, %d sent", held, len(clamd.Scanned()))
	}
	if n := s.count("SELECT count(*) FROM file_quarantine WHERE next_try_at = 'infinity'"); n != 1 {
		t.Fatalf("%d files wait for someone to act, want the one", n)
	}

	// Scan again tries once more, with the limits as they are.
	s.admin.want(204, "POST", "/api/v1/admin/virus-scanner/files/"+held["id"].(string)+"/scan", nil)
	s.scan()
	if again := s.heldFile("packed.zip"); again["problem"] != attachments.ProblemTooLarge || again["attempts"] != float64(2) {
		t.Fatalf("asked again: %+v", again)
	}
	// Turning the part off lets it out, as every file that was not scanned (D8).
	setScanning(s.admin, false)
	s.scan()
	wantServed(s.env, s.owner, contentOf(packed), zipOfZeros(t, 1<<20+1))
}

func TestClamdAtItsLimitsIsTooLargeToScanAndNoFinding(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	clamd.Answer(func([]byte) string { return "stream: Heuristics.Limits.Exceeded.MaxScanSize FOUND" })
	s := newScannerSetup(t, withScanner(clamd.Address))
	s.owner.file(s.page, "deep.zip", zipOfZeros(t, 10))
	s.scan()
	if held := s.heldFile("deep.zip"); held["state"] != "pending" || held["problem"] != attachments.ProblemTooLarge || s.auditActions("attachment.scan_rejected") != 0 {
		t.Fatalf("clamd at its limits: %+v", held)
	}
}

func TestWithTheScannerOffEveryFileOpensAtOnce(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	e := newEnvWith(t, withScanner(clamd.Address))
	root := admin(e)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, _ := owner.space("ENG")
	page := owner.page(space, nil, "Report", "words")

	status, body := owner.upload(page, "plan.txt", "clean words")
	if status != 201 || strings.Contains(body, "quarantine") {
		t.Fatalf("%d %s", status, body)
	}
	wantServed(e, owner, contentOf(uploadedID(t, body)), "clean words")
	e.runTask("scan-files")
	root.want(404, "GET", "/api/v1/admin/virus-scanner", nil)
	if got := owner.ok("GET", "/api/v1/system/capabilities", nil); got["virus_scanner"] != false || len(clamd.Scanned()) != 0 {
		t.Fatalf("with the part off no file is scanned: %v", got)
	}

	// A file that waits when the part goes off is released, with an audit event.
	setScanning(root, true)
	waiting := owner.file(page, "later.txt", "later words")
	setScanning(root, false)
	e.runTask("scan-files")
	wantServed(e, owner, contentOf(waiting), "later words")
	if e.auditActions("attachment.scan_skipped") != 1 || len(clamd.Scanned()) != 0 {
		t.Fatal("the release without a scan is audited")
	}
}

func TestOnlyAnAdministratorSeesTheQuarantine(t *testing.T) {
	s := newScannerSetup(t, func(*config.Config) {})
	s.owner.file(s.page, "plan.txt", "clean words")
	held := s.heldFiles()[0]
	s.owner.want(403, "GET", "/api/v1/admin/virus-scanner", nil)
	s.owner.want(403, "POST", "/api/v1/admin/virus-scanner/files/"+held["id"].(string)+"/scan", nil)
	s.admin.want(404, "POST", "/api/v1/admin/virus-scanner/files/"+s.page+"/scan", nil)
	if s.auditActions("attachment.scan_requested") != 0 {
		t.Fatal("nothing was asked")
	}
	// The module checks again, so no caller that skips the route reaches it.
	owner := identity.Caller{UserID: uuid.MustParse(s.owner.id)}
	if _, err := s.app.VirusScannerView(context.Background(), owner); !isForbidden(err) {
		t.Fatalf("view: %v", err)
	}
	if err := s.app.ScanFileAgain(context.Background(), owner, uuid.MustParse(held["id"].(string))); !isForbidden(err) {
		t.Fatalf("scan again: %v", err)
	}
}

func isForbidden(err error) bool {
	e, ok := apperr.As(err)
	return ok && e.Kind == apperr.KindForbidden
}

// A node of the previous release does not know the quarantine and would serve a file that waits,
// so the part cannot be turned on while one runs (spec 111, D10).
func TestTheScannerStaysOffWhileAnOlderReleaseRuns(t *testing.T) {
	e := newEnvWith(t, withScanner(virusscantest.NewClamd(t).Address))
	root := admin(e)
	e.sql(`INSERT INTO nodes (id, role, version, max_migration, last_seen_at) VALUES (gen_random_uuid(), 'all', 'older', 90, now())`)
	out := root.want(409, "PUT", "/api/v1/admin/experimental", map[string]any{"on": []string{scannerPart}})
	if !strings.Contains(out, "older_release_running") {
		t.Fatalf("refusal: %s", out)
	}
	e.sql(`UPDATE nodes SET last_seen_at = now() - interval '1 hour' WHERE version = 'older'`)
	setScanning(root, true)
}

// A file that comes in with a bundle from another instance is an upload like any other.
func TestAFileFromABundleWaitsForTheScanner(t *testing.T) {
	clamd := virusscantest.NewClamd(t)
	e := newEnvWith(t, withScanner(clamd.Address))
	root := admin(e)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, _ := owner.space("SRC")
	page := owner.page(space, nil, "Bundled", "first")
	owner.file(page, "a.txt", "hello")
	data := bundleOf(t, owner, space)

	setScanning(root, true)
	status, got := root.post("/api/v1/admin/bundles?filename=b.zip", data)
	if status != 202 {
		t.Fatalf("%d %v", status, got)
	}
	e.runJobs()
	id := got["id"].(string)
	root.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "COPY"})
	if done := root.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	waiting := func() int {
		var n int
		if err := e.app.Pool().QueryRow(context.Background(), `SELECT count(*) FROM file_quarantine q JOIN attachments a ON a.id = q.attachment_id
			JOIN spaces s ON s.id = a.space_id WHERE s.key = 'COPY' AND q.state = 'pending'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := waiting(); n != 1 {
		t.Fatalf("%d files of the bundle wait", n)
	}
	e.runTask("scan-files")
	if n := waiting(); n != 0 || len(clamd.Scanned()) != 1 {
		t.Fatalf("%d files wait after the scan", n)
	}
}
